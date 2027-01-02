const assert = require('node:assert/strict');
const compactStock = require('../scripts/compact-stock.cjs');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

// Exercise the shipped inline application without a browser or third-party packages.
const html = fs.readFileSync(path.join(__dirname, '..', 'index.html'), 'utf8');
const script = [...html.matchAll(/<script\b[^>]*>([\s\S]*?)<\/script>/g)]
    .map(match => match[1]).find(source => source.includes('function loadInventory'));
assert.ok(script, 'The page contains its inventory application script');

class Element {
    constructor(tagName = 'div') {
        this.tagName = tagName.toUpperCase();
        this.style = {
            setProperty(name, value) { this[name] = value; },
            removeProperty(name) { delete this[name]; }
        };
        this.dataset = {};
        this.attributes = new Map();
        this.children = [];
        this.value = '';
        this.hidden = false;
        this.className = '';
        this.classList = { add() {}, remove() {}, toggle() {} };
        this.textContent = '';
    }
    set innerHTML(value) { this.children = []; this._html = value; }
    get innerHTML() { return this._html || ''; }
    get childElementCount() { return this.children.length; }
    get lastElementChild() { return this.children.at(-1); }
    appendChild(child) { this.children.push(child); child.parentElement = this; return child; }
    append(...children) { children.forEach(child => this.appendChild(child)); }
    get previousElementSibling() {
        const siblings = this.parentElement.children;
        return siblings[siblings.indexOf(this) - 1] || null;
    }
    get nextElementSibling() {
        const siblings = this.parentElement.children;
        return siblings[siblings.indexOf(this) + 1] || null;
    }
    remove() {
        if (!this.parentElement) return;
        const siblings = this.parentElement.children;
        siblings.splice(siblings.indexOf(this), 1);
        this.parentElement = null;
    }
    replaceChildren(...children) { this.children = children; }
    setAttribute(name, value) { this.attributes.set(name, String(value)); }
    getAttribute(name) { return this.attributes.get(name) ?? null; }
    hasAttribute(name) { return this.attributes.has(name); }
    removeAttribute(name) { this.attributes.delete(name); }
    addEventListener(type, listener) {
        if (type === 'toggle') this.ontoggle = listener;
    }
    contains(target) { return target === this || this.children.some(child => child.contains?.(target)); }
    focus() { this.focused = true; }
    querySelector(selector) {
        return this.querySelectorAll(selector)[0] || null;
    }
    querySelectorAll(selector) {
        const matches = child => selector.startsWith('.')
            ? child.className.split(' ').includes(selector.slice(1))
            : selector === 'input[type="checkbox"]' ? child.type === 'checkbox'
            : child.tagName === selector.toUpperCase();
        return this.children.flatMap(child => [
            ...(matches(child) ? [child] : []),
            ...(child.querySelectorAll?.(selector) || [])
        ]);
    }
}

function inventoryItem(state, productId, storeId = '100') {
    return {
        'bt.state': state,
        'bt.productId': productId,
        'bt.productName': `${state} product ${productId}`,
        'bt.storeId': storeId,
        'bt.quantity': 3,
        'bt.listingType': 'Allocation',
        'geo.location': { lat: state === 'VA' ? 37.5 : 35.8, lon: -78.6 },
        '@timestamp': new Date().toISOString()
    };
}

function response(inventory) {
    return { ok: true, json: async () => inventory };
}

// Tests describe stock one row per count. The site receives it as the publisher packs it.
async function published(url, result) {
    const state = /^inventory-(nc|va)\.json$/.exec(url)?.[1].toUpperCase();
    const reply = await result;
    if (!state || !reply.ok) return reply;
    return { ...reply, json: async () => compactStock(await reply.json(), state) };
}

function deferred() {
    let resolve;
    const promise = new Promise(done => { resolve = done; });
    return { promise, resolve };
}

function application(fetch) {
    const elements = new Map();
    const getElement = id => {
        if (!elements.has(id)) elements.set(id, new Element());
        return elements.get(id);
    };
    getElement('error').hidden = true;
    getElement('product-dropdown').style.display = 'none';
    const map = {
        controls: { topLeft: [] },
        fitBounds(bounds) { this.bounds = bounds; },
        setCenter(position) { this.center = position; },
        setZoom(zoom) { this.zoom = zoom; }
    };
    const context = vm.createContext({
        console: { log() {}, error() {}, warn() {} },
        URLSearchParams,
        AbortController,
        AbortSignal,
        setTimeout,
        clearTimeout,
        fetch: async (url, options) => published(url, fetch(url, options)),
        localStorage: { getItem: () => null, setItem() {} },
        document: {
            getElementById: getElement,
            createElement: tag => new Element(tag),
            querySelectorAll: selector => selector === '.filter-buttons button'
                ? [getElement('select-products-button'), getElement('clear-products-button')]
                : [],
            addEventListener() {},
            body: new Element('body'),
            head: new Element('head')
        },
        window: { location: { search: '' }, matchMedia: () => ({ matches: false }) },
        google: { maps: {
            Marker: class {
                constructor(options) { Object.assign(this, options); }
                setMap(value) { this.map = value; }
                getPosition() { return this.position; }
                addListener(event, handler) { this[event] = handler; }
            },
            SymbolPath: { CIRCLE: 'circle' },
            LatLngBounds: class {
                points = [];
                extend(point) { this.points.push(point); }
                getNorthEast() { return { equals: () => this.points.length === 1 }; }
                getSouthWest() { return this.points[0]; }
            },
            event: { addListenerOnce() {} }
        } },
        testMap: map
    });
    vm.runInContext(script, context, { filename: 'index.html' });
    const run = source => vm.runInContext(source, context);
    run("regionInitialized = true; selectedRegion = 'VA'; map = testMap; infoWindow = { close() {} };");
    return { run, getElement, context };
}

test('changing region removes unavailable product selections and refreshes chips', async () => {
    const app = application(async url => response([
        inventoryItem(url.includes('-va.') ? 'VA' : 'NC', url.includes('-va.') ? 'va-only' : 'nc-only')
    ]));
    await app.run('loadInventory()');
    app.run("toggleProduct('VA:va-only')");
    assert.equal(app.run('selectedProducts.size'), 1);
    app.getElement('region-select').value = 'NC';
    await app.run('filterByRegion()');
    assert.equal(app.run('selectedProducts.size'), 0);
    assert.equal(app.getElement('selected-products').children.length, 0);
    assert.equal(app.run("allInventory[0]['bt.state']"), 'NC');
    assert.equal(String(app.getElement('stores-count').textContent), '1');
    assert.doesNotThrow(() => app.run("toggleProduct('NC:nc-only')"));
});

test('late inventory responses cannot replace the most recently selected region', async () => {
    const started = deferred();
    const older = deferred();
    const app = application(url => {
        if (url.includes('-va.')) {
            started.resolve();
            return older.promise;
        }
        return Promise.resolve(response([inventoryItem('NC', 'nc-only')]));
    });
    const firstLoad = app.run('loadInventory()');
    await started.promise;
    app.getElement('region-select').value = 'NC';
    await app.run('filterByRegion()');
    older.resolve(response([inventoryItem('VA', 'va-only')]));
    await firstLoad;
    assert.equal(app.run('selectedRegion'), 'NC');
    assert.equal(app.run("allInventory[0]['bt.state']"), 'NC');
    assert.equal(app.run("Object.hasOwn(allProducts, 'VA:va-only')"), false);
    assert.equal(app.getElement('loading').style.display, 'none');
});

test('failed loads remove stale markers and a later successful load clears the error', async () => {
    let fail = false;
    const app = application(async () => {
        if (fail) throw new Error('Simulated unavailable inventory');
        return response([inventoryItem('VA', 'va-only')]);
    });
    await app.run('loadInventory()');
    app.run("toggleProduct('VA:va-only')");
    assert.equal(app.getElement('selected-products').children.length, 1);
    const oldMarker = app.run('markers[0]');
    assert.ok(oldMarker);
    fail = true;
    await app.run('loadInventory()');
    assert.equal(app.getElement('error').hidden, false);
    assert.equal(app.run('markers.length'), 0);
    assert.equal(oldMarker.map, null);
    const inventoryControls = [
        'product-search', 'listing-select', 'select-products-button', 'clear-products-button'
    ];
    for (const id of inventoryControls) {
        assert.equal(app.getElement(id).disabled, true, `${id} cannot act on stale inventory`);
    }
    assert.equal(app.getElement('selected-products').hidden, true);
    fail = false;
    await app.run('loadInventory()');
    assert.equal(app.getElement('error').hidden, true);
    assert.equal(app.getElement('loading').style.display, 'none');
    assert.equal(app.run('markers.length'), 1);
    for (const id of inventoryControls) {
        assert.equal(app.getElement(id).disabled, false, `${id} is usable after recovery`);
    }
    assert.equal(app.getElement('selected-products').hidden, false);
    assert.equal(app.getElement('selected-products').children.length, 1);
});

test('empty filtered results retain inventory freshness without displaying Invalid Date', () => {
    const app = application(async () => response([]));
    app.context.fixture = [inventoryItem('VA', 'va-only')];
    app.run('allInventory = fixture; updateFreshness(); updateStats(allInventory)');
    const freshness = String(app.getElement('last-updated').textContent);
    app.run('updateStats([])');
    assert.equal(String(app.getElement('total-items').textContent), '0');
    assert.equal(String(app.getElement('last-updated').textContent), freshness);
    assert.doesNotMatch(freshness, /Invalid Date/);
    app.run('allInventory = []; updateFreshness(); updateStats([])');
    assert.doesNotMatch(String(app.getElement('last-updated').textContent), /Invalid Date/);
});

test('the latest NC check cannot hide an older Virginia report, including after filtering', async () => {
    const va = { ...inventoryItem('VA', 'va-only'), '@timestamp': '2026-12-26T21:12:36.563351407Z' };
    const wake = { ...inventoryItem('NC', 'wake-only'), '@timestamp': '2026-12-27T13:57:33Z' };
    const app = application(async url => response([url.includes('-va.') ? va : wake]));
    app.run("Date.now = () => Date.parse('2026-12-27T15:00:00Z')");
    const note = app.getElement('va-stock-notice');
    await app.run('loadInventory()');
    const lastVA = app.getElement('last-updated').textContent;
    assert.equal(note.hidden, false);
    assert.ok(note.textContent.includes(lastVA));
    assert.equal(app.getElement('bottle-label').textContent, 'To verify:');
    assert.equal(app.getElement('total-items').textContent, '3');
    assert.equal(app.getElement('verify-stat').hidden, true);
    assert.match(app.getElement('coverage-counts').textContent, /Virginia/);
    app.getElement('region-select').value = 'all';
    await app.run('filterByRegion()');
    assert.equal(app.getElement('freshness-label').textContent, 'Latest check:');
    assert.notEqual(app.getElement('last-updated').textContent, lastVA);
    assert.equal(app.getElement('total-items').textContent, '3');
    assert.equal(app.getElement('other-counts').textContent, '3');
    assert.equal(app.run("allProducts['VA:va-only'].other"), 3);
    assert.equal(app.getElement('verify-stat').hidden, false);
    app.run("toggleProduct('VA:va-only')");
    assert.equal(note.hidden, false);
    assert.ok(note.textContent.includes(lastVA));
    assert.match(note.textContent, /Virginia.*Call/);
    assert.equal(app.getElement('total-items').textContent, '3');
    app.getElement('region-select').value = 'NC';
    await app.run('filterByRegion()');
    assert.equal(note.hidden, true);
    assert.equal(note.textContent, '');
    app.getElement('region-select').value = 'VA';
    va['@timestamp'] = '2026-12-27T03:00:00Z';
    await app.run('filterByRegion()');
    assert.equal(note.hidden, false);
    assert.equal(app.getElement('bottle-label').textContent, 'To verify:');
    va['@timestamp'] = '2026-12-27T03:00:01Z';
    await app.run('loadInventory()');
    assert.equal(note.hidden, true);
    assert.equal(app.getElement('bottle-label').textContent, 'Bottles:');
});

