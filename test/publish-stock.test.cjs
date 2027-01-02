const assert = require('node:assert/strict');
const { createHash } = require('node:crypto');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const test = require('node:test');
const { gunzipSync } = require('node:zlib');
const compactStock = require('../scripts/compact-stock.cjs');
const productIndex = require('../scripts/product-index.cjs');
const publishStock = require('../scripts/publish-stock.cjs');

const origin = 'https://cask-watch-stock.spahrj.workers.dev';

function fixture(t) {
    const directory = fs.mkdtempSync(path.join(os.tmpdir(), 'publish-stock-'));
    t.after(() => fs.rmSync(directory, { recursive: true }));
    fs.copyFileSync(path.join(__dirname, 'new-inventory-nc.json'), path.join(directory, 'inventory-nc.json'));
    fs.writeFileSync(path.join(directory, 'inventory-va.json'), '[]\n');
    fs.writeFileSync(path.join(directory, 'nc-catalog.json'), '[]');
    return { origin, directory, run: '42', newHanover: null };
}

const observedAt = '2026-12-26T00:00:03.987654321Z';
const watch = [
    { productId: '18366', productName: 'B 750 ml', observedAt, status: 'stocked' },
    { productId: '00026', productName: 'A 750 ml', observedAt, status: 'not_listed' },
    { productId: '20195', productName: 'C 750 ml', observedAt: '2026-12-26T00:00:05Z', status: 'out_of_stock' }
];
const stock = {
    '@timestamp': observedAt, 'bt.productId': '18366', 'bt.productName': 'B 750 ml', 'bt.quantity': 7,
    'bt.priceCents': 4000, 'bt.listingType': 'Limited', 'bt.state': 'NC', 'bt.board': 'Durham', 'bt.county': 'Durham',
    'bt.storeId': 'durham-store-10', 'bt.storeAddress': '5608 Hwy 55, Durham, NC', 'bt.mixedUse': true,
    'bt.sourceDate': '2026-12-09',
    'bt.storeurl': 'https://www.durhamabc.com/stores/10', 'geo.location': { lat: 35.8865, lon: -78.8955 }
};

function writeDurham(directory, rows, checks) {
    fs.writeFileSync(path.join(directory, 'inventory-durham.json'), JSON.stringify(rows));
    fs.writeFileSync(path.join(directory, 'durham-watch.json'), JSON.stringify(checks));
}

test('a single identity publishes compact reports and commits the hashes of their uncompressed bytes', async t => {
    const input = fixture(t);
    const audiences = [];
    const calls = [];
    await publishStock({
        ...input,
        getIDToken: async audience => { audiences.push(audience); return 'test'; },
        request: async (url, options) => {
            calls.push({ url, ...options });
            return new Response(null, { status: 204 });
        }
    });
    assert.deepEqual(audiences, [origin]);
    const lookups = calls.splice(2, 2);
    assert.deepEqual(lookups.map(({ url }) => url), ['nc', 'va'].map(region => `${origin}/publish/42/products-${region}.txt`));
    for (const { headers, body } of lookups) {
        assert.equal(headers['Content-Type'], 'text/plain');
        assert.equal(headers['X-Content-SHA256'], createHash('sha256').update(body).digest('hex'));
    }
    assert.equal(calls.length, 3);
    for (const call of calls) {
        assert.equal(call.headers.Authorization, 'Bearer test');
        assert.equal(call.headers['Content-Encoding'], undefined);
        assert.equal(call.redirect, 'error');
    }
    const hashes = {};
    for (const [i, region] of ['nc', 'va'].entries()) {
        const name = `inventory-${region}.json`;
        const rows = JSON.parse(fs.readFileSync(path.join(input.directory, name)));
        const bytes = Buffer.from(JSON.stringify(compactStock(rows, region.toUpperCase())));
        hashes[region] = createHash('sha256').update(bytes).digest('hex');
        assert.equal(calls[i].method, 'PUT');
        assert.equal(calls[i].url, `${origin}/publish/42/${name}`);
        const { body, headers } = calls[i];
        assert.equal(headers['X-Content-SHA256'], createHash('sha256').update(body).digest('hex'));
        if (region === 'nc') {
            assert.equal(headers['Content-Type'], 'application/gzip');
            assert.equal(headers['X-Inventory-SHA256'], hashes[region]);
            assert.equal(headers['X-Inventory-Length'], String(bytes.length));
            assert.ok(body.length < bytes.length);
            assert.deepEqual(gunzipSync(body), bytes);
        } else {
            assert.equal(headers['Content-Type'], 'application/json');
            assert.equal(headers['X-Inventory-SHA256'], undefined);
            assert.equal(headers['X-Inventory-Length'], undefined);
            assert.deepEqual(body, bytes);
        }
    }
    assert.equal(calls[2].method, 'POST');
    assert.equal(calls[2].headers['Content-Type'], 'application/json');
    assert.equal(calls[2].url, `${origin}/publish/42/commit`);
    assert.deepEqual(JSON.parse(calls[2].body), hashes);
});

