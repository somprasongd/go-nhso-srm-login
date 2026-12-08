# Verifying the packages

The packaging workflow attaches four files to a release: the Windows installer, the
`.deb`, the `.rpm` and the macOS `.pkg`. CI builds them; each one still has to be
installed once on a real computer with a card reader. This is the checklist for each.
Record the OS version and the reader for every result.

All of them: after the install the agent answers at http://127.0.0.1:9899 and the page
shows the card holder when a card is inserted. A page from another origin can not connect:
open the test page as `http://localhost:9899` instead of `127.0.0.1` and it gets no card.

## Windows

1. Run `nhso-srm-login-setup-<version>.exe` as an administrator. The task “Start the agent
   at login” is on, and the agent starts at the end of the installer.
2. `tasklist /FI "IMAGENAME eq nhso-srm-login-agent.exe"` lists the agent under the
   account of the user who is logged in, not as SYSTEM or the administrator of the
   installer.
3. Start menu > NHSO SRM Login Agent > Settings (agent.env): Notepad saves
   `%ProgramData%\nhso-srm-login\agent.env` without asking for administrator rights.
4. Stop agent, then Start agent: `%LOCALAPPDATA%\nhso-srm-login\agent.log` has a new line
   `nhso-srm-login-agent <version>`.
5. Log in again: the agent starts by itself (`HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Run`,
   value `NhsoSrmLoginAgent`).
6. Install the next version over it: the settings are kept. Uninstall: the agent is
   stopped, the login entry is gone, the settings file stays.

## Debian / Ubuntu

```sh
sudo apt install ./nhso-srm-login-agent_<version>_amd64.deb
dpkg -L nhso-srm-login-agent   # /usr/bin/nhso-srm-login-agent
                               # /usr/lib/systemd/user/nhso-srm-login.service
                               # /usr/lib/systemd/user/graphical-session.target.wants/nhso-srm-login.service
                               # /etc/nhso-srm-login/agent.env
systemctl --user status nhso-srm-login
journalctl --user -u nhso-srm-login -b
```

1. The unit is active after the next login. In a session that was open during the install,
   `systemctl --user start nhso-srm-login` works at once.
2. The agent runs as the user who is logged in and its log names the reader: pcscd lets it
   in because the session is local.
3. Edit `/etc/nhso-srm-login/agent.env` and run `systemctl --user restart
   nhso-srm-login`: the agent serves with the new settings.
4. Upgrade over an installed version: the edited settings file is kept.

## RPM-based Linux

The same steps with `sudo dnf install ./nhso-srm-login-agent-<version>.x86_64.rpm` and
`rpm -ql nhso-srm-login-agent`.

## macOS

1. Open `nhso-srm-login-agent-<version>.pkg`. The agent starts for the user who is logged
   in: `launchctl print gui/$(id -u)/com.somprasongd.nhso-srm-login`.
2. The log is `~/Library/Logs/nhso-srm-login/agent.log`.
3. `sudo nano "/Library/Application Support/nhso-srm-login/agent.env"`, then
   `launchctl kickstart -k gui/$(id -u)/com.somprasongd.nhso-srm-login`.
4. Log in again: the agent starts by itself.