test('saved Virginia counts remain visible in descending order behind fresher results', async () => {
    const rows = [3, 7].map(quantity => ({
        ...inventoryItem('VA', String(quantity)), 'bt.quantity': quantity, '@timestamp': '2026-12-26T21:00:00Z'
    }));
    const current = { ...inventoryItem('NC', '00026'), '@timestamp': '2026-12-27T14:00:00Z' };
    const app = application(async url => response(url.includes('-va.') ? rows : [current]));
    await app.run("Date.now = () => Date.parse('2026-12-27T15:00:00Z'); selectedRegion = 'all'; loadInventory()");
    app.run('handleProductSearch()');
    assert.deepEqual(Array.from(app.run('pickerMatches'), ([key]) => key), ['NC:00026', 'VA:7', 'VA:3']);
    assert.equal(app.getElement('other-counts').textContent, '10');
    assert.equal(app.getElement('total-items').textContent, '3');
    assert.equal(app.run('storeDetails(stores.find(s => s.other)).querySelector(".stock-note").textContent'), 'Call ahead');
});

test('Virginia warnings handle missing, invalid and future times and clear on empty loads', () => {
    const app = application();
    app.run("Date.now = () => Date.parse('2026-12-27T15:00:00Z')");
    const note = app.getElement('va-stock-notice');
    for (const stamp of [null, undefined, 'invalid', '2027-01-01T00:00:00Z']) {
        app.context.va = { ...inventoryItem('VA', 'va-only'), '@timestamp': stamp };
        app.run('allInventory = [va]; updateFreshness()');
        assert.equal(note.hidden, false);
        assert.match(note.textContent, /Virginia.*unavailable/);
        assert.doesNotMatch(note.textContent, /Invalid Date|1970/);
        assert.equal(app.getElement('last-updated').textContent, 'Not available');
    }
    app.run('allInventory = []; updateFreshness()');
    assert.equal(note.hidden, true);
});

test('stores with identical IDs in different states count separately', () => {
    const app = application(async () => response([]));
    app.context.fixture = [
        inventoryItem('VA', 'va-only', '100'),
        inventoryItem('NC', 'nc-only', '100'),
        inventoryItem('VA', 'va-other', '100')
    ];
    app.run('allInventory = fixture; updateFreshness(); updateStats(allInventory)');
    assert.equal(String(app.getElement('stores-count').textContent), '2');
});

test('mobile search scrolls into view once and stays open through a label tap', () => {
    const app = application();
    const search = app.getElement('product-search');
    const dropdown = app.getElement('product-dropdown');
    const container = app.getElement('product-filter-container');
    container.append(search, dropdown);
    const listeners = {};
    container.addEventListener = (type, listener) => { listeners[type] = listener; };
    app.context.document.addEventListener = (type, listener) => { listeners[type] = listener; };
    app.context.window.matchMedia = () => ({ matches: true });
    let scrolls = 0;
    search.scrollIntoView = () => { scrolls++; };
    app.context.fixture = [inventoryItem('VA', 'va-only')];
    app.run('allInventory = fixture; populateProductSelector(fixture)');
    const open = () => app.run("handleProductSearch({target: document.getElementById('product-search')})");
    open();
    search.value = 'va';
    open();
    assert.equal(scrolls, 1);

    // Tapping label text blurs the search field before the checkbox gets focus.
    listeners.focusout?.({ currentTarget: container, relatedTarget: null });
    const option = dropdown.querySelector('.product-option');
    listeners.click({ target: option });
    assert.equal(dropdown.style.display, 'block');
    listeners.click({ target: app.getElement('map') });
    assert.equal(dropdown.style.display, 'none');
});

test('an open picker follows the keyboard and keeps its place until the query changes', async () => {
    const app = application(async () => response([inventoryItem('VA', 'one'), inventoryItem('VA', 'two')]));
    const search = app.getElement('product-search');
    const dropdown = app.getElement('product-dropdown');
    const viewport = Object.assign(new EventTarget(), { height: 667, offsetTop: 0 });
    app.context.window.visualViewport = viewport;
    app.context.window.innerWidth = 375;
    app.context.window.matchMedia = () => ({ matches: true });
    let frame, alignments = 0;
    app.context.window.requestAnimationFrame = callback => { frame = callback; };
    search.scrollIntoView = () => { alignments++; };
    dropdown.getBoundingClientRect = () => ({ top: 88 });
    await app.run('loadInventory()');

    const tap = () => app.run("handleProductSearch({type:'click', target:document.getElementById('product-search')})");
    tap();
    const option = dropdown.querySelector('.product-option');
    dropdown.scrollTop = 240;
    viewport.height = 315;
    viewport.dispatchEvent(new Event('resize'));
    frame();
    const height = () => parseInt(dropdown.style['--picker-space'], 10);
    assert.ok(height() > 150 && 88 + height() <= viewport.height);
    viewport.offsetTop = 24;
    const oldHeight = height();
    viewport.dispatchEvent(new Event('scroll'));
    frame();
    assert.equal(height(), oldHeight + 24);
    tap();
    assert.equal(alignments, 1);
    app.context.window.innerWidth = 667;
    viewport.height = 187;
    viewport.dispatchEvent(new Event('resize'));
    frame();
    assert.equal(alignments, 2, 'rotation realigns the field');
    assert.equal(dropdown.scrollTop, 240);
    assert.equal(dropdown.querySelector('.product-option'), option);

    // A focused keyboard selection may fall below the new bottom edge.
    const checkbox = option.querySelector('input[type="checkbox"]');
    app.context.document.activeElement = checkbox;
    checkbox.closest = () => option;
    let aligned = false;
    option.scrollIntoView = () => { aligned = true; };
    checkbox.matches = () => false;
    viewport.dispatchEvent(new Event('resize'));
    frame();
    assert.equal(aligned, false, 'pointer selection does not move the page');
    checkbox.matches = selector => selector === ':focus-visible';
    viewport.dispatchEvent(new Event('resize'));
    frame();
    assert.equal(aligned, true);

    search.value = 'two';
    app.run("handleProductSearch({type:'input', target:document.getElementById('product-search')})");
    assert.equal(dropdown.scrollTop, 0);
    assert.equal(dropdown.querySelectorAll('.product-option').length, 1);
    viewport.height = 667;
    viewport.dispatchEvent(new Event('resize'));
    app.run('closeDropdown()');
    frame();
    assert.equal(dropdown.style['--picker-space'], undefined);
    assert.equal(dropdown.style.display, 'none');
});

test('All Regions shows partial results, identifies failed sources and recovers on retry', async () => {
    for (const fail of [
        () => ({ ok: false }),
        () => { throw new Error('Offline'); },
        () => response(null),
        () => response([{}])
    ]) {
        let broken = true;
        const app = application(async url => {
            if (url.includes('-va.')) return broken ? fail() : response([inventoryItem('VA', 'va')]);
            return response([inventoryItem('NC', 'nc')]);
        });
        app.run("selectedRegion = 'all'");
        await app.run('loadInventory()');
        assert.equal(app.getElement('partial-results').hidden, false);
        assert.match(app.getElement('partial-message').textContent, /Virginia/);
        assert.equal(app.getElement('va-stock-notice').hidden, true);
        assert.equal(String(app.getElement('total-items').textContent), '3');
        assert.equal(app.getElement('error').hidden, true);
        broken = false;
        await app.run('loadInventory()');
        assert.equal(app.getElement('partial-results').hidden, true);
        assert.equal(String(app.getElement('total-items').textContent), '6');
    }
});

test('listing changes discard incompatible selections and stale search text', async () => {
    const inventory = JSON.parse(fs.readFileSync(path.join(__dirname, 'new-inventory-nc.json')));
    const app = application(async () => response(inventory));
    app.run("selectedRegion = 'NC'");
    await app.run('loadInventory()');
    app.getElement('product-search').value = 'Jim Beam';
    app.run('selectAllProducts()');
    assert.equal(app.run('selectedProducts.size'), 1);
    app.getElement('listing-select').value = 'Allocation';
    app.run('filterByListing()');
    assert.equal(app.getElement('product-search').value, '');
    assert.equal(app.run('selectedProducts.size'), 0);
    assert.equal(app.getElement('selected-products').children.length, 0);
    assert.equal(String(app.getElement('total-items').textContent), '6');
    app.getElement('product-search').value = '  blantons ';
    app.run('selectAllProducts()');
    assert.equal(app.run('selectedProducts.size'), 1);
    app.getElement('listing-select').value = 'all';
    app.run('filterByListing()');
    assert.equal(app.run('selectedProducts.size'), 1);
    assert.equal(String(app.getElement('total-items').textContent), '6');
});

test('same product code in different regions has independent selections', async () => {
    const app = application(async url => response([inventoryItem(url.includes('-va.') ? 'VA' : 'NC', '42')]));
    app.run("selectedRegion = 'all'");
    await app.run('loadInventory()');
    assert.equal(String(app.getElement('unique-products').textContent), '2');
    app.getElement('product-search').value = 'NC product';
    app.run('selectAllProducts()');
    assert.equal(String(app.getElement('total-items').textContent), '3');
});

test('inventory remains browsable with a failed map or missing coordinates', async () => {
    const missingLocation = { ...inventoryItem('VA', 'one'), 'geo.location': { lat: 0, lon: 0 } };
    const app = application(async () => response([missingLocation, inventoryItem('VA', 'two', '200')]));
    await app.run('loadInventory()');
    assert.equal(app.run('markers.length'), 1);
    assert.equal(app.getElement('location-notice').hidden, false);
    app.run('mapFailed()');
    assert.equal(app.getElement('store-list').hidden, false);
    assert.equal(app.getElement('store-list').children.length, 2);
    assert.equal(app.getElement('map-notice').hidden, false);
    await app.run('loadInventory()');
    assert.equal(app.getElement('map-notice').hidden, false);
    assert.equal(app.getElement('store-list').children.length, 2);
    assert.equal(app.getElement('product-search').disabled, false);
});

test('search never matches a code across the product name and ID boundary', async () => {
    const app = application(async () => response([
        { ...inventoryItem('VA', '21517'), 'bt.productName': 'Spiced 100' },
        { ...inventoryItem('VA', '00215'), 'bt.productName': 'Glendronach' }
    ]));
    await app.run('loadInventory()');
    app.getElement('product-search').value = '00215';
    app.run('selectAllProducts()');
    assert.equal(app.run('selectedProducts.size'), 1);
    assert.equal(app.run("selectedProducts.has('VA:00215')"), true);
});

