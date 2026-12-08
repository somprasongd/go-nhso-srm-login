VERSION ?= dev

dev:
	go run ./cmd/agent

test:
	go test ./...

vet:
	go vet ./...

fmt-check:
	test -z "$(gofmt -l .)"

# The whole local gate. Run it before opening a PR.
check:
	go build ./... && go test ./... && go vet ./... && test -z "$(gofmt -l .)"

# Linux and macOS need cgo for PC/SC, so build on that system.
build-linux:
	go build -trimpath -ldflags "-X main.version=$(VERSION)" -o ./bin/nhso-srm-login-agent.linux-amd64 ./cmd/agent

# A Mac builds both of its processors. cgo stays on for the other one: a cross
# build turns it off by default, and PC/SC needs it.
build-mac:
	CGO_ENABLED=1 GOARCH=amd64 go build -trimpath -ldflags "-X main.version=$(VERSION)" -o ./bin/nhso-srm-login-agent.darwin-amd64 ./cmd/agent
	CGO_ENABLED=1 GOARCH=arm64 go build -trimpath -ldflags "-X main.version=$(VERSION)" -o ./bin/nhso-srm-login-agent.darwin-arm64 ./cmd/agent

# The same windowless binary the installer ships. For a window with the log,
# run go run ./cmd/agent.
build-win:
	go build -trimpath -ldflags "-H=windowsgui -X main.version=$(VERSION)" -o ./bin/nhso-srm-login-agent.windows-amd64.exe ./cmd/agent

# The .deb/.rpm/.pkg are built by the packaging workflow on a release tag, and
# locally by these targets on that system. VERSION is the version without the v,
# e.g. `make package-deb VERSION=0.2.0`. The Windows installer needs Inno Setup
# (https://jrsoftware.org/isinfo.php): ISCC /DAppVersion=<version> packaging\windows\installer.iss
package-deb: build-linux
	NFPM_VERSION=$(VERSION) nfpm package -p deb -f packaging/nfpm.yaml -t ./dist/nhso-srm-login-agent_$(VERSION)_amd64.deb

package-rpm: build-linux
	NFPM_VERSION=$(VERSION) nfpm package -p rpm -f packaging/nfpm.yaml -t ./dist/nhso-srm-login-agent-$(VERSION).x86_64.rpm

package-mac:
	VERSION=$(VERSION) packaging/macos/build-pkg.sh
