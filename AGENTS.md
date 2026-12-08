# AGENTS.md

Go agent that logs in to the NHSO SRM portal (สปสช.) with a Thai national ID card and gives
the access token to web pages over WebSocket and socket.io. It replaces the NHSO SRM Smart
Card Single Sign-On program: nothing of that program, its license or its DLL is used.

## Setup commands

- Build:        `go build ./...`
- Test:         `go test ./...`
- Race check:   `go test -race ./pkg/agent/ ./pkg/server/` (needs cgo)
- Lint:         `go vet ./...` and `gofmt -l .` (no linter config in the repo)
- Run agent:    `go run ./cmd/agent`, then open http://127.0.0.1:9899 — the window shows the log
- Licenses:     `go run ./tools/third-party-licenses > THIRD_PARTY_LICENSES.txt`

Go 1.27+ per `go.mod`. `make check` is the whole local gate, and `make build-*` and
`make package-*` build what the packaging workflow builds.

## Project layout

- `cmd/agent` — the flags, the log, the web server and the card loop
- `pkg/srm` — the NHSO login: the card protocol, the PIN block, the envelope, the two
  NHSO servers and `token.txt`. The only package that talks to NHSO
- `pkg/apdu` — command APDU constants of the NHSO applet
- `pkg/agent` — watches the readers, reads the card holder when a card is inserted and
  serves one login at a time
- `pkg/server` — WebSocket, socket.io v4 and the bundled test page (embedded)
- `pkg/model` — `Message` and the payloads of the events
- `pkg/util` — environment settings, the config file, the log file, opening a URL
- `tools/third-party-licenses` — writes `THIRD_PARTY_LICENSES.txt`
- `packaging/` — the nfpm config, the systemd user unit, the Inno Setup script and the
  macOS package script; `packaging/VERIFY.md` is the checklist for a package on a real
  computer
- `docs/` — installation

## Architecture constraints

The card is read with go-thai-smartcard (`github.com/somprasongd/go-thai-smartcard/v6`)
as a library, through its `pkg/smc` and `pkg/transport` only. This repository does the
NHSO login: card reading features belong in go-thai-smartcard, not here.

`pkg/srm` talks to a `Channel` and an `Http` interface, never to a reader or to `net/http`
directly, so its tests use a simulated card and a simulated NHSO server.

The agent runs in the login session of the user, not as a system service, because it
opens the SRM portal in the web browser of the user. It holds the card open only while it
sends a command to it, never while it waits for the PIN: a card that is held in a PC/SC
transaction is reset after a few seconds on some computers. A failed command is sent
again after a reconnect only before the PIN was sent.

Every setting is an environment variable, and `--config` reads them from one file. The
settings file of the packages starts with `SMC_ALLOWED_ORIGINS` set to the test page
only: an agent that every web page can reach lets a wrong PIN block the card.

## Code style

- `gofmt` clean, no linter configured — keep it that way
- Doc comments on exported identifiers explain *why* and what breaks, not what the
  signature already says
- Messages that the agent sends to a page are Thai; comments, logs and documentation are
  English
- The Hospital-OS module `module-gnr-nhso-uc-search` has the same card protocol in Java.
  The PIN block and the envelope must give the same bytes in both; the tests share their
  known-answer values

## Testing instructions

- Unit tests: `go test ./...` (standard library `testing`, no assertion library). No
  reader is needed
- Real card, the PIN is never sent: `SMC_REAL_CARD=1 go test ./pkg/srm -run TestRealCardDryRun -v`
  and `SMC_REAL_CARD=1 go test ./pkg/agent -run TestLoginWithRealCard -v`
- Never test the PIN verification and never call the NHSO servers with a real card unless
  the owner of the card asks for it: three wrong PINs block the card
- Add tests alongside the code they cover

## PR & commit conventions

- Branch from `main`; never push work to it directly. The one exception is a release: the
  versioned-changelog commit and its tag are pushed to `main`
- Test CI runs on PRs and main on Linux, macOS and Windows. Keep this local gate before a
  PR, or `make check`:
  `go build ./... && go test ./... && go vet ./... && test -z "$(gofmt -l .)"`,
  plus `go test -race ./pkg/agent/ ./pkg/server/` when you touch them
- Commit messages are short, lowercase and imperative, without conventional-commit
  prefixes — e.g. `add the v6 module path`
- `CHANGELOG.md` follows Keep a Changelog. Add an entry under `[Unreleased]` for
  user-visible changes, then follow the release workflow

## Release workflow

Order matters: **changelog → commit → tag → release**. Tag the commit that already
contains the versioned changelog. The packaging workflow attaches the installers to the
release of a pushed tag. To try the packaging before a release, run the workflow by hand
with a version: it keeps the files as workflow artifacts instead.

### 1. Pick the version

Semantic Versioning, on the API surface and on what a deployment relies on: MAJOR for an
incompatible change or a new default, MINOR for a new capability, PATCH for bug fixes.

### 2. Version the changelog, then commit it

In `CHANGELOG.md`, replace the `[Unreleased]` heading with `## [X.Y.Z] - YYYY-MM-DD`,
leave `[Unreleased]` empty above it, and add the compare link at the bottom. Then verify
and commit, in the repo's own message style:

```sh
make check
git add CHANGELOG.md && git commit -m "update changelog for vX.Y.Z"
```

### 3. Tag the release commit

Confirm that the pushed commit resolves as a module, then use an annotated tag with a
short imperative message:

```sh
go list -m github.com/somprasongd/go-nhso-srm-login@<commit>
git tag -a vX.Y.Z -m "<one-line summary of the release>"
git push origin main && git push origin vX.Y.Z
```

### 4. Publish the release, using the changelog as the body

The changelog section is the release notes:

```sh
awk '/^## \[X.Y.Z\]/{f=1;next} /^## \[/{f=0} f' CHANGELOG.md > /tmp/notes.md
gh release create vX.Y.Z --title "vX.Y.Z" --notes-file /tmp/notes.md
```

Title it with the bare tag. Create the release right after the tag: the packaging
workflow uploads to it.

### 5. Confirm

The release has four files: `nhso-srm-login-setup-<v>.exe`,
`nhso-srm-login-agent_<v>_amd64.deb`, `nhso-srm-login-agent-<v>.x86_64.rpm` and
`nhso-srm-login-agent-<v>.pkg`, and `go get github.com/somprasongd/go-nhso-srm-login@vX.Y.Z`
works. If a release was created under the wrong tag or with the wrong notes, fix it rather
than tagging around it.

## Security

- Never log, print or commit a citizen id, a name read from a card or a token. The tests
  that read a real card print them masked
- The token goes only to the page that asked for the login, and no error message holds the
  URL with the token
- Keep secrets out of the repo. A trace or a log of a real card is personal data