test('a replay adds only current Durham stock and coverage, with identical original reports and commit', async t => {
    const input = fixture(t);
    const snapshot = path.join(input.directory, 'snapshot');
    fs.mkdirSync(snapshot);
    const calls = [];
    const replay = () => publishStock({
        ...input, snapshot, getIDToken: async () => 'test',
        request: async (url, { method, headers, body }) => {
            if (!url.includes('/products-')) calls.push({ url, method, headers, body });
            return new Response(null);
        }
    });
    await replay();
    const pair = calls.splice(0);
    fs.writeFileSync(path.join(snapshot, 'durham-history.jsonl'), 'private history');
    fs.writeFileSync(path.join(snapshot, 'nc-catalog.json'), 'unused catalog');
    writeDurham(snapshot, [{ ...stock, history: [1], 'geo.location': { ...stock['geo.location'], extra: 1 } }],
        watch.map(item => ({ ...item, stores: [1] })));
    await replay();
    assert.equal(calls.length, 4);
    assert.deepEqual([calls[0], calls[1], calls[3]], pair);
    const { method, url, headers, body } = calls[2];
    assert.equal(method, 'PUT');
    assert.equal(url, `${origin}/publish/42/inventory-durham.json`);
    assert.equal(headers['Content-Type'], 'application/gzip');
    assert.equal(headers['X-Content-SHA256'], createHash('sha256').update(body).digest('hex'));
    const bytes = gunzipSync(body);
    assert.equal(headers['X-Inventory-SHA256'], createHash('sha256').update(bytes).digest('hex'));
    assert.equal(headers['X-Inventory-Length'], String(bytes.length));
    assert.deepEqual(JSON.parse(bytes), {
        ...compactStock([stock], 'NC'), watch
    });
    assert.doesNotMatch(bytes.toString(), /history|extra/);
    assert.ok(!fs.existsSync(path.join(input.directory, 'inventory-durham.json')));
});

test('replaying the checked-in New Hanover watch adds just the board report and chat lookup', async t => {
    const input = fixture(t);
    writeDurham(input.directory, [stock], watch);
    const calls = [];
    const replay = async () => {
        await publishStock({
            ...input, getIDToken: async () => 'test',
            request: async (url, { method, body, headers }) => {
                calls.push({ url, method, body, headers });
                return new Response(null);
            }
        });
        return calls.splice(0);
    };
    const prior = await replay();
    delete input.newHanover; // Use the same snapshot and options as the workflow.
    const published = await replay();
    assert.deepEqual(await replay(), published);
    assert.deepEqual(published.filter(call => !call.url.includes('-newhanover.')), prior);
    const [report, lookup] = published.filter(call => call.url.includes('-newhanover.'));
    const source = require('../reports/new-hanover.json');
    assert.equal(report.method, 'PUT');
    assert.equal(report.url, origin + '/publish/42/inventory-newhanover.json');
    const bytes = gunzipSync(report.body);
    assert.equal(report.headers['X-Inventory-SHA256'], createHash('sha256').update(bytes).digest('hex'));
    assert.deepEqual(JSON.parse(bytes), { ...compactStock(source.stock, 'NC'), watch: source.watch });
    assert.equal(lookup.method, 'PUT');
    assert.equal(lookup.url, origin + '/publish/42/products-newhanover.txt');
    assert.equal(lookup.body.toString(), productIndex(source.stock));
    assert.equal(lookup.headers['X-Content-SHA256'], createHash('sha256').update(lookup.body).digest('hex'));
    assert.equal(published.at(-1).url, origin + '/publish/42/commit');
});

test('unknown New Hanover searches have no counts, and a conflicting board upload stops publication', async t => {
    const input = fixture(t);
    input.newHanover = {
        watch: require('../reports/new-hanover.json').watch.map(({ productId, productName, observedAt }) =>
            ({ productId, productName, observedAt, status: 'no_exact_match' })),
        stock: []
    };
    const calls = [];
    await assert.rejects(publishStock({
        ...input, getIDToken: async () => 'test',
        request: async (url, { body }) => {
            const name = new URL(url).pathname.split('/').pop();
            calls.push(name);
            if (name !== 'inventory-newhanover.json') return new Response(null);
            assert.deepEqual(JSON.parse(gunzipSync(body)), {
                state: 'NC', stores: [], products: [], watch: input.newHanover.watch
            });
            return new Response(null, { status: 409 });
        }
    }), /inventory-newhanover.json .*409/);
    assert.deepEqual(calls, ['inventory-nc.json', 'inventory-va.json', 'inventory-newhanover.json']);
});

