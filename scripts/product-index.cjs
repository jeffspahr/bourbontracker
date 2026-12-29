// One line per product, so the Stash chat lookup never parses a full report. The stock
// service runs on a plan with too little CPU per request to build this itself.
//
// Line 1 is a JSON array of store addresses. Every other line is one product, by name:
//   " eagle rare 10 year " TAB price in cents or empty TAB listing type or empty TAB JSON details

// Must match words() in the Stash repository's mcp/stock/products.ts.
function words(name) {
    return name.toLowerCase().normalize('NFD').replace(/[\p{M}'’.]/gu, '').split(/[^\p{L}\p{N}]+/u).filter(Boolean);
}

module.exports = function productIndex(rows) {
    const stores = new Map();
    const products = new Map();
    for (const row of rows) {
        const { 'bt.productId': id, 'bt.productName': name, 'bt.quantity': units } = row;
        if (!name || !words(name).length) continue;
        const address = row['bt.storeAddress'] || row['bt.storeId'];
        if (!stores.has(address)) stores.set(address, stores.size);
        const checked = String(row['@timestamp'] ?? '').slice(0, 19);
        let product = products.get(id);
        if (!product) {
            product = { id, name, price: row['bt.priceCents'], listing: row['bt.listingType'], units: 0, checked, stock: new Map() };
            products.set(id, product);
        }
        const store = stores.get(address);
        product.units += units;
        product.stock.set(store, (product.stock.get(store) ?? 0) + units);
        // Keep the oldest check, so a mixed run never looks fresher than it is.
        if (checked < product.checked) product.checked = checked;
    }
    const lines = [...products.values()].map(({ id, name, price, listing, units, checked, stock }) => {
        const top = [...stock].sort((a, b) => b[1] - a[1]).slice(0, 3);
        const details = { id, name, units, stores: stock.size, top, checked: checked && checked + 'Z' };
        return [` ${words(name).join(' ')} `, price || '', String(listing ?? '').replace(/\s+/g, ' ').trim(),
            JSON.stringify(details)].join('\t');
    }).sort();
    return [JSON.stringify([...stores.keys()]), ...lines].join('\n') + '\n';
};
