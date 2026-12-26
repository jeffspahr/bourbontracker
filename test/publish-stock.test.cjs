const assert = require('node:assert/strict');
const { createHash } = require('node:crypto');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const test = require('node:test');
const { gunzipSync } = require('node:zlib');
const publishStock = require('../scripts/publish-stock.cjs');

const origin = 'https://cask-watch-stock.spahrj.workers.dev';

function fixture(t) {
    const directory = fs.mkdtempSync(path.join(os.tmpdir(), 'publish-stock-'));
    t.after(() => fs.rmSync(directory, { recursive: true }));
    fs.copyFileSync(path.join(__dirname, 'new-inventory-nc.json'), path.join(directory, 'inventory-nc.json'));
    fs.writeFileSync(path.join(directory, 'inventory-va.json'), '[]\n');
    fs.writeFileSync(path.join(directory, 'nc-catalog.json'), '[]');
    return { origin, directory, run: '42' };
}

test('a single identity publishes lossless gzip or smaller plain bytes and commits the original hashes', async t => {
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
    assert.equal(calls.length, 3);
    for (const call of calls) {
        assert.equal(call.headers.Authorization, 'Bearer test');
        assert.equal(call.headers['Content-Encoding'], undefined);
        assert.equal(call.redirect, 'error');
    }
    const hashes = {};
    for (const [i, region] of ['nc', 'va'].entries()) {
        const name = `inventory-${region}.json`;
        const bytes = fs.readFileSync(path.join(input.directory, name));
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
