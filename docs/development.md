# Development

How to build, run and test Omini from a checkout, and how changes reach a
release. Conventions in detail are in [CONTRIBUTING.md](../CONTRIBUTING.md).

- [Requirements](#requirements)
- [Make targets](#make-targets)
- [Running it](#running-it)
- [The simulated network](#the-simulated-network)
- [Tests](#tests)
- [Generated code](#generated-code)
- [Style and hooks](#style-and-hooks)
- [CI](#ci)
- [Commits and releases](#commits-and-releases)

## Requirements

- Go (the version in `go.mod`)
- Node.js 24
- [uv](https://docs.astral.sh/uv/) (Python SDK, plugins, tools)
- `make`
- [golangci-lint](https://golangci-lint.run) v2 and [lefthook](https://lefthook.dev)
  for linting and git hooks

With Nix, `nix develop` gives you all of them (plus `net-snmp` for poking at
SNMP devices).

## Make targets

| Target | What it does |
|---|---|
| `make run` | Builds the UI and runs Omini on `http://localhost:8080`. It scans your network |
| `make dev` | Backend on `:8080` and the Vite dev server with hot reload on `http://localhost:5173` |
| `make devnet` | Runs Omini on `http://localhost:8093` against a large [simulated network](#the-simulated-network) |
| `make web` | Builds the UI into `web/dist` (embedded into the binary) |
| `make site` | Builds the [project site](#the-project-site-and-the-demo) (landing page and demo) into `_site` |
| `make test` | Go, Python SDK and web tests |
| `make cover` | Tests with a coverage report per package |
| `make lint` | golangci-lint, ruff, ESLint + oxlint, Prettier check, vue-tsc |
| `make fmt` | Formats Go, Python and web code |
| `make ci` | Everything CI runs, locally. Run it before pushing |
| `make generate` | Regenerates Go types and Python models from `schema/` |
| `make check-generated` | Fails if generated code does not match the schema |
| `make hooks` | Installs the git hooks (lefthook) |
| `make image` | Builds the Docker image locally as `omini:dev` |
| `make icons` | Refreshes the app icon catalog and downloads the icon bundle |
| `make oui` | Refreshes the embedded MAC vendor database from the IEEE registry |
| `make models` | Refreshes the device model names (Apple identifiers, Google Play devices) |

## Running it

```bash
make dev
```

Open `http://localhost:5173`. Vite proxies the API to the Go server on
`:8080`. The first visit asks you to create the admin user. Data goes to
`./data` (delete it to start over).

Useful environment variables while developing:

```bash
OMINI_LOG_LEVEL=debug                      # verbose, with plugin stderr
OMINI_PLUGIN_DIRS=../omini-plugin-opnsense # load a plugin from its checkout
OMINI_AUTOSCAN=false                       # do not create the network scan
OMINI_PLUGIN_INDEX=off                     # do not fetch the store index
```

## The simulated network

`make devnet` runs Omini against **Acme**, a mid-size company's network whose
devices' APIs are emulated in `testdata/devnet/`: an OPNsense HA pair with
fiber (PPPoE) and 5G uplinks, a Cisco core with per-VLAN MAC tables, Aruba,
UniFi, Juniper, MikroTik and Horaco switches, UniFi and Mercusys Wi-Fi, a
three-node Proxmox cluster, NAS, desk phones with PCs behind them, about 80
people coming and going, a branch office (MikroTik + Omada, over WireGuard), a
store (OpenWrt, over IPsec) and a pfSense lab behind double NAT. Omini runs
its **real integrations** against it: the plugins from their own repositories
and the network scan with SNMP. People arrive, roam and leave; the fiber fails
on Tuesday afternoon; devices reboot and fill up on a schedule. The design is
[testdata/devnet/DESIGN.md](../testdata/devnet/DESIGN.md); how it runs is in
[testdata/devnet/README.md](../testdata/devnet/README.md).

It needs Linux with unprivileged user namespaces (every emulated device gets
its own address in a network namespace), `uv`, and the `omini-plugin-*`
repositories next to this one (or `OMINI_DEVNET_PLUGINS=<folder>`). It uses
its own data folder (`data-devnet/`); `bootstrap.py` creates the admin user
with generated credentials (saved in `data-devnet/devnet-admin.json`) and adds
the integrations. It only reads simulated data and never touches a real
device.

## The project site and the demo

The GitHub Pages site (<https://riccardoalv.github.io/omini/>) is built by
`site/build.sh` and published by `.github/workflows/pages.yml` on every push
to `main` that touches `site/`, `web/` or `docs/assets/`:

- `site/index.html` is the landing page; it uses `docs/assets` (the
  screenshots, `omini-map.gif` for the README and `omini-map.mp4` for the
  page).
- `demo/` is the web UI built with `VITE_DEMO=1`: no server behind it. Every
  GET is answered from `site/demo/data.json` (dates moved so the capture is
  "now"), traffic history is drawn from each port's current rate, app icons
  come from `site/demo/icons/`, alert popups are off, and anything that would
  change something is refused (`web/src/lib/demo.ts`).

`data.json` and the icons are captured from Acme, never from a real
network: run `make devnet`, let it go a few rounds, then
`python3 site/demo/capture.py`. It reads the screens' GET routes and each
device's panel routes, swaps local paths for `/data`, and keeps the catalog
icons the map can name. Check what changed before committing it: whatever it
read is published.

## Tests

Every change ships with tests that run in CI.

| Suite | Where | Run |
|---|---|---|
| Go | `*_test.go` next to the code | `go test ./...` (`-race` in CI) |
| Python SDK | `sdk/python/tests` | `cd sdk/python && uv run pytest` |
| Web | `web/src/**/__tests__` (Vitest) | `cd web && npm test` |
| Devnet emulator | `testdata/devnet/tests` | `cd testdata/devnet && uv run pytest` |

- Topology and insights tests use JSON fixtures of anonymized real networks in
  `testdata/`; `internal/demo` is a fictional network used as a fixture.
- `internal/collector/devnet_test.go` runs the real plugins against the
  emulated network, builds the map and checks that every device and client
  hangs where the design says, and which alerts fire (Tuesday morning; the
  fiber down in the afternoon). It needs `uv` and the plugin repositories, and
  is skipped without them or with `-short`.
- `testdata/devnet/tests` (`cd testdata/devnet && uv run pytest`) checks the
  emulators: each plugin against its emulated API, the SNMP agents, the scan
  services and the design.
- SNMP code is tested against an in-memory agent (`internal/snmp/snmptest`).

Never commit credentials, communities, public IPs, serial numbers or real MAC
addresses: anonymize fixtures first.

## Generated code

`schema/omini.schema.json` is the single source of truth for the data that
crosses the plugin boundary. From it, `make generate` writes:

- `internal/model/model_gen.go` (Go types),
- `sdk/python/src/omini_sdk/models.py` (pydantic models).

Never edit those files by hand. Change the schema, run `make generate` and
commit both. CI fails when they are stale.

## Style and hooks

| Language | Formatter | Linter |
|---|---|---|
| Go | gofumpt + goimports | golangci-lint v2 (`.golangci.yml`) |
| Python | ruff format | ruff |
| TypeScript / Vue | Prettier | ESLint + oxlint, vue-tsc |

`make hooks` installs lefthook: on commit it formats and lints the staged
files and checks the commit message.

Everything is in English: code, comments, docs, commits, issues. UI strings
go through vue-i18n (`web/src/i18n/en.ts` and `pt-BR.ts`). Alert texts sent by
notifications live in `internal/notify/messages.go` and are kept in step with
the UI's.

## CI

GitHub Actions run on every push and pull request:

| Job | Checks |
|---|---|
| Go | build (also for arm64 and armv7), tests with `-race` and coverage, golangci-lint |
| Generated code | `make check-generated` |
| Python SDK | ruff, pytest |
| Web UI | lint, type-check, Vitest with coverage, build |
| Conventional Commits | every commit message and the PR title |

`make ci` runs the same checks locally.

## Commits and releases

Commits and PR titles follow [Conventional Commits](https://www.conventionalcommits.org):

```
feat(map): fold a host's VMs like clients
fix(topology): ignore uplink ports when placing wired clients
docs: explain the plugin manifest
```

PRs are squash-merged, so the PR title becomes the commit on `main`. Scopes
and types are listed in [CONTRIBUTING.md](../CONTRIBUTING.md).

Releases are made by [release-please](https://github.com/googleapis/release-please):

1. Every push to `main` updates a release PR with the next version and the
   changelog, from the commits since the last release (`feat` → minor, `fix`
   → patch, `!` or `BREAKING CHANGE` → major).
2. Merging that PR tags the release (`vX.Y.Z`) and creates the GitHub release.
3. The same workflow builds the Docker image for amd64 and arm64 and pushes
   it to `ghcr.io/riccardoalv/omini` and Docker Hub with the tags `X.Y.Z`,
   `X.Y` and `latest`. The version is stamped into the binary
   (`-X main.version`).

Plugins are released from their own repositories; see
[Publishing](plugins.md#publishing).
