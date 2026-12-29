# Cask Watch map and store list

## Try the UI with sample inventory

From the repository root, run the fixture server.

```bash
python3 test/ui-server.py 8001
```

Open [the local UI](http://localhost:8001/) and choose North Carolina (Wake). The fixtures contain three Wake products and an empty Virginia inventory. The server substitutes sample data without changing any local inventory files. If you have a local `config.js`, the page uses it for Maps.

## Show real inventory

Build the regional tracker and run it from the repository root. It reads `stores`, `products.json` and `nc-products.json`.

```bash
go build -o tracker ./cmd/tracker
./tracker -va -wake
python3 -m http.server 8000 --bind 127.0.0.1
```

Open [Cask Watch](http://localhost:8000/). The page uses `index.html` and fetches `inventory-va.json` and `inventory-nc.json` over HTTP. The legacy root `tracker.go` writes a different file for older clients.

- For Virginia only, run `./tracker` and choose Virginia.
- For Wake County only, run `./tracker -va=false -wake` and choose North Carolina.
- To run in a container, follow the [Docker instructions](README.md#run-using-docker). Serve the generated files alongside the UI.

The store list works without a Maps key. For an interactive map, enable the Maps JavaScript API in Google Cloud, copy `config.example.js` to `config.js` and replace the placeholder with a browser key restricted to the intended origins. Keep local configuration out of Git.

## Find a bottle

1. Choose a region. The browser remembers your selection. Wake County also offers a listing type filter.
2. Search by name or product code. The picker shows the state, code, quantity and number of stores. Check one or more products, or use **Select all** to add all matches. With a search term the button shows the match count.
3. Choose **Done** to close the picker. Remove individual selections with the × button. For a large selection, choose **Show all** to reveal the individual controls. **Clear** removes the product selection and search text.
4. Open a map marker or choose **Store list** and expand a store. Choose **Show more products** for the next 50 rows. The Wake ABC link opens the county search page where you can enter the displayed code.

The copy icon on the store list, an open store, the product picker, the Durham and High Point watchlists and **My Wake checks** copies that list as plain text to paste into a chat. The store list names each bottle once your filters narrow it to 50 products or fewer. Before that it gives each store’s totals.

Typing narrows the picker. Checking products changes the results. A new region or listing keeps compatible selections. On a keyboard, Down Arrow enters the results, arrows move between them, Home and End jump to the first and last match, Space toggles a selection, and Escape closes the picker.

The bottle, product and store counts reflect the current filters. The timestamp shows the newest observation in the loaded inventory. Individual products can be older because the tracker caches listed stock. Reload the page after publishing new files.

| Marker | Bottles matching the filters |
| --- | --- |
| Red | 1–5 |
| Orange | 6–10 |
| Green | 11 or more |

## Troubleshooting

- **Map unavailable** — Browse the store list while checking the Maps configuration and allowed origins. Stores without coordinates remain listed.
- **One region unavailable** — The other region stays usable. Totals exclude the unavailable region. Check its file and choose **Retry**.
- **Inventory could not be loaded** — Check the selected region's filename and HTTP response. The file should contain a JSON array, with `[]` representing confirmed zero stock. Select another region or choose **Try again** after correcting the file.
- **No matches** — Check the listing type and product selection. If the entire region has no stock, try another region.

## Hosting and refreshes

Serve only the UI assets, browser configuration and regional inventory files. In Kubernetes, write the JSON files to a shared volume and serve that volume from the web server alongside the UI. The map shows a snapshot. Historical analysis requires a separate data pipeline.

Every successful inventory refresh on `main` triggers a [Cloudflare Pages deployment](cloudflare/DEPLOYMENT.md). Frontend changes and manual deployments also publish the latest successful snapshot. Reload the map after deployment to see the updated stock.
