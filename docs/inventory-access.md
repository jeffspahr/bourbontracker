# Inventory access and public records

An access error describes a particular request. Keep the host, request stage, response status and any retry deadline. Keep the original observation dates on the last good inventory. See [board coverage](nc-boards.md) and [request budgets](../ARCHITECTURE.md#rate-limiting--best-practices).

## Reading a stop

| Observation | What the tracker does |
| --- | --- |
| HTTP 401 or 403 reading `robots.txt` | Pause the host and record `stage: robots.txt`. The rules could not be verified. [RFC 9309 §2.3.1.3](https://www.rfc-editor.org/rfc/rfc9309.html#section-2.3.1.3) classifies 4xx as unavailable and permits a crawler to proceed. Cask Watch takes the more conservative approach for these two responses. |
| HTTP 401 or 403 on a data request | Pause that source and record `stage: data`. [A refusal](https://www.rfc-editor.org/rfc/rfc9110.html#section-15.5.4) does not tell us the reason. Review the supported access method before resuming. |
| HTTP 429 or a server retry deadline | Stop the run and honor [the saved cooldown](../pkg/boardhttp/client.go) for at least six hours and any longer server delay. |
| Published crawler rules | Respect disallowed paths and longer crawl delays, except for the [targeted Virginia lookup](#virginia). [Crawler instructions](https://www.rfc-editor.org/rfc/rfc9309.html#section-1) do not establish a legal right to use or redistribute data. |

Earlier saved stops have no stage. Maintain them until reviewed. Never clear a denial just to retry it. Avoid logging request URLs, cookies or challenge pages.

## Findings on December 26, 2026

### New Hanover

The product search returned HTTP 403 during a paced pilot. There was no confirmed rate limit. Earlier successful samples for NC codes 27127 and 27128 showed nine locations with October 25 modification dates. The meaning of that timestamp is uncertain. Live polling is disabled. [Local imports](nc-boards.md#new-hanover-imports) retain the original dates.

The [2026 Commission audit, p. 15](https://www.abc.nc.gov/local-abc-boards/new-hanover-county-abc-board-2026/open#page=15) documents a monthly scanner count in every store. The [State Archives schedule, Standard 6, item 6](https://archives.ncdcr.gov/alcoholic-beverage-control-abc-boards-schedule/open#page=14) calls the store managers’ periodic reports *Inventories of Stock*. The [board describes its public records obligations](https://www.newhanovercountyabc.com/our-board/). This identifies a specific historical record to request. A public download, native file layout and polling limit remain unverified.

The [location directory](https://www.newhanovercountyabc.com/locations-hours/) distinguishes walk-in stores and liquor-by-the-drink outlets for permit holders. Preserve location identifiers even when addresses coincide. The [barrel picks](https://www.newhanovercountyabc.com/barrels/) and [Bourbon Blast alerts](https://www.newhanovercountyabc.com/bourbon-blast/) describe products and releases without verifying shelf quantities.

### Virginia

Cask Watch looks up stock for a fixed list of bottles and stores at one public, unauthenticated URL. It is a targeted inventory lookup for a specific purpose. It does not crawl the site, follow links or collect other pages. For that reason the [client](../pkg/boardhttp/client.go) does not apply `robots.txt` path rules to this exact URL. Every other request follows them.

The hosted refresh makes one pass a day, waits at least a second between requests and identifies itself as Cask Watch. A 401, 403 or bot check stops Virginia until the owner reviews it. Never disguise or reroute requests to get past a refusal. A failed check keeps the last report with its original dates, so a newer publication number does not establish newer Virginia stock.

[Refresh 1322](https://github.com/jeffspahr/bourbontracker/actions/runs/52008988284) on December 26 reported 1,068 positive rows for four products at 377 stores from a 380-store scan. The products were Booker’s, Elijah Craig Toasted Barrel, Buffalo Trace and Sazerac Rye 6 Year. Virginia checks were off from December 27 to 29, 2026.

- [Store inventory guidance](https://www.abc.virginia.gov/products/products-faqs) describes how often the consumer display updates. It does not specify a polling allowance. The [web policy](https://www.abc.virginia.gov/web-policy) restricts advertising and implied endorsement. No public bulk store feed or numeric request allowance was verified.
- On December 29, 2026 a single lookup at one store accepted 641 codes and reported 130 in stock. The list then grew from 48 codes to 642, still with one request per store.
- Of the original 48 codes, 18 matched the November 23 [limited-release section](https://www.abc.virginia.gov/products/limited-availability) by six-digit code. None appeared in refresh 1322. [Virginia withholds those counts online](https://www.abc.virginia.gov/products/limited-availability/limited-availability-faqs). Buffalo Trace 018006 appears separately in the regular on-shelf section. Absence from either list proves nothing about current stock.
- [Lotteries](https://www.abc.virginia.gov/products/limited-availability/lottery) have their own dates and quantities. [Private barrels](https://www.abc.virginia.gov/products/limited-availability/barrel-picks) can show positive counts while reserved for customers. Neither establishes walk-in availability.

## NC Limited Product Record

[G.S. 18B-204(a3)](https://www.ncleg.gov/EnactedLegislation/Statutes/HTML/BySection/Chapter_18B/GS_18B-204.html) describes an existing record updated at least monthly and available to local boards. The [public product list](https://www.abc.nc.gov/pricing/pricing-reports) lacks the receipt dates and quantities. Keep Commission and board receipts separate. Preserve each original quantity and unit. An unknown unit must remain unknown.
