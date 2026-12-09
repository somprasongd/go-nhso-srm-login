# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.3.1] - 2026-12-09

### Fixed

- The PIN id was sent in the wrong place of the VERIFY command, so a registered card
  refused the PIN with `6300`. The command is now `80 20 01 00 20`, the same as the NHSO
  program sends it. It has not been tried with a registered card yet.

- `6300` is not reported as a blocked card anymore, because the card does not tell whether
  the PIN is wrong or the card is blocked. The reason is now `pin_rejected`, the PIN must
  not be sent again. A blocked card answers `6983`, which is `pin_blocked`.

## [0.3.0] - 2026-12-08

### Added

- `agent.ReadCard` and `Card.Login`, the login with the card of one reader for a program that
  watches the readers itself. It connects the card again after a reset.
- `srm.LoginContext` and `Agent.LoginContext`, a login that can be canceled.
- `srm.DefaultLk2BaseUrl` and `srm.DefaultPortalBaseUrl`.
- The reasons `invalid_pin` and `canceled`.

### Changed

- The PIN must be 4 to 16 digits, any other text is refused before the card is asked.
- `Agent.Login` runs one login at a time and answers `busy` to the others at once, so two
  pages can not use two tries of the card with the same PIN.
- `srm-error` of `pin_wrong` always has `tries_left`, also when it is 0.

### Fixed

- A JSON answer with a number or a boolean in it no longer fails, and it no longer gives a
  successful login with an empty token.
- An answer of the SRM Portal without an access token, such as an error text, is no longer
  taken as the token.
- The messages of the errors no longer quote the answers of NHSO with a token or a citizen id
  in them, the wrapped errors no longer hold the URL of the request, and the error of the PIN
  verification no longer holds the PIN block.
- A login that the page stopped waiting for no longer continues to get a token.
- The status word `6983` is `pin_blocked`.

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

[unreleased]: https://github.com/somprasongd/go-nhso-srm-login/compare/v0.3.1...HEAD
[0.3.1]: https://github.com/somprasongd/go-nhso-srm-login/compare/v0.3.0...v0.3.1
[0.3.0]: https://github.com/somprasongd/go-nhso-srm-login/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/somprasongd/go-nhso-srm-login/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/somprasongd/go-nhso-srm-login/releases/tag/v0.1.0
