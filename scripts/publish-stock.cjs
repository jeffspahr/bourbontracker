const { createHash } = require('node:crypto');
const { lstatSync, readFileSync } = require('node:fs');
const { join } = require('node:path');
const { gzipSync, gunzipSync } = require('node:zlib');
const readDurham = require('./embed-watch.cjs');
const compactStock = require('./compact-stock.cjs');
const productIndex = require('./product-index.cjs');

function sha256(bytes) {
    return createHash('sha256').update(bytes).digest('hex');
}

function validCheckTime(value) {
    return typeof value === 'string' && /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,9})?Z$/.test(value) &&
        Number.isFinite(Date.parse(value)) && value.startsWith(new Date(value).toISOString().slice(0, 19));
}

function validStoreDetails(row) {
    const { lat, lon } = row['geo.location'] ?? {};
    const { 'bt.storeAddress': address, 'bt.priceCents': price } = row;
    return typeof address === 'string' && address.trim().length > 0 && address.length <= 512 &&
        !/[\u0000-\u001f\u007f-\u009f]/.test(address) && (lat !== 0 || lon !== 0) &&
        Number.isFinite(lat) && Math.abs(lat) <= 90 && Number.isFinite(lon) && Math.abs(lon) <= 180 &&
        typeof row['bt.listingType'] === 'string' && row['bt.listingType'].length <= 64 &&
        (price === undefined || (Number.isInteger(price) && price > 0 && price <= 2147483647));
}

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
        if (productName.length > 512 || !validCheckTime(observedAt)) {
            throw new Error('Invalid Durham coverage');
        }
        products.set(productId, productName);
    }
    const stores = new Map();
    for (const row of rows) {
        const store = /^durham-store-([1-9]\d{0,2})$/.exec(row['bt.storeId'])?.[1];
        const { lat, lon } = row['geo.location'] ?? {};
        const { 'bt.storeAddress': address, 'bt.mixedUse': mixedUse = false } = row;
        const date = row['bt.sourceDate'];
        if (!store || row['bt.county'] !== 'Durham' || row['bt.quantity'] > 1_000_000_000 ||
            mixedUse !== (store === '10' || store === '11') ||
            row['bt.productName'] !== products.get(row['bt.productId']) ||
            !validStoreDetails(row) ||
            (date !== undefined && (typeof date !== 'string' || !/^\d{4}-\d\d-\d\d$/.test(date) ||
                !Number.isFinite(Date.parse(date)) || new Date(date).toISOString().slice(0, 10) !== date)) ||
            row['bt.storeurl'] !== `https://www.durhamabc.com/stores/${store}`) {
            throw new Error('Invalid Durham stock details');
        }
        // The tracker checks ten stores for each of at most 24 products.
        const location = JSON.stringify([address, lat, lon]);
        if (!stores.has(store)) stores.set(store, location);
        if (stores.size > 10 || stores.get(store) !== location) throw new Error('Invalid Durham stores');
    }
    return { rows, watch };
}

