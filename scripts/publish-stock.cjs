const { createHash } = require('node:crypto');
const { lstatSync, readFileSync } = require('node:fs');
const { join } = require('node:path');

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
        hashes[region] = createHash('sha256').update(bytes).digest('hex');
        await send('PUT', name, bytes, { 'X-Content-SHA256': hashes[region] });
    }
    await send('POST', 'commit', JSON.stringify(hashes));
};