test('a slow Maps script preserves the open store list and its focus', async () => {
    const app = application(async () => response([inventoryItem('VA', '42')]));
    app.run('map = undefined');
    await app.run('loadInventory()');
    const list = app.getElement('store-list');
    const first = list.children[0];
    app.context.document.activeElement = first.children[0];
    app.context.google.maps.Map = class { constructor() { return app.context.testMap; } };
    app.context.google.maps.InfoWindow = class { close() {} };
    app.context.google.maps.MapTypeControlStyle = {};
    app.context.google.maps.ControlPosition = { TOP_LEFT: 'topLeft' };
    app.run('initMap()');
    assert.equal(list.hidden, false);
    assert.equal(list.children[0], first);
    app.run('toggleView()');
    assert.equal(list.hidden, true);
    assert.equal(app.run('markers.length'), 1);
    assert.equal(app.context.testMap.zoom, 14);
});

test('bulk selection stays compact and closing the picker releases option controls', async () => {
    const app = application(async () => response(Array.from({ length: 100 }, (_, i) => inventoryItem('VA', String(i)))));
    await app.run('loadInventory()');
    app.run("handleProductSearch({target: document.getElementById('product-search')})");
    assert.equal(app.getElement('product-dropdown').children.length, 101);
    app.run('selectAllProducts()');
    assert.equal(app.run('selectedProducts.size'), 100);
    assert.equal(app.getElement('product-dropdown').children.length, 0);
    const summary = app.getElement('selected-products').children;
    assert.equal(summary.length, 1);
    assert.match(summary[0].textContent, /100 selected/);
});

test('large product searches append sorted results and preserve all matches for selection', async () => {
    const rows = Array.from({ length: 251 }, (_, i) => ({
        ...inventoryItem('VA', 'match-' + i), 'bt.quantity': i + 1
    }));
    const app = application(async () => response([...rows, inventoryItem('VA', 'other')]));
    const search = app.getElement('product-search');
    const dropdown = app.getElement('product-dropdown');
    const listeners = {};
    dropdown.addEventListener = (name, fn) => { listeners[name] = fn; };
    await app.run('loadInventory()');
    search.value = 'match-';
    const type = () => app.run("handleProductSearch({type: 'input'})");
    type();
    const options = () => dropdown.querySelectorAll('.product-option');
    const first = options()[0];
    const batch = options().length;
    assert.ok(batch > 0 && batch < rows.length);
    assert.equal(app.getElement('select-products-button').textContent, 'Select 251');
    first.querySelector('input').onchange();
    assert.match(dropdown.querySelector('.dropdown-header-text').textContent, /251 matches · 1 selected/);
    assert.ok(app.run('selectedProducts.has("VA:match-250")'));

    Object.assign(dropdown, { clientHeight: 300, scrollHeight: 6000, scrollTop: 10 });
    listeners.scroll();
    assert.equal(options().length, batch);
    dropdown.scrollTop = 5650;
    listeners.scroll();
    assert.equal(options()[0], first);
    assert.equal(dropdown.scrollTop, 5650);
    assert.ok(options().length > batch);
    for (let i = 0; i <= Math.ceil(rows.length / batch); i++) listeners.scroll();
    assert.deepEqual(options().map(row => row.children[1].textContent), rows.map(item => item['bt.productName']).reverse());

    search.value = 'match-250';
    type();
    listeners.scroll();
    assert.equal(dropdown.scrollTop, 0);
    assert.equal(options().length, 1);
    assert.equal(options()[0].querySelector('input').checked, true);
    search.value = 'match-';
    type();
    assert.equal(options().length, batch);
    app.run('selectAllProducts()');
    assert.equal(app.run('selectedProducts.size'), 251);
    assert.equal(app.run('selectedProducts.has("VA:other")'), false);
    listeners.scroll();
    assert.equal(dropdown.childElementCount, 0);
});

test('keyboard browsing crosses unloaded product boundaries and End reaches the final result', async () => {
    const rows = Array.from({ length: 501 }, (_, i) => inventoryItem('VA', String(i)));
    const app = application(async () => response(rows));
    const dropdown = app.getElement('product-dropdown');
    let keydown;
    dropdown.addEventListener = (name, fn) => { if (name === 'keydown') keydown = fn; };
    await app.run('loadInventory()');
    app.run("handleProductSearch({type: 'click'})");
    const atEnd = (key, shiftKey = false) => {
        const row = dropdown.lastElementChild;
        const target = row.querySelector('input');
        target.closest = () => row;
        let prevented = false;
        keydown({ key, target, currentTarget: dropdown, shiftKey, preventDefault() { prevented = true; } });
        return { row, prevented };
    };
    assert.equal(atEnd('Tab', true).row.nextElementSibling, null);
    const tab = atEnd('Tab');
    assert.ok(tab.row.nextElementSibling);
    assert.equal(tab.prevented, false);
    const arrow = atEnd('ArrowDown');
    assert.equal(arrow.row.nextElementSibling.querySelector('input').focused, true);
    assert.equal(atEnd('End').prevented, true);
    assert.equal(dropdown.querySelectorAll('input').length, rows.length);
    assert.equal(dropdown.lastElementChild.querySelector('input').focused, true);
    assert.equal(atEnd('Tab').row.nextElementSibling, null);
    atEnd('Home');
    assert.equal(dropdown.querySelector('input').focused, true);
});

test('removing a product keeps the expanded review, nearby controls and keyboard focus', async () => {
    const app = application(async () => response(Array.from({ length: 12 }, (_, i) => inventoryItem('VA', String(i)))));
    await app.run('loadInventory()');
    app.run('selectAllProducts()');
    const list = app.getElement('selected-products');
    list.children[0].onclick();
    const summary = list.children[0];
    const buttons = () => list.querySelectorAll('.product-chip-remove');
    const next = buttons()[6];
    let focused = null;
    next.focus = () => { focused = next; };
    buttons()[5].onclick({ detail: 0 });
    assert.equal(buttons().length, 11);
    assert.equal(buttons()[5], next);
    assert.equal(focused, next);
    assert.equal(list.children[0], summary);
    assert.equal(summary.getAttribute('aria-expanded'), 'true');
    assert.match(summary.textContent, /11 selected/);
    assert.equal(app.run('selectedProducts.has("VA:5")'), false);
    focused = null;
    for (let n = 10; n >= 8; n--) {
        buttons()[0].onclick({ detail: 1 });
        assert.equal(buttons().length, n);
    }
    assert.equal(focused, null, 'pointer removal leaves focus alone');
    assert.equal(list.children.length, 8, 'the summary disappears at eight without rebuilding the review');
    assert.equal(buttons()[2], next);
    assert.equal(app.getElement('unique-products').textContent, '8');
});

test('Escape dismisses the picker without triggering the native search clear action', async () => {
    const app = application(async () => response([inventoryItem('VA', '42')]));
    let keydown;
    const container = app.getElement('product-filter-container');
    container.addEventListener = (event, listener) => { if (event === 'keydown') keydown = listener; };
    await app.run('loadInventory()');
    const search = app.getElement('product-search');
    search.value = '42';
    app.run("handleProductSearch({ target: document.getElementById('product-search') })");
    let prevented = false;
    keydown({ key: 'Escape', preventDefault() { prevented = true; } });
    assert.equal(prevented, true);
    assert.equal(search.value, '42');
    assert.equal(app.getElement('product-dropdown').style.display, 'none');
});

test('an empty region gives a useful message without a reset loop', async () => {
    const app = application(async () => response([]));
    await app.run('loadInventory()');
    assert.equal(app.getElement('empty-results').hidden, false);
    assert.equal(app.getElement('reset-filters').hidden, true);
    assert.equal(app.getElement('select-products-button').disabled, true);
    assert.equal(app.getElement('error').hidden, true);
});

test('marker rendering failure leaves store results available', async () => {
    const app = application(async () => response([inventoryItem('VA', 'one')]));
    app.context.google.maps.Marker = class { constructor() { throw new Error('Map unavailable'); } };
    await app.run('loadInventory()');
    assert.equal(app.getElement('error').hidden, true);
    assert.equal(app.getElement('store-list').children.length, 1);
    assert.equal(app.getElement('store-list').hidden, false);
    assert.equal(app.getElement('map-notice').hidden, false);
});

test('full-screen picker preserves drafts across searches and only applies on Done', async () => {
    const app = application(async () => response([inventoryItem('VA', 'one'), inventoryItem('VA', 'two')]));
    const dialog = app.getElement('product-picker');
    dialog.showModal = () => { dialog.open = true; };
    dialog.close = () => { dialog.open = false; };
    app.getElement('selected-products').before = element => element.remove();
    app.run('mobileLayout.matches = true');
    await app.run('loadInventory()');
    app.context.window.visualViewport = { height: 315, offsetTop: 16, scale: 1 };
    app.run('openProducts()');
    assert.equal(dialog.style['--picker-height'], '315px');
    assert.equal(dialog.style['--picker-top'], '16px');
    const dropdown = app.getElement('product-dropdown');
    const search = app.getElement('product-search');
    search.value = 'one';
    app.run("handleProductSearch({type: 'input'})");
    dropdown.querySelector('button').onclick();
    assert.equal(app.getElement('unique-products').textContent, '2');
    search.value = '';
    app.run("handleProductSearch({type: 'input'})");
    assert.deepEqual(dropdown.querySelectorAll('input').map(input => input.checked), [true, false]);
    app.run('finishProducts(true)');
    assert.equal(app.getElement('unique-products').textContent, '1');
    assert.equal(app.getElement('product-summary').textContent, '1 product selected');
    assert.equal(app.getElement('open-products').focused, true);

    app.run('openProducts()');
    dropdown.querySelectorAll('button')[1].onclick();
    assert.equal(dropdown.querySelector('input').checked, false);
    app.run('finishProducts(false)');
    assert.equal(app.run('selectedProducts.has("VA:one")'), true);
    assert.equal(app.getElement('unique-products').textContent, '1');
    assert.equal(dialog.open, false);
});

test('picker prices stay regional and store details preserve each bottle price', async () => {
    const items = [
        { ...inventoryItem('NC', '00026'), 'bt.priceCents': 3995 },
        { ...inventoryItem('VA', '00026'), 'bt.priceCents': 105000, 'bt.priceMonth': '2026-12' },
        { ...inventoryItem('VA', '00026', '101'), 'bt.priceCents': 105000, 'bt.priceMonth': '2026-12' },
    ];
    const app = application(async url => response(items.filter(item => url.includes(item['bt.state'].toLowerCase()))));
    await app.run("selectedRegion = 'all'; loadInventory()");
    app.run('handleProductSearch()');
    const prices = app.getElement('product-dropdown').querySelectorAll('.retail-price');
    assert.deepEqual(prices.map(price => price.textContent), ['List $1,050.00', '$39.95']);
    const details = app.run('storeDetails(stores.find(store => store.items.length === 1 && store.items[0]["bt.state"] === "NC"))');
    assert.equal(details.querySelector('small').textContent, '$39.95 · Product 00026');
    const va = app.run('storeDetails(stores.find(store => store.items[0]["bt.state"] === "VA"))');
    assert.equal(va.querySelector('small').textContent, 'List $1,050.00 (2026-12) · Product 00026');
});

