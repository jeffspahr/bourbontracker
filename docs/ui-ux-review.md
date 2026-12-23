# Mobile and desktop UI/UX review

## Changes

The filter values were clipped because the mobile rules added 20px of vertical padding to controls that already had a 44px height and 44px line-height. Horizontal filter groups also competed with labels sized to 100% width.

The updated single-file UI uses normal text line-height, 44px or larger touch targets, visible desktop labels, explicit text colors, and responsive wrapping. The existing Cask Watch branding is retained.

| Area | Improvement |
| --- | --- |
| Filter layout | Closed select values remain readable; desktop inputs align; region and listing share a row on phones. |
| Map space | Mobile totals and the view toggle sit below the results. A selection count replaces chips on phones. |
| Product picker | Native checkbox labels, named removal buttons, visible focus, Arrow Down entry, Space selection, and Escape/Done focus restoration. |
| Search feedback | Empty searches explain that no products match instead of silently hiding the picker. |
| Region changes | Product selections are reconciled with newly loaded inventory; stale responses cannot replace newer results. |
| Loading/recovery | Old markers clear while loading; unavailable inventory controls stay disabled after failures; retry restores controls and clears stale inventory errors. |
| Empty inventory | An explanatory state includes a reset action; freshness never renders Invalid Date. |
| Statistics | Store identity includes state; freshness uses loaded inventory even when filters match nothing; counts use locale formatting. |
| Readability | Higher contrast controls, larger touch targets, safe-area spacing, reduced-motion support, and a map skip link. |
| Map failures | Configuration/authentication failures show a short user-facing message and retry action. |

## Earlier verification

- `node --test test/ui-regression.test.cjs`: 5 passing tests; no dependencies required.
- `git diff --check`: passed.
- HTML duplicate-ID and label-target checks, inline JavaScript parsing, and Python fixture-server syntax checks: passed.
- Browser viewport checks: 320×568, 390×844, 768×1024, 1024×768, and 1440×900. No horizontal document overflow in the checked layouts; phone controls measure 46px high and the map retains at least 360px height.
- Browser interactions: search/no-match feedback, checkbox selection, chip removal, region changes, empty listing counts, Arrow Down/Space/Escape, and Done returning focus to search.
- Fixture-backed testing uses the existing NC sample inventory and empty VA sample. Map calls are also covered with test doubles in the regression suite.

To reproduce locally with sample data, run `python3 test/ui-server.py 8001` and open `http://localhost:8001`. The server substitutes test inventory responses and leaves local inventory files untouched. Google Maps still uses the normal local configuration.

## Previous verification limits

Google Maps rejected the local configuration, so live tiles and marker popups were not verified end to end. Repeat the map smoke test on an authorized origin. Viewport testing also does not substitute for a physical iPhone/Android test with the software keyboard open.

## December 2026 review

- Inventory loads independently of Maps. When a region fails, the available region stays usable with an explicit warning and retry. A store list covers missing coordinates, unavailable maps and keyboard browsing.
- Region and listing changes keep only compatible selections. Searches match product names and codes independently. Large selections collapse to one review button.
- Mobile results occupy space in the page. Swipes can continue into the page at either end of the list. Escape dismisses the picker without clearing the query, and arrow keys, Home and End navigate options.
- The latest observation time is computed once per load. The product picker releases its options when closed, and a store renders products in batches of 50 on demand.

Run `node --test test/ui-regression.test.cjs` for the dependency-free checks. Chromium and WebKit fixture checks covered eight sizes from 320×568 to 1440×900, including landscape and missing-map recovery. Large-catalog checks used 47,853 inventory rows. Browser emulation used a Maps test double for marker interactions. A physical-device keyboard and live Google tiles remain unverified.

### Mobile keyboard checks

At widths up to 768px and on short touch screens, Products opens a full-screen dialog. The map and store list keep their applied filters until Done. On very short visual viewports, the search field moves between Cancel and Done.

1. Open Products. Confirm the keyboard stays closed until you tap search.
2. Select a row, search for another product and select it. Check that the first selection survives clearing the query.
3. Rotate with the keyboard open. Confirm search, Done and the last result remain reachable. Scrolling the list should leave the page underneath in place.
4. Tap Done. Verify the selection count and filtered totals. Reopen, clear the selection and cancel. The applied filters should remain unchanged.
5. Switch between the map and store list. Confirm that both show the same selection.

[Store list](../screenshots/mobile-results.png) · [Portrait picker](../screenshots/mobile-picker.png) · [Landscape picker](../screenshots/mobile-picker-landscape.png)
