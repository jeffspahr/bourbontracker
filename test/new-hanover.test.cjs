const assert = require('node:assert/strict');
const { execFileSync } = require('node:child_process');
const fs = require('node:fs');
const { tmpdir } = require('node:os');
const { join } = require('node:path');
const test = require('node:test');
const { gunzipSync } = require('node:zlib');
const seed = require('../reports/new-hanover.json');
const catalog = require('../nc-products.json');
const { header, ledger, historyCSV, newHanoverReport, parseCapture, readNewHanover, reviewQueue } = require('../scripts/new-hanover.cjs');
const publish = require('../scripts/publish-stock.cjs');

const root = join(__dirname, '..');
const changed = '17720,2027-01-02T01:40:00Z,stocked,6995,7,2,011:4 002:3';
const missing = '17720,2027-01-02T01:42:00Z,no_exact_match,,,,';
const capture = (row, products = catalog) => [{ csv: header + '\r\n' + row + '\r\n', catalog: products }];

function temporary(t) {
    const dir = fs.mkdtempSync(join(tmpdir(), 'new-hanover-'));
    t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
    return dir;
}

function save(dir, history) {
    fs.writeFileSync(join(dir, ledger), history.map(record => JSON.stringify(record) + '\n').join(''));
}

test('the first history reconstructs the original report and retries never invent new check times', t => {
    const dir = temporary(t);
    const first = readNewHanover(dir);
    assert.deepEqual(first.report, newHanoverReport(seed));
    assert.equal(first.history.length, 15);
    assert.equal(first.report.rows.reduce((n, r) => n + r['bt.quantity'], 0), 85);
    assert.equal(first.history.filter(r => !('stores' in r)).length, 11);
    save(dir, first.history);
    assert.deepEqual(readNewHanover(dir, { required: true }), first);
    const again = capture('17720,2027-01-02T01:21:19.368Z,stocked,6995,1,1,002:1');
    assert.deepEqual(readNewHanover(dir, { incoming: again }), first);
});

test('only the checked code advances, including unchanged counts and later inconclusive searches', t => {
    const dir = temporary(t);
    const update = capture(changed);
    const { report, history, added } = readNewHanover(dir, { incoming: [...update, ...update] });
    assert.equal(added, 1);
    assert.deepEqual(report.watch.filter(w => w.productId !== '17720'), seed.watch.filter(w => w.productId !== '17720'));
    assert.equal(report.rows.find(row => row['bt.productId'] === '17720' && row['bt.mixedUse'])['bt.quantity'], 4);
    assert.equal(history.at(-1).stores[1].mixedUse, true);
    save(dir, history);
    const next = readNewHanover(dir, { incoming: [
        ...capture(changed.replace('01:40', '01:41')), ...capture(missing), ...update
    ] });
    assert.equal(next.added, 2);
    assert.equal(next.history.length, 18);
    assert.equal(next.history.at(-2).quantity, 7);
    assert.ok(!('quantity' in next.history.at(-1)));
    assert.equal(next.report.rows.some(row => row['bt.productId'] === '17720'), false);
    assert.equal(next.report.watch.find(w => w.productId === '17720').status, 'no_exact_match');
    assert.throws(() => readNewHanover(dir, { incoming: capture(changed.replace('6995', '5995')) }), /conflicting/);
    assert.throws(() => readNewHanover(dir, { incoming: capture(changed.replace('01:40', '01:38')) }), /older/);
});

test('a catalog change or removal cannot turn the same capture into a new observation', t => {
    const dir = temporary(t);
    const line = '27127,2027-01-02T01:45:00Z,stocked,3995,5,1,009:5';
    const { history } = readNewHanover(dir, { incoming: capture(line) });
    save(dir, history);
    const revised = [{ nc_code: '27127', brand_name: 'Reclassified', size: '.75L', listing_type: 'Limited' }];
    for (const products of [revised, []]) {
        const result = readNewHanover(dir, { incoming: capture(line, products) });
        assert.equal(result.added, 0);
        assert.deepEqual(result.history, history);
        assert.throws(() => readNewHanover(dir, { incoming: capture(line.replace('3995', '4995'), products) }), /conflicting/);
    }
    assert.throws(() => readNewHanover(dir, { incoming: capture(line.replace('01:45', '01:46'), []) }), /known NC code/);
});

test('manual review waits a day from each actual search without making requests', t => {
    const dir = temporary(t);
    const { history } = readNewHanover(dir, { incoming: capture(changed) });
    const start = Date.parse('2027-01-03T01:12:23Z');
    assert.equal(reviewQueue(history, start - 1).some(row => row.due), false);
    assert.deepEqual(reviewQueue(history, start).filter(row => row.due).map(row => row.productId), ['17641', '23241']);
    const queue = reviewQueue(history, Date.parse('2027-01-03T01:39:59Z'));
    assert.equal(queue.length, 15);
    assert.deepEqual(queue.filter(row => !row.due).map(row => row.productId), ['17720']);
});

test('reject malformed captures, ambiguous store totals and unverified zeros', () => {
    for (const row of [
        missing.replace('no_exact_match', 'out_of_stock'), missing + '0', missing.replace(',,,,', ',0,0,0,'),
        changed.replace('17720', '99999'), changed.replace('17720', '1772'), changed.replace('2027', '2999'),
        changed.replace('01-02T', '02-30T'), changed.replace('00Z', '00'), changed.replace('6995', '6e3'),
        changed.replace('011:4', '003:4'), changed.replace('011:4', '002:4'), changed.replace('002:3', '002:0'),
        changed.replace('002:3', '002:2'), changed.replace(',7,2,', ',7,3,'), changed + ',anything'
    ]) assert.throws(() => parseCapture(header + '\n' + row, catalog), /New Hanover/, row);
    assert.throws(() => parseCapture(header + '\n', catalog), /New Hanover/);
    assert.throws(() => parseCapture('x'.repeat(65536), catalog), /oversized/);
});