test('missing, invalid or inconsistent prices never hide stock or invent a picker price', async () => {
    const items = [undefined, 0, -5, '3995', 12.5].map((price, i) => ({
        ...inventoryItem('VA', String(i)), 'bt.priceCents': price
    }));
    items.push({ ...inventoryItem('VA', 'a'), 'bt.priceCents': 4999 },
        { ...inventoryItem('VA', 'a', '101'), 'bt.priceCents': 5999 });
    const app = application(async () => response(items));
    await app.run('loadInventory()');
    app.run('handleProductSearch()');
    const list = app.getElement('product-dropdown');
    assert.equal(list.querySelectorAll('.product-option').length, 6);
    assert.equal(list.querySelector('.retail-price'), null);
    const codes = app.run('storeDetails(stores.find(store => store.items.length > 1))').querySelectorAll('small');
    assert.deepEqual(codes.map(code => code.textContent), [
        'Product 0', 'Product 1', 'Product 2', 'Product 3', 'Product 4', '$49.99 · Product a'
    ]);
});

test('My location is opt-in and stays independent of filters, store markers and totals', async () => {
    const app = application(async () => response([inventoryItem('VA', 'one'), inventoryItem('VA', 'two', '200')]));
    let requests = 0;
    app.context.navigator = { geolocation: { getCurrentPosition(success) {
        requests++;
        success({ coords: { latitude: 37.6, longitude: -78.5 } });
    } } };
    await app.run('loadInventory()');
    assert.equal(requests, 0);
    app.run('toggleMyLocation()');
    const dot = app.run('myLocationMarker');
    assert.equal(dot.map, app.context.testMap);
    assert.equal(dot.icon.path, 'circle');
    assert.equal(dot.position.lat, 37.6);
    assert.equal(dot.position.lng, -78.5);
    assert.equal(app.context.testMap.bounds.points.length, 3);
    assert.equal(app.getElement('stores-count').textContent, '2');
    app.run("toggleProduct('VA:one'); toggleView(); toggleView()");
    assert.equal(app.run('myLocationMarker'), dot);
    assert.equal(app.run('markers.length'), 1);
    assert.equal(app.context.testMap.bounds.points.includes(dot.position), true);
    assert.equal(app.getElement('stores-count').textContent, '1');
    app.run('toggleMyLocation()');
    assert.equal(dot.map, null);
    assert.equal(app.context.testMap.zoom, 14);
    assert.equal(app.getElement('locate-button').getAttribute('aria-pressed'), 'false');
    assert.equal(requests, 1);
});

test('location denial, timeout and late responses leave inventory usable', async () => {
    const app = application(async () => response([inventoryItem('VA', 'one')]));
    app.context.setTimeout = () => 1;
    await app.run('loadInventory()');
    const store = app.run('markers[0]');
    const button = app.getElement('locate-button');
    const error = app.getElement('locate-error');
    let resolve, reject;
    app.context.navigator = { geolocation: { getCurrentPosition(success, failure) {
        resolve = success;
        reject = failure;
    } } };
    app.run('toggleMyLocation()');
    assert.equal(button.disabled, true);
    reject({ code: 1 });
    assert.match(error.textContent, /blocked/);
    assert.equal(button.disabled, false);
    app.run('toggleMyLocation()');
    reject({ code: 3 });
    assert.match(error.textContent, /try again/);
    assert.equal(app.run('markers[0]'), store);
    app.run('toggleMyLocation(); toggleView()');
    resolve({ coords: { latitude: 37.6, longitude: -78.5 } });
    assert.equal(app.run('myLocationMarker'), undefined);
    assert.equal(app.getElement('store-list').hidden, false);
    assert.equal(error.textContent, '');
    assert.equal(button.disabled, false);
});

test('store list and map popups link to directions independently of location permission', async () => {
    const address = '100 Main & Oak #2, Raleigh, NC';
    const app = application(async url => response(url.includes('nc')
        ? [inventoryItem('NC', 'one', address)]
        : [inventoryItem('VA', 'two', '32')]));
    await app.run("selectedRegion = 'all'; loadInventory()");
    app.run('infoWindow.setContent = content => infoWindow.content = content; infoWindow.open = () => {}');
    const destination = link => {
        const url = new URL(link.href);
        assert.equal(url.origin + url.pathname, 'https://www.google.com/maps/dir/');
        assert.equal(url.searchParams.has('origin'), false);
        assert.equal(link.rel, 'noopener noreferrer');
        return url.searchParams.get('destination');
    };
    app.run("markers.find(marker => marker.title.startsWith('100 Main')).click()");
    const popup = app.run('infoWindow.content').querySelector('.store-address');
    assert.equal(destination(popup), address);
    app.run('toggleView()');
    const links = app.getElement('store-list').querySelectorAll('.store-address');
    assert.equal(destination(links.find(link => link.textContent === address)), address);
    assert.equal(destination(links.find(link => link.textContent === 'Virginia ABC #32')), '37.5,-78.6');
});

test('copy buttons put the visible bottles on the clipboard as a plain list', async () => {
    const priced = { ...inventoryItem('VA', 'one'), 'bt.priceCents': 2499 };
    const old = { ...inventoryItem('VA', 'two', '7'), '@timestamp': '2020-01-01T00:00:00Z' };
    const app = application(async () => response([priced, old]));
    let text;
    app.context.navigator = { clipboard: { writeText: async value => { text = value; } } };
    await app.run('loadInventory()');
    assert.equal(app.getElement('store-tools').hidden, true);
    app.run('toggleView()');
    assert.equal(app.getElement('store-tools').hidden, false);
    const copy = app.getElement('store-tools').children[1];
    assert.equal(copy.getAttribute('aria-label'), 'Copy list');
    await copy.onclick();
    assert.equal(text, 'Cask Watch stores\n' +
        '- Virginia ABC #7: VA product two, ×3 to verify, VA #two\n' +
        '- Virginia ABC #100: VA product one, $24.99, ×3, VA #one');
    assert.equal(copy.getAttribute('aria-label'), 'List copied');

    app.getElement('product-search').value = 'one';
    app.run("handleProductSearch({type: 'input'})");
    await app.getElement('product-dropdown').querySelector('.copy-list').onclick();
    assert.equal(text, 'Cask Watch products\n- VA product one, $24.99, 3 bottles at 1 store, VA #one');

    await app.run("storeDetails(stores.find(store => store.name.endsWith('#100')))").querySelector('.copy-list').onclick();
    assert.equal(text, 'Reported at Virginia ABC #100\n- VA product one, $24.99, ×3, VA #one');

    app.context.navigator.clipboard.writeText = async () => { throw new Error('denied'); };
    await copy.onclick();
    assert.match(copy.getAttribute('aria-label'), /Couldn’t copy/);
});

test('a broad store list copies totals instead of every bottle', async () => {
    const app = application(async () => response(Array.from({ length: 51 }, (_, i) => inventoryItem('VA', `p${i}`))));
    let text;
    app.context.navigator = { clipboard: { writeText: async value => { text = value; } } };
    await app.run('loadInventory()');
    app.run('toggleView()');
    await app.getElement('store-tools').children[1].onclick();
    assert.equal(text, 'Cask Watch stores\n- Virginia ABC #100: 51 products · 153 bottles');
});

test('Wake addresses without coordinates still open directions in the fallback list', async () => {
    const address = '7200 Sandy Fork Rd, Raleigh, NC';
    const app = application(async () => response([{ ...inventoryItem('NC', 'one', address), 'geo.location': null }]));
    await app.run("selectedRegion = 'NC'; loadInventory()");
    const link = app.getElement('store-list').querySelector('.store-address');
    assert.equal(new URL(link.href).searchParams.get('destination'), address);
});

test('Wake shelf confidence uses observed counts and expires on the regional cache schedule', () => {
    const app = application();
    const now = Date.parse('2026-12-23T18:00:00Z');
    const hour = 3600000;
    const item = { ...inventoryItem('NC', '20595'), '@timestamp': new Date(now).toISOString() };
    const level = (fields, age = 0) => app.run(`wakeConfidence(${JSON.stringify({ ...item, ...fields })}, ${now + age * hour}).level`);
    assert.equal(level({}), 'unknown');
    assert.equal(level({ 'bt.previousQuantity': 2 }), 'moderate');
    assert.equal(level({ 'bt.previousQuantity': 5 }), 'low');
    assert.equal(level({ 'bt.quantity': 445, 'bt.previousQuantity': 455 }), 'unknown');
    assert.equal(level({ 'bt.previousQuantity': 2 }, 12), 'low');
    assert.equal(level({ 'bt.unchangedSince': now / 1000 + 60 }), 'unknown');
    const steady = { 'bt.unchangedSince': (now - 36 * hour) / 1000 };
    assert.equal(level(steady), 'low');
    const listed = { ...steady, 'bt.listingType': 'Listed' };
    assert.equal(level(listed, 24), 'unknown');
    assert.equal(level(listed, 36), 'low');
    assert.equal(level({ ...listed, 'bt.quantity': 1 }), 'low');
});

test('Wake confidence appears in map and list details without changing VA or hiding stock', async () => {
    const wake = { ...inventoryItem('NC', '20595', '665 Cary'), 'bt.county': 'Wake',
        '@timestamp': new Date().toISOString(), 'bt.unchangedSince': Math.floor(Date.now() / 1000) - 47 * 3600 };
    const app = application(async url => response(url.includes('nc') ? [wake] : [inventoryItem('VA', '20595')]));
    await app.run("selectedRegion = 'all'; loadInventory()");
    app.run('infoWindow.setContent = content => infoWindow.content = content; infoWindow.open = () => {}');
    app.run("markers.find(marker => marker.title.startsWith('665 Cary')).click()");
    const expected = 'Shelf confidence: low · Count unchanged for 47h';
    assert.equal(app.run('infoWindow.content').querySelector('.availability').textContent, expected);
    app.run('toggleView()');
    for (const details of app.getElement('store-list').querySelectorAll('details')) {
        details.open = true;
        details.ontoggle();
    }
    const list = app.getElement('store-list');
    assert.deepEqual(list.querySelectorAll('.availability').map(el => el.textContent), [expected]);
    assert.equal(list.querySelectorAll('.info-value').length, 2);
});

test('Rare bottles combines Wake releases with exact curated codes and preserves normal filters', async () => {
    assert.match(html, /<option value="rare">Rare bottles<\/option>/);
    const nc = ['18023', '17113', '17639', '18059', '27130'].map(id => ({
        ...inventoryItem('NC', id), 'bt.county': 'Wake', 'bt.listingType': 'Listed'
    }));
    nc.push(inventoryItem('NC', '20595'), { ...inventoryItem('NC', '99999'), 'bt.listingType': 'Limited' });
    const app = application(async url => response(url.includes('-nc.') ? nc : [inventoryItem('VA', '18023')]));
    await app.run("selectedRegion = 'NC'; loadInventory()");
    const select = app.getElement('listing-select');
    select.value = 'rare';
    app.run('filterByListing(); handleProductSearch()');
    assert.equal(app.run('listingInventory.length'), 6);
    assert.equal(app.run('matchesNCListing({"bt.state":"VA","bt.productId":"18023"})'), false);
    assert.equal(app.run('Object.hasOwn(allProducts, "NC:27130")'), false);
    assert.equal(String(app.getElement('total-items').textContent), '18');
    assert.ok(app.getElement('product-dropdown').querySelectorAll('small').some(el => el.textContent.includes('18023 · Listed')));
    assert.match(app.run('storeDetails(stores[0])').querySelector('small').textContent, /Listed/);
    select.value = 'Listed';
    app.run('filterByListing()');
    assert.equal(app.run('listingInventory.length'), 5);
    select.value = 'rare';
    app.run('filterByListing()');
    app.getElement('region-select').value = 'VA';
    await app.run('filterByRegion()');
    assert.equal(select.value, 'all');
    assert.equal(app.run('listingInventory[0]["bt.state"]'), 'VA');
});

