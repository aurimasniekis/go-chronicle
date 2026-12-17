# Publishing the site

This site is built from `site/` with [VitePress](https://vitepress.dev) and deployed to GitHub Pages at
<https://aurimasniekis.github.io/go-chronicle/> by the `pages` workflow (`.github/workflows/pages.yaml`).

## Reading it locally

```sh
make site                    # installs the dependencies and builds site/.vitepress/dist (needs Node 24 and pnpm 11)
cd site && pnpm preview      # serves the built site at http://localhost:4173/go-chronicle/
make site-dev                # or: a live-reloading development server
```

`make site` runs `pnpm build`, which does three things in order:

1. `scripts/gen-api.mjs` writes the [HTTP API](/reference/api) page from `api/openapi.yaml`. The page is not committed.
2. `scripts/check-shots.mjs` fails when a page shows a screenshot that is not in `site/public/screenshots` (in both its
   `-light` and `-dark` capture), when a screenshot has no descriptive alt text, or when a file in that directory is not
   shown anywhere. `make site-check` runs only this step.
3. `vitepress build` renders the pages and fails on a dead link, including a link to a heading that no page shows.

## Where the pages come from

Almost no page is written in `site/`. A guide or reference page lives once, in `docs/` or in the repository's own
`README.md`, `CONTRIBUTING.md` and `SECURITY.md`, where it is also readable on GitHub. The site page holds a VitePress
include directive, an HTML comment holding `@include:` and the relative path of the source file, and at most a title and
a few sentences of its own.

A page can include a whole file, or one region of it: the lines between `<!-- #region name -->` and
`<!-- #endregion name -->`, which GitHub does not show. Regions let one document feed several pages; `docs/mcp.md`, for
example, is split between [MCP for agents](/guide/mcp), [Policies and approvals](/guide/approvals) and the
[MCP tools](/reference/mcp-tools) reference.

| Site page | Source |
|---|---|
| What is Chronicle?, Quick start | `README.md`, regions `intro`, `web-interface`, `quick-start` and `first-steps` |
| Connecting calendars | `docs/integrations.md`, region `providers` |
| Policies and approvals | `docs/mcp.md`, regions `access` and `outcomes` |
| MCP for agents | `docs/mcp.md`, regions `overview` and `agents` |
| Pulse and webhooks | `docs/integrations.md`, regions `pulse`, `published` and `webhooks` |
| Terraform | `docs/terraform.md`, regions `setup` and `behaviour` |
| Installation | `docs/installation.md` |
| Configuration | `docs/configuration.md` |
| Single sign-on | `docs/integrations.md`, region `sso` |
| Security | `docs/security.md` |
| Health and metrics | `docs/architecture.md`, region `health` |
| Backup and retention | `docs/backup.md` |
| MCP tools | `docs/mcp.md`, region `tools` |
| Events catalogue | `docs/integrations.md`, region `event-types` |
| HTTP API | generated from `api/openapi.yaml` at build time |
| Terraform resources | `docs/terraform.md`, region `resources`, and `docs/integrations.md`, region `terralink` |
| Architecture | `docs/architecture.md`, region `architecture` |
| Calendar model | `docs/calendar-model.md` |
| Building and testing | `docs/development.md` |
| Implementation status | `docs/implementation-plan.md` |
| Contributing, Security policy | `CONTRIBUTING.md`, `SECURITY.md` |
| Home page, this page | written in `site/` |

To change a guide, edit the file in `docs/`. When you add a heading to a document, nothing else needs to change. When
you add a document, include it in a page under `site/` and add the page to the sidebar in `site/.vitepress/config.mts`.
When you move a region's markers, the page that includes it follows.

Two things in `site/.vitepress/config.mts` make the shared files work in both places:

- **Links.** The files link to each other as they do on GitHub, with relative paths such as `mcp.md#restrictions`,
  `../SECURITY.md` or `docs/terraform.md`. When the configuration loads, it reads every page and the regions it
  includes, and works out which page and anchor shows each heading; `rewriteDocLink` then points each link there. A
  link to a heading that no page shows fails the build. A link to a file that has no page (`../LICENSE`,
  `deploy/docker-compose.yml`) becomes a link to the file on GitHub.
- **Screenshots.** A document may show a screenshot as an ordinary image that points into `site/public/screenshots/`,
  so that it renders on GitHub; on the site it becomes the `Shot` component, which shows the capture that matches the
  site's theme.

## Screenshots

The screenshots in `site/public/screenshots/` are 1440 × 900 captures of the real web interface, each in the dark
(`-dark`) and the light (`-light`) theme; the `phone-` ones are a 390 px wide window at twice the pixel density, which
the README shows. They are taken by `site/scripts/take-shots.mjs`, which:

1. starts a throwaway Radicale CalDAV server in Docker (the image and users of `make radicale`, on a free port, with no
   stored data), and creates sample Work, Personal and Family calendars with invented events in it over CalDAV;
2. starts `bin/chronicle serve` on a free port with a fresh data directory, connects the CalDAV account through the
   admin API, sets the account's MCP policy with two calendars setting their own, and creates a sample MCP client with
   a grant for the account;
3. has that client propose changes through the agent API, so the approval queue has something in it;
4. drives Chromium through the pages, then stops everything and deletes the data.

```sh
make web build        # the binary the script runs, with the web interface embedded
make site-shots       # rewrites site/public/screenshots (needs Docker and Playwright's Chromium)
```

Playwright comes with the web dependencies; install its Chromium once with `cd web && pnpm exec playwright install
chromium`. Nothing in the screenshots is anyone's real calendar, and none shows a token or a secret; keep it that way
when you change the script. Set `SHOTS_BROWSER_ARGS` when Chromium needs flags in your environment.

## How publication works

```mermaid
flowchart LR
  P["push to main<br/>(site/, docs/, README.md, CONTRIBUTING.md,<br/>SECURITY.md, the OpenAPI document<br/>or the workflow)"] --> B["pages workflow: build job"]
  M["manual run<br/>(workflow_dispatch)"] --> B
  Q["pull request touching the same paths"] --> B
  B -->|"pnpm build"| A["Pages artifact<br/>site/.vitepress/dist"]
  A -->|"main and manual runs only"| D["deploy job<br/>actions/deploy-pages"]
  D --> S["aurimasniekis.github.io/go-chronicle"]
```

A pull request builds the site, so a dead link or a missing screenshot fails the check before it is merged, but does not
deploy it. The site is configured for its address (`base: '/go-chronicle/'` in `site/.vitepress/config.mts`). A different
repository name or a custom domain needs `base` changed to match.

## Publishing it

1. In the repository's **Settings → Pages**, set **Source** to **GitHub Actions**.
2. Make sure Actions are enabled and the `github-pages` environment allows deployments from `main`.
3. Push a change under `site/` or `docs/` to `main`, or run the **pages** workflow by hand (**Actions → pages → Run
   workflow**).
4. Check the deployment URL in the workflow run.