test('after cutover, missing, incomplete, invalid and repeated saved observations fail closed', t => {
    const dir = temporary(t);
    const { history } = readNewHanover(dir);
    const load = () => readNewHanover(dir, { required: true });
    assert.throws(load, /missing published history/);
    save(dir, history.slice(1));
    assert.throws(load, /lost the original/);
    save(dir, [...history, history[0]]);
    assert.throws(load, /duplicate/);
    const [bad] = parseCapture(header + '\n' + changed, catalog);
    bad.stores[1].mixedUse = false;
    save(dir, [...history, bad]);
    assert.throws(load, /store totals/);
    save(dir, history);
    fs.appendFileSync(join(dir, ledger), '{"productId"');
    assert.throws(load, /truncated/);
});

test('supplemental checks appear only in the download and empty store cells are unknown', t => {
    const folder = temporary(t);
    const incoming = capture('27127,2027-01-02T01:41:11Z,stocked,3995,5,1,009:5');
    const { history, report } = readNewHanover(folder, { incoming });
    assert.deepEqual(report, newHanoverReport(seed));
    const csv = historyCSV(history).split('\r\n');
    assert.equal(csv.length, 18);
    assert.equal((csv[0].match(/mixed use/g) || []).length, 2);
    assert.match(csv[1], /"no_exact_match"(,""){12},"unknown","https:/);
    assert.match(csv.at(-2), /"supplemental","stocked","39.95","5","1"(,""){6},"5","",""/);
    assert.match(historyCSV([{ ...history.at(-1), productName: '=1+"x"' }]), /"'=1\+""x"""/);
});

test('offline refresh, Pages and Stash select the same numbered history and preserve the other files', async t => {
    const dir = temporary(t);
    const snapshot = join(dir, 'snapshots/inventory-1340');
    fs.mkdirSync(snapshot, { recursive: true });
    fs.copyFileSync(join(__dirname, 'new-inventory-nc.json'), join(snapshot, 'inventory-nc.json'));
    fs.writeFileSync(join(snapshot, 'inventory-va.json'), '[]');
    fs.writeFileSync(join(snapshot, 'nc-catalog.json'), JSON.stringify(catalog));
    const run = (cmd, args, env = {}) => execFileSync(cmd, args, { cwd: dir, env: { PATH: process.env.PATH, ...env }, stdio: 'pipe' });
    const prepare = env => run('bash', [join(root, 'scripts/prepare-boards.sh')], env);
    const upload = { IMPORT_ONLY: 'true', NEW_HANOVER_CSV: header + '\n' + changed };
    for (const extra of [{ HIGHPOINT_CSV: 'conflict' }, { DURHAM_ONLY: 'true' }, { CACHED_ONLY: 'true' }]) {
        assert.throws(() => prepare({ ...upload, ...extra }));
    }
    assert.throws(() => prepare({ ...upload, IMPORT_ONLY: 'false' }));
    assert.throws(() => prepare({ ...upload, NEW_HANOVER_REQUIRED: 'true' }));
    prepare(upload);
    const before = fs.readFileSync(join(dir, ledger));
    for (const name of fs.readdirSync(snapshot)) {
        assert.deepEqual(fs.readFileSync(join(dir, name)), fs.readFileSync(join(snapshot, name)));
    }
    assert.equal(fs.existsSync(join(dir, 'inventory-checks.state')), false);
    run('bash', [join(root, 'scripts/stage-inventory.sh'), '--check-refresh']);
    fs.writeFileSync(join(snapshot, ledger), before);
    prepare({ NEW_HANOVER_REQUIRED: 'true' });
    assert.deepEqual(fs.readFileSync(join(dir, ledger)), before);
    assert.throws(() => prepare({ ...upload, NEW_HANOVER_CSV: header + '\n' + changed + '\ninvalid' }));
    assert.deepEqual(fs.readFileSync(join(dir, ledger)), before);

    fs.copyFileSync(join(root, 'index.html'), join(dir, 'index.html'));
    run(process.execPath, [join(root, 'scripts/embed-watch.cjs'), 'index.html', '--new-hanover', snapshot]);
    const html = fs.readFileSync(join(dir, 'index.html'), 'utf8');
    const checks = JSON.parse(html.match(/id="newhanover-watch">(.+?)<\/script>/)[1]);
    assert.equal(checks.find(w => w.productId === '17720').quantity, 7);
    assert.match(html, /href="new-hanover-history.csv" download/);
    assert.match(fs.readFileSync(join(dir, 'new-hanover-history.csv'), 'utf8'), /01:40:00Z","17720"/);
    const sent = new Map();
    await publish({ origin: 'https://cask-watch-stock.spahrj.workers.dev', run: '1344', directory: dir, snapshot,
        getIDToken: async () => 'offline',
        request: async (url, options) => {
            sent.set(url.split('/').pop(), options.body);
            return new Response(null, { status: 204 });
        } });
    const decoded = JSON.parse(gunzipSync(sent.get('inventory-newhanover.json')));
    assert.deepEqual(decoded.watch, checks);
    assert.match(sent.get('products-newhanover.txt').toString(), /"id":"17720".*?"units":7/);
});
