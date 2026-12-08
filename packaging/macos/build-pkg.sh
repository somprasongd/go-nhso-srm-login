#!/bin/sh
# Build the macOS installer package with pkgbuild, which ships with macOS.
#
#   VERSION=0.2.0 packaging/macos/build-pkg.sh
#
# The package is not signed: there is no Apple Developer certificate in this
# repository. On the first download macOS refuses to open it, and the user has
# to allow it in System Settings > Privacy & Security.

set -e
cd "$(dirname "$0")/../.."

VERSION="${VERSION:-0.0.0}"

rm -rf build/pkgroot
mkdir -p build/pkgroot/usr/local/bin build/pkgroot/usr/local/share/doc/nhso-srm-login \
    build/pkgroot/Library/LaunchAgents
cp LICENSE NOTICE THIRD_PARTY_LICENSES.txt packaging/agent.env build/pkgroot/usr/local/share/doc/nhso-srm-login/

# One agent for Apple Silicon and for Intel: both are built on this Mac, the
# system compiler makes the other processor too, and lipo joins them. cgo is
# on for the other processor by hand: a cross build turns it off by default.
for arch in arm64 amd64; do
    CGO_ENABLED=1 GOARCH=$arch go build -trimpath -ldflags "-s -w -X main.version=$VERSION" \
        -o build/nhso-srm-login-agent.$arch ./cmd/agent
done
lipo -create build/nhso-srm-login-agent.arm64 build/nhso-srm-login-agent.amd64 \
    -output build/pkgroot/usr/local/bin/nhso-srm-login-agent
test "$(build/pkgroot/usr/local/bin/nhso-srm-login-agent --version)" = "$VERSION"
cp packaging/macos/com.somprasongd.nhso-srm-login.plist build/pkgroot/Library/LaunchAgents/

pkgbuild \
    --root build/pkgroot \
    --scripts packaging/macos/scripts \
    --identifier com.somprasongd.nhso-srm-login \
    --version "$VERSION" \
    --install-location / \
    build/nhso-srm-login-agent-$VERSION.pkg

echo "built build/nhso-srm-login-agent-$VERSION.pkg"
