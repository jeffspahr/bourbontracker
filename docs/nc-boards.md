# North Carolina ABC board coverage

Cask Watch combines local board results under North Carolina. The production Wake and Virginia reports remain compatible with clients that only support those regions. The website adds Durham, High Point and New Hanover from the same numbered refresh. Each board keeps its own original observation times. Select **North Carolina** and choose an **ABC board** when multiple boards are covered. The picker, list, map and totals filter the saved file locally. A missing result can mean a board did not check that bottle. Switching boards keeps the selected bottle visible even when the new board has no report.

## Board coverage

| Source | Available evidence | How Cask Watch uses it |
| --- | --- | --- |
| [Wake](https://wakeabc.com/search-our-inventory/) | Search by five-digit NC code, store address, quantity and bottle price | Existing catalog tracker. Shelf history and confidence apply only to Wake. |
| [Durham](https://www.durhamabc.com/products/18366) | Per-code pages with a PLU, store table, board totals and prices | Opt-in live watchlist. Store IDs and addresses must agree with the [store directory](https://www.durhamabc.com/stores). [Drops](https://www.durhamabc.com/drops) are events, separate from stock. |
| [High Point](https://highpointabc.com/pages/view-inventory) | Per-code counts for seven stores, sizes and prices | [Manually checked watchlist and downloadable history](#high-point-stock-reports). The report does not distinguish customer channels. |
| [New Hanover](https://nh.abcgo.app/) | Product totals and nine [store locations](https://www.newhanovercountyabc.com/locations-hours/). | [Dated ABCGo checks and history](#new-hanover-imports). All counts need verification. The board also takes [monthly store counts](inventory-access.md#new-hanover). |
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

On the website, select **North Carolina**, then **High Point**. Expand the watchlist to see the last check for each of [Durham’s 15 default codes](../cmd/tracker/durham-watch.txt) and download the dated CSV. The map shows positive counts. The CSV preserves all seven store columns, including explicit zeros. Blank counts mean the search yielded no exact match. Counts at least 24 hours old move to **To verify**.

The [board report](https://highpointabc.com/pages/view-inventory) describes hourly updates. It does not show when each bottle was counted or whether quantities include reservations or permit orders. Microsoft lists [data export from published visuals](https://learn.microsoft.com/en-us/power-bi/collaborate-share/service-publish-to-web#considerations-and-limitations) as unsupported. The report host returned an HTML error page for its crawler rules during review. Use the public report manually. The importer has no network client.

### Record a check

Use the most recent successful **Refresh Inventory** run on `main`. Its numbered artifact holds the original catalog, watch, stock and complete High Point history. The command below prints each code’s earliest next check in UTC and works offline after download.

```sh
review=$(mktemp -d)
gh run download "$RUN_ID" --name "inventory-$RUN_NUMBER" --dir "$review"
node scripts/highpoint.cjs "$review" --due
```

Reuse each result for at least 24 hours, including a search without a match. Search one due NC code at a time and allow at least 12 seconds between submissions. These are local safeguards. Honor any longer wait requested by the service. Stop on an access restriction, error, incomplete page or unexpected format. Do not interpret these as stock changes.

Create a UTF-8 `capture.csv` with the following header. Record the actual observation time with its time zone. Use the full five-digit NC code.

```csv
observed_at,NC Code,Description,Bottle Size (L),Retail Price,Wendover Ave,Fairfield Rd,Parris Ave,Gate City Blvd,English Rd,Skeet Club Rd,Brookridge Lane,result
```

- For `reported`, copy the name, liters to three decimal places, price and all seven whole-bottle counts, including zeros. Verify code and size. Omit partial rows.
- Use `no_match` only when the NC code search completes without an exact row. Leave every field between NC Code and result empty. Earlier description-only misses use `description_miss` so their weaker evidence remains identifiable.

### Verify and publish

Preview the capture against a disposable copy of the downloaded release. The first import must cover the 15 codes. Later captures can cover any subset. The importer rejects conflicting, incomplete, out-of-order and future observations. Replaying an identical observation is safe.

```sh
go run ./cmd/highpoint-import -watch-file cmd/tracker/durham-watch.txt \
  -nc-products "$review/nc-catalog.json" -out-dir "$review" capture.csv
node scripts/highpoint.cjs "$review"
```

Review the new rows in `high-point-history.jsonl`, the latest `highpoint-watch.json` and the positive counts in `inventory-highpoint.json`. To rebuild the two views from the ledger, omit `capture.csv` from the Go command. Keep original captures in a separate location. Never include credentials or personal data in workflow inputs.

```sh
test -s capture.csv && gh workflow run inventory-refresh.yml --ref main -F highpoint_csv=@capture.csv
```

A capture runs by itself. It copies the published reports, skips all provider requests and leaves their access restrictions and caches untouched. Later scheduled and recovery runs carry the High Point files forward unchanged. Copying a report never adds a reading or advances its timestamp. Each numbered release includes the full ledger. Keep an independent backup before artifacts expire.

For first deployment, verify the seeded release, set the repository variable `CASK_WATCH_HIGHPOINT=true` and run **Deploy to Cloudflare Pages** on `main`. Pages embeds the latest checks and counts and builds `high-point-history.csv`. The stock publisher keeps the existing native client contract. Set the variable to `false` and redeploy Pages to hide the board while preserving its history.

### Separate local imports

For research outside the watchlist, use a different directory. Remove the final `result` column, supply only complete reported rows and pass all earlier CSVs on each run. Codes missing from the catalog remain flagged with `catalogMatched: false`. This mode writes only a local ledger and rejects changes to existing history.

```sh
mkdir -p ./research
go run ./cmd/highpoint-import -nc-products nc-products.json -out-dir ./research ./captures/*.csv
```

### Store locations

Map pins use address points from [High Point GIS](https://gisentapp01.highpointnc.gov/server/rest/services/Addresses/MapServer/0), [Guilford County GIS](https://gcgis.guilfordcountync.gov/arcgis/rest/services/SiteStructureAddressPoints/MapServer/0) and [AddressNC](https://services.gis.nc.gov/secure/rest/services/AddressNC/NC1Map_Addresses/FeatureServer/0).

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

On [New Hanover](https://caskwatch.com/?board=newhanover), expand the watchlist and choose **Download history (CSV)**. Each line records one search result for an exact NC product and size. A blank store count is unknown. All reported quantities need verification. Stores 001 and 011 also fill permit orders. [ABCGo](https://nh.abcgo.app/) mentions weekly deliveries but gives no store count time. Search times are UTC in the file and local on the map.

![New Hanover watchlist with the history download](../screenshots/new-hanover-history.png)

The [first report](../reports/new-hanover.json) used Durham and High Point’s 15 products so the same labels and sizes could be compared across counties. The installed Stash client expects 15 checks. This is a client constraint. ABCGo has no published 15-item limit that we could verify. Extra NC catalog codes go into history as **supplemental**. They stay out of the map and Stash totals. For example, Woodford Reserve 750 ml (27127) is distinct from the watched liter (23241).

### Supply new observations

The [existing refresh](../.github/workflows/inventory-refresh.yml) automatically merges [supplied rows](../reports/new-hanover-checks.csv) on each run. For an immediate update, a trusted producer with Actions access can send the same CSV to the existing workflow. This mode imports only the supplied observations and saved files. It skips store requests, warehouse checks and changes to any board’s request cache.

```sh
gh workflow run inventory-refresh.yml --ref main --repo jeffspahr/bourbontracker \
  --field new_hanover_csv=@checks.csv
```

Use this exact header. The example replays two original observations and therefore adds nothing.

```csv
code,observed_at,status,price_cents,reported_total,reported_stores,counts
17720,2027-01-02T01:21:19.368Z,stocked,6995,1,1,002:1
18366,2027-01-02T01:22:18.016Z,no_exact_match,,,,
```

- Use the verified five-digit NC code and the actual UTC search time. Keep one product per line. Supply only these unquoted fields. Keep private information, page contents and credentials out of public reports.
- For `stocked`, match the exact size, product code and street. Record positive counts as space-separated pairs such as `001:7 011:5`. Use the directory address for Castle Hayne (6015). Distinct stores and their sum must match the independent search totals. For `no_exact_match`, leave all four numeric and store fields empty. A failed search, access refusal or missing detail page supplies no observation.
- The latest result per code replaces that code alone. A later check with the same values is a new observation. Exact replays are ignored. Older new rows, contradictions and invalid batches stop the import before publication. Keep monthly physical counts and archived modification dates separate from these searches.

### Cadence and rollout

ABCGo polling is paused after a [403 on a product lookup](inventory-access.md#new-hanover). Refresh, deployment, history downloads and Stash make **zero** ABCGo requests. The shopper interface has no verified numerical rate allowance. For direct review, allow at least a day per product and a minute between search and store-detail actions. Those are Cask Watch precautions. Honor any longer provider delay. Stop on a denial, challenge or throttling. A successful form search does not clear an automated access stop.

The following commands read a locally downloaded `inventory-N` artifact without contacting stores. The review queue uses the latest real observation for each code.

```sh
node scripts/new-hanover.cjs --check snapshots/inventory-N
node scripts/new-hanover.cjs --due snapshots/inventory-N
```

The first release bootstraps the dated January 1 checks. After verifying the first successful `inventory-N` contains `new-hanover-history.jsonl`, set the repository variable `CASK_WATCH_NEWHANOVER=true`. Refresh, Pages and Stash then refuse a missing history file. Subsequent successful NC artifacts carry the ledger forward. Download a backup before an extended pause because GitHub retains each individual artifact for up to 90 days. If a release is incomplete, restore its history from a verified backup before the next publication. Keep the original dates.

### Local exports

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
- The workflow refreshes NC and retains the last dated Virginia report between its [daily checks](inventory-access.md#virginia). The separate `inventory-checks` Actions artifact holds completed NC stock, its catalog and access state. Keep it out of the website. Artifacts follow repository visibility and retention limits.
- A combined CLI invocation still checks both regions before writing stock. For NC alone use `-va=false`. Only a complete pair can publish.

## More sources

For retail counts, preserve the time, store identifier and address, NC product code, unit, retail quantity, price and any permit-holder allocation. Keep movements between the Commission, board warehouse and stores as dated events with explicit units. See [record names and source evidence](inventory-access.md).