test('Wake discovery separates barrel selections, Listed gems and priced value picks', async () => {
    const pick = (code, price, listing = 'Listed', store = 'East') => ({
        ...inventoryItem('NC', code, store), 'bt.county': 'Wake',
        'bt.priceCents': price, 'bt.listingType': listing
    });
    const items = [pick('17922', 5995, 'Barrel'), pick('22065', 4995), pick('17351', 6000),
        pick('17351', 6001, 'Listed', 'West'), pick('18023', 19995), pick('27130', 2995),
        pick('23087', undefined), pick('23566', 0), pick('17112', '4995', 'Allocation')];
    const app = application(async () => response(items));
    await app.run("selectedRegion = 'NC'; loadInventory()");
    function codes(filter) {
        app.getElement('listing-select').value = filter;
        app.run('filterByListing()');
        return app.run('listingInventory.map(item => item["bt.productId"]).sort().join(",")');
    }
    assert.equal(codes('Barrel'), '17922');
    assert.equal(codes('gems'), '17351,17351,18023,22065,23087,23566');
    assert.equal(codes('value'), '17351,17922,22065');
    assert.equal(app.run('stores.length'), 1);
    assert.ok(app.run('storeDetails(stores[0])').querySelectorAll('small').some(el => el.textContent.includes('Pick at $50.00')));
    assert.equal(app.run('matchesNCListing({"bt.state":"VA","bt.productId":"17351","bt.priceCents":5000})'), false);
    app.run('resetFilters()');
    assert.equal(app.run('listingInventory.length'), items.length);
});

test('shelf checks preserve observed confidence, isolate stores and support removal after reload', () => {
    const saved = new Map();
    const storage = { getItem: key => saved.get(key) ?? null, setItem: (key, value) => saved.set(key, value) };
    function setup() {
        const app = application();
        app.context.localStorage = storage;
        // Two observations at the same millisecond must still be independently removable.
        app.run('Date.now = () => 1798066800000');
        // Two checks can share a timestamp. Removing one must preserve the other.
        app.context.Date = class extends Date {
            static now() { return Date.parse(wake['@timestamp']); }
        };
        const dialog = app.getElement('shelf-dialog');
        dialog.showModal = () => { dialog.open = true; };
        dialog.close = () => { dialog.open = false; };
        return app;
    }
    const wake = { ...inventoryItem('NC', '17922', 'East'), 'bt.county': 'Wake',
        '@timestamp': new Date(1798066800000).toISOString(), 'bt.previousQuantity': 1 };
    const button = (app, item) => app.run(`storeDetails({items:[${JSON.stringify(item)}]})`).querySelector('.check-shelf');
    const first = setup();
    assert.equal(button(first, inventoryItem('VA', '17922')), null);
    const east = button(first, wake);
    east.onclick();
    first.getElement('shelf-found').onclick();
    assert.match(east.textContent, /^On shelf · .+ · Update$/);
    const second = setup();
    const loaded = button(second, { ...wake, 'bt.previousQuantity': 5 });
    assert.equal(loaded.textContent, east.textContent);
    assert.equal(button(second, { ...wake, 'bt.storeId': 'West' }).textContent, 'Check shelf');
    assert.equal(button(second, { ...wake, 'bt.productId': '22065' }).textContent, 'Check shelf');
    loaded.onclick();
    second.getElement('shelf-missed').onclick();
    assert.match(loaded.textContent, /^Not seen/);
    loaded.onclick();
    assert.match(second.getElement('shelf-summary').textContent, /moderate 1\/1 · low 0\/1/);
    second.getElement('shelf-log').querySelector('button').onclick();
    assert.equal(loaded.textContent, east.textContent);
    assert.equal(second.run('readShelfChecks().length'), 1);
    storage.setItem = () => { throw new Error('Storage disabled'); };
    loaded.onclick();
    second.getElement('shelf-missed').onclick();
    assert.match(second.getElement('shelf-error').textContent, /Could not save/);
    assert.equal(loaded.textContent, east.textContent);
    assert.equal(second.getElement('shelf-dialog').open, true);
});

function ncRow(board, code, store, extra = {}) {
    return { ...inventoryItem('NC', code, store), 'bt.county': board, ...extra };
}

test('boards share PLUs and isolate store IDs, confidence, directions and links', async () => {
    let loads = 0;
    const rows = [
        ncRow('Wake', '18366', '10'),
        ncRow('Durham', '18366', '10', {
            'bt.mixedUse': true, 'bt.quantity': 159, 'bt.storeAddress': '5608 Hwy 55, Durham, NC',
            'bt.storeurl': 'https://www.durhamabc.com/stores/10'
        }),
        ncRow('Wake', '18366', '10', { 'bt.board': 'City', 'bt.storeurl': 'https://example.test/' }),
        ncRow('New Hanover', '18366', '10', {
            'bt.sourceDate': '2001-10-25', 'bt.mixedUse': true, 'bt.quantity': 12
        }),
        ncRow('New Hanover', '18366', '9', { 'bt.sourceDate': '2001-10-26', 'bt.quantity': 8 })
    ];
    const app = application(async () => { loads++; return response(rows); });
    await app.run("selectedRegion = 'NC'; loadInventory()");
    assert.equal(app.getElement('board-filter').hidden, false);
    assert.deepEqual(app.getElement('board-select').children.map(o => o.value),
        ['all', 'City', 'Durham', 'New Hanover', 'Wake']);
    assert.equal(app.getElement('unique-products').textContent, '1');
    assert.equal(app.getElement('stores-count').textContent, '5');
    assert.equal(app.getElement('total-items').textContent, '6');
    assert.equal(app.getElement('other-counts').textContent, '179');
    assert.equal(app.run("allProducts['NC:18366'].other"), 179);
    assert.equal(app.run('stores.length'), 5);
    assert.ok(app.run('storeDetails(stores[0])').querySelector('.check-shelf'));
    assert.equal(app.run('storeDetails(stores[2])').querySelector('.check-shelf'), null);
    assert.equal(app.run('storeDetails(stores[2])').querySelector('a'), null);
    const details = app.run('storeDetails(stores[1])');
    assert.match(details.querySelector('.stock-note').textContent, /bars and restaurants/);
    assert.equal(details.querySelector('.check-shelf'), null);
    assert.equal(details.querySelector('.store-link').href, rows[1]['bt.storeurl']);
    assert.equal(new URL(app.run('storeAddress(stores[1]).href')).searchParams.get('destination'), rows[1]['bt.storeAddress']);
    app.run("toggleProduct('NC:18366')");
    app.getElement('board-select').value = 'New Hanover';
    app.run('filterByBoard()');
    assert.equal(app.getElement('bottle-label').textContent, 'To verify:');
    assert.equal(app.getElement('total-items').textContent, '20');
    assert.equal(app.getElement('verify-stat').hidden, true);
    assert.equal(app.getElement('other-counts').textContent, '20');
    assert.equal(app.getElement('unique-products').textContent, '1');
    assert.equal(app.getElement('freshness-label').textContent, 'Latest record:');
    assert.equal(app.getElement('last-updated').textContent, '2001-10-26');
    app.getElement('board-select').value = 'Wake';
    app.run('filterByBoard()');
    assert.equal(app.getElement('total-items').textContent, '3');
    assert.equal(app.getElement('verify-stat').hidden, true);
    assert.equal(app.getElement('freshness-label').textContent, 'Last checked:');
    app.run('resetFilters()');
    assert.equal(app.run('selectedBoard'), 'all');
    assert.equal(app.getElement('stores-count').textContent, '5');
    assert.equal(loads, 1);
});

test('switching boards keeps a selected product even when there is no report', async () => {
    const app = application(async () => response([
        ncRow('Wake', '00026', '1'), ncRow('Durham', '18366', '1')
    ]));
    await app.run("selectedRegion = 'NC'; loadInventory()");
    app.run("toggleProduct('NC:00026')");
    app.getElement('board-select').value = 'Durham';
    app.run('filterByBoard()');
    assert.equal(app.run('selectedProducts.size'), 1);
    assert.equal(app.run('stores.length'), 0);
    assert.match(app.getElement('empty-message').textContent, /No report.*Durham/);
    assert.equal(app.getElement('selected-products').children.length, 1);
    app.getElement('board-select').value = 'Wake';
    app.run('filterByBoard()');
    assert.equal(app.run('stores.length'), 1);
    assert.equal(app.run("stores[0].items[0]['bt.productId']"), '00026');
    app.run('resetFilters()');
    assert.equal(app.run('stores.length'), 2);
});

test('New Hanover record dates never count as a live retail check', async () => {
    const rows = [
        ncRow('New Hanover', '27128', '002', { 'bt.sourceDate': '2026-12-29', 'bt.quantity': 8 }),
        ncRow('New Hanover', '27127', '011', { 'bt.board': 'New Hanover', 'bt.mixedUse': true,
            'bt.sourceDate': '2026-12-30', 'bt.quantity': 2 })
    ];
    const app = application(async () => response(rows));
    await app.run("Date.now = () => Date.parse('2026-12-30T02:00:00Z'); selectedRegion = 'NC'; loadInventory()");
    assert.equal(app.getElement('other-counts').textContent, '10');
    assert.equal(app.getElement('last-updated').textContent, '2026-12-29');
    assert.equal(app.run("allProducts['NC:27128'].other"), 8);
    assert.match(app.run('copiedItem(stores[0].items[0])'), /to verify/);
    assert.match(app.getElement('coverage-counts').textContent, /New Hanover/);

    const missing = application(async () => response([ncRow('New Hanover', '27128', '002')]));
    await missing.run("selectedRegion = 'NC'; loadInventory()");
    assert.equal(missing.getElement('last-updated').textContent, 'Not available');
    assert.equal(missing.getElement('other-counts').textContent, '3');
});

test('board records age after seven North Carolina calendar days, including DST', () => {
    const app = application();
    for (const [reported, now, stale] of [
        ['2026-12-20', '2026-12-27T01:00:00Z', false],
        ['2026-12-20', '2026-12-28T04:59:59Z', false],
        ['2026-12-20', '2026-12-28T05:00:00Z', true],
        ['2026-12-28', '2026-12-28T04:59:59Z', true],
        ['2026-03-02', '2026-03-10T03:59:59Z', false],
        ['2026-03-02', '2026-03-10T04:00:00Z', true]
    ]) {
        app.context.reported = reported;
        app.context.now = now;
        assert.equal(app.run("Date.now = () => Date.parse(now); needsConfirmation({'bt.sourceDate': reported})"), stale, now);
    }
});

