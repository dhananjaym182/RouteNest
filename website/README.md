# RouteNest product website

A standalone static website for RouteNest. It is intentionally independent from the
Go gateway, the Wails desktop app, the administrator console and the application build:
no Go, Node.js runtime, framework, database or backend API is required to render it.

- Hosted at: <https://dhananjaym182.github.io/RouteNest/>
- Deployed by: `.github/workflows/pages.yml`
- Asset base path: `/RouteNest/`

## Structure

```text
website/
├── index.html            Homepage
├── features/index.html   Detailed feature guide
├── docs/index.html       Index of authoritative GitHub documentation
├── developers/index.html Client setup, provider directory, routing and API reference
├── updates/index.html    Release history and curated project notes
├── download/index.html   Desktop artifacts and source-build instructions
├── 404.html              Not-found page (served by GitHub Pages)
├── robots.txt
├── sitemap.xml
├── assets/
│   ├── css/              base.css, pages.css, docs.css
│   ├── js/               theme-init.js, site.js, developers.js
│   ├── images/           logo.svg, icon-512.png, verified admin screenshots
│   └── data/             releases.json, updates.json, providers.json
└── scripts/
    ├── build-provider-catalog.mjs
    ├── fetch-releases.mjs
    └── validate-site.mjs
```

All internal links and asset URLs are written as `/RouteNest/...` so nested pages work
with direct navigation and refresh on GitHub Pages project sites. Do not change them to
root-relative `/...` paths.

## Local preview

Serve the site under the same `/RouteNest/` base path:

```bash
tmp="$(mktemp -d)"
ln -s "$PWD/website" "$tmp/RouteNest"
(cd "$tmp" && python3 -m http.server 8080)
# open http://localhost:8080/RouteNest/
```

Validate without a server:

```bash
node website/scripts/validate-site.mjs
```

The validator checks required files, internal links and anchors, base-path usage,
GitHub documentation paths, JSON data shapes and sitemap entries. It exits non-zero on any issue.

## Release updates

`assets/data/releases.json` is the single source for the current stable version, date,
release URL, versioned documentation links and published asset names. The Pages workflow
runs `scripts/fetch-releases.mjs` before deployment; it performs one bounded, read-only
request to the GitHub Releases API and overwrites the file with published (non-draft)
releases. If the request fails or there are no releases, the existing fallback is kept.
Release note text is rendered as plain text through DOM APIs, never as raw HTML.

Do not hard-code a release version, date or asset filename in HTML. Use the hydration
hooks in `assets/js/site.js`:

| Hook | Fills |
| --- | --- |
| `data-release-version` | Tag with the `v` prefix, such as `v0.3.0` |
| `data-release-version-number` | Tag without the `v`, for commands and filenames |
| `data-release-status` | `Stable` or `Prerelease` |
| `data-release-date` | Formatted publish date |
| `data-release-url` | Release page URL |
| `data-release-doc="path.md"` or `path.md#anchor` | `blob/<tag>/...` documentation URL |
| `data-release-filename="suffix"` | `routenest_<version>_suffix` |
| `data-release-asset="suffix"` | Asset status, direct download link and installer availability |
| `data-release-raw-asset="SHA256SUMS"` | Direct link to an asset whose name has no version prefix |

The installation selector uses `data-install-tab` and `data-install-panel` for the
accessible tabs. Options marked with `data-install-option` are hidden when the
selected release does not publish that asset. Keep a version-neutral fallback in
markup so the page still reads correctly if metadata cannot be refreshed. A new
release then updates every page after the next Pages build.

`assets/data/updates.json` holds curated development announcements. Keep it separate
from releases and only include verified project information.

## Developer reference

`developers/index.html` contains the client integration gallery, first-request
walkthrough, provider directory, routing illustration, troubleshooting guide and API
compatibility matrix. Detailed behavior remains in the repository’s GitHub Markdown;
the page links to it instead of copying full guides.

- `assets/data/providers.json` is generated from
  `internal/providerreg/imported.json` and `internal/providerreg/manual/*.json`.
  Regenerate it after changing provider definitions; do not edit it by hand:
  `node website/scripts/build-provider-catalog.mjs`
- The provider directory reads a same-origin JSON file and never calls a provider from
  the browser. It distinguishes built-in runtime integrations from preset templates,
  shows capabilities only when the registry declares them, and keeps pricing, quotas
  and modalities explicitly unknown otherwise.
- `assets/js/developers.js` renders the directory and owns its search and filters. It
  also contains the fixed routing samples; keep those deterministic and labelled as
  illustrations, never as live predictions.
- The troubleshooting guide is client-side only. It must not ask for, collect or store
  passwords, tokens, recovery codes or private configuration.
- The API compatibility matrix must match the endpoints and limitations documented in
  `README.md` and `docs/api-configuration.md`.

## One-time GitHub Pages setup

1. Open the repository on GitHub.
2. Go to **Settings → Pages**.
3. Under **Build and deployment → Source**, choose **GitHub Actions**.
4. Push to `main` (or run the **Website (GitHub Pages)** workflow manually).

After that, each push to `main` validates and deploys the contents of `website/` to
<https://dhananjaym182.github.io/RouteNest/>.

The workflow uses `actions/checkout@v4`, `actions/configure-pages@v5`,
`actions/upload-pages-artifact@v4` and `actions/deploy-pages@v4` with the
`contents: read`, `pages: write` and `id-token: write` permissions. It does not modify
or depend on the application’s existing CI/build workflows.
