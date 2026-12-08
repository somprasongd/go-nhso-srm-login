[← README](../README.md)

# Installation

## Install a release package

Download the package for your OS from
[Releases](https://github.com/somprasongd/go-nhso-srm-login/releases) and install it on the
computer connected to the card reader.

- **Windows:** run `nhso-srm-login-setup-<version>.exe` with administrator rights and follow
  the installer.
- **macOS:** open `nhso-srm-login-agent-<version>.pkg` and follow the installer.
- **Debian/Ubuntu:** `sudo apt install ./nhso-srm-login-agent_<version>_amd64.deb`
- **RPM-based Linux:** `sudo dnf install ./nhso-srm-login-agent-<version>.x86_64.rpm`

The packages are for 64-bit computers: x64 on Windows and x86_64 on Linux. The macOS
package has the agent for Apple Silicon and for Intel in one file.

The packages are built by the packaging workflow from a release tag. They are not signed:

- **Windows** shows “Windows protected your PC” (SmartScreen): choose *More info* > *Run
  anyway*.
- **macOS** refuses to open the package on the first download: right-click it in Finder and
  choose *Open*, or allow it in System Settings > Privacy & Security.
- **Linux** does not check a signature on a package that is installed by hand.

## What the package does

The agent has no window. It starts when the user logs in and waits for a web page to ask
for a login. It runs in the login session, not as a system service, because it opens the
SRM portal in the web browser of the user.

| | Windows | Debian/Ubuntu, RPM | macOS |
| --- | --- | --- | --- |
| Program | `%ProgramFiles%\nhso-srm-login\nhso-srm-login-agent.exe` | `/usr/bin/nhso-srm-login-agent` | `/usr/local/bin/nhso-srm-login-agent` |
| Settings | `%ProgramData%\nhso-srm-login\agent.env` | `/etc/nhso-srm-login/agent.env` | `/Library/Application Support/nhso-srm-login/agent.env` |
| Log | `%LOCALAPPDATA%\nhso-srm-login\agent.log` | the journal | `~/Library/Logs/nhso-srm-login/agent.log` |
| Starts | at login, for every user | in every desktop session | at login, for every user |
| Stop | Start menu > NHSO SRM Login Agent > Stop agent | `systemctl --user stop nhso-srm-login` | `launchctl bootout gui/$(id -u)/com.somprasongd.nhso-srm-login` |

## Settings

The settings are one file with `NAME=value` lines. Every name is the environment variable
of the [configurations](../README.md#configurations). The file starts with one setting:

```sh
SMC_ALLOWED_ORIGINS=http://127.0.0.1:9899
```

That is the test page of the agent and nothing else: no other web page can connect, read
the card or send a PIN. Add the origin of your web app, then restart the agent:

```sh
SMC_ALLOWED_ORIGINS=https://hospital.example.com,http://127.0.0.1:9899
```

On Windows every user can edit the file: Start menu > NHSO SRM Login Agent > Settings
(agent.env). On Debian, Ubuntu, RPM and macOS the file belongs to the administrator.

## Control the agent

- **Windows** — Start menu > NHSO SRM Login Agent: *Start agent*, *Stop agent*, *Log* and
  *Settings*. After a change to the settings, stop and start the agent. To have it not
  start at login: Settings > Apps > Startup.
- **Linux** — a systemd user unit:

  ```sh
  systemctl --user status nhso-srm-login
  systemctl --user restart nhso-srm-login   # after a change to the settings
  journalctl --user -u nhso-srm-login -b    # the log
  ```

  The unit starts in every desktop session. In a session that was open while the package was
  installed, the agent can be started at once:

  ```sh
  systemctl --user daemon-reload && systemctl --user start nhso-srm-login
  ```

- **macOS** — a LaunchAgent for every user:

  ```sh
  # restart, for example after a change to the settings
  launchctl kickstart -k gui/$(id -u)/com.somprasongd.nhso-srm-login
  ```

  To have it not start at login: System Settings > General > Login Items.

Then open [localhost:9899](http://127.0.0.1:9899) and insert a card.

## Run from source

Requires [Go](https://go.dev/dl/) 1.27 or newer and a reader that PC/SC can see.

```sh
go run ./cmd/agent
```

<http://127.0.0.1:9899>. The window shows the log and Ctrl+C stops the agent. The settings
are environment variables, or the file given with `go run ./cmd/agent --config agent.env`.
`--log <file>` writes the log to a file as well, for an agent that runs without a window.
To ship it as a binary:

```sh
go build -o bin/nhso-srm-login-agent ./cmd/agent

# Windows: the windowless binary the installer ships
make build-win VERSION=<version>
```