test('invalid optional board fields reject the snapshot and a Wake-only file hides the selector', async () => {
    for (const extra of [{ 'bt.mixedUse': 'false' }, { 'bt.sourceDate': '2026-02-29' },
        { 'bt.board': {} }, { 'bt.storeAddress': 123 }]) {
        const app = application(async () => response([ncRow('Wake', '00026', '10', extra)]));
        await app.run("selectedRegion = 'NC'; loadInventory()");
        assert.equal(app.getElement('error').hidden, false);
    }
    const app = application(async () => response([ncRow('Wake', '00026', '10')]));
    await app.run("selectedRegion = 'NC'; loadInventory()");
    assert.equal(app.getElement('board-filter').hidden, true);
    assert.equal(app.getElement('verify-stat').hidden, true);
    assert.equal(app.getElement('total-items').textContent, '3');
});

test('coverage shows only the selected region’s sources, even without stock', async () => {
    const app = application(async () => response([]));
    for (const region of ['VA', 'all', 'NC', 'VA']) {
        await app.run(`selectedRegion = '${region}'; loadInventory()`);
        assert.equal(app.getElement('nc-coverage').hidden, region === 'VA');
        assert.equal(app.getElement('va-coverage').hidden, region === 'NC');
        assert.equal(app.getElement('product-search').placeholder, 'No products reported');
        assert.match(app.getElement('coverage-title').textContent,
            region === 'VA' ? /Virginia/ : region === 'NC' ? /NC/ : /Inventory/);
    }
});

function durhamCheck(productId, status) {
    return { productId, productName: `Bottle ${productId}`, status, observedAt: '2026-12-27T00:00:00Z' };
}

test('embedded Durham inventory supplements a successful Wake report without additional requests', async () => {
    assert.equal(html.split('<script type="application/json" id="nc-board-stock">[]</script>').length, 2);
    const calls = [];
    let failNC = false;
    const app = application(async url => {
        calls.push(url);
        if (url === 'inventory-va.json') return response([inventoryItem('VA', '00001')]);
        if (failNC) throw new Error('NC unavailable');
        return response([ncRow('Wake', '00001', '1')]);
    });
    app.getElement('durham-watch').textContent = JSON.stringify([
        durhamCheck('00001', 'stocked'), durhamCheck('00002', 'out_of_stock')
    ]);
    app.getElement('nc-board-stock').textContent = JSON.stringify([
        ncRow('Durham', '00001', '1', { 'bt.board': 'Durham', 'bt.quantity': 7 }),
        ncRow('Durham', '00001', '10', { 'bt.mixedUse': true })
    ]);
    await app.run("selectedRegion = 'NC'; loadInventory()");
    assert.deepEqual(app.getElement('board-select').children.map(o => o.value), ['all', 'Durham', 'Wake']);
    assert.equal(app.getElement('total-items').textContent, '10');
    assert.equal(app.getElement('other-counts').textContent, '3');
    assert.equal(app.getElement('stores-count').textContent, '3');
    app.getElement('board-select').value = 'Durham';
    app.run('filterByBoard()');
    assert.equal(app.getElement('total-items').textContent, '7');
    assert.match(app.getElement('coverage-title').textContent, /2 watched · 1 reporting stock/);
    assert.deepEqual(calls, ['inventory-nc.json']);
    for (const [region, failed, count] of [['VA', false, 1], ['all', true, 1], ['NC', true, 0], ['all', false, 4], ['NC', false, 3]]) {
        failNC = failed;
        app.getElement('region-select').value = region;
        await app.run('filterByRegion()');
        assert.equal(app.run('allInventory.length'), count);
        assert.equal(app.getElement('durham-coverage').hidden, failed || region === 'VA');
    }
    assert.equal(calls.length, 8);
});

test('a fetched Durham report supersedes every embedded store for that board', async () => {
    const app = application(async () => response([ncRow('Wake', '00001', '1'), ncRow('Durham', '00001', '1')]));
    app.getElement('durham-watch').textContent = JSON.stringify([durhamCheck('00001', 'stocked')]);
    app.getElement('nc-board-stock').textContent = JSON.stringify([
        ncRow('Durham', '00001', '1', { 'bt.quantity': 40 }), ncRow('Durham', '00001', '2')
    ]);
    await app.run("selectedRegion = 'NC'; loadInventory()");
    assert.equal(app.run('allInventory.length'), 2);
    assert.equal(app.getElement('total-items').textContent, '6');
    assert.equal(app.getElement('durham-coverage').hidden, false);
});

test('invalid, duplicated or unmatched embedded rows leave Wake available by itself', async () => {
    const row = ncRow('Durham', '00001', '1');
    const watch = JSON.stringify([durhamCheck('00001', 'stocked')]);
    const invalid = ['{', 'null', '[null]', ...[
        [row, row], [row, { ...row, 'bt.storeId': '2', 'bt.quantity': 0 }],
        [{ ...row, 'bt.mixedUse': 'true' }], [{ ...row, 'bt.state': 'VA' }],
        [{ ...row, 'bt.county': 'Wake' }], [{ ...row, 'bt.county': 'Wake', 'bt.board': 'Durham' }],
        [{ ...row, 'bt.board': 'New Hanover' }], [{ ...row, 'bt.productId': '00002' }]
    ].map(rows => JSON.stringify(rows))];
    const valid = JSON.stringify([row]);
    for (const [data, summary] of [
        ...invalid.map(data => [data, watch]), [valid, '[]'], [valid, '{'],
        [valid, JSON.stringify([durhamCheck('00001', 'not_listed')])]
    ]) {
        const app = application(async () => response([ncRow('Wake', '00001', '1')]));
        app.getElement('durham-watch').textContent = summary;
        app.getElement('nc-board-stock').textContent = data;
        await app.run("selectedRegion = 'NC'; loadInventory()");
        assert.equal(app.getElement('error').hidden, true);
        assert.equal(app.getElement('durham-coverage').hidden, true);
        assert.equal(app.getElement('total-items').textContent, '3');
        assert.deepEqual(app.getElement('board-select').children.map(o => o.value), ['all', 'Wake']);
    }
});

test('Durham coverage counts checked products, keeps mixed quantities separate and displays check times locally', async () => {
    assert.equal(html.split('<script type="application/json" id="durham-watch">[]</script>').length, 2);
    const watch = Array.from({ length: 15 }, (_, i) => durhamCheck(String(i + 1).padStart(5, '0'),
        i < 2 ? 'stocked' : i === 2 ? 'out_of_stock' : 'not_listed'));
    watch[2].productName = '<b>Test & Co</b>';
    watch[2].observedAt = '2026-12-24T00:00:00Z';
    let loads = 0;
    const app = application(async () => {
        loads++;
        return response([
            ncRow('Wake', '00003', '1'),
            ncRow('Durham', '00001', '1'), ncRow('Durham', '00001', '2'),
            ncRow('Durham', '00002', '10', { 'bt.mixedUse': true })
        ]);
    });
    app.getElement('durham-watch').textContent = JSON.stringify([...watch.slice(2), ...watch.slice(0, 2)]);
    await app.run("Date.now = () => Date.parse('2026-12-27T01:00:00Z'); selectedRegion = 'NC'; loadInventory()");
    const title = app.getElement('coverage-title');
    assert.match(title.textContent, /Durham · 15 watched · 2 reporting stock/);
    assert.equal(app.getElement('durham-coverage').hidden, false);
    const products = app.getElement('durham-products');
    assert.equal(products.childElementCount, 15);
    assert.equal(products.children[2].querySelector('strong').textContent, '<b>Test & Co</b> · 00003');
    assert.equal(products.children[2].querySelector('b'), null);
    assert.deepEqual(products.querySelectorAll('span').slice(0, 4).map(el => el.textContent),
        ['Stock reported', 'Stock reported', 'Zero stock reported', 'No listing found']);
    const times = products.querySelectorAll('time');
    const local = new Intl.DateTimeFormat(undefined, { dateStyle: 'short', timeStyle: 'short' });
    assert.equal(times[0].dateTime, watch[0].observedAt);
    assert.equal(times[0].textContent, ' · Checked ' + local.format(Date.parse(watch[0].observedAt)));
    assert.match(times[2].textContent, /over 2 days ago/);
    app.getElement('board-select').value = 'Wake';
    app.run('filterByBoard()');
    assert.doesNotMatch(title.textContent, /Durham/);
    app.getElement('board-select').value = 'Durham';
    app.run('filterByBoard()');
    assert.match(title.textContent, /15 watched · 2 reporting stock/);
    assert.equal(app.getElement('total-items').textContent, '6');
    assert.equal(app.getElement('other-counts').textContent, '3');
    assert.equal(loads, 1);
});

test('a completed Durham check with no positive rows still offers the board and reports the last check', async () => {
    const app = application(async () => response([]));
    const watch = [durhamCheck('00001', 'not_listed'), durhamCheck('00002', 'out_of_stock')];
    app.getElement('durham-watch').textContent = JSON.stringify(watch);
    await app.run("selectedRegion = 'NC'; loadInventory()");
    assert.equal(app.getElement('board-filter').hidden, false);
    assert.deepEqual(app.getElement('board-select').children.map(o => o.value), ['all', 'Durham']);
    app.getElement('board-select').value = 'Durham';
    app.run('filterByBoard()');
    assert.match(app.getElement('coverage-title').textContent, /2 watched · 0 reporting stock/);
    assert.equal(app.getElement('stores-count').textContent, '0');
    assert.notEqual(app.getElement('last-updated').textContent, 'Not available');
});

test('Durham scope clears when the NC report fails or the user leaves NC and returns on recovery', async () => {
    let fail = false;
    const app = application(async url => {
        if (fail && url.includes('-nc.')) throw new Error('No NC report');
        return response([]);
    });
    app.getElement('durham-watch').textContent = JSON.stringify([durhamCheck('00001', 'not_listed')]);
    for (const [region, failed, visible] of [
        ['NC', false, true], ['NC', true, false], ['all', true, false],
        ['all', false, true], ['VA', false, false], ['NC', false, true]
    ]) {
        fail = failed;
        await app.run(`selectedRegion = '${region}'; loadInventory()`);
        assert.equal(app.getElement('durham-coverage').hidden, !visible);
        assert.equal(app.getElement('durham-products').childElementCount, visible ? 1 : 0);
        if (!visible) {
            assert.doesNotMatch(app.getElement('coverage-title').textContent, /Durham/);
            assert.equal(app.getElement('coverage-boards').textContent, '');
        }
    }
});

test('missing, invalid or mismatched watch metadata cannot replace NC stock or contradict its reported PLUs', async () => {
    const check = durhamCheck('00001', 'stocked');
    for (const value of ['', '[]', '{', 'null', '[null]', ...[
        [check, check], [{ ...check, status: 'not_listed' }], [{ ...check, status: 'unknown' }],
        [{ ...check, observedAt: 'invalid' }], [durhamCheck('00002', 'stocked')],
        [durhamCheck('00002', 'not_listed')]
    ].map(rows => JSON.stringify(rows))]) {
        const app = application(async () => response([ncRow('Durham', '00001', '1')]));
        app.getElement('durham-watch').textContent = value;
        await app.run("selectedRegion = 'NC'; loadInventory()");
        assert.equal(app.getElement('error').hidden, true);
        assert.equal(app.getElement('durham-coverage').hidden, true);
        assert.match(app.getElement('coverage-boards').textContent, /Durham covers a watchlist/);
        assert.equal(app.getElement('total-items').textContent, '3');
    }
});

