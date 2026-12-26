const { createHash } = require('node:crypto');
const { lstatSync, readFileSync } = require('node:fs');
const { join } = require('node:path');
const { gzipSync, gunzipSync } = require('node:zlib');

function sha256(bytes) {
    return createHash('sha256').update(bytes).digest('hex');
}

// Only the two reports verified by stage-inventory.sh are eligible for publication.
module.exports = async function publishStock({ origin, run, getIDToken, directory = 'deploy', request = fetch }) {
    if (origin !== 'https://cask-watch-stock.spahrj.workers.dev') {
        throw new Error('Unexpected stock service origin');
    }
    if (!/^[1-9][0-9]*$/.test(run) || !Number.isSafeInteger(Number(run))) {
        throw new Error('Invalid inventory refresh number');
    }

    const files = ['nc', 'va'].map(region => {
        const name = `inventory-${region}.json`;
        const path = join(directory, name);
        const stat = lstatSync(path);
        if (!stat.isFile() || stat.size < 2 || stat.size > 64 * 1024 * 1024) {
            throw new Error(`Invalid staged report ${name}`);
        }
        return { name, region, path };
    });

    const token = await getIDToken(origin);
    if (!token) throw new Error('Missing publisher identity');
    async function send(method, name, body, extraHeaders) {
        const response = await request(`${origin}/publish/${run}/${name}`, {
            method, body, redirect: 'error', signal: AbortSignal.timeout(60_000),
            headers: {
                'Authorization': `Bearer ${token}`, 'Content-Type': 'application/json', ...extraHeaders
            }
        });
        await response.body?.cancel();
        if (!response.ok) throw new Error(`Stock publication failed for ${name} (HTTP ${response.status})`);
    }

    const hashes = {};
    for (const { region, path, name } of files) {
        const bytes = readFileSync(path);
        hashes[region] = sha256(bytes);
        const packed = gzipSync(bytes, { level: 9 });
        if (packed.length >= bytes.length) {
            await send('PUT', name, bytes, { 'X-Content-SHA256': hashes[region] });
            continue;
        }

        // Verify the exact original bytes here, keeping compression off the Worker.
        // Upload an opaque gzip file so HTTP intermediaries leave the bytes alone.
        if (!gunzipSync(packed, { maxOutputLength: bytes.length }).equals(bytes)) {
            throw new Error(`Compression check failed for ${name}`);
        }
        await send('PUT', name, packed, {
            'Content-Type': 'application/gzip',
            'X-Content-SHA256': sha256(packed),
            'X-Inventory-SHA256': hashes[region],
            'X-Inventory-Length': String(bytes.length)
        });
    }
    await send('POST', 'commit', JSON.stringify(hashes));
};
