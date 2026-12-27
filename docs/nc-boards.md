# North Carolina ABC board coverage

Cask Watch combines local board results under North Carolina. The production Wake and Virginia reports remain compatible with clients that only support those regions. The website adds the small Durham stock and watchlist from the same numbered refresh. Select **North Carolina** and choose an **ABC board** when multiple boards are covered. The picker, list, map and totals filter the saved file locally. A missing result can mean a board did not check that bottle. Switching boards keeps the selected bottle visible even when the new board has no report.

## Coverage reviewed December 26, 2026

| Source | Available evidence | How Cask Watch uses it |
| --- | --- | --- |
| [Wake](https://wakeabc.com/search-our-inventory/) | Search by five-digit NC code, store address, quantity and bottle price | Existing catalog tracker. Shelf history and confidence apply only to Wake. |
| [Durham](https://www.durhamabc.com/products/18366) | Per-code pages with a PLU, store table, board totals and prices | Opt-in live watchlist. Store IDs and addresses must agree with the [store directory](https://www.durhamabc.com/stores). [Drops](https://www.durhamabc.com/drops) are events, separate from stock. |
| [High Point](https://highpointabc.com/pages/view-inventory) | Per-code counts for seven stores, sizes and prices | [Local observations](#high-point-stock-reports) only. The report does not distinguish customer channels. |
| [New Hanover](https://nh.abcgo.app/) | Product totals and nine [store locations](https://www.newhanovercountyabc.com/locations-hours/). Sample records were dated October 25. | A pilot returned HTTP 403. Live checks stopped. Local imports only. The board also takes [monthly store counts](inventory-access.md#new-hanover). |
| [Mecklenburg](https://www.meckabc.com/) | Public product search. Its [search code](https://www.meckabc.com/_assets_/js/scripts.js) uses a provider whose [crawler rules](https://cms.revize.com/robots.txt) disallow automated requests. | Manual search. Look for an independent export. |
| [Greensboro](https://www.greensboroabc.com/) | The [shop FAQ](https://shop.greensboroabc.com/faq) limits online availability of allocated products. The [shop terms](https://shop.greensboroabc.com/terms-of-service) require consent for redistribution. | Manual lookup only. |
| [NC warehouse](https://abc2.nc.gov/StoresBoards/Stocks) | Product codes, listings and cases at the state warehouse | Catalog metadata only. A zero case count cannot clear a store's bottles. |
| [Board shipments](https://ncabc.ullberg.us/shipments/boards) | Third-party shipment history. The [commission's sales reports](https://www.abc.nc.gov/boards-stores/abc-board-sales-and-revenue-reports) do not supply a current store-level feed. | Manual reference. The [Limited Product Record](inventory-access.md#nc-limited-product-record) describes board receipts. A delivery to a board cannot establish shelf availability. |

### Release information

The [New Hanover picks](https://www.newhanovercountyabc.com/barrels/) list nine products. Seven codes matched the December 26 warehouse report with zero warehouse cases. Codes 19531 and 27107 were absent. Preserve those official listings separately. A missing warehouse code cannot establish a local sellout.

[Rowan/Kannapolis](https://rowankannapolisabc.com/wordpress/?page_id=23) describes a monthly release schedule. [Orange County](https://orangeabc.com/specialty-lottery/) publishes lottery eligibility and dates. [Alamance](https://www.alamanceabc.com/promotions) lists promotions. [Dunn](https://dunnabc.com/allocation-policy/) explains that a store may receive a product before releasing it. Use these sources for planning visits only.

### Why some counts need verification

A mixed beverage (MXB) pickup location fills liquor orders for licensed customers such as bars and restaurants. [Durham's pickup instructions](https://www.durhamabc.com/mixed-beverage) identify [store 10](https://www.durhamabc.com/stores/10) and [store 11](https://www.durhamabc.com/stores/11). Both publish regular retail hours. The product table does not separate permit orders from walk-in stock. The map retains both stores and places their counts under **To verify**. It uses the same treatment for New Hanover locations 001 and 011.

The Durham sample for PLU 18366 illustrates the distinction. Four bottles were reported at a regular store and 322 at the two pickup locations. The sample cannot tell us how many of those 322 a walk-in shopper could buy.

The **To verify** count also includes records dated more than seven North Carolina calendar days ago. This is a conservative display rule for imported records. An older mixed-use row is counted once. Retail and verification counts add up to the board-reported bottles. Store and product counts include both groups. Call ahead for availability.

## Running a small check

Build from the repository root. Use a separate output for a one-board pilot, since each successful refresh replaces its output with only the selected boards and products. Keep snapshots in the same directory so they share saved restrictions. Reuse the same filenames to retain stock caches.

```sh
go build -o tracker ./cmd/tracker
./tracker -va=false -nc-boards durham -nc-watch 18366,27127 -output-nc durham-pilot.json
```

For a combined local NC file, use `./tracker -va=false -nc-boards wake,durham`. The existing `-wake` flag still selects Wake. Virginia defaults to enabled unless `-va=false` is supplied. Use `-nc-products` to choose a merged catalog. A cold Wake run checks the full catalog and can take over an hour.

- Durham defaults to the [15-code watchlist](../cmd/tracker/durham-watch.txt). A custom comma-separated list of up to 24 distinct five-digit catalog codes replaces it. Keep leading zeros. Explicit unknown codes stop before network access. Wake always uses its full catalog.
- Each board caches both stocked and explicitly empty checks. Listed products are reused for 24 hours. Other products are reused for one hour on Wake and six hours on Durham. New codes and listing changes require new checks.
- Use one refresh process at a time. The host budget is shared within a process. Scheduled and manual production refreshes share a queue. Separate shells or machines do not share a live request limiter.

## Durham history

On the site, expand the Durham summary to see the watched codes, availability and check times. Store counts include only positive rows. Mixed-use stores 10 and 11 may include permit orders.

Each successful Durham scan adds one line per freshly checked product to `durham-history.jsonl` in the `inventory-checks` Actions artifact. Each new artifact carries the ledger forward. Individual uploads expire after 90 days or the repository limit. Download the latest artifact for a separate backup before pausing refreshes for an extended period. The artifact follows repository visibility and contains only public product and store information plus collection state.

- `stocked` records the observed counts, including explicit per-store zeros, the mixed-use flag and the price in cents when reported.
- `out_of_stock` means the board explicitly reported no stock. A board-wide response does not create individual store zeros.
- `not_listed` requires a product-specific response identifying that code. A denied request, malformed response or interrupted scan adds no observations.
- `observedAt` uses the actual UTC check time. A cache hit never adds another observation. The history cannot tell when a sale occurred.

For local collection use `-nc-history-dir` with an existing directory and reuse it on each run. This command reads a downloaded ledger for the 750 ml Buffalo Trace code.

```sh
jq -c 'select(.productId == "20611") | {observedAt, status, stores}' durham-history.jsonl
```

## High Point stock reports

The board links to a [stock report](https://highpointabc.com/pages/view-inventory) with seven store columns. The report describes hourly updates. It does not show when each product was last counted or whether the quantities include reservations. Microsoft lists [data export from published visuals](https://learn.microsoft.com/en-us/power-bi/collaborate-share/service-publish-to-web#considerations-and-limitations) as unsupported. The importer uses manually recorded rows and has no network client or scheduled job.

Create a UTF-8 CSV with this header. Record the time you read the row with its time zone, keep the five digits in the NC code, use three decimal places for liters and copy each observed whole-bottle count, including explicit zeros. Omit rows you did not see in full. An absent search result cannot establish zero stock.

```csv
observed_at,NC Code,Description,Bottle Size (L),Retail Price,Wendover Ave,Fairfield Rd,Parris Ave,Gate City Blvd,English Rd,Skeet Club Rd,Brookridge Lane
```

Keep the original CSVs together and pass all captures to each run. Use a consistent catalog file to reproduce the matching decisions. Run one import at a time per output directory.

```sh
mkdir -p ./review
go run ./cmd/highpoint-import -nc-products nc-products.json -out-dir ./review ./captures/*.csv
```

`review/high-point-history.jsonl` uses the NC observation format with the source URL, `salesChannel: "unspecified"` and a catalog match flag. The output stays outside the retail map, publisher and scheduled checks. A code missing from the catalog remains visible with `catalogMatched: false` and no listing category. Check those rows independently. The importer rejects incomplete counts and duplicate observations of a code at the same instant. It also rejects a name or size that conflicts with the catalog or an earlier row, even when the catalog has no entry. Existing history must remain an exact prefix of the rebuilt file. To review corrections, rebuild in a new directory.

The [Commission list](https://abc2.nc.gov/StoresBoards/BoardList) identifies the board as 123. The [directory](https://abc2.nc.gov/Districts/Board/100) and [store numbers](https://booking.page/en/company/page/highpointabcboard) give this crosswalk. The number in the directory URL is a separate identifier.

| Report column | Store | Street address | City |
| --- | --- | --- | --- |
| Wendover Ave | 1 | 4835 W. Wendover Ave, Suite 147 | Jamestown |
| Fairfield Rd | 2 | 201 W. Fairfield Rd | High Point |
| Parris Ave | 3 | 242 E. Parris Ave | High Point |
| Gate City Blvd | 5 | 6023-A West Gate City Blvd | Greensboro |
| English Rd | 6 | 2806 English Rd | High Point |
| Skeet Club Rd | 7 | 1583 Skeet Club Rd | High Point |
| Brookridge Lane | 8 | 3318 Brookridge Lane | High Point |

## New Hanover imports

Supply an existing export directory with `<code>.search.json` for each selected code and `<code>.details.json` for each exact, positive retail match. The files contain the source's JSON arrays. A valid empty search is `[]`. Check the provenance and any applicable terms for the files. A board’s monthly count report may use a different format. This command makes no website requests.

```sh
./tracker -va=false -newhanover-dir ./authorized-records -output-nc newhanover-review.json
```

The importer checks board 070, matching codes, store IDs and streets, positive counts, dates and totals. It skips records explicitly excluded from retail. Unknown stores, missing details and inconsistent totals fail the import. The source's `ModifiedOn` date appears as `bt.sourceDate`. Reimporting a file cannot refresh that date. For combined local output, include the same import directory and the desired live boards in a single run.

The [FY2026 audit, PDF pp. 56–59](https://www.newhanovercountyabc.com/wp-content/uploads/2026/09/FY26-Audit.pdf#page=56) separates retail sales (#101) and permit sales (#103) at 523 S. 17th St. Store #111 at 4840 Carolina Beach Rd. reports both. The audit leaves the split of search results unclear, so the importer keeps search IDs `001` and `011` under **To verify** and rejects audit IDs. The [quarterly price list, p. 22](https://www.newhanovercountyabc.com/wp-content/uploads/2026/11/11.2026-Quarterly-Price-List.pdf#page=22) confirms 1792 Full Proof Single Barrel Select (19-531) at $49.95. The [Commission’s May entry](https://abc2.nc.gov/Pricing/ViewItemDetails/170009) for code 27107 matches the board’s 750 ml Elijah Craig barrel at $74.95, with a different proof. Keep the specific barrel details separate. Store quantities still require dated records.

## Rollout and access restrictions

[Refresh Inventory](../.github/workflows/inventory-refresh.yml) runs on `main` every six hours. It defaults to Wake for NC. Deploy readers that understand `bt.board`, `bt.storeAddress`, `bt.mixedUse` and `bt.sourceDate` before enabling additional boards. Older clients may combine uncertain counts with retail or display a store ID as an address.

Set the repository variable `NC_BOARDS` to `wake,durham` to opt in. A manual run with `durham_only` checks only due Durham products and carries forward the last published Wake and Virginia observations with original timestamps. It requires an existing validated regional pair. To recover a completed NC scan without querying any providers, run with only `cached_only` selected. The Wake catalog must cover its stock. The active Durham watch and every positive store count must agree with the latest checks in the saved history. Scheduled runs check the enabled NC boards. Optionally set `NC_WATCH` to a short code list. To roll back, clear `NC_WATCH` and return `NC_BOARDS` to `wake`. The next successful run publishes only the selected boards. No automated New Hanover, Mecklenburg, Greensboro or shipment lookup is available.

All live inventory clients identify Cask Watch, check crawler rules, avoid redirects, and serialize requests to each host. See the [request budgets](../ARCHITECTURE.md#rate-limiting--best-practices) and [access findings](inventory-access.md). In production, a Durham failure preserves its last successful observations while Wake continues. A failed manual Durham-only run leaves the previous pair in place. A combined CLI command cancels its peers on failure.

- HTTP 429 or a server-specified retry delay stops the current run. A later run waits at least six hours and honors longer server delays, including HTTP dates.
- HTTP 401 and 403 pause that source pending review. The saved stage distinguishes a crawler rules check from a data lookup. Only remove the affected source’s `stop` entry once the supported access method is verified.
- `inventory-checks.state` stores checks and restrictions for all outputs in the same directory. The warehouse has its own entry and falls back to the last known catalog when unavailable.
- The workflow refreshes NC and retains the last dated Virginia report while [Virginia collection is paused](inventory-access.md#virginia). The separate `inventory-checks` Actions artifact holds completed NC stock, its catalog and access state. Keep it out of the website. Artifacts follow repository visibility and retention limits.
- A combined CLI invocation still checks both regions before writing stock. For NC alone use `-va=false`. Only a complete pair can publish.

## More sources

For retail counts, preserve the time, store identifier and address, NC product code, unit, retail quantity, price and any permit-holder allocation. Keep movements between the Commission, board warehouse and stores as dated events with explicit units. See [record names and source evidence](inventory-access.md).