const hpSource = 'https://highpointabc.com/pages/view-inventory';
const hpChecked = '2026-12-28T16:33:33Z';
const hpSearched = '2026-12-27T15:33:17Z';

function highPointFixture() {
    const codes = fs.readFileSync(path.join(__dirname, '../cmd/tracker/durham-watch.txt'), 'utf8').trim().split(',');
    const counts = {
        '17720': [4, 6, 10, 5, 7, 12, 0],
        '23087': [5, 4, 7, 0, 7, 9, 5],
        '23566': [0, 0, 0, 0, 0, 8, 8]
    };
    const stock = [];
    const watch = codes.map(productId => {
        const quantities = counts[productId];
        const productName = 'Bottle <b>' + productId + '</b>';
        const status = quantities ? 'stocked' : 'no_exact_match';
        const observedAt = quantities ? hpChecked : hpSearched;
        quantities?.forEach((quantity, index) => {
            const number = [1, 2, 3, 5, 6, 7, 8][index];
            if (quantity) stock.push(ncRow('Guilford', productId, 'highpoint-store-' + number, {
                'bt.board': 'High Point', 'bt.storeAddress': number + ' Main St, NC', 'bt.storeurl': hpSource,
                'bt.productName': productName, 'bt.quantity': quantity, 'bt.listingType': 'Listed', '@timestamp': observedAt
            }));
        });
        return { productId, productName, status, observedAt };
    });
    return { watch, stock };
}

function embedHighPoint(app, { watch, stock }) {
    app.getElement('highpoint-watch').textContent = JSON.stringify(watch);
    app.getElement('highpoint-stock').textContent = JSON.stringify(stock);
    app.run("Date.now = () => Date.parse('2026-12-28T18:00:00Z'); selectedRegion = 'NC'");
}

function selectBoard(app, name) {
    app.getElement('board-select').value = name;
    app.run('filterByBoard()');
}

test('High Point and Durham share the watch codes, keeping each board’s stores and checks separate', async () => {
    for (const id of ['highpoint-watch', 'highpoint-stock']) {
        assert.equal(html.split(`<script type="application/json" id="${id}">[]</script>`).length, 2);
    }
    assert.match(html, /id="highpoint-coverage"[^]*?href="high-point-history.csv" download>Download High Point history/);
    const calls = [];
    const app = application(async url => {
        calls.push(url);
        return response([ncRow('Wake', '17720', '1'), ncRow('Durham', '17720', '1')]);
    });
    app.getElement('durham-watch').textContent = JSON.stringify([durhamCheck('17720', 'stocked')]);
    const { stock, watch } = highPointFixture();
    embedHighPoint(app, { stock, watch });
    await app.run('loadInventory()');
    assert.deepEqual(app.getElement('board-select').children.map(o => o.value), ['all', 'Durham', 'High Point', 'Wake']);
    assert.equal(app.getElement('total-items').textContent, '103');
    assert.equal(app.getElement('stores-count').textContent, '9');
    assert.equal(app.getElement('unique-products').textContent, '3');
    selectBoard(app, 'High Point');
    assert.equal(app.getElement('durham-coverage').hidden, true);
    assert.equal(app.getElement('highpoint-coverage').hidden, false);
    assert.match(app.getElement('coverage-title').textContent, /High Point · 15 watched · 3 reporting stock/);
    const products = app.getElement('highpoint-products');
    assert.equal(products.childElementCount, 15);
    assert.equal(products.querySelectorAll('b').length, 0);
    const sorted = watch.sort((a, b) => Number(b.status === 'stocked') - Number(a.status === 'stocked'));
    for (const [i, item] of products.children.entries()) {
        const row = sorted[i];
        const stocked = row.status === 'stocked';
        assert.equal(item.querySelector('strong').textContent, row.productName + ' · ' + row.productId);
        assert.equal(item.querySelector('time').dateTime, row.observedAt);
        assert.match(item.querySelector('time').textContent, stocked ? /Checked/ : /Searched/);
        assert.equal(item.querySelector('span').textContent, stocked ? 'Stock reported' : 'No exact match');
    }
    assert.equal(app.getElement('total-items').textContent, '97');
    assert.equal(app.getElement('verify-stat').hidden, true);
    assert.equal(app.run('markers.length'), 7);
    assert.equal(app.run('listingInventory.length'), 14);
    const store = app.run('storeDetails(stores[0])');
    assert.equal(store.querySelector('.store-link').href, hpSource);
    assert.match(store.querySelector('.stock-note').textContent, /reserved/);
    assert.ok(store.querySelectorAll('small').some(el => el.textContent.includes(app.getElement('last-updated').textContent)));
    assert.equal(store.querySelector('.check-shelf'), null);
    assert.equal(new URL(app.run('storeAddress(stores[0]).href')).searchParams.get('destination'), '1 Main St, NC');
    // Location-based NC defaults can start on Allocation while the three reported bottles are Listed.
    app.getElement('listing-select').value = 'Allocation';
    app.run('filterByListing()');
    assert.match(app.getElement('empty-message').textContent, /High Point.*All Types/);
    assert.equal(app.getElement('highpoint-products').childElementCount, 15);
    app.getElement('listing-select').value = 'all';
    app.run('filterByListing()');
    app.run("toggleProduct('NC:17720')");
    assert.equal(app.getElement('total-items').textContent, '44');
    selectBoard(app, 'Durham');
    assert.equal(app.getElement('total-items').textContent, '3');
    assert.equal(app.getElement('highpoint-coverage').hidden, true);
    assert.equal(app.getElement('durham-coverage').hidden, false);
    selectBoard(app, 'Wake');
    assert.equal(app.getElement('durham-coverage').hidden, true);
    assert.equal(app.getElement('highpoint-coverage').hidden, true);
    assert.deepEqual(calls, ['inventory-nc.json']);
});

test('High Point readings move to verification at 24 hours even alongside newer Wake reports', async () => {
    const app = application(async () => response([ncRow('Wake', '17720', '1', { '@timestamp': '2026-12-29T16:33:32Z' })]));
    embedHighPoint(app, highPointFixture());
    app.run("Date.now = () => Date.parse('2026-12-29T16:33:32Z')");
    await app.run('loadInventory()');
    assert.equal(app.getElement('total-items').textContent, '100');
    app.run("Date.now = () => Date.parse('2026-12-29T16:33:33Z')");
    await app.run('loadInventory()');
    assert.equal(app.getElement('total-items').textContent, '3');
    assert.equal(app.getElement('other-counts').textContent, '97');
    assert.match(app.getElement('coverage-counts').textContent, /High Point.*24 hours/);
    selectBoard(app, 'High Point');
    assert.equal(app.getElement('total-items').textContent, '97');
    assert.equal(app.getElement('bottle-label').textContent, 'To verify:');
    assert.equal(app.getElement('verify-stat').hidden, true);
    assert.equal(app.run("allProducts['NC:17720'].other"), 44);
    assert.equal(app.getElement('highpoint-products').querySelector('time').className, 'older-check');
    assert.equal(app.run('storeDetails(stores[0]).querySelector(".quantity-check").querySelector("small").textContent'), 'Call ahead');
    selectBoard(app, 'Wake');
    assert.equal(app.getElement('coverage-counts').textContent, '');
    assert.equal(app.getElement('verify-hint').hidden, true);
});

test('High Point keeps unmatched searches separate from zero stock and clears stale coverage on reload', async () => {
    let fail = false;
    const app = application(async () => {
        if (fail) throw new Error('NC unavailable');
        return response([]);
    });
    const { watch } = highPointFixture();
    for (const check of watch) check.status = 'no_exact_match';
    embedHighPoint(app, { watch, stock: [] });
    await app.run('loadInventory()');
    selectBoard(app, 'High Point');
    assert.equal(app.getElement('board-filter').hidden, false);
    assert.equal(app.getElement('stores-count').textContent, '0');
    assert.equal(app.getElement('freshness-label').textContent, 'Last searched:');
    assert.equal(app.getElement('highpoint-products').childElementCount, 15);
    watch[0].status = 'out_of_stock';
    app.getElement('highpoint-watch').textContent = JSON.stringify(watch);
    await app.run('loadInventory()');
    assert.equal(app.getElement('highpoint-products').querySelector('span').textContent, 'Zero stock reported');
    assert.equal(app.getElement('freshness-label').textContent, 'Last checked:');
    const local = new Intl.DateTimeFormat(undefined, { dateStyle: 'short', timeStyle: 'short' });
    assert.equal(app.getElement('last-updated').textContent, local.format(Date.parse(hpSearched)));
    for (const [region, failed, visible] of [['NC', true, false], ['NC', false, true], ['VA', false, false], ['NC', false, true]]) {
        fail = failed;
        await app.run(`selectedRegion = '${region}'; loadInventory()`);
        assert.equal(app.getElement('highpoint-coverage').hidden, !visible);
        assert.equal(app.getElement('highpoint-products').childElementCount, visible ? 15 : 0);
    }
});

test('a regional High Point report supersedes the saved report without mixing their watches', async () => {
    const { watch, stock } = highPointFixture();
    const newer = { ...stock[0], 'bt.quantity': 2, '@timestamp': '2026-12-28T17:20:22Z' };
    const app = application(async () => response([newer]));
    embedHighPoint(app, { watch, stock });
    await app.run('loadInventory()');
    assert.equal(app.getElement('total-items').textContent, '2');
    assert.equal(app.getElement('highpoint-coverage').hidden, true);
    assert.match(app.getElement('coverage-boards').textContent, /High Point covers a watchlist/);
});

test('malformed High Point snapshots leave Wake and Durham usable', async () => {
    const { watch, stock } = highPointFixture();
    const badChecks = [
        watch.slice(1), [watch[1], ...watch.slice(1)], null,
        ...[{ status: 'not_listed' }, { observedAt: 'invalid' }, { status: 'stocked' }].map(change => [
            { ...watch[0], ...change }, ...watch.slice(1)
        ])
    ];
    const badStock = [
        [stock[0], ...stock], [], null, ...[
            { 'bt.storeId': 'highpoint-store-4' }, { 'bt.county': 'Wake' }, { 'bt.board': 'Durham' },
            { 'bt.storeurl': hpSource + '.example.com' }, { 'bt.productName': 'Different size' },
            { 'bt.storeAddress': '' }, { 'bt.quantity': 0 }, { '@timestamp': hpSearched },
            { 'bt.mixedUse': true }, { 'bt.sourceDate': '2026-12-12' }
        ].map(change => [{ ...stock[0], ...change }, ...stock.slice(1)])
    ];
    for (const data of [...badChecks.map(rows => ({ watch: rows, stock })), ...badStock.map(rows => ({ watch, stock: rows }))]) {
        const app = application(async () => response([ncRow('Wake', '00001', '1')]));
        app.getElement('durham-watch').textContent = JSON.stringify([durhamCheck('00002', 'stocked')]);
        app.getElement('nc-board-stock').textContent = JSON.stringify([ncRow('Durham', '00002', '1')]);
        embedHighPoint(app, data);
        await app.run('loadInventory()');
        assert.equal(app.getElement('error').hidden, true);
        assert.equal(app.getElement('total-items').textContent, '6');
        assert.equal(app.getElement('highpoint-coverage').hidden, true);
        assert.equal(app.getElement('durham-coverage').hidden, false);
    }
});

