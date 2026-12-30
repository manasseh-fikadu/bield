# Contributing to Bield

Thanks for helping. If you're looking for something to start with, try a [good first issue](https://github.com/manasseh-fikadu/bield/issues?q=is%3Aissue%20is%3Aopen%20label%3A%22good%20first%20issue%22). Questions and early ideas go in [Discussions](https://github.com/manasseh-fikadu/bield/discussions).

## Before you start

- For anything bigger than a small fix, comment on the issue first (or open one), so we agree on the approach before you write code.
- Report security problems privately, as described in the [security policy](SECURITY.md), never in a public issue.
- Be kind to the people you work with here. The [code of conduct](CODE_OF_CONDUCT.md) says what we expect and how to report a problem.

## Set up

You need Go 1.27.3 or newer, Node 22.17 or newer, and [Bun](https://bun.sh). To run `make lint`, you also need [golangci-lint](https://golangci-lint.run/) v2 and [ShellCheck](https://www.shellcheck.net/).

```sh
git clone https://github.com/manasseh-fikadu/bield
cd bield
make dev
```

`make dev` runs the Vite dev server and the Go server, which serves Bield on your tailnet and proxies the web UI to Vite. Open the URL the Go server logs (`bield is running url=...`), not Vite's, so the API sees requests come over the tailnet the way it does in production. The first time, Bield joins your tailnet as a new machine: open <http://127.0.0.1:4700> to log it in. Bield makes whoever logs it in an admin, and only admins get the UI from Vite. If the machine you work on has Tailscale, `BIELD_TAILSCALE=host make dev` uses it instead and skips the login, but then open Bield from another device, since in host mode Bield signs no one in from its own machine. See [docs/tailscale.md](docs/tailscale.md) for both modes.

The Go server doesn't reload on changes, so restart `make dev` after editing Go code.

| Command | What it does |
| --- | --- |
| `make test` | Runs the Go tests with the race detector, the web tests with `bun test`, then `svelte-check` |
| `make lint` | Runs golangci-lint, ShellCheck and Prettier |
| `make build` | Builds `./bield` with the web UI embedded |
| `make demo` | Runs Bield against a made-up tailnet, with the web UI from Vite, so you need no Tailscale (see [docs/demo.md](docs/demo.md)) |
| `make e2e` | Runs the Playwright smoke test against the demo, which needs `make build` first |
| `make site`, `make docs` | Run the landing page on <http://127.0.0.1:4701> and the documentation site on <http://127.0.0.1:4702/docs/>. Run both, and the landing page's Docs link works |
| `make site-demo` | Builds the clickable demo for the landing page (see [docs/demo.md](docs/demo.md)) |
| `make social` | Redraws the picture shown when the site is shared, `site/public/social.png`, from `site/social/card.html` |
| `make screenshots` | Retakes the screenshots in `docs/images` from the demo, which needs `make build` first |
| `make recording` | Films the demo into `docs/images/demo.webp`, the clip at the top of the README, and `demo.mp4`, which needs `make build` and ffmpeg |
| `make perf` | Measures the binary, the pages, the hub and the agent, and compares them with the last saved run. Takes about 12 minutes on a slow VPS (see [docs/benchmark.md](docs/benchmark.md)) |
| `make bench`, `make load` | Measure the store's queries, and Bield with 200 devices and 90 days of history (see [docs/benchmark.md](docs/benchmark.md)) |
| `make types` | Regenerates the web app's API types from `internal/api/types.go` |
| `make help` | Lists every target |

## Writing code

- **Go:** format with `gofmt` and prefer the standard library; a new dependency needs a reason. `.golangci.yml` sets the linters. If you have to silence one, say which and why: `//nolint:gosec // reason`.
- **Web:** use Svelte 5 runes and SvelteKit 3 only. SvelteKit 3 changed a lot, and most examples online are for version 2, so check [CLAUDE.md](CLAUDE.md) for the old patterns and their replacements. Run `bun run format` in `web/` before committing.
- **Web UI:** build pages from the components in `web/src/lib/ui` and the charts in `web/src/lib/charts`, which `make dev` shows together at `/design`. Pages read live data from `live` in `web/src/lib/live.svelte.ts`, and send changes with `mutate` from `web/src/lib/api/client.ts`, which shows any error as a toast. A page only admins can open gets `adminOnly` in `web/src/lib/shell/nav.ts`.
- **API routes:** register each route in `routes` in `internal/api/api.go` with the role it needs. A route that reads says whether it's for `anyone`, `viewers` or `admins`, and a route that changes something is always for admins. `TestRoutes` checks every route against that. Viewers never get logs, files or secrets, so a route that returns those is for admins, and a response field that can carry a secret, such as an environment variable or a command line, gets the tag `bield:"secret"`. The API leaves it empty for everyone but admins, so handlers don't check who's asking. In the web app, wrap admin-only controls in `AdminOnly`.
- **API types:** change `internal/api/types.go` and run `make types`. Never edit `web/src/lib/api/types.ts` by hand.
- **Database:** to change the schema, add the next numbered file to `internal/store/migrations`, such as `0002_add_device_notes.sql`. On startup, Bield copies the database to `bield.db.bak` and runs the new files in one transaction, so a failed upgrade leaves the database as it was. If a file goes through the history, which can take minutes, put a line such as `-- step: Converting the history of metrics` before each of its slow statements, and people see that while it runs. Never edit or renumber a migration once it's merged; add another one. A new table that keeps history also needs a line in `retention` in `internal/store/prune.go`, so its old rows get deleted. A history that gets long (metrics and pings are kept for up to 90 days) is summed up into buckets, as `internal/store/rollup.go` does.
- **Docs:** a pull request that adds or changes a flag, an environment variable or a setting also updates [docs/configuration.md](docs/configuration.md) or [docs/settings.md](docs/settings.md), so every one stays documented. The screenshots in `docs/images` are from the demo, and `make screenshots` retakes them when a page changes enough to show. `make recording` does the same for the clip, whose steps are in `web/screenshots/recording.spec.ts`.
- **Site:** `site/` is the landing page, a static Vite page, and `site/docs-site/` is the documentation site, Astro Starlight reading `docs/` in place, so GitHub and the site show the same files. A page needs no front matter: its title is its first heading and its description its first paragraph. Link pages to each other as files (`tailscale.md#https`), to pictures as `images/overview.png` and to the rest of the repository as `../SECURITY.md`, as GitHub resolves them, and the site rewrites them. `> [!NOTE]` blocks work too. The sidebar is `docs/README.md`, so a new page has to be listed there, or the build fails. `cd site && bun run build` builds both, the docs into `site/build/docs`, and writes `sitemap.xml` and `robots.txt`. `bun run links` then checks that every link inside the site lands on a page and a heading, and `bun run links:external` requests the links to other sites, which the weekly `Links` workflow does. The built pages must work under a path as well as at a domain's root, so set `BIELD_SITE_URL` to where the site is served (`https://example.test/bield/`) to try that. Run `bun run format` in `site/` and in `site/docs-site/` before committing.
- **Changelog:** a pull request that someone using Bield would notice adds a line to [CHANGELOG.md](CHANGELOG.md) under Unreleased, under Added, Changed, Fixed, Security or Removed, in the words you'd tell a user in. Whoever cuts a release renames Unreleased to the version and its date (`## 0.1.2 - 2026-11-20`) and starts a new Unreleased above it. The landing page's "What's new" section is made from the latest three releases in that file when the site is built, and a heading without a date, or a change outside a `###` heading, fails the build.
- **Agent:** `agent/` has to run on macOS's bash 3.2 and with any POSIX awk, using only `curl` and standard system tools.

## Tests

- Put tests in a `_test.go` file next to the code they test, as table tests with a `name` for each case. Test through the package's exported API (`package foo_test`) where you can, and call `t.Parallel()` unless a test shares state.
- Unit tests never reach a real tailnet, SSH server or outside network. For HTTP, use `httptest.NewRecorder`, or `httptest.NewTestServer`, which runs on an in-memory network.
- **Time:** don't add a clock interface. Code calls `time.Now`, timers and tickers directly, and a test that depends on time runs inside `synctest.Test` from `testing/synctest`. That gives the test a fake clock that jumps ahead whenever every goroutine is blocked, so a test of a 5-minute alert window takes microseconds.
- **Tailscale and SSH:** code that needs them takes a small interface instead of the real client. The package that wraps the real client also ships a fake, in a test package named the way the standard library names `httptest` and `fstest` (for example `internal/tailnet/tailnettest`). Collector and alert tests run against these fakes. Fakes block on channels rather than sockets, so they work inside `synctest`.
- **The command line's output:** `TestGolden` in `internal/cli` compares what the commands print, as tables and as `--json`, with the files in `internal/cli/testdata/golden`, with times and IDs masked. Scripts and AI agents read that output, so a change to it should be on purpose: run `go test ./internal/cli -run TestGolden -update`, read the diff, and commit the files with the change.
- **Web:** keep logic that doesn't need the page, such as formatting or chart geometry, in plain `.ts` modules, and test it in a `.test.ts` file next to it with `bun test`, as table tests with `test.each`.
- Tests that need a real tailnet or SSH server go in files tagged `//go:build integration`, and run with `go test -tags integration ./...`. CI doesn't run them.

## Commits and pull requests

- Write commit subjects as [Conventional Commits](https://www.conventionalcommits.org/) without a scope, for example `feat: add disk alerts` or `fix: keep the terminal open on resize`.
- Sign off every commit (see below).
- Keep each pull request to one issue, and link it with `Closes #123`. Give the pull request a Conventional Commits title too, because a squash merge turns it into the commit subject.
- Run `make test` and `make lint` before you push. CI runs both on every pull request, along with govulncheck, a build of the binary and a check that every commit is signed off.

## Releases

Pull requests go to `main`, and a release is a tag on it. There's no release branch.

A release with new features, such as 0.13.0, is a candidate first. Aim for one about every two weeks. A release with only small fixes, such as 0.12.1, can skip the candidate.

1. When `main` is green, tag a candidate. Leave the changes under Unreleased in `CHANGELOG.md`:

   ```sh
   git tag v0.13.0-rc.1
   git push origin v0.13.0-rc.1
   ```

2. Run it on a real tailnet for 2 or 3 days. Fixes go to `main` as usual, and then `-rc.2` if they need another try.
3. Open a `chore: prepare v0.13.0` pull request that renames Unreleased in `CHANGELOG.md` and rewrites `release.header` in `.goreleaser.yaml`. Merge it only when you're about to release, because the website's changelog page is published from `main`.
4. When `main` is green again, tag that commit `v0.13.0` and push the tag.

Only admins of the repository can push a `v*` tag.

The [Release workflow](.github/workflows/release.yml) then runs GoReleaser (`.goreleaser.yaml`), which builds the web app and the binary for Linux and macOS on amd64 and arm64, publishes the archives, `checksums.txt` and a changelog as a GitHub release, and pushes the Docker image to `ghcr.io/manasseh-fikadu/bield`. A tag with a suffix, such as `v0.13.0-rc.1`, is a pre-release: it gets short notes of its own, it doesn't move the image's `latest` tag, and Bield doesn't offer it as an update.

The changelog is made from the commit subjects since the last release that isn't a candidate, grouped as features (`feat:`), fixes (`fix:`) and performance (`perf:`), then the rest. `docs:`, `test:`, `chore:`, `ci:` and `style:` commits are left out, so write a subject that makes sense to someone who only reads the changelog.

The `Release build` job in CI runs the same GoReleaser build without publishing, and starts the image it makes, so a change that breaks the release fails the pull request. To do the same on your machine, install [GoReleaser](https://goreleaser.com/install/), Docker and Bun, and run:

```sh
goreleaser release --snapshot --clean --skip=publish
```

Everything lands in `dist/`, and the images stay in your local Docker. `GORELEASER_VERSION` is pinned by hand in `ci.yml` and `release.yml`, so change it in both. The first time a tag pushes the image, check on GitHub that the package is public (the repository's *Packages*, then *Package settings*), or no one can pull it. `install.sh` builds the archive names from `uname`, so change the `name_template` in `.goreleaser.yaml` and the script together.

### bield-desktop

`bield-desktop`, the program that sends a Linux desktop as video (`cmd/bield-desktop` and `internal/screen`), has releases of its own, since it needs x264 and changes less often than Bield. `make test-desktop` runs its tests in Docker, and `make desktop-agent` builds it for your processor into `dist-desktop`. To try a build of your own, point `BIELD_DESKTOP_RELEASE` at a file like `internal/desktop/release.json` that lists it.

After a change to it is on `main`:

1. Tag that commit `desktop-v1.0.0`, with the next version, and push the tag. The [workflow](.github/workflows/desktop.yml) builds it for amd64 and arm64 and publishes the release.
2. Run `make desktop-pin`, which writes the version and its SHA-256s to `internal/desktop/release.json`, and commit that in a pull request. The next release of Bield installs it, and offers the update on machines that have an older one.

A Bield only uses the version it pins, so the two never have to speak to an older one.

## Sign your work

Bield uses the [Developer Certificate of Origin](https://developercertificate.org/) (DCO). The `Signed-off-by` line on a commit certifies that you wrote the change, or otherwise have the right to submit it under the project's licenses. Add it with `-s`:

```sh
git commit -s -m "fix: keep the terminal open on resize"
```

The line uses the name and email in your git config. If you forgot it, `git commit --amend -s` signs off your last commit, and `git rebase --signoff main` signs off every commit on your branch.

## License

Your contributions are licensed the same way as the files you change: [AGPL-3.0](LICENSE) for everything outside `agent/`, and [MIT](agent/LICENSE) for `agent/`.
