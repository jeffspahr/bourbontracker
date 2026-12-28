// Verify the saved ledger against both public views on every release, including
// the ordinary scheduled runs which just carry forward the three files.
const { lstatSync, readFileSync, writeFileSync } = require('node:fs');
const { join } = require('node:path');
const { embed } = require('./embed-watch.cjs');

const source = 'https://highpointabc.com/pages/view-inventory';
const stores = new Map([
    [1, 'Wendover Ave'], [2, 'Fairfield Rd'], [3, 'Parris Ave'], [5, 'Gate City Blvd'],
    [6, 'English Rd'], [7, 'Skeet Club Rd'], [8, 'Brookridge Lane']
]);
const ids = [...stores.keys()].map(n => 'highpoint-store-' + n);

function check(ok, reason) {
    if (!ok) throw new Error('High Point: ' + reason);
}

function readHighPoint(folder) {
    const files = ['high-point-history.jsonl', 'highpoint-watch.json', 'inventory-highpoint.json']
        .map(name => join(folder, name));
    const stats = files.map(path => lstatSync(path, { throwIfNoEntry: false }));
    if (stats.every(s => !s)) {
        check(process.env.HIGHPOINT_ENABLED !== 'true', 'missing published history');
        return; // Prior release predates High Point.
    }
    check(stats.every(s => s?.isFile() && s.size > 0), 'incomplete snapshot');
    const [ledger, watchFile, stockFile] = files.map(path => readFileSync(path, 'utf8'));
    const codes = new Set(readFileSync(join(__dirname, '../cmd/tracker/durham-watch.txt'), 'utf8').trim().split(','));
    const watch = JSON.parse(watchFile);
    const stock = JSON.parse(stockFile);
    check(codes.size === 15 && Array.isArray(watch) && watch.length === codes.size && Array.isArray(stock),
        'invalid watch or stock');
    check(ledger.endsWith('\n'), 'incomplete final observation');
    const history = ledger.trimEnd().split('\n').map(line => JSON.parse(line));
    const latest = new Map();
    for (const r of history) {
        const at = Date.parse(r.observedAt);
        const previous = latest.get(r.productId);
        check(codes.has(r.productId) && r.board === 'High Point' && r.catalogMatched === true &&
            r.source === source && r.salesChannel === 'unspecified' && typeof r.productName === 'string' &&
            r.productName.trim() && ['Listed', 'Allocation', 'Limited', 'Christmas', 'Barrel'].includes(r.listing) &&
            typeof r.observedAt === 'string' && /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d{1,9})?Z$/.test(r.observedAt) &&
            at <= Date.now() && new Date(at).toISOString().slice(0, 19) === r.observedAt.slice(0, 19) &&
            (!previous || at > Date.parse(previous.observedAt)), 'invalid or repeated observation');
        if (r.status === 'no_exact_match') {
            check(!Object.hasOwn(r, 'stores') && !Object.hasOwn(r, 'priceCents') && ['code', 'description'].includes(r.searchMethod),
                'unmatched search contains stock or an invalid method');
        } else {
            check(Number.isSafeInteger(r.priceCents) && r.priceCents > 0 && !r.searchMethod &&
                Array.isArray(r.stores) && r.stores.length === ids.length && r.stores.every((s, i) =>
                    s.id === ids[i] && Number.isSafeInteger(s.quantity) && s.quantity >= 0 && !s.mixedUse) &&
                r.status === (r.stores.some(s => s.quantity) ? 'stocked' : 'out_of_stock'), 'invalid store counts');
        }
        latest.set(r.productId, r);
    }

    const counts = new Map();
    for (const w of watch) {
        const r = latest.get(w.productId);
        check(codes.delete(w.productId) && r && w.observedAt === r.observedAt &&
            w.productName === r.productName && w.status === r.status, 'watch disagrees with ledger');
        for (const s of r.stores || []) {
            if (s.quantity > 0) counts.set(w.productId + '/' + s.id, s.quantity);
        }
    }
    for (const row of stock) {
        const code = row['bt.productId'];
        const key = code + '/' + row['bt.storeId'];
        const r = latest.get(code);
        const point = row['geo.location'];
        check(r && counts.has(key) && counts.get(key) === row['bt.quantity'] &&
            row['@timestamp'] === r.observedAt && row['bt.priceCents'] === r.priceCents &&
            row['bt.productName'] === r.productName && row['bt.listingType'] === r.listing &&
            row['bt.state'] === 'NC' && row['bt.board'] === 'High Point' && row['bt.county'] === 'Guilford' &&
            row['bt.storeurl'] === source && row['bt.storeAddress']?.trim() && !row['bt.mixedUse'] &&
            Number.isFinite(point?.lat) && Number.isFinite(point.lon), 'stock disagrees with ledger');
        counts.delete(key);
    }
    check(!counts.size, 'missing positive store count');
    return { history, watch, stock };
}

function historyCSV(history) {
    function quote(value) {
        const raw = String(value);
        const safe = /^\s*[=+@-]/.test(raw) ? "'" + raw : raw;
        return '"' + safe.replaceAll('"', '""') + '"';
    }
    const rows = [['observed_at_utc', 'nc_code', 'product', 'status', 'search_method', 'price_usd',
        ...Array.from(stores, ([id, street]) => '#' + id + ' ' + street)]];
    for (const r of history) {
        rows.push([r.observedAt, r.productId, r.productName, r.status, r.searchMethod ?? '',
            r.priceCents ? (r.priceCents / 100).toFixed(2) : '',
            ...ids.map((_, i) => r.stores?.[i].quantity ?? '')]);
    }
    return rows.map(row => row.map(quote).join(',')).join('\r\n') + '\r\n';
}

if (require.main === module) {
    const [, , folder, deploy] = process.argv;
    const report = readHighPoint(folder);
    if (deploy === '--due') {
        check(report, 'download the latest numbered release first');
        const now = Date.now();
        for (const row of report.watch.toSorted((a, b) => Date.parse(a.observedAt) - Date.parse(b.observedAt))) {
            const next = Math.ceil(Date.parse(row.observedAt) / 1000) * 1000 + 24 * 60 * 60 * 1000;
            console.log([now >= next ? 'due' : 'wait', new Date(next).toISOString(), row.productId, row.productName].join('\t'));
        }
    } else if (report && deploy) {
        const path = join(deploy, 'index.html');
        const html = embed(readFileSync(path, 'utf8'), 'highpoint-watch', report.watch);
        writeFileSync(path, embed(html, 'highpoint-stock', report.stock));
        writeFileSync(join(deploy, 'high-point-history.csv'), historyCSV(report.history));
    }
}
module.exports = { readHighPoint, historyCSV };