function embedNewHanover(app, { watch, stock }) {
    app.getElement('newhanover-watch').textContent = JSON.stringify(watch);
    app.getElement('newhanover-stock').textContent = JSON.stringify(stock);
}

test('New Hanover displays the dated ABCGo watch and store counts without requesting the provider', async () => {
    const report = require('../reports/new-hanover.json');
    const { stock, watch } = report;
    const codes = fs.readFileSync(path.join(__dirname, '../cmd/tracker/durham-watch.txt'), 'utf8').trim().split(',');
    assert.deepEqual(watch.map(p => p.productId), codes);
    const calls = [];
    const app = application(async url => {
        calls.push(url);
        return response([ncRow('Wake', '17720', '1')]);
    });
    embedNewHanover(app, report);
    const newest = Math.max(...stock.map(item => Date.parse(item['@timestamp'])));
    const lastSearch = Math.max(...watch.map(check => Date.parse(check.observedAt)));
    assert.ok(lastSearch <= Date.now());
    await app.run(`Date.now = () => ${lastSearch + 1000}; selectedRegion = 'NC'; loadInventory()`);
    const total = stock.reduce((sum, row) => sum + row['bt.quantity'], 0);
    assert.equal(app.getElement('total-items').textContent, '3');
    assert.equal(app.getElement('other-counts').textContent, total.toLocaleString());
    selectBoard(app, 'New Hanover');
    assert.equal(app.getElement('newhanover-coverage').hidden, false);
    assert.equal(app.getElement('durham-coverage').hidden, true);
    assert.equal(app.getElement('highpoint-coverage').hidden, true);
    assert.match(app.getElement('coverage-title').textContent, /New Hanover · 15 watched/);
    assert.equal(app.getElement('bottle-label').textContent, 'To verify:');
    assert.equal(app.getElement('total-items').textContent, total.toLocaleString());
    assert.equal(app.getElement('last-updated').textContent, app.run(`localCheckTime.format(${newest})`));
    assert.equal(app.run('stores.length'), new Set(stock.map(item => item['bt.storeId'])).size);
    const products = app.getElement('newhanover-products').children;
    assert.equal(products.length, 15);
    for (const item of products) {
        const label = item.querySelector('strong').textContent;
        const check = watch.find(row => label === row.productName + ' · ' + row.productId);
        assert.equal(item.querySelector('time').dateTime, check.observedAt);
        const status = item.querySelector('span').textContent;
        if (check.status === 'stocked') {
            assert.ok(status.startsWith(check.quantity + ' reported at ' + check.locations + ' store'));
        } else {
            assert.equal(status, 'No exact match');
            assert.equal(check.quantity, undefined);
        }
    }
    const store = app.run('storeDetails(stores[0])');
    assert.equal(store.querySelector('.store-link').href, 'https://nh.abcgo.app/');
    assert.ok(store.querySelectorAll('small').some(el => el.textContent.includes('ABCGo checked')));
    let copied;
    app.context.navigator = { clipboard: { writeText: async value => { copied = value; } } };
    await app.getElement('newhanover-tools').querySelector('.copy-list').onclick();
    assert.match(copied, /ABCGo check times .*verify before visiting/);
    assert.match(copied, /reported at .*store/);
    assert.match(copied, /No exact match/);
    assert.equal(calls.length, 1);
    assert.match(calls[0], /inventory-nc/);
});

test('a watchlist link opens on All Types without geolocation or changing the saved region', async () => {
    const calls = [];
    const app = application(async url => { calls.push(url); return response([]); });
    app.context.window.location.search = '?board=newhanover';
    app.context.localStorage = { getItem: () => 'VA', setItem: () => { calls.push('saved'); } };
    embedNewHanover(app, require('../reports/new-hanover.json'));
    await app.run('regionInitialized = false; loadInventory()');
    assert.equal(app.getElement('region-select').value, 'NC');
    assert.equal(app.getElement('board-select').value, 'New Hanover');
    assert.equal(app.run('selectedListing'), 'all');
    assert.equal(app.run('stores.length'), 9);
    assert.deepEqual(calls, ['inventory-nc.json']);
    app.getElement('region-select').value = 'VA';
    await app.run('filterByRegion()');
    assert.equal(app.run('selectedBoard'), 'all');
    assert.equal(app.run('selectedRegion'), 'VA');
});

test('opening a board can clear an empty location default but keeps an explicit Allocation choice', async () => {
    const app = application(async url => url.includes('ipapi.co')
        ? response({ latitude: 34.22, longitude: -77.94 })
        : response([ncRow('Wake', '18366', '1')]));
    embedNewHanover(app, require('../reports/new-hanover.json'));
    await app.run('regionInitialized = false; loadInventory()');
    assert.equal(app.run('selectedListing'), 'Allocation');
    selectBoard(app, 'New Hanover');
    assert.equal(app.getElement('listing-select').value, 'all');
    assert.equal(app.run('stores.length'), 9);
    selectBoard(app, 'Wake');
    app.getElement('listing-select').value = 'Allocation';
    app.run('filterByListing()');
    selectBoard(app, 'New Hanover');
    assert.equal(app.getElement('listing-select').value, 'Allocation');
    assert.match(app.getElement('empty-message').textContent, /New Hanover.*All Types/);
});

test('a partial or mismatched ABCGo snapshot cannot clear Wake or supply misleading counts', async () => {
    for (const change of [
        ({ stock }) => stock.pop(),
        ({ stock }) => stock[0]['bt.quantity']++,
        ({ stock }) => stock.push(stock[0]),
        ({ stock }) => { stock[0]['bt.storeurl'] = 'https://example.com/'; },
        ({ stock }) => { stock[0]['bt.storeId'] = 'newhanover-store-003'; },
        ({ stock }) => { stock[0]['@timestamp'] = '2000-01-01T00:00:00Z'; },
        ({ watch }) => watch.pop(),
        ({ watch }) => { watch.find(p => p.status === 'no_exact_match').status = 'out_of_stock'; },
        ({ watch }) => { watch.find(p => p.status === 'no_exact_match').quantity = 0; }
    ]) {
        const data = structuredClone(require('../reports/new-hanover.json'));
        change(data);
        const app = application(async () => response([ncRow('Wake', '17720', '1')]));
        embedNewHanover(app, data);
        await app.run("selectedRegion = 'NC'; loadInventory()");
        assert.equal(app.getElement('error').hidden, true);
        assert.equal(app.getElement('newhanover-coverage').hidden, true);
        assert.equal(app.getElement('total-items').textContent, '3');
        assert.equal(app.run('stores.length'), 1);
    }
});

test('a New Hanover search without any exact matches leaves inventory unknown', async () => {
    const watch = require('../reports/new-hanover.json').watch.map(({productId, productName, observedAt}) =>
        ({ productId, productName, observedAt, status: 'no_exact_match' }));
    const app = application(async () => response([ncRow('Wake', '17720', '1')]));
    embedNewHanover(app, { watch, stock: [] });
    await app.run("selectedRegion = 'NC'; loadInventory()");
    selectBoard(app, 'New Hanover');
    assert.equal(app.getElement('total-items').textContent, 'Unknown');
    assert.match(app.getElement('empty-message').textContent, /Stock is unknown/);
    assert.equal(app.getElement('freshness-label').textContent, 'Last searched:');
    selectBoard(app, 'Wake');
    assert.equal(app.getElement('total-items').textContent, '3');
});

test('regional imports replace New Hanover shopper rows without borrowing their check times', async () => {
    const report = require('../reports/new-hanover.json');
    const app = application(async () => response(report.stock));
    embedNewHanover(app, report);
    await app.run("selectedRegion = 'NC'; loadInventory()");
    assert.equal(app.getElement('newhanover-coverage').hidden, true);
    assert.equal(app.getElement('last-updated').textContent, 'Not available');
    assert.equal(app.run('allInventory.length'), report.stock.length);
    assert.equal(app.getElement('bottle-label').textContent, 'To verify:');
});

test('a clock behind the ABCGo report never shows a future time as a completed check', async () => {
    const app = application(async () => response([]));
    embedNewHanover(app, require('../reports/new-hanover.json'));
    await app.run("Date.now = () => 0; selectedRegion = 'NC'; loadInventory()");
    selectBoard(app, 'New Hanover');
    assert.equal(app.getElement('last-updated').textContent, 'Not available');
    const checks = app.getElement('newhanover-products').children;
    assert.ok(checks.every(row => row.querySelector('time').textContent.includes('Check time unavailable')));
    let copied;
    app.context.navigator = { clipboard: { writeText: async value => { copied = value; } } };
    await app.getElement('newhanover-tools').querySelector('.copy-list').onclick();
    assert.match(copied, /Check time unavailable/);
});

test('the site restores every published count from the compact report', () => {
    const app = application(async () => response([]));
    const at = '2026-12-30T01:00:00.123Z';
    const nc = [
        { ...inventoryItem('NC', '1', 'A'), '@timestamp': at, 'bt.county': 'Wake', 'bt.priceCents': 2499, 'bt.previousQuantity': 5 },
        { ...inventoryItem('NC', '1', 'B'), '@timestamp': at, 'bt.county': 'Wake', 'bt.priceCents': 2499, 'bt.unchangedSince': 1798084700 },
        { ...inventoryItem('NC', '2', 'B'), '@timestamp': '2026-12-30T02:00:00Z', 'bt.county': 'Wake', 'bt.mixedUse': true,
            'bt.storeAddress': '1 Main', 'bt.storeurl': 'https://example.test/', 'bt.sourceDate': '2026-12-01' }
    ];
    const restore = (rows, state) => {
        const report = JSON.stringify(compactStock(rows, state));
        return JSON.parse(app.run(`JSON.stringify(expandStock(${report}))`)).map(row =>
            Object.fromEntries(Object.entries(row).filter(([, value]) => value !== null)));
    };
    const byKey = rows => [...rows].sort((a, b) => (a['bt.productId'] + a['bt.storeId']).localeCompare(b['bt.productId'] + b['bt.storeId']));
    assert.deepEqual(byKey(restore(nc, 'NC')), byKey(nc));
    // Virginia is checked store by store, so each store keeps its oldest check.
    const va = [
        { ...inventoryItem('VA', '1', '7'), '@timestamp': '2026-12-30T01:00:00.9Z' },
        { ...inventoryItem('VA', '1', '8'), '@timestamp': '2026-12-30T01:00:05.1Z' },
        { ...inventoryItem('VA', '2', '7'), '@timestamp': '2026-12-30T01:00:01.0Z' }
    ];
    assert.deepEqual(byKey(restore(va, 'VA')).map(row => row['@timestamp']),
        ['2026-12-30T01:00:00Z', '2026-12-30T01:00:05Z', '2026-12-30T01:00:01.0Z']);
    assert.throws(() => compactStock(nc, 'VA'), /Unexpected state/);
});
