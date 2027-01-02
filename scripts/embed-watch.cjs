const { readFileSync, writeFileSync } = require('node:fs');
const { dirname, join } = require('node:path');

// Pages and the optional stock report must agree on coverage and positive counts.
function readDurham(watchPath) {
    const watch = JSON.parse(readFileSync(watchPath, 'utf8'));
    const stock = JSON.parse(readFileSync(join(dirname(watchPath), 'inventory-durham.json'), 'utf8'));
    if (!Array.isArray(watch) || watch.length < 1 || watch.length > 24 ||
        new Set(watch.map(row => row.productId)).size !== watch.length || !Array.isArray(stock)) {
        throw new Error('Invalid Durham snapshot');
    }
    const checked = new Map();
    const data = watch.map(({ productId, productName, observedAt, status }) => {
        if (typeof productId !== 'string' || !/^\d{5}$/.test(productId) ||
            typeof productName !== 'string' || !productName.trim() ||
            typeof observedAt !== 'string' || !Number.isFinite(Date.parse(observedAt)) ||
            !['stocked', 'out_of_stock', 'not_listed'].includes(status)) {
            throw new Error('Invalid Durham observation');
        }
        if (status === 'stocked') checked.set(productId, observedAt);
        return { productId, productName, observedAt, status };
    });
    const stores = new Set();
    const reported = new Set();
    for (const row of stock) {
        const id = row['bt.productId'];
        const store = row['bt.storeId'];
        const key = JSON.stringify([id, store]);
        if (row['bt.state'] !== 'NC' || row['bt.board'] !== 'Durham' ||
            !checked.has(id) || checked.get(id) !== row['@timestamp'] ||
            typeof store !== 'string' || !store.trim() || stores.has(key) ||
            !Number.isSafeInteger(row['bt.quantity']) || row['bt.quantity'] <= 0 ||
            (row['bt.mixedUse'] != null && typeof row['bt.mixedUse'] !== 'boolean')) {
            throw new Error('Invalid or mismatched Durham stock');
        }
        stores.add(key);
        reported.add(id);
    }
    if (reported.size !== checked.size) throw new Error('Missing Durham stock');
    return { stock, watch: data };
}

function embed(html, id, rows) {
    const placeholder = `<script type="application/json" id="${id}">[]</script>`;
    if (!html.includes(placeholder)) throw new Error(`Missing placeholder for ${id}`);
    // Escape HTML end tags and avoid interpreting replacement patterns in names.
    const safe = JSON.stringify(rows).replaceAll('<', '\\u003c');
    return html.replace(placeholder, () => placeholder.replace('[]', () => safe));
}

if (require.main === module) {
    const [, , htmlPath, watchPath, snapshot] = process.argv;
    const newHanover = watchPath === '--new-hanover';
    let stock, watch;
    if (newHanover) {
        const { readNewHanover, historyCSV } = require('./new-hanover.cjs');
        const { history, report } = readNewHanover(snapshot);
        ({ rows: stock, watch } = report);
        writeFileSync(join(dirname(htmlPath), 'new-hanover-history.csv'), historyCSV(history));
    } else {
        ({ stock, watch } = readDurham(watchPath));
    }
    const html = embed(readFileSync(htmlPath, 'utf8'), newHanover ? 'newhanover-watch' : 'durham-watch', watch);
    writeFileSync(htmlPath, embed(html, newHanover ? 'newhanover-stock' : 'nc-board-stock', stock));
}

module.exports = readDurham;
module.exports.embed = embed;
