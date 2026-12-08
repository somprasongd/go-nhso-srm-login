# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.2.0] - 2026-12-08

### Added

- Installers for Windows, Debian/Ubuntu, RPM-based Linux and macOS, built by the
  packaging workflow from a release tag. The agent starts when the user logs in
  and reads its settings from one file. The macOS package is for Apple Silicon
  and for Intel.

- `--config` for a file with `NAME=value` lines, `--log` for an agent that runs
  without a window, and `--version`.

- CI that builds, tests, vets and checks the formatting on Linux, macOS and
  Windows.

- `NOTICE` and `THIRD_PARTY_LICENSES.txt`, the licenses shipped with the
  installers.

## [0.1.0] - 2026-12-08

### Added

- Card login agent for the NHSO SRM portal: it reads the Thai ID card with
  go-thai-smartcard, sends the PIN to the card once and gives the access token
  and the refresh token to the web page that asked, over WebSocket or socket.io.

- Thai test page, an allowlist of the web pages that may connect, and the
  optional `token.txt` for the Hospital-OS module.

[unreleased]: https://github.com/somprasongd/go-nhso-srm-login/compare/v0.2.0...HEAD
[0.2.0]: https://github.com/somprasongd/go-nhso-srm-login/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/somprasongd/go-nhso-srm-login/releases/tag/v0.1.0