// The ABCGo search and store table are read separately. Require both totals
// to agree with the saved rows before publishing the same snapshot as Pages.
function newHanoverReport(report) {
    const { watch, stock: rows } = report;
    const expected = new Set(readFileSync(join(__dirname, '../cmd/tracker/durham-watch.txt'), 'utf8').trim().split(','));
    if (!Array.isArray(watch) || watch.length !== expected.size ||
        !Array.isArray(rows) || rows.length > 9 * watch.length) {
        throw new Error('Invalid New Hanover snapshot');
    }
    const stocked = new Map();
    const checks = watch.map(check => {
        const { productId, productName, observedAt, status, quantity, locations } = check ?? {};
        if (!expected.delete(productId) || typeof productName !== 'string' || !productName.trim() ||
            productName.length > 512 || !validCheckTime(observedAt) || Date.parse(observedAt) > Date.now()) {
            throw new Error('Invalid New Hanover observation');
        }
        const observation = { productId, productName, observedAt, status };
        if (status === 'no_exact_match' && quantity === undefined && locations === undefined) return observation;
        if (status !== 'stocked' || !Number.isSafeInteger(quantity) || quantity <= 0 ||
            !Number.isInteger(locations) || locations < 1 || locations > 9) {
            throw new Error('Invalid New Hanover totals');
        }
        stocked.set(productId, { productName, observedAt, quantity, locations, stores: new Set(), total: 0 });
        return { ...observation, quantity, locations };
    });
    const stores = new Map();
    for (const row of rows) {
        const check = stocked.get(row?.['bt.productId']);
        const store = row?.['bt.storeId'];
        const quantity = row?.['bt.quantity'];
        if (!check || row['bt.state'] !== 'NC' || row['bt.board'] !== 'New Hanover' || row['bt.county'] !== 'New Hanover' ||
            typeof store !== 'string' || !/^newhanover-store-(00[1245689]|01[01])$/.test(store) ||
            check.stores.has(store) || (row['bt.mixedUse'] ?? false) !== /-(001|011)$/.test(store) ||
            row['bt.storeurl'] !== 'https://nh.abcgo.app/' || !validStoreDetails(row) ||
            row['bt.productName'] !== check.productName || row['@timestamp'] !== check.observedAt ||
            !Number.isSafeInteger(quantity) || quantity <= 0 || quantity > 1_000_000_000 ||
            row['bt.sourceDate'] !== undefined || row['bt.unchangedSince'] !== undefined ||
            row['bt.previousQuantity'] !== undefined || row['bt.priceMonth'] !== undefined) {
            throw new Error('Invalid New Hanover stock details');
        }
        const { lat, lon } = row['geo.location'];
        const location = JSON.stringify([row['bt.storeAddress'], lat, lon, row['bt.mixedUse']]);
        const product = JSON.stringify([row['bt.priceCents'], row['bt.listingType']]);
        if (!stores.has(store)) stores.set(store, location);
        if (stores.get(store) !== location || (check.product && check.product !== product)) {
            throw new Error('Inconsistent New Hanover store or product');
        }
        check.product = product;
        check.stores.add(store);
        check.total += quantity;
    }
    for (const check of stocked.values()) {
        if (check.stores.size !== check.locations || check.total !== check.quantity) {
            throw new Error('New Hanover store counts disagree with search totals');
        }
    }
    return { rows, watch: checks };
}

module.exports = async function publishStock({
    origin, run, getIDToken, directory = 'deploy', snapshot = directory, request = fetch,
    newHanover = require('../reports/new-hanover.json')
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
    const boards = {
        durham: durhamReport(snapshot),
        newhanover: newHanover === null ? undefined : newHanoverReport(newHanover)
    };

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
        const rows = JSON.parse(readFileSync(path, 'utf8'));
        hashes[region] = await upload(name, Buffer.from(JSON.stringify(compactStock(rows, region.toUpperCase()))));
        lookups.push([region, rows]);
    }
    for (const [region, board] of Object.entries(boards)) {
        if (!board) continue;
        const { rows, watch } = board;
        await upload(`inventory-${region}.json`, Buffer.from(JSON.stringify({ ...compactStock(rows, 'NC'), watch })));
        lookups.push([region, rows]);
    }

    // The chat lookup is optional. Publish the reports even if it fails, then fail the job.
    let lookupError;
    try {
        for (const [region, rows] of lookups) {
            const body = Buffer.from(productIndex(rows));
            await send('PUT', `products-${region}.txt`, body, { 'Content-Type': 'text/plain', 'X-Content-SHA256': sha256(body) });
        }
    } catch (error) {
        lookupError = error;
    }
    // A retry can add an optional board without changing either original digest.
    await send('POST', 'commit', JSON.stringify(hashes));
    if (lookupError) throw lookupError;
};

// Validate the same optional board before the refresh becomes a published candidate.
module.exports.durhamReport = durhamReport;
