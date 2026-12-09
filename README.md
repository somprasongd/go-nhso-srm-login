# go-nhso-srm-login

Go agent that logs in to the NHSO SRM portal (สปสช.) with a Thai ID card and gives the token
to your web app over WebSocket or socket.io. It runs on Windows, macOS and Linux and does not
need the NHSO SRM Smart Card Single Sign-On program, its license or its DLL.

The card is read with [go-thai-smartcard](https://github.com/somprasongd/go-thai-smartcard)
v6.3.0 as a library, this program only does the NHSO login.

## How it works

Install the agent on the computer connected to the card reader. Your web page connects
directly to that agent, even when the page is hosted on another server.

```mermaid
flowchart LR
    Page[Browser: your web app] -->|PIN| Agent[nhso-srm-login-agent]
    Agent -->|PC/SC, go-thai-smartcard| Card[Thai ID card]
    Agent -->|citizen id, chip number, random| Lk2[linkageproxy.nhso.go.th]
    Agent -->|signature of the card| Lk2
    Agent -->|lk2 token| Portal[srmportal.nhso.go.th]
    Portal -->|access token, refresh token| Agent
    Agent -->|srm-token, to that page only| Page
```

The agent never sends anything to NHSO by itself. When a card is inserted it reads the citizen
id and the name, tells every connected page, and closes the card. It opens the card again only
for a login request, so other programs can use the card in between.

## Warning

**The card is blocked after 3 wrong PINs.** The agent sends the PIN to the card once per
request and answers `pin_wrong` with `tries_left`. Never send the same PIN again automatically,
wait for the user to type it again.

**Not every step is verified with a registered card yet.** The card protocol was recovered
from the NHSO Single Sign-On program, and the PIN block and the envelope give the same result
as the Java implementation of the Hospital-OS module. Reading the card, the chip data, the
applet status and the challenge are tested with a real card. The PIN verification, the
signature of the card and both NHSO servers are not, because the test card is not registered
with NHSO. Test with a registered card and its own PIN before you rely on it.

## Installation

Download the package for your OS from
[Releases](https://github.com/somprasongd/go-nhso-srm-login/releases): an installer for
Windows, a `.deb` and an `.rpm` for Linux, and a `.pkg` for macOS. The agent has no window,
it starts when the user logs in, and its settings are one file that allows the test page
only until you add your web app. See [installation](docs/installation.md) for what the
package does on each OS and how to change the settings.

To run it from the source instead: Go 1.27 or newer, and a PC/SC card reader. Linux needs
the PC/SC service: `sudo apt install build-essential pkg-config libpcsclite-dev pcscd`.

A registered card: the NHSO applet on the card must be activated by สปสช. The agent
reports `activated: false` for a card that is not.

## Build

```sh
go build -o bin/nhso-srm-login-agent ./cmd/agent
```

Windows: `go build -o bin/nhso-srm-login-agent.exe ./cmd/agent`. Linux and macOS need cgo
for PC/SC, so build on that system. `make build-linux`, `make build-mac` and `make build-win`
set the version; `make build-win` builds the windowless binary the installer ships, while
`go build` and `go run` give a window with the log.

## Run

```sh
./bin/nhso-srm-login-agent
./bin/nhso-srm-login-agent --config agent.env --log agent.log
```

`--config` reads the settings from a file with `NAME=value` lines and `--log` also writes
the log to a file: both are what the packages use.

Then open [localhost:9899](http://127.0.0.1:9899) for the test page and insert a card.
The test page is Thai, it shows the card holder and a PIN field.

The agent reads the card holder when the card is inserted and tells every connected page.
A page that is opened while the card is already in the reader does not get it, so ask the
user to insert the card after the page is ready.

The go-thai-smartcard agent keeps the card open from the insert until the card is removed, so
this agent can not open the card for the login while it watches the same reader. Run one of
the two agents on a reader.

### Configurations

| ENV | Default | Description |
| --- | --- | --- |
| **SMC_AGENT_LISTEN** | `127.0.0.1:9899` | Address to serve. `127.0.0.1` is only this computer, `0.0.0.0:9899` serves the network together with `SMC_ALLOWED_ORIGINS`. |
| **SMC_ALLOWED_ORIGINS** | any origin | Comma separated web origins that may connect, such as `https://hospital.example.com,http://127.0.0.1:9899`. The exact scheme, host and port. A request without an Origin header is not from a web page and is always allowed. |
| **SMC_SRM_LK2_BASE** | `https://linkageproxy.nhso.go.th` | The linkage proxy of NHSO. Change it only for a test with a stub. |
| **SMC_SRM_PORTAL_BASE** | `https://srmportal.nhso.go.th` | The SRM portal of NHSO. |
| **SMC_SRM_OPEN_BROWSER** | `true` | Open the SRM portal in the web browser before asking the access token, the same as the NHSO Single Sign-On program does. `false` for a computer without a desktop. |
| **SMC_SRM_TOKEN_FILE** | not write | Write the answer of the SRM Portal to this file as `token.txt` after each login, the Hospital-OS module reads it. |

**Set `SMC_ALLOWED_ORIGINS`.** With the default, every web page that the user opens can connect
to the agent: it can read the citizen id and the name from the card, and it can block the card
by sending a wrong PIN three times. Add the origin of the test page
(`http://127.0.0.1:9899`) when you set it and still want the test page.

## Connect your web app

The page connects with WebSocket, no library is needed. The agent also accepts socket.io v4
clients with the same events.

```html
<p id="srm-status">Waiting for a card…</p>
<input id="srm-pin" type="password" disabled />
<button id="srm-login" onclick="login()" disabled>Login</button>
<script>
  const status = document.getElementById('srm-status');
  const pin = document.getElementById('srm-pin');
  const button = document.getElementById('srm-login');
  let card = null;
  const socket = new WebSocket('ws://127.0.0.1:9899/ws');

  socket.onmessage = ({ data }) => {
    const { event, payload } = JSON.parse(data);
    switch (event) {
      case 'srm-card':
        card = payload;
        status.textContent = payload.activated
          ? `Enter the PIN of ${payload.full_name}`
          : 'This card is not registered with NHSO';
        pin.disabled = button.disabled = !payload.activated;
        break;
      case 'srm-removed':
        card = null;
        pin.disabled = button.disabled = true;
        status.textContent = 'Waiting for a card…';
        break;
      case 'srm-token':
        // send payload.access_token and payload.refresh_token to your server here
        status.textContent = 'Logged in';
        break;
      case 'srm-error':
        // pin_wrong has payload.tries_left: do not send the PIN again by yourself,
        // the card is blocked after 3 wrong PINs
        status.textContent = payload.message;
        break;
    }
  };

  function login() {
    if (card && pin.value) {
      button.disabled = true;
      socket.send(JSON.stringify({ event: 'srm-login', payload: { pin: pin.value } }));
      pin.value = '';
    }
  }
</script>
```

socket.io client:

```javascript
const socket = io('http://127.0.0.1:9899');
socket.on('srm-card', (data) => { /* ... */ });
socket.on('srm-token', (data) => { /* ... */ });
socket.emit('srm-login', { pin: '123456' });
```

`127.0.0.1` is the user's computer, not your web server. For a reader on another computer, use
that agent's address, serve the network and restrict `SMC_ALLOWED_ORIGINS` to your app.

### Events

The agent sends these to every page:

| Event | Payload | When |
| --- | --- | --- |
| `srm-card` | `pid`, `full_name`, `activated`, `reader_name` | A card is inserted and read. `activated` is false when the card is not registered with NHSO. |
| `srm-removed` | `reader_name` | The card is removed. |
| `srm-error` | `message`, `reason` | The card can not be read, or the agent lost the card reader (`agent_error`). |

The page asks for the login with `srm-login` and `{ "pin": "123456" }`. The answer goes to
that page only, because it has the token. A second request of the same page that comes while
its login is still running is answered `busy` and never reaches the card.

| Event | Payload | When |
| --- | --- | --- |
| `srm-token` | `pid`, `full_name`, `access_token`, `refresh_token` | The login is done. The token is for the SRM API, send it to your server yourself. |
| `srm-error` | `message`, `reason`, `tries_left` | The login failed. `tries_left` is only of `pin_wrong`. |

| reason | Meaning |
| --- | --- |
| `no_card` | There is no card in the reader, or the card in the reader is not the card holder that the page was told. |
| `no_pin` | The PIN is empty. |
| `invalid_pin` | The PIN is not 4 to 16 digits, it was not sent to the card. |
| `busy` | Another login is running, from this page or another one. |
| `canceled` | The program that embeds the login canceled it. |
| `pin_wrong` | The PIN is wrong, `tries_left` is the number of the tries left before the card is blocked. |
| `pin_blocked` | The card is blocked, contact สปสช. |
| `pin_rejected` | The card refused the PIN without telling how many tries are left: the PIN may be wrong or the card may be blocked. Do not send the PIN again, check with สปสช. first. |
| `card_not_activated` | The NHSO applet on the card is not activated, the PIN was not sent. |
| `card_not_registered` | NHSO does not know the citizen id with this card, the PIN was not sent. |
| `card_error`, `card_comm_error` | The card answered wrong or was removed. |
| `server_error` | The NHSO server can not be reached or answered with an error. |
| `agent_error` | The agent lost the card reader and starts again. |

If the card is reset while the login waits for the NHSO server, for example by another program
that wants the card, the agent opens the card again, checks that it is the same card holder and
sends the command again. It never does that after the PIN was sent.

## Use in Go

```go
import (
	"github.com/somprasongd/go-nhso-srm-login/pkg/agent"
	"github.com/somprasongd/go-nhso-srm-login/pkg/srm"
	"github.com/somprasongd/go-thai-smartcard/v6/pkg/smc"
)

reader, err := smc.NewTransport() // PC/SC
// ... after WaitCardPresent
card, err := agent.ReadCard(reader, name) // the PIN is not sent
// show card.Identity() and card.Activated(), then ask for the PIN
opts := &srm.Options{Lk2BaseUrl: srm.DefaultLk2BaseUrl, PortalBaseUrl: srm.DefaultPortalBaseUrl}
result, err := card.Login(ctx, []byte(pin), opts)
// result.AccessToken, result.RefreshToken; err is *srm.Error with the Reason
```

`agent.ReadCard` is for a program that watches the readers itself. It holds the card only while
it sends a command, connects it again after a reset and never sends the PIN twice. The program
must not read the card of that reader for other work while `ReadCard` or `Login` runs.
`srm.LoginContext` is the login with any `Channel`, without the reconnect.

The login sends the PIN to the card once and clears it. A result without an error always has
the access token. The message of an error never has a token or a citizen id, so it can be shown
to the user. When an answer of NHSO is not the expected one, the message names its fields
without their values.

`srm.Options` made like above does not open a web browser. Whether the SRM Portal gives the
token without that step is not verified yet.

go-thai-smartcard v6.3.0 is the first release with the `/v6` module path, so it is required as
`github.com/somprasongd/go-thai-smartcard/v6`. Earlier tags, `v6.2.0` back to `v2.0.0`, can not be
required.

## Tests

```sh
go test ./...
```

No reader is needed. With a reader and a card, these read the real card up to the challenge
and never send the PIN:

```sh
SMC_REAL_CARD=1 go test ./pkg/srm -run TestRealCardDryRun -v
```

`SMC_REAL_CARD=1 go test ./pkg/agent -run TestLoginWithRealCard -v` runs the agent and the
web server with the real card and a stub for the NHSO server, and asks for the login twice.
It skips itself when the card is activated, because the login would send the PIN.

## License

Copyright 2026 Somprasong Damyos. Licensed under [Apache-2.0](LICENSE).
