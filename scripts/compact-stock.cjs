// The published stock format. Each store and product appears once, so a report grows by a
// few bytes per count instead of repeating every detail. ARCHITECTURE.md describes the fields.
// The tracker's own files keep one full row per count. Nothing here validates stock.
const { readFileSync, writeFileSync } = require('node:fs');
const { join } = require('node:path');

const storeFields = {
    id: 'bt.storeId', county: 'bt.county', board: 'bt.board', address: 'bt.storeAddress',
    url: 'bt.storeurl', mixedUse: 'bt.mixedUse', at: 'geo.location'
};
const productFields = {
    id: 'bt.productId', name: 'bt.productName', price: 'bt.priceCents', month: 'bt.priceMonth', listing: 'bt.listingType'
};
const countFields = ['bt.quantity', 'bt.previousQuantity', 'bt.unchangedSince', 'bt.sourceDate'];

function pick(row, fields) {
    const item = {};
    for (const [key, field] of Object.entries(fields)) {
        const value = row[field];
        if (value != null && value !== '') item[key] = key === 'at' ? [value.lat, value.lon] : value;
    }
    return item;
}

function compactStock(rows, state) {
    const stores = new Map();
    const products = new Map();
    const find = (items, item, extra) => {
        const key = JSON.stringify(item);
        if (!items.has(key)) items.set(key, { item, index: items.size, ...extra });
        return items.get(key);
    };
    for (const row of rows) {
        if (row['bt.state'] !== state) throw new Error(`Unexpected state in the ${state} report`);
        const store = find(stores, pick(row, storeFields));
        const product = find(products, pick(row, productFields), { rows: [], stamps: new Set() });
        const count = countFields.map(field => row[field] ?? null);
        while (count.length > 1 && count.at(-1) === null) count.pop();
        product.rows.push([store.index, ...count]);
        const stamp = row['@timestamp'];
        product.stamps.add(stamp);
        // Virginia is checked store by store. Keep the store's oldest check, to the second.
        const checked = typeof stamp === 'string' ? stamp.replace(/\.\d+Z$/, 'Z') : undefined;
        if (checked && (!store.checked || checked < store.checked)) store.checked = checked;
    }
    const usesStoreCheck = [...products.values()].some(({ stamps }) => stamps.size > 1);
    return {
        state,
        stores: [...stores.values()].map(({ item, checked }) => usesStoreCheck && checked ? { ...item, checked } : item),
        products: [...products.values()].map(({ item, stamps, rows }) => {
            const [checked] = stamps;
            return { ...item, ...(stamps.size === 1 && checked != null ? { checked } : {}), stock: rows };
        })
    };
}

module.exports = compactStock;

if (require.main === module) {
    for (const state of ['NC', 'VA']) {
        const path = join(process.argv[2], `inventory-${state.toLowerCase()}.json`);
        writeFileSync(path, JSON.stringify(compactStock(JSON.parse(readFileSync(path, 'utf8')), state)));
    }
}
