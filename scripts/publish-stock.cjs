const { createHash } = require('node:crypto');
const { lstatSync, readFileSync } = require('node:fs');
const { join } = require('node:path');
const { gzipSync, gunzipSync } = require('node:zlib');
const readDurham = require('./embed-watch.cjs');
const productIndex = require('./product-index.cjs');

function sha256(bytes) {
    return createHash('sha256').update(bytes).digest('hex');
}

// Only publish the fields the Durham tracker emits, even if an artifact gains extra metadata.
const stockFields = [
    '@timestamp', 'bt.productId', 'bt.productName', 'bt.quantity', 'bt.priceCents', 'bt.listingType',
    'bt.state', 'bt.county', 'bt.board', 'bt.storeId', 'bt.storeAddress', 'bt.storeurl', 'bt.mixedUse', 'bt.sourceDate'
];

// Keep the optional board separate from the Wake and Virginia files staged for Pages.
function durhamReport(snapshot) {
    const watchPath = join(snapshot, 'durham-watch.json');
    const inputs = [watchPath, join(snapshot, 'inventory-durham.json')].map(path =>
        lstatSync(path, { throwIfNoEntry: false }));
    if (inputs.every(file => !file)) return;
    if (inputs.some(file => !file?.isFile() || file.size < 2 || file.size > 1024 * 1024)) {
        throw new Error('Invalid or incomplete Durham snapshot');
    }

    const { stock: rows, watch } = readDurham(watchPath);
    const products = new Map();
    for (const { productId, productName, observedAt } of watch) {
        if (productName.length > 512 || !/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,9})?Z$/.test(observedAt) ||
            !observedAt.startsWith(new Date(observedAt).toISOString().slice(0, 19))) {
            throw new Error('Invalid Durham coverage');
        }
        products.set(productId, productName);
    }
    const stores = new Map();
    const stock = rows.map(row => {
        const store = /^durham-store-([1-9]\d{0,2})$/.exec(row['bt.storeId'])?.[1];
        const { lat, lon } = row['geo.location'] ?? {};
        const { 'bt.storeAddress': address, 'bt.priceCents': price, 'bt.mixedUse': mixedUse = false } = row;
        const date = row['bt.sourceDate'];
        if (!store || row['bt.county'] !== 'Durham' || row['bt.quantity'] > 1_000_000_000 ||
            mixedUse !== (store === '10' || store === '11') ||
            row['bt.productName'] !== products.get(row['bt.productId']) ||
            typeof address !== 'string' || !address.trim() || address.length > 512 ||
            /[\u0000-\u001f\u007f-\u009f]/.test(address) || (lat === 0 && lon === 0) ||
            (date !== undefined && (typeof date !== 'string' || !/^\d{4}-\d\d-\d\d$/.test(date) ||
                !Number.isFinite(Date.parse(date)) || new Date(date).toISOString().slice(0, 10) !== date)) ||
            row['bt.storeurl'] !== `https://www.durhamabc.com/stores/${store}` ||
            typeof row['bt.listingType'] !== 'string' || row['bt.listingType'].length > 64 ||
            (price !== undefined && (!Number.isInteger(price) || price <= 0 || price > 2147483647)) ||
            !Number.isFinite(lat) || Math.abs(lat) > 90 || !Number.isFinite(lon) || Math.abs(lon) > 180) {
            throw new Error('Invalid Durham stock details');
        }
        // The tracker checks ten stores for each of at most 24 products.
        const location = JSON.stringify([address, lat, lon]);
        if (!stores.has(store)) stores.set(store, location);
        if (stores.size > 10 || stores.get(store) !== location) throw new Error('Invalid Durham stores');
        const item = Object.fromEntries(stockFields.map(key => [key, row[key]]));
        item['geo.location'] = { lat, lon };
        return item;
    });
    return Buffer.from(JSON.stringify({ stock, watch }));
}

module.exports = async function publishStock({
    origin, run, getIDToken, directory = 'deploy', snapshot = directory, request = fetch
}) {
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
    const durham = durhamReport(snapshot);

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

    async function upload(name, bytes) {
        const hash = sha256(bytes);
        const packed = gzipSync(bytes, { level: 9 });
        if (packed.length >= bytes.length) {
            await send('PUT', name, bytes, { 'X-Content-SHA256': hash });
            return hash;
        }

        // Verify the exact original bytes here, keeping compression off the Worker.
        // Upload an opaque gzip file so HTTP intermediaries leave the bytes alone.
        if (!gunzipSync(packed, { maxOutputLength: bytes.length }).equals(bytes)) {
            throw new Error(`Compression check failed for ${name}`);
        }
        await send('PUT', name, packed, {
            'Content-Type': 'application/gzip',
            'X-Content-SHA256': sha256(packed),
            'X-Inventory-SHA256': hash,
            'X-Inventory-Length': String(bytes.length)
        });
        return hash;
    }

    const hashes = {};
    const lookups = [];
    for (const { region, path, name } of files) {
        const bytes = readFileSync(path);
        hashes[region] = await upload(name, bytes);
        lookups.push([region, () => JSON.parse(bytes)]);
    }
    if (durham) {
        await upload('inventory-durham.json', durham);
        lookups.push(['durham', () => JSON.parse(durham).stock]);
    }

    // The chat lookup is optional. Publish the reports even if it fails, then fail the job.
    let lookupError;
    try {
        for (const [region, rows] of lookups) {
            const body = Buffer.from(productIndex(rows()));
            await send('PUT', `products-${region}.txt`, body, { 'Content-Type': 'text/plain', 'X-Content-SHA256': sha256(body) });
        }
    } catch (error) {
        lookupError = error;
    }
    // A retry can add Durham to the same run without changing either original digest.
    await send('POST', 'commit', JSON.stringify(hashes));
    if (lookupError) throw lookupError;
};

// Validate the same optional board before the refresh becomes a published candidate.
module.exports.durhamReport = durhamReport;
