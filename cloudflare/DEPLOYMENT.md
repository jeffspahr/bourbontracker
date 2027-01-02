# Deploy Cask Watch to Cloudflare Pages

[Cask Watch](https://caskwatch.com) runs on the Cloudflare Pages project `cask-watch`. GitHub Actions publishes the production branch `main`. Cloudflare Access covers the homepage and both regional inventory files.

## Choose a workflow

By default, Pages serves the paired reports together with the web app. The [private stock publisher](#private-stock-publisher) can serve the same two paths independently of a frontend deployment. The small Durham board snapshot and watchlist ship together in the HTML in either mode. When R2 is active, use **Publish regional stock** to retry stock publication, and **Deploy to Cloudflare Pages** for frontend updates.

| Goal | Action on `main` | What happens |
| --- | --- | --- |
| Update NC stock and the catalog | Run [Refresh Inventory](../.github/workflows/inventory-refresh.yml) or wait for its six-hour schedule | Checks the selected NC boards and preserves Virginia's original report |
| Update Virginia stock | Run [Refresh Virginia](../.github/workflows/refresh-virginia.yml) or wait for its daily schedule | Checks Virginia only and publishes it with the latest NC report |
| Refresh Durham only | With `NC_BOARDS=wake,durham`, run **Refresh Inventory** with `durham_only` checked | Reuses the last published Wake and Virginia results with original timestamps |
| Recover a completed NC scan after an interrupted publication | Run **Refresh Inventory** with only `cached_only` checked | Verifies saved NC stock and the last published Virginia report. No provider requests or changes to the checks cache |
| Republish the latest successful inventory | Run [Deploy to Cloudflare Pages](../.github/workflows/deploy-cloudflare.yml) | Publishes the current frontend with the latest successful snapshot. No store queries |
| Ship a frontend change | Merge a change to `index.html`, `favicon.svg`, `logo*.svg`, `social-preview.svg`, the staging script or the deploy workflow | Starts the same deployment automatically |

For a manual run, open **Actions**, select the workflow, choose **Run workflow**, and select **main**. If no successful inventory artifact is available, run **Refresh Inventory** first. A failed or cancelled refresh leaves the deployed site in place. A refresh on a test branch cannot trigger a production deployment.

## How a release is assembled

1. **Refresh Inventory** restores access restrictions and the most recent completed NC scan from `inventory-checks`. If there is no previous NC scan in that cache it uses the last successful `main` snapshot. It combines known NC codes with the [state warehouse report](https://abc2.nc.gov/StoresBoards/Stocks) before checking the [selected NC boards](../docs/nc-boards.md). A missing warehouse listing can still have local stock. An unavailable or incomplete report produces a warning and the tracker continues with known codes.
2. The Durham step retains its last complete scan and rolling history separately. A failed Durham scan on a scheduled run leaves its original observations in place and allows Wake to continue. A failed Wake scan retains the prior cache and stops publication. [Virginia is checked](../docs/inventory-access.md#virginia) by its own daily workflow. Each NC run requires a dated Virginia file and copies the newest one without rewriting it. See [catalog handling](../ARCHITECTURE.md#deployment-pipeline).
3. The refresh saves both regional files, `nc-catalog.json` and any current `durham-watch.json` and `inventory-durham.json` in one `inventory-<run number>` artifact for 90 days on new uploads, subject to the repository retention limit. Signed-in users with repository read access can [download artifacts](https://docs.github.com/en/actions/how-tos/manage-workflow-runs/download-workflow-artifacts) independently of Cloudflare Access. Include only public store data in these files.
4. **Deploy to Cloudflare Pages** serializes production deployments. After entering the queue, it checks out current `main` and downloads the latest successful `main` snapshot. A refresh-triggered deployment requires a snapshot at least as new as its triggering run.
5. [The staging script](../scripts/stage-inventory.sh) validates both regional arrays and creates `deploy/`. The workflow embeds matching Durham stock and product observations when available and adds the HTML with its browser Maps key, favicon, logos and social preview. The two regional reports are converted to the [compact format](../ARCHITECTURE.md#frontend-deployment) there. Wrangler uploads only `deploy/`. Keep the repository root, NC catalog, local `config.js` and other working files out of the upload.

## Private stock publisher

The [publisher](../.github/workflows/publish-stock.yml) is off until configured. After a successful NC or Virginia refresh on `main`, it downloads the latest NC artifact, adds the newest Virginia report, checks both regions using [the same validator](../scripts/stage-inventory.sh), converts them to the [compact format](../ARCHITECTURE.md#frontend-deployment) and uploads Wake and Virginia. A manual run reuses the latest successful refresh without querying stores. The catalog and rolling history stay in Actions.

The [publisher](../scripts/publish-stock.cjs) validates the board reports before requesting an identity. These compact reports add a `watch` array and leave the `nc` and `va` commit digests unchanged.

- `inventory-durham.json` combines the artifact's two Durham files when present. The [Pages validator](../scripts/embed-watch.cjs) checks their coverage. An incomplete pair stops publication.
- `inventory-newhanover.json` and its chat lookup use the same [dated ABCGo observations](../docs/nc-boards.md#new-hanover-imports) as Pages. Both derive the shared watchlist from `new-hanover-history.jsonl` in the selected NC artifact. The CSV also includes supplemental checks. Replaying a publication keeps the original check times and makes no requests to ABCGo.

Deploy support for each board and its lookup in the stock service first. Run **Publish regional stock** on `main` to add a missing board to the current publication. A run accepts identical retries but rejects changes to a report it already holds. Publish revised counts with the next regional run.

The publisher also uploads one [product lookup](../scripts/product-index.cjs) per region as `products-<region>.txt` for stock questions in Stash chats. Deploy support in the stock service first. If a lookup upload fails, the reports are still published and the job then fails. A manual run retries it.

The publication number is the sum of the latest successful run numbers of the two refresh workflows. The stock service refuses a lower one, so don’t recreate or renumber either workflow. Each publication is independently restorable. The publisher compresses each report with gzip and checks that the original bytes round-trip. If gzip would increase the size, it sends plain JSON. `X-Content-SHA256` covers the stored bytes. For `application/gzip` uploads, `X-Inventory-SHA256` and `X-Inventory-Length` describe the original JSON. The commit always uses the original digests, keeping the public JSON and conditional requests compatible across formats. Deploy a stock service that accepts both formats before enabling the publisher.

The publishing job requests a short-lived [GitHub OIDC identity](https://docs.github.com/en/actions/reference/security/oidc) scoped to the service origin. The service checks the issuing workflow, repository, owner, branch and audience. No permanent bucket token or new Actions secret is required. The Worker verifies the two SHA-256 digests and promotes the pair together. A missing upload, older run or conflicting retry leaves the last complete pair in place.

### Enable in stages

1. Provision a private R2 bucket and the authenticated stock service. Keep public bucket access off. The service must require the existing Cloudflare Access login for web reports.
2. Set the Actions repository **variable** `CASK_WATCH_STOCK_ORIGIN` to `https://cask-watch-stock.spahrj.workers.dev`. This enables the publisher in parallel with the existing Pages deployment. Run **Publish regional stock** on `main` and verify that the accepted number is the sum of the latest successful NC and Virginia run numbers.
3. After seeding both reports, route `/inventory-nc.json` and `/inventory-va.json` on the existing Cask Watch hostname to the protected Worker. In a signed-in browser, verify that the same `X-Inventory-Run` is returned on both reports, the map loads, and conditional requests with the matching ETag return 304. Verify that a signed-out browser still reaches Access.
4. Only then set `CASK_WATCH_R2_WEB` to `true` and run **Deploy to Cloudflare Pages**. The web app keeps its two existing URLs. Future refreshes publish the Wake and Virginia reports to R2. With `NC_BOARDS=wake,durham`, a successful refresh also redeploys the frontend with the current Durham snapshot. Set `NC_BOARDS=wake` for a full refresh to remove Durham, then clear that variable to resume R2-only refreshes. Both regional files stay out of Pages assets, which have a [25 MiB per-file limit](https://developers.cloudflare.com/pages/platform/limits/).

### Roll back

While both reports fit on Pages, clear `CASK_WATCH_R2_WEB` and manually redeploy Pages. Verify that both validated files were staged successfully before removing the two Worker report routes. Leave Access enabled. Clearing `CASK_WATCH_STOCK_ORIGIN` pauses new publications without deleting the last pair. If either report exceeds the Pages limit, keep routing to the working Worker version and roll back its code independently.

## Configure a new environment

- Use [Cloudflare Pages Direct Upload with CI](https://developers.cloudflare.com/pages/how-to/use-direct-upload-with-continuous-integration/). Match the project name, production branch and custom domain to the workflow and site.
- In the repository's Actions secrets, set `CLOUDFLARE_ACCOUNT_ID` and `CLOUDFLARE_API_TOKEN`. Scope the token to the target account with **Cloudflare Pages** edit permission.
- Set `GOOGLE_MAPS_API_KEY` for Maps JavaScript. This key is visible in the delivered HTML. [Restrict it to the required API and website origins](https://developers.google.com/maps/api-security-best-practices). Local development uses [config.example.js](../config.example.js) instead.
- Configure [Google as an identity provider](https://developers.cloudflare.com/cloudflare-one/integrations/identity-providers/google/) in Cloudflare Zero Trust. Register `https://<team-name>.cloudflareaccess.com/cdn-cgi/access/callback` as the OAuth redirect URI. Keep the OAuth client secret in the provider configuration.
- Under **Zero Trust → Access controls → Applications**, configure a [self-hosted application](https://developers.cloudflare.com/cloudflare-one/access-controls/applications/http-apps/self-hosted-public-app/) for the entire public hostname. Add an **Allow** policy for the intended users. Check the homepage and both JSON paths when validating the policy.

## Verify or recover

Run the catalog and staging checks from the repository root with Bash and jq. They use temporary directories and contact no stores.

```bash
bash test/prepare-inventory.sh
bash test/stage-inventory.sh
bash test/refresh-nc.sh
bash test/refresh-va.sh
bash test/latest-virginia.sh
```

- **Stale stock** — Compare the refresh run number with the deploy log's `Using inventory from snapshots/inventory-…` line and inspect timestamps separately by region. Review warehouse warnings and store lookup failures in the refresh logs. A manual frontend deployment reuses existing stock. If a refresh saved completed NC data but could not publish, check the saved scan and catalog before running `cached_only`. Confirm both publishers use the new numbered artifact, Virginia bytes match the prior version and NC timestamps match the completed scan.
- **Virginia is stale** — A failed Virginia refresh publishes nothing and leaves its last report in place. Check that run’s log. If access was refused, review `virginia-checks` before running it again.
- **Missing refresh cache** — The first run or a verified migration from the previous combined tracker can initialize empty state. Later cache loss stops collection. Restore the last verified access state and check for newer denials before resuming. After a cancelled run or an upload error, check that the latest `inventory-checks` artifact contains any new restrictions. Cleanup is best effort if the runner is terminated.
- **Staging failed** — Check for exactly one snapshot with both regional files. An empty array is a valid sold-out region. Missing files, invalid rows or an older snapshot stop publication. Fix the upstream failure before rerunning the appropriate workflow.
- **Sign-in or loading failed** — In a signed-out window, check that `/`, `/inventory-va.json` and `/inventory-nc.json` reach Access. After signing in, verify both files return JSON arrays and select each region on the map. If only the map fails, check the Maps key restrictions and use the store list.
- **Bad production deployment** — [Roll back to a known good production deployment](https://developers.cloudflare.com/pages/configuration/rollbacks/) in Pages. Correct the source or refresh failure before the next automatic deployment supersedes the rollback.