test('invalid New Hanover counts or coverage stop before identity or upload', async t => {
    const input = fixture(t);
    input.getIDToken = () => assert.fail('unexpected identity request');
    input.request = () => assert.fail('unexpected upload');
    for (const change of [
        ({ watch }) => watch.pop(),
        ({ watch }) => { watch[0].productId = '99999'; },
        ({ watch }) => { watch[0].observedAt = '2026-02-30T12:00:00Z'; },
        ({ watch }) => { watch.find(item => item.status === 'no_exact_match').quantity = 0; },
        ({ watch }) => { watch.find(item => item.status === 'no_exact_match').status = 'out_of_stock'; },
        ({ watch }) => { watch.find(item => item.status === 'stocked').locations++; },
        ({ stock }) => stock.pop(),
        ({ stock }) => stock.push(stock[0]),
        ({ stock }) => { stock[0]['bt.quantity']++; },
        ({ stock }) => { stock[0]['@timestamp'] = observedAt; },
        ({ stock }) => { stock[0]['bt.board'] = 'Durham'; },
        ({ stock }) => { stock[0]['bt.storeId'] = 'newhanover-store-003'; },
        ({ stock }) => { stock.find(row => row['bt.mixedUse'])['bt.mixedUse'] = false; },
        ({ stock }) => { stock[0]['bt.sourceDate'] = '2026-10-25'; },
        ({ stock }) => { stock[0]['geo.location'].lat = 91; },
        ({ stock }) => { stock[0]['bt.storeurl'] = 'https://example.com/'; }
    ]) {
        const report = structuredClone(require('../reports/new-hanover.json'));
        change(report);
        await assert.rejects(publishStock({ ...input, newHanover: report }), /New Hanover/);
    }
});

test('Durham coverage with no positive counts is still uploaded and any upload failure stops the commit', async t => {
    const input = fixture(t);
    writeDurham(input.directory, [], watch.slice(1));
    const calls = [];
    await assert.rejects(publishStock({
        ...input, getIDToken: async () => 'test',
        request: async (url, { body }) => {
            const name = new URL(url).pathname.split('/').pop();
            calls.push(name);
            if (name !== 'inventory-durham.json') return new Response(null);
            assert.deepEqual(JSON.parse(gunzipSync(body)), { state: 'NC', stores: [], products: [], watch: watch.slice(1) });
            return new Response(null, { status: 409 });
        }
    }), /inventory-durham.json .*409/);
    assert.deepEqual(calls, ['inventory-nc.json', 'inventory-va.json', 'inventory-durham.json']);
});

test('incomplete or inconsistent Durham snapshots stop before identity or upload', async t => {
    const input = fixture(t);
    input.getIDToken = () => assert.fail('unexpected identity request');
    input.request = () => assert.fail('unexpected upload');
    const reject = () => assert.rejects(publishStock(input), /Durham/);
    const other = { ...stock, 'bt.productId': '00026', 'bt.productName': 'A 750 ml', 'bt.storeAddress': 'Moved' };
    const tooManyStores = Array.from({ length: 11 }, (_, i) => ({
        ...stock, 'bt.storeId': `durham-store-${i + 1}`, 'bt.mixedUse': i >= 9,
        'bt.storeurl': `https://www.durhamabc.com/stores/${i + 1}`
    }));
    for (const [rows, checks] of [
        [[], watch], [[stock, stock], watch], [[stock], []], [[stock], watch.slice(1)],
        [tooManyStores, watch], [[stock, other], [watch[0], { ...watch[1], status: 'stocked' }]],
        [[stock], [{ ...watch[0], status: 'pending' }]], [[stock], [{ ...watch[0], status: 'out_of_stock' }]],
        [[stock], [watch[0], watch[0]]], [[], [{ ...watch[1], observedAt: '2026-02-30T10:00:00Z' }]],
        [[], Array.from({ length: 25 }, (_, i) => ({ ...watch[1], productId: String(10000 + i) }))]
    ]) {
        writeDurham(input.directory, rows, checks);
        await reject();
    }
    for (const change of [
        { 'bt.board': 'Wake' }, { 'bt.county': 'Wake' }, { 'bt.quantity': 0 }, { 'bt.mixedUse': false },
        { 'bt.storeId': '10' }, { 'bt.productName': 'Different' }, { '@timestamp': '2026-12-26T00:00:00Z' },
        { 'bt.quantity': 1_000_000_001 }, { 'bt.sourceDate': '2026-02-29' }, { 'bt.storeAddress': 'ABC\nNC' },
        { 'geo.location': { lat: 0, lon: 0 } },
        { 'geo.location': { lat: 91, lon: -78 } }, { 'bt.storeAddress': '' }
    ]) {
        writeDurham(input.directory, [{ ...stock, ...change }], watch);
        await reject();
    }
    for (const name of ['inventory-durham.json', 'durham-watch.json']) {
        const file = path.join(input.directory, name);
        writeDurham(input.directory, [stock], watch);
        fs.truncateSync(file, 1024 * 1024 + 1);
        await reject();
        fs.unlinkSync(file);
        await reject();
        fs.symlinkSync(path.join(input.directory, 'inventory-va.json'), file);
        await reject();
        fs.unlinkSync(file);
    }
});

