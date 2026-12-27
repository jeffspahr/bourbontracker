// The stock API stays a positive-only array. Include just the public watchlist
// from the same successful snapshot in the static site.
const { readFileSync, writeFileSync } = require('node:fs');
const [, , htmlPath, watchPath] = process.argv;
const html = readFileSync(htmlPath, 'utf8');
const watch = JSON.parse(readFileSync(watchPath, 'utf8'));
const placeholder = '<script type="application/json" id="durham-watch">[]</script>';
if (!html.includes(placeholder) || !Array.isArray(watch) || watch.length < 1 || watch.length > 24 ||
    new Set(watch.map(row => row.productId)).size !== watch.length) {
    throw new Error('Missing coverage placeholder or invalid Durham watchlist');
}
const data = watch.map(({ productId, productName, observedAt, status }) => {
    if (typeof productId !== 'string' || !/^\d{5}$/.test(productId) ||
        typeof productName !== 'string' || !productName.trim() ||
        typeof observedAt !== 'string' || !Number.isFinite(Date.parse(observedAt)) ||
        !['stocked', 'out_of_stock', 'not_listed'].includes(status)) {
        throw new Error('Invalid Durham observation');
    }
    return { productId, productName, observedAt, status };
});
// Escape HTML end tags and avoid interpreting replacement patterns in names.
const safe = JSON.stringify(data).replaceAll('<', '\\u003c');
writeFileSync(htmlPath, html.replace(placeholder, () => placeholder.replace('[]', () => safe)));
