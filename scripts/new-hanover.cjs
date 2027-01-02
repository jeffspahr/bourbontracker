// New Hanover ABCGo. Only import supplied observations. No network client.
const { lstatSync, readFileSync, renameSync, writeFileSync } = require('node:fs');
const { join } = require('node:path');
const { isDeepStrictEqual } = require('node:util');
const { validCheckTime, validStoreDetails } = require('./stock-validation.cjs');
const seed = require('../reports/new-hanover.json');

// The ABCGo search and store table are read separately. Require both totals
// to agree with the saved rows before publishing the same snapshot as Pages.
function newHanoverReport(report) {
    const { watch, stock: rows } = report;
    // Older Stash releases require the original 15 entries even if Durham changes.
    const expected = new Set(watched.keys());
    if (expected.size !== 15 || !Array.isArray(watch) || watch.length !== expected.size ||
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

const ledger = 'new-hanover-history.jsonl';
const header = 'code,observed_at,status,price_cents,reported_total,reported_stores,counts';
const watched = new Map(seed.watch.map(w => [w.productId, w.productName]));
const directory = new Map(seed.stock.map(row => [row['bt.storeId'].slice(-3), row]));
const storeIDs = [...directory.keys()].sort();
const listings = new Set(['Allocation', 'Barrel', 'Christmas', 'Limited', 'Listed']);

function check(ok, why) {
    if (!ok) throw new Error('New Hanover: ' + why);
}

// The initial report is the immutable baseline, including the directory for all
// nine stores. Future imports carry codes and counts, never addresses or URLs.
function baseline() {
    const { rows, watch } = newHanoverReport(seed);
    check(storeIDs.length === 9, 'incomplete store directory');
    return watch.map(w => {
        const items = rows.filter(row => row['bt.productId'] === w.productId);
        const record = { board: 'New Hanover', ...w };
        if (items.length) {
            record.listing = items[0]['bt.listingType'];
            record.priceCents = items[0]['bt.priceCents'];
            record.stores = items.map(row => storeCount(row['bt.storeId'].slice(-3), row['bt.quantity']));
        }
        return record;
    });
}

function storeCount(id, quantity) {
    check(directory.has(id) && Number.isSafeInteger(quantity) && quantity > 0 && quantity <= 1e9,
        'unknown store or invalid count');
    return { id, quantity, ...(directory.get(id)['bt.mixedUse'] ? { mixedUse: true } : {}) };
}

function validateObservation(row) {
    check(row?.board === 'New Hanover' && typeof row.productId === 'string' && /^\d{5}$/.test(row.productId) &&
        typeof row.productName === 'string' && row.productName.trim() && row.productName.length <= 512 &&
        !/[\x00-\x1f\x7f-\x9f]/.test(row.productName) &&
        (!watched.has(row.productId) || watched.get(row.productId) === row.productName) &&
        validCheckTime(row.observedAt) && Date.parse(row.observedAt) <= Date.now(), 'invalid product or check time');
    const { board, productId, productName, observedAt, status } = row;
    const identity = { board, productId, productName, observedAt, status };
    if (status === 'no_exact_match') {
        check(isDeepStrictEqual(row, identity), 'unknown availability cannot include quantities');
        return;
    }
    const { priceCents, listing, stores, locations, quantity } = row;
    check(status === 'stocked' && listings.has(listing) && Number.isSafeInteger(priceCents) &&
        priceCents > 0 && priceCents <= 2147483647 && Array.isArray(stores) && stores.length > 0 &&
        locations === stores.length && locations <= storeIDs.length &&
        stores.every((s, i) => s && isDeepStrictEqual(s, storeCount(s.id, s.quantity)) &&
            (i === 0 || stores[i - 1].id < s.id)) &&
        quantity === stores.reduce((sum, s) => sum + s.quantity, 0) &&
        isDeepStrictEqual(row, { ...identity, priceCents, listing, stores, locations, quantity }),
        'invalid price, counts or store totals');
}

function observationKey(productId, observedAt) {
    return productId + '/' + Date.parse(observedAt);
}

// Fixed, unquoted, machine-readable fields. No page bodies, free text, URLs or
// inferred dates. A single search can cover several different product sizes.
function parseCapture(text, catalog, seen = new Map()) {
    check(typeof text === 'string' && Buffer.byteLength(text) <= 65535, 'oversized capture');
    const lines = text.replace(/^\uFEFF/, '').replace(/\r?\n$/, '').split(/\r?\n/);
    check(lines.shift() === header && lines.length, 'expected capture header and observations');
    const products = new Map(catalog.map(p => [p.nc_code, p]));
    return lines.map(line => {
        const fields = line.split(',');
        const [productId, observedAt, status, price, total, count, counts] = fields;
        const product = products.get(productId);
        // Preserve catalog metadata on replay. All observed fields still have to match.
        const prior = seen.get(observationKey(productId, observedAt));
        check(fields.length === 7 && (prior || (product && typeof product.brand_name === 'string' &&
            product.brand_name.trim() && typeof product.size === 'string' && product.size.trim())),
            'expected a known NC code and seven fields');
        const productName = prior?.productName ?? watched.get(productId) ?? (product.brand_name.trim() + ' ' + product.size.trim());
        const record = { board: 'New Hanover', productId, productName, observedAt, status };
        if (status === 'stocked') {
            check([price, total, count].every(v => /^[1-9]\d{0,10}$/.test(v)), 'missing or invalid product totals');
            record.priceCents = Number(price);
            record.quantity = Number(total);
            record.locations = Number(count);
            record.listing = prior?.listing ?? product?.listing_type;
            record.stores = counts.split(' ').sort().map(pair => {
                check(/^\d{3}:[1-9]\d{0,9}$/.test(pair), 'expected store:quantity');
                return storeCount(pair.slice(0, 3), Number(pair.slice(4)));
            });
        } else {
            check(status === 'no_exact_match' && !price && !total && !count && !counts, 'invalid search outcome');
        }
        validateObservation(record);
        return record;
    });
}

// Only the shared watchlist goes to the map and older Stash clients. Other
// exact sizes stay identifiable in the download and cannot inflate its totals.
function latestReport(latest) {
    const watch = [], stock = [];
    for (const productId of watched.keys()) {
        const record = latest.get(productId);
        const { board, listing, priceCents, stores, ...check } = record;
        watch.push(check);
        for (const { id, quantity } of stores || []) {
            const store = directory.get(id);
            stock.push({
                '@timestamp': record.observedAt, 'bt.productName': record.productName, 'bt.productId': productId,
                'geo.location': store['geo.location'], 'bt.priceCents': priceCents, 'bt.quantity': quantity,
                'bt.storeId': store['bt.storeId'], 'bt.storeAddress': store['bt.storeAddress'],
                'bt.storeurl': store['bt.storeurl'], 'bt.state': 'NC', 'bt.board': board, 'bt.county': board,
                'bt.listingType': listing, ...(store['bt.mixedUse'] ? { 'bt.mixedUse': true } : {})
            });
        }
    }
    return newHanoverReport({ watch, stock });
}

function readNewHanover(folder, { required = process.env.NEW_HANOVER_REQUIRED === 'true', incoming = [] } = {}) {
    const path = join(folder, ledger);
    const stat = lstatSync(path, { throwIfNoEntry: false });
    const initial = baseline();
    let saved = initial;
    if (stat) {
        check(stat.isFile() && stat.size > 0 && stat.size <= 64 * 1024 * 1024, 'invalid history file');
        const data = readFileSync(path, 'utf8');
        check(data.endsWith('\n'), 'truncated history');
        saved = data.slice(0, -1).split('\n').map(line => JSON.parse(line));
        check(isDeepStrictEqual(saved.slice(0, initial.length), initial), 'history lost the original observations');
    } else {
        check(!required, 'missing published history');
    }

    const latest = new Map(), seen = new Map();
    const history = [];
    function append(row, replay) {
        validateObservation(row);
        const time = Date.parse(row.observedAt);
        const key = observationKey(row.productId, row.observedAt);
        if (replay && seen.has(key)) {
            check(isDeepStrictEqual(row, seen.get(key)), 'conflicting observations at the same time');
            return;
        }
        const previous = latest.get(row.productId);
        check(!previous || time > Date.parse(previous.observedAt), 'duplicate or older observation');
        history.push(row);
        latest.set(row.productId, row);
        seen.set(key, row);
    }
    for (const record of saved) append(record, false);
    for (const { csv, catalog } of incoming) {
        for (const record of parseCapture(csv, catalog, seen)) append(record, true);
    }
    return { history, report: latestReport(latest), added: history.length - saved.length };
}

function historyCSV(history) {
    const rows = [['observed_at_utc', 'nc_code', 'product', 'coverage', 'status', 'price_usd', 'reported_total',
        'reported_stores', ...storeIDs.map(id => '#' + id + ' ' + directory.get(id)['bt.storeAddress'] +
            (directory.get(id)['bt.mixedUse'] ? ' (mixed use)' : '')), 'retail_availability', 'source']];
    for (const row of history) {
        const counts = new Map(row.stores?.map(s => [s.id, s.quantity]));
        rows.push([row.observedAt, row.productId, row.productName, watched.has(row.productId) ? 'watchlist' : 'supplemental',
            row.status, row.priceCents ? (row.priceCents / 100).toFixed(2) : '', row.quantity, row.locations,
            ...storeIDs.map(id => counts.get(id)), row.status === 'stocked' ? 'unconfirmed' : 'unknown',
            'https://nh.abcgo.app/']);
    }
    function quote(value) {
        const raw = String(value ?? '');
        const safe = /^\s*[=+@-]/.test(raw) ? "'" + raw : raw;
        return '"' + safe.replaceAll('"', '""') + '"';
    }
    return rows.map(row => row.map(quote).join(',')).join('\r\n') + '\r\n';
}

// This is a planning aid for manual review. It grants no network access and
// never discards a legitimate export just because it arrived sooner.
function reviewQueue(history, now = Date.now()) {
    const latest = new Map(history.map(row => [row.productId, row]));
    return Array.from(latest.values(), row => {
        const next = Math.ceil(Date.parse(row.observedAt) / 1000) * 1000 + 24 * 60 * 60 * 1000;
        return { next, due: now >= next, productId: row.productId, productName: row.productName };
    }).sort((a, b) => a.next - b.next);
}

module.exports = { header, ledger, historyCSV, newHanoverReport, parseCapture, readNewHanover, reviewQueue };

if (require.main === module) {
    const [, , action, folder] = process.argv;
    check(folder && process.argv.length === 4, 'supply an action and one inventory folder');
    if (action === '--prepare') {
        const inbox = readFileSync(join(__dirname, '../reports/new-hanover-checks.csv'), 'utf8');
        const incoming = [{ csv: inbox, catalog: require('../nc-products.json') }];
        if (process.env.NEW_HANOVER_CSV) {
            const catalog = JSON.parse(readFileSync(join(folder, 'nc-catalog.json'), 'utf8'));
            incoming.push({ csv: process.env.NEW_HANOVER_CSV, catalog });
        }
        const { history, added } = readNewHanover(folder, { incoming });
        const body = history.map(row => JSON.stringify(row) + '\n').join('');
        check(Buffer.byteLength(body) <= 64 * 1024 * 1024, 'history exceeds the artifact reader limit');
        const temp = ledger + '.' + process.pid + '.tmp';
        writeFileSync(temp, body, { flag: 'wx' });
        renameSync(temp, ledger);
        console.log('New Hanover: %d saved checks, %d new after baseline, no board requests.', history.length, added);
    } else if (action === '--check') {
        readNewHanover(folder, { required: true });
    } else if (action === '--due') {
        const { history } = readNewHanover(folder, { required: true });
        for (const row of reviewQueue(history)) {
            console.log([row.due ? 'due' : 'wait', new Date(row.next).toISOString(), row.productId, row.productName].join('\t'));
        }
    } else {
        throw new Error('Expected --prepare, --check or --due');
    }
}