test('invalid destinations, run numbers and incomplete pairs fail before requesting an identity', async t => {
    const input = fixture(t);
    input.getIDToken = () => assert.fail('unexpected identity request');
    input.request = () => assert.fail('unexpected upload');
    await assert.rejects(publishStock({ ...input, origin: origin + '.example.com' }), /origin/);
    await assert.rejects(publishStock({ ...input, origin: origin.replace('https:', 'http:') }), /origin/);
    for (const run of ['0', '-1', '1.1', '1/commit', '9007199254740992']) {
        await assert.rejects(publishStock({ ...input, run }), /number/);
    }
    fs.unlinkSync(path.join(input.directory, 'inventory-va.json'));
    await assert.rejects(publishStock(input), { code: 'ENOENT' });
});

test('a failed lookup upload still publishes the reports and then fails the job', async t => {
    const calls = [];
    await assert.rejects(publishStock({
        ...fixture(t), getIDToken: async () => 'test',
        request: async url => {
            const name = new URL(url).pathname.split('/').pop();
            calls.push(name);
            return new Response(null, { status: name.startsWith('products-') ? 503 : 204 });
        }
    }), /products-nc.txt .*503/);
    assert.deepEqual(calls, ['inventory-nc.json', 'inventory-va.json', 'products-nc.txt', 'commit']);
});

test('the product lookup keeps one line per product with its oldest check and fullest stores', () => {
    const row = (id, name, store, units, extra) => ({
        'bt.productId': id, 'bt.productName': name, 'bt.storeId': store, 'bt.storeAddress': store + ' St',
        'bt.quantity': units, '@timestamp': '2026-12-29T07:02:29.123Z', ...extra
    });
    const text = productIndex([
        row('2', "MAKER'S MARK", 'A', 2, { 'bt.priceCents': 4599, 'bt.listingType': 'Listed' }),
        row('1', 'Eagle Rare*', 'A', 1), row('1', 'Eagle Rare*', 'B', 9, { '@timestamp': '2026-12-27T01:00:00Z' }),
        row('1', 'Eagle Rare*', 'C', 3), row('1', 'Eagle Rare*', 'D', 2), row('3', null, 'A', 1)
    ]);
    const [stores, ...lines] = text.trimEnd().split('\n');
    assert.deepEqual(JSON.parse(stores), ['A St', 'B St', 'C St', 'D St']);
    assert.deepEqual(lines.map(line => line.split('\t').slice(0, 3)), [[' eagle rare ', '', ''], [' makers mark ', '4599', 'Listed']]);
    assert.deepEqual(JSON.parse(lines[0].split('\t')[3]), {
        id: '1', name: 'Eagle Rare*', units: 15, stores: 4, top: [[1, 9], [2, 3], [3, 2]], checked: '2026-12-27T01:00:00Z'
    });
    assert.equal(productIndex([]), '[]\n');
});

test('a failed second upload prevents publication and a failed commit fails the job', async t => {
    for (const failure of ['inventory-va.json', 'commit']) {
        const calls = [];
        await assert.rejects(publishStock({
            ...fixture(t),
            getIDToken: async () => 'test',
            request: async url => {
                const name = new URL(url).pathname.split('/').pop();
                calls.push(name);
                return name === failure ? new Response('ignored', { status: 409 }) : new Response(null);
            }
        }), { message: `Stock publication failed for ${failure} (HTTP 409)` });
        assert.equal(calls.at(-1), failure);
    }
});
