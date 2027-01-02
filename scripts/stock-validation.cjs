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

module.exports = { validCheckTime, validStoreDetails };
