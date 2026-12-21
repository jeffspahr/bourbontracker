# Deploy Cask Watch to Cloudflare Pages

[Cask Watch](https://caskwatch.com) runs on the Cloudflare Pages project `cask-watch`. GitHub Actions publishes the production branch `main`. Cloudflare Access covers the homepage and both regional inventory files.

## Choose a workflow

| Goal | Action on `main` | What happens |
| --- | --- | --- |
| Update stock and the NC catalog | Run [Refresh Inventory](../.github/workflows/inventory-refresh.yml) or wait for its six-hour schedule | Checks stores, can send subscriber alerts, and triggers a deployment on success |
| Republish the latest successful inventory | Run [Deploy to Cloudflare Pages](../.github/workflows/deploy-cloudflare.yml) | Publishes the current frontend with the latest successful snapshot. No store queries or emails |
| Ship a frontend change | Merge a change to `index.html`, `favicon.svg`, `logo*.svg`, `social-preview.svg`, the staging script or the deploy workflow | Starts the same deployment automatically |

For a manual run, open **Actions**, select the workflow, choose **Run workflow**, and select **main**. If no successful inventory artifact is available, run **Refresh Inventory** first. A failed or cancelled refresh leaves the deployed site in place. Manual refreshes on other branches skip the job so they cannot overlap production scans.

## How a release is assembled

1. **Refresh Inventory** downloads the previous successful `main` snapshot. It combines known NC codes with the [state warehouse report](https://abc2.nc.gov/StoresBoards/Stocks) before checking Wake stores. A missing warehouse listing can still have local stock. An unavailable or incomplete report produces a warning and the tracker continues with known codes.
2. The tracker writes `inventory-va.json` and `inventory-nc.json`. Alerts require a usable previous snapshot for the region. On the first successful catalog expansion, newly tracked NC products establish a baseline without triggering arrival emails. Existing restocks and quantity increases remain eligible. See [catalog and alert behavior](../ARCHITECTURE.md#deployment-pipeline).
3. The refresh saves both files in one `inventory-<run number>` artifact for seven days. It carries `inventory-nc.json.empty` for short-lived empty Listed results and, after the first expansion, `nc-catalog.json` for the next scan. Both stay out of the published site.
4. **Deploy to Cloudflare Pages** serializes production deployments. After entering the queue, it checks out current `main` and downloads the latest successful `main` snapshot. A refresh-triggered deployment requires a snapshot at least as new as its triggering run.
5. [The staging script](../scripts/stage-inventory.sh) validates both regional arrays and creates `deploy/`. The workflow adds the HTML with its browser Maps key, favicon, logos and social preview. Wrangler uploads only `deploy/`. Keep the repository root, NC catalog, subscriber configuration, local `config.js` and other working files out of the upload.

## Configure a new environment

- Use [Cloudflare Pages Direct Upload with CI](https://developers.cloudflare.com/pages/how-to/use-direct-upload-with-continuous-integration/). Match the project name, production branch and custom domain to the workflow and site.
- In the repository's Actions secrets, set `CLOUDFLARE_ACCOUNT_ID` and `CLOUDFLARE_API_TOKEN`. Scope the token to the target account with **Cloudflare Pages** edit permission.
- Set `GOOGLE_MAPS_API_KEY` for Maps JavaScript. This key is visible in the delivered HTML. [Restrict it to the required API and website origins](https://developers.google.com/maps/api-security-best-practices). Local development uses [config.example.js](../config.example.js) instead.
- For subscriber mail, keep `subscriptions.json` at the root of `jeffspahr/bourbontracker-subscriptions`. For a different installation, update the checkout repository in the refresh workflow. Add a dedicated [read-only deploy key](https://docs.github.com/en/authentication/connecting-to-github-with-ssh/managing-deploy-keys#deploy-keys) to that private repository. Put its private half in the tracker's [Actions secrets](https://docs.github.com/en/actions/how-tos/write-workflows/choose-what-workflows-do/use-secrets) as `SUBSCRIPTIONS_DEPLOY_KEY`. Installations using a read-only `SUBSCRIPTIONS_REPO_TOKEN` can leave the SSH key unset. Set `MAILGUN_DOMAIN` and `MAILGUN_API_KEY` for delivery. See [alert testing](../README.md#alert-preferences-and-testing) for a local dry run.
- Configure [Google as an identity provider](https://developers.cloudflare.com/cloudflare-one/integrations/identity-providers/google/) in Cloudflare Zero Trust. Register `https://<team-name>.cloudflareaccess.com/cdn-cgi/access/callback` as the OAuth redirect URI. Keep the OAuth client secret in the provider configuration.
- Under **Zero Trust → Access controls → Applications**, configure a [self-hosted application](https://developers.cloudflare.com/cloudflare-one/access-controls/applications/http-apps/self-hosted-public-app/) for the entire public hostname. Add an **Allow** policy for the intended users. Check the homepage and both JSON paths when validating the policy.

## Verify or recover

Run the catalog and staging checks from the repository root with Bash and jq. They use temporary directories, contact no stores and send no mail.

```bash
bash test/prepare-inventory.sh
bash test/stage-inventory.sh
```

- **Stale stock** — Compare the refresh run number with the deploy log's `Using inventory from snapshots/inventory-…` line. Review warehouse warnings and store lookup failures in the refresh logs. A manual frontend deployment reuses existing stock.
- **Throttling** — Check the refresh summary for each region's 429 count and cooldown time. A requested pause longer than the remaining lookup budget stops the refresh and preserves the last successful snapshot. Allow the server's requested delay to pass before starting another run.
- **Missing mail** — Check the refresh summary for a **Subscriber alerts** warning even when publication succeeded. Check **Checkout subscriptions config** for access failures and **Send allocation alerts** for skipped comparisons or failed messages. A first snapshot, disabled mail or no matches can all result in no messages. A published inventory becomes the next baseline even if delivery failed. Review partial batches before retrying to avoid duplicates.
- **Staging failed** — Check for exactly one snapshot with both regional files. An empty array is a valid sold-out region. Missing files, invalid rows or an older snapshot stop publication. Fix the upstream failure before rerunning the appropriate workflow.
- **Sign-in or loading failed** — In a signed-out window, check that `/`, `/inventory-va.json` and `/inventory-nc.json` reach Access. After signing in, verify both files return JSON arrays and select each region on the map. If only the map fails, check the Maps key restrictions and use the store list.
- **Bad production deployment** — [Roll back to a known good production deployment](https://developers.cloudflare.com/pages/configuration/rollbacks/) in Pages. Correct the source or refresh failure before the next automatic deployment supersedes the rollback.
