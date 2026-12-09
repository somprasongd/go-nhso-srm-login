package srm

import (
	"bytes"
	"crypto/des"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

var (
	testAtr, _ = hex.DecodeString("3b799600005448204e4944203138")
	testChipNo = "0123456789abcdef"
	testToken  = "access-token=ACCESS\nrefresh-token=REFRESH\n"
	testRandom = randomHex(32)
	// the citizen id and the name are read from the card by go-thai-smartcard
	testIdentity = Identity{Pid: "1234567890123", FullName: "นายสมชาย ใจดี"}

	// the same values are in the test of the Hospital-OS module, both must give the same result
	knownPinBlock = "562c7eeca5dbce01ac47487d49c315d98408455aa41db74ea9397977a76f9c68"
	knownEnvelope = "5341534d000100600e3b799600005448204e49442031382d9f7f2a090c0f1215181b1e2124" +
		"0123456789abcdef3f4245484b4e5154575a5d606366696c6f7275787b7e8184010120" +
		"dcd5cec7c0b9b2aba49d968f88817a736c655e575049423b342d261f18110a03"
)

// command headers, 5 bytes
const (
	selectCardManager   = "00a4040000"
	selectNhsoAppletCmd = "00a4040008"
	readCplcHeader      = "80ca9f7f00"
	readAdmHeader       = "8000000000"
	readChallengeCmd    = "80b4000000"
	verifyHeader        = "8020010020"
	match32BytesHeader  = "8054000026"
)

func TestLoginSuccess(t *testing.T) {
	card := newSimCard()
	server := &fakeServer{}
	pin := []byte("123456")

	result, err := Login(card, testAtr, testIdentity, pin, testOptions(server))

	if err != nil {
		t.Fatalf("login error %v, commands %v", err, card.log)
	}
	if result.Pid != testIdentity.Pid || result.FullName != testIdentity.FullName {
		t.Errorf("got identity %+v", result)
	}
	if result.AccessToken != "ACCESS" || result.RefreshToken != "REFRESH" || result.Raw != testToken {
		t.Errorf("got token %v, want %q", result, testToken)
	}
	if result.TokenFile != "" {
		t.Errorf("token file = %q, want not write", result.TokenFile)
	}
	if card.verifyCount != 1 {
		t.Errorf("verify called %d times, want 1", card.verifyCount)
	}
	for i, c := range pin {
		if c != 0 {
			t.Fatalf("pin byte %d was not cleared", i)
		}
	}

	// the card must give the new challenge and the PIN is sent only once
	wantCommands := []string{selectCardManager, readCplcHeader,
		selectNhsoAppletCmd, readAdmHeader, readChallengeCmd, verifyHeader, match32BytesHeader,
		selectCardManager, readCplcHeader}
	if got := headers(card.log); !equalStrings(got, wantCommands) {
		t.Errorf("commands = %v, want %v", got, wantCommands)
	}
	wantRequests := []string{
		`POST https://lk2.example/api/center/login/ {"loginType":1,"personalID":1234567890123,"chipNo":"` + testChipNo + `"}`,
		`POST https://lk2.example/api/center/login/confirm {"loginType":1,"personalID":1234567890123,"officeID":154,"random":"` + testRandom + `","envelope":"` + knownEnvelope + `"}`,
		`GET https://portal.example/api/scard/access-token?pid=1234567890123&lk2_token=LK2-TOKEN`,
	}
	if got := server.requests; !equalStrings(got, wantRequests) {
		t.Errorf("requests:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(wantRequests, "\n"))
	}
	if len(server.opened) != 0 {
		t.Errorf("the browser was opened %v, want not open", server.opened)
	}
}

func TestEnvelopeKnownValue(t *testing.T) {
	card := newSimCard()
	cryptogram := reverse(decodeHex(testRandom))

	got, err := buildEnvelope(testAtr, card.cplc(), cryptogram)

	if err != nil || got != knownEnvelope {
		t.Errorf("envelope = %s (%v), want %s", got, err, knownEnvelope)
	}
	if _, err := buildEnvelope(testAtr, card.cplc(), make([]byte, 256)); ReasonOf(err) != ReasonServer {
		t.Errorf("too long cryptogram error = %v, want %s", err, ReasonServer)
	}
}

func TestLoginCardAnswersWrongLeAndSplitData(t *testing.T) {
	card := newSimCard()
	card.split = true
	server := &fakeServer{}

	result, err := Login(card, testAtr, testIdentity, []byte("123456"), testOptions(server))

	if err != nil {
		t.Fatalf("login error %v, commands %v", err, card.log)
	}
	if result.Raw != testToken {
		t.Errorf("got %q, want %q", result.Raw, testToken)
	}
	// the command must be sent again with the Le that the card wants and GET RESPONSE must be called
	log := card.log
	for _, pair := range [][2]string{{"80b4000000", "80b4000020"}, {"80ca9f7f00", "80ca9f7f2d"},
		{"8000000000", "8000000008"}, {"00a4040000", "00a4040002"}} {
		if indexOf(log, pair[1]) <= indexOf(log, pair[0]) {
			t.Errorf("%s must be sent after %s, log %v", pair[1], pair[0], log)
		}
	}
	if indexOf(log, "00c0000004") < 0 || indexOf(log, "00c0000006") < 0 {
		t.Errorf("GET RESPONSE was not called, log %v", log)
	}
}

func TestWrongPinIsSentOnceAndStops(t *testing.T) {
	tests := []struct {
		name      string
		triesLeft int
		wantLeft  int
	}{
		{"still has tries", 3, 2},
		{"last try", 1, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			card := newSimCard()
			card.pin = "654321"
			card.triesLeft = tt.triesLeft
			server := &fakeServer{}
			pin := []byte("123456")

			_, err := Login(card, testAtr, testIdentity, pin, testOptions(server))

			var e *Error
			if !errors.As(err, &e) || e.Reason != ReasonPinWrong || e.TriesLeft != tt.wantLeft {
				t.Fatalf("error = %v (%+v), want %s with %d tries left", err, e, ReasonPinWrong, tt.wantLeft)
			}
			if e.Error() != "PIN ไม่ถูกต้อง" {
				t.Errorf("message = %q", e.Error())
			}
			if card.verifyCount != 1 {
				t.Errorf("verify called %d times, want 1", card.verifyCount)
			}
			// must not ask the token after the wrong PIN
			if len(server.requests) != 1 || !strings.Contains(server.requests[0], "/api/center/login/ {") {
				t.Errorf("requests = %v, want only the login request", server.requests)
			}
			for i, c := range pin {
				if c != 0 {
					t.Fatalf("pin byte %d was not cleared", i)
				}
			}
		})
	}
}

func TestPinBlocked(t *testing.T) {
	card := newSimCard()
	card.triesLeft = 0

	_, err := Login(card, testAtr, testIdentity, []byte("123456"), testOptions(&fakeServer{}))

	if ReasonOf(err) != ReasonPinBlocked {
		t.Errorf("error = %v, want %s", err, ReasonPinBlocked)
	}
	if card.verifyCount != 1 {
		t.Errorf("verify called %d times, want 1", card.verifyCount)
	}
}

// 6300 does not tell whether the PIN is wrong or the card is blocked, so the card is not reported as blocked
func TestPinRejectedWithoutTheTriesLeft(t *testing.T) {
	card := newSimCard()
	card.rejectWithoutCount = true

	_, err := Login(card, testAtr, testIdentity, []byte("123456"), testOptions(&fakeServer{}))

	if ReasonOf(err) != ReasonPinRejected {
		t.Errorf("error = %v, want %s", err, ReasonPinRejected)
	}
	if card.verifyCount != 1 {
		t.Errorf("verify called %d times, want 1", card.verifyCount)
	}
}

// A registered card answered 6300 to 80 20 00 01: the NHSO program sends the PIN id in P1 and 0 in P2.
func TestVerifyCommand(t *testing.T) {
	card := newSimCard()
	if _, err := Login(card, testAtr, testIdentity, []byte("123456"), testOptions(&fakeServer{})); err != nil {
		t.Fatalf("login error %v", err)
	}

	want, err := referencePinBlock([]byte("123456"), card.lastChallenge)
	if err != nil {
		t.Fatal(err)
	}
	wantCommand := verifyHeader + hex.EncodeToString(want)
	found := false
	for _, cmd := range card.log {
		if strings.HasPrefix(cmd, "8020") {
			found = true
			if cmd != wantCommand {
				t.Errorf("verify command = %s, want %s", cmd, wantCommand)
			}
		}
	}
	if !found {
		t.Errorf("no verify command in %v", card.log)
	}
}

func TestSecondAttemptUsesNewChallenge(t *testing.T) {
	card := newSimCard()
	server := &fakeServer{}
	opts := testOptions(server)

	if _, err := Login(card, testAtr, testIdentity, []byte("000000"), opts); ReasonOf(err) != ReasonPinWrong {
		t.Fatalf("first login error = %v, want %s", err, ReasonPinWrong)
	}
	result, err := Login(card, testAtr, testIdentity, []byte("123456"), opts)

	if err != nil {
		t.Fatalf("second login error %v", err)
	}
	if card.verifyCount != 2 || card.challengeCount != 2 {
		t.Errorf("verify %d challenge %d, want 2 and 2", card.verifyCount, card.challengeCount)
	}
	if result.Raw != testToken {
		t.Errorf("got %q", result.Raw)
	}
}

func TestLoginErrors(t *testing.T) {
	tests := []struct {
		name     string
		prepare  func(card *simCard, server *fakeServer)
		identity Identity
		want     Reason
		verifies int
		requests int
	}{
		{"bad citizen id", func(card *simCard, server *fakeServer) {}, Identity{Pid: "12345"},
			ReasonCard, 0, 0},
		{"not activated stops before the PIN", func(card *simCard, server *fakeServer) { card.activated = false },
			testIdentity, ReasonNotActivated, 0, 1},
		{"unregistered card", func(card *simCard, server *fakeServer) { server.loginStatus = 404 },
			testIdentity, ReasonNotRegistered, 0, 1},
		{"missing NHSO applet", func(card *simCard, server *fakeServer) { card.noNhsoApplet = true },
			testIdentity, ReasonNotActivated, 0, 1},
		// when select the NHSO applet but the card answers the previous applet, the applet is missing
		{"card answers the previous applet", func(card *simCard, server *fakeServer) { card.staleSelect = true },
			testIdentity, ReasonNotActivated, 0, 1},
		{"card removed when read the challenge", func(card *simCard, server *fakeServer) { card.removedIns = 0xB4 },
			testIdentity, ReasonTransport, 0, 1},
		// the chip number is needed before ask the server, so the server is not called
		{"card removed when read the chip data", func(card *simCard, server *fakeServer) { card.removedIns = 0xCA },
			testIdentity, ReasonTransport, 0, 0},
		{"confirm server error", func(card *simCard, server *fakeServer) { server.confirmStatus = 500 },
			testIdentity, ReasonServer, 1, 2},
		{"empty token from the server", func(card *simCard, server *fakeServer) { server.emptyToken = true },
			testIdentity, ReasonServer, 1, 2},
		{"portal not ready", func(card *simCard, server *fakeServer) { server.tokenPending = 1 },
			testIdentity, ReasonServer, 1, 3},
		{"server unreachable", func(card *simCard, server *fakeServer) { server.unreachable = true },
			testIdentity, ReasonServer, 0, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			card := newSimCard()
			server := &fakeServer{}
			tt.prepare(card, server)

			_, err := Login(card, testAtr, tt.identity, []byte("123456"), testOptions(server))

			if ReasonOf(err) != tt.want {
				t.Errorf("error = %v (%+v), want %s", err, err, tt.want)
			}
			if card.verifyCount != tt.verifies {
				t.Errorf("verify called %d times, want %d", card.verifyCount, tt.verifies)
			}
			if len(server.requests) != tt.requests {
				t.Errorf("requests = %d %v, want %d", len(server.requests), server.requests, tt.requests)
			}
		})
	}
}

func TestPortalErrorDetails(t *testing.T) {
	card := newSimCard()
	server := &fakeServer{}
	server.confirmStatus = 500

	_, err := Login(card, testAtr, testIdentity, []byte("123456"), testOptions(server))

	var e *Error
	if !errors.As(err, &e) || e.StatusCode != 500 || !strings.Contains(e.Error(), "500") {
		t.Errorf("error = %v (%+v), want status 500 in it", err, e)
	}

	server = &fakeServer{}
	server.unreachable = true
	_, err = Login(card, testAtr, testIdentity, []byte("123456"), testOptions(server))
	if errors.As(err, &e) && strings.Contains(e.Error(), "lk2.example") {
		t.Errorf("the message has the url, it may have the token: %q", e.Error())
	}
}

func TestOldCardUsesOtherChallengeCommand(t *testing.T) {
	card := newSimCard()
	card.oldChallenge = true

	if _, err := Login(card, testAtr, testIdentity, []byte("123456"), testOptions(&fakeServer{})); err != nil {
		t.Fatalf("login error %v", err)
	}
	log := card.log
	if indexOf(log, "8084000000") <= indexOf(log, "80b4000000") {
		t.Errorf("80 84 must be sent after 80 B4, log %v", log)
	}
}

func TestLoginOpensBrowserAndAsksAgain(t *testing.T) {
	card := newSimCard()
	server := &fakeServer{}
	server.tokenPending = 2
	opts := testOptions(server)
	opts.OpenBrowser = true
	opts.portalWait = time.Millisecond
	opts.retryDelay = time.Millisecond

	result, err := Login(card, testAtr, testIdentity, []byte("123456"), opts)

	if err != nil {
		t.Fatalf("login error %v", err)
	}
	if result.Raw != testToken {
		t.Errorf("got %q", result.Raw)
	}
	if len(server.opened) != 1 || !strings.HasPrefix(server.opened[0], "https://portal.example/api/scard/authen?client_id=srm-portal&") ||
		!strings.Contains(server.opened[0], "lk2_token=LK2-TOKEN&pid=1234567890123") {
		t.Errorf("opened = %v", server.opened)
	}
	gets := 0
	for _, r := range server.requests {
		if strings.HasPrefix(r, "GET ") {
			gets++
		}
	}
	if gets != 3 {
		t.Errorf("asked the access token %d times, want 3", gets)
	}
}

func TestLoginWritesTokenFile(t *testing.T) {
	card := newSimCard()
	path := filepath.Join(t.TempDir(), "token", "token.txt")
	opts := testOptions(&fakeServer{})
	opts.TokenFile = path

	result, err := Login(card, testAtr, testIdentity, []byte("123456"), opts)

	if err != nil {
		t.Fatalf("login error %v", err)
	}
	if result.TokenFile != path {
		t.Errorf("token file = %q, want %q", result.TokenFile, path)
	}
	content, err := os.ReadFile(path)
	if err != nil || string(content) != testToken {
		t.Errorf("file = %q %v, want %q", content, err, testToken)
	}

	// the old file is replaced and the login is still success when the file can not be written
	opts.TokenFile = filepath.Join(path, "nested", "token.txt")
	result, err = Login(card, testAtr, testIdentity, []byte("123456"), opts)
	if result == nil || result.Raw != testToken || ReasonOf(err) != ReasonTokenFile {
		t.Errorf("got result %v error %v, want the result with %s", result, err, ReasonTokenFile)
	}
}

func TestIsActivated(t *testing.T) {
	card := newSimCard()
	if activated, err := IsActivated(card); err != nil || !activated {
		t.Errorf("activated = %v %v, want true", activated, err)
	}

	card = newSimCard()
	card.activated = false
	if activated, err := IsActivated(card); err != nil || activated {
		t.Errorf("activated = %v %v, want false", activated, err)
	}

	card = newSimCard()
	card.noNhsoApplet = true
	if activated, err := IsActivated(card); err != nil || activated {
		t.Errorf("missing applet activated = %v %v, want false without error", activated, err)
	}

	// the card was removed is not the same as not activated
	card = newSimCard()
	card.removedIns = 0x00
	if activated, err := IsActivated(card); err == nil || activated {
		t.Errorf("card removed activated = %v %v, want the error", activated, err)
	}
}

func TestChannelKeepsItsOwnError(t *testing.T) {
	// the agent wraps the card to connect it again after a reset, its error must not become the
	// generic error of the communication
	own := &Error{Reason: ReasonCard, Message: "บัตรในเครื่องอ่านไม่ใช่ใบเดิม"}
	card := &errorCard{err: own}

	_, err := ReadCplc(card)
	if err != own {
		t.Errorf("ReadCplc error = %v, want the error of the channel", err)
	}

	card.err = errors.New("SCARD_W_REMOVED_CARD")
	if _, err := ReadCplc(card); ReasonOf(err) != ReasonTransport {
		t.Errorf("other error = %v, want %s", err, ReasonTransport)
	}

	// the same for the applet status: only the wrong answer of the applet means not activated,
	// the error of the channel must reach the caller
	card.err = &Error{Reason: ReasonNoCard, Message: "บัตรในเครื่องอ่านไม่ใช่ใบเดิม"}
	if activated, err := IsActivated(card); activated || err != card.err {
		t.Errorf("IsActivated = %v %v, want the error of the channel", activated, err)
	}
	card.err = errors.New("SCARD_W_RESET_CARD")
	if activated, err := IsActivated(card); activated || ReasonOf(err) != ReasonTransport {
		t.Errorf("IsActivated = %v %v, want the error of the transport", activated, err)
	}
}

// errorCard is the card that can not be talked to.
type errorCard struct {
	err error
}

func (c *errorCard) Transmit([]byte) ([]byte, error) {
	return nil, c.err
}

func TestMatchSplitsLongRandom(t *testing.T) {
	card := newSimCard()
	card.pinVerified = true
	random := make([]byte, 400)
	for i := range random {
		random[i] = byte(i)
	}

	cryptogram, err := match(card, random)

	if err != nil {
		t.Fatalf("match error %v", err)
	}
	// the signature of the sim card is the reversed chunk
	want := bytes.NewBuffer(nil)
	for _, chunk := range [][]byte{random[0:160], random[160:320], random[320:400]} {
		want.Write(reverse(chunk))
	}
	if !bytes.Equal(cryptogram, want.Bytes()) {
		t.Errorf("cryptogram = %x, want %x", cryptogram, want.Bytes())
	}
	sizes := []int{160, 160, 80}
	if len(card.matchChunks) != len(sizes) {
		t.Fatalf("chunks = %d, want %d", len(card.matchChunks), len(sizes))
	}
	for i, request := range card.matchChunks {
		last := byte(0)
		if i == len(sizes)-1 {
			last = 1
		}
		wantHeader := []byte{1, 0, byte(i), last, byte(sizes[i] >> 8), byte(sizes[i])}
		if !bytes.Equal(request[:6], wantHeader) {
			t.Errorf("chunk %d header = %x, want %x", i, request[:6], wantHeader)
		}
		if !bytes.Equal(request[6:], random[160*i:160*i+sizes[i]]) {
			t.Errorf("chunk %d data is wrong", i)
		}
	}

	card = newSimCard()
	card.pinVerified = true
	card.badMatchHeader = true
	if _, err := match(card, make([]byte, 32)); ReasonOf(err) != ReasonCard {
		t.Errorf("bad header error = %v, want %s", err, ReasonCard)
	}
}

func TestPinBlock(t *testing.T) {
	challenges := [][]byte{
		{0x00, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0a, 0x0b, 0x0c, 0x0d, 0x0e, 0x0f,
			0x10, 0x11, 0x12, 0x13, 0x14, 0x15, 0x16, 0x17, 0x18, 0x19, 0x1a, 0x1b, 0x1c, 0x1d, 0x1e, 0x1f},
		bytes.Repeat([]byte{0xFF}, 32),
		make([]byte, 32),
		make([]byte, 20),
	}
	for _, pin := range []string{"123456", "0000", "12345678", "1"} {
		for _, challenge := range challenges {
			got, err := PinBlock([]byte(pin), challenge)
			if err != nil {
				t.Fatalf("PinBlock error %v", err)
			}
			if reference, err := referencePinBlock([]byte(pin), challenge); err != nil || !bytes.Equal(got, reference) {
				t.Errorf("PinBlock(%q) = %x, reference = %x %v", pin, got, reference, err)
			}
		}
	}

	got, err := PinBlock([]byte("123456"), challenges[0])
	if hex.EncodeToString(got) != knownPinBlock || err != nil {
		t.Errorf("PinBlock = %x %v, want %s", got, err, knownPinBlock)
	}
	if _, err := PinBlock(nil, challenges[0]); err == nil {
		t.Error("empty PIN must be an error")
	}
}

func TestDecodeHex(t *testing.T) {
	if got := hex.EncodeToString(decodeHex("A1B2C3")); got != "a1b2c3" {
		t.Errorf("decodeHex = %s", got)
	}
	// the character that is not a hex digit is 0 and the odd character at the end is ignored
	if got := hex.EncodeToString(decodeHex("ZZab0X")); got != "00ab00" {
		t.Errorf("decodeHex = %s, want 00ab00", got)
	}
}

func TestParseToken(t *testing.T) {
	tests := []struct {
		raw, accessToken, refreshToken string
	}{
		{"access-token=ACCESS\nrefresh-token=REFRESH\n", "ACCESS", "REFRESH"},
		{"access-token=ACCESS&refresh-token=REFRESH", "ACCESS", "REFRESH"},
		{`{"access_token":"ACCESS","refresh_token":"REFRESH"}`, "ACCESS", "REFRESH"},
		{`{ "accessToken": "ACCESS", "refreshToken": "REFRESH" }`, "ACCESS", "REFRESH"},
		{"access_token: ACCESS, refresh_token: REFRESH", "ACCESS", "REFRESH"},
		{"ACCESS#REFRESH", "ACCESS", "REFRESH"},
		{"access-token=ACCESS", "ACCESS", ""},
		{"\ufeffaccess-token=ACCESS\r\nrefresh-token=REFRESH\r\n", "ACCESS", "REFRESH"},
	}
	for _, tt := range tests {
		accessToken, refreshToken := ParseToken(tt.raw)
		if accessToken != tt.accessToken || refreshToken != tt.refreshToken {
			t.Errorf("ParseToken(%q) = %q %q, want %q %q", tt.raw, accessToken, refreshToken, tt.accessToken, tt.refreshToken)
		}
	}
}

func TestWriteTokenFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token.txt")

	if err := WriteTokenFile(path, "access-token=OLD\n"); err != nil {
		t.Fatalf("WriteTokenFile error %v", err)
	}
	if err := WriteTokenFile(path, testToken); err != nil {
		t.Fatalf("WriteTokenFile error %v", err)
	}
	content, err := os.ReadFile(path)
	if err != nil || string(content) != testToken {
		t.Errorf("file = %q %v, want %q", content, err, testToken)
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
			t.Errorf("file mode = %v %v, want 0600", info, err)
		}
	}
	// no temporary file left
	files, _ := os.ReadDir(filepath.Dir(path))
	if len(files) != 1 {
		t.Errorf("files = %v, want only token.txt", files)
	}
}

// referencePinBlock calculates the PIN block in another way, encrypt each block with ECB and XOR by itself,
// use to check the result of PinBlock that uses CBC.
func referencePinBlock(pin []byte, challenge []byte) ([]byte, error) {
	padded := bytes.Repeat([]byte{0xFF}, 32)
	copy(padded, pin)
	hash := sha1.Sum(padded)
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i)
	}
	for round := 0; round < 5; round++ {
		copy(key[7*round:7*round+4], hash[4*round:4*round+4])
	}
	x := make([]byte, 32)
	copy(x, challenge)
	for at := 0; at <= 16; at += 8 {
		desKey := make([]byte, 24)
		copy(desKey, key[at:at+8])
		copy(desKey[8:], key[at+8:at+16])
		copy(desKey[16:], key[at:at+8])
		block, err := des.NewTripleDESCipher(desKey)
		if err != nil {
			return nil, err
		}
		encrypted := make([]byte, 32)
		var previous [8]byte
		for offset := 0; offset < 32; offset += 8 {
			input := make([]byte, 8)
			for i := range input {
				input[i] = x[offset+i] ^ previous[i]
			}
			block.Encrypt(previous[:], input)
			copy(encrypted[offset:offset+8], previous[:])
		}
		x = encrypted
	}
	return x, nil
}

// simCard answers the APDUs of the NHSO applet like the thai id card and keeps every command as the hex string.
type simCard struct {
	pin       string
	activated bool
	triesLeft int
	// some cards answer 6CXX when Le is not match and split the data with 61XX
	split bool
	// the old card does not support 80 B4
	oldChallenge bool
	noNhsoApplet bool
	// the card answers the FCI of the other applet when select the NHSO applet
	staleSelect bool
	// the card refuses the PIN without telling the tries left
	rejectWithoutCount bool
	badMatchHeader     bool
	// the card is removed when got this INS, after that every command fails
	removedIns byte
	removed    bool

	log            []string
	matchChunks    [][]byte
	verifyCount    int
	challengeCount int
	selectedNhso   bool
	pinVerified    bool
	lastChallenge  []byte
	pending        []byte
}

func newSimCard() *simCard {
	return &simCard{pin: "123456", activated: true, triesLeft: 3, removedIns: 0xFF}
}

func (s *simCard) Transmit(cmd []byte) ([]byte, error) {
	if len(s.log) > 200 {
		return nil, errors.New("the card is called in the endless loop")
	}
	s.log = append(s.log, hex.EncodeToString(cmd))
	if s.removed || cmd[1] == s.removedIns {
		s.removed = true
		return nil, errors.New("SCARD_W_REMOVED_CARD")
	}
	ins := cmd[1]
	switch {
	case cmd[0] == 0x00 && ins == 0xA4:
		return s.selectApplet(cmd), nil
	case cmd[0] == 0x00 && ins == 0xC0:
		return s.getResponse(cmd), nil
	case cmd[0] == 0x80 && ins == 0xCA:
		return s.send(s.cplc(), true, cmd), nil
	case cmd[0] == 0x80 && ins == 0x00:
		if !s.selectedNhso {
			return reply(nil, 0x69, 0x85), nil
		}
		// version 0.15, 8, then the byte that tell the card is activated
		activated := byte(0)
		if s.activated {
			activated = 1
		}
		return s.send([]byte{0, 15, 8, activated, 0, 0, 0, 0}, true, cmd), nil
	case cmd[0] == 0x80 && (ins == 0xB4 || ins == 0x84):
		if !s.selectedNhso {
			return reply(nil, 0x69, 0x85), nil
		}
		if ins == 0xB4 && s.oldChallenge {
			return reply(nil, 0x6D, 0x00), nil
		}
		s.challengeCount++
		s.lastChallenge = make([]byte, 32)
		for i := range s.lastChallenge {
			s.lastChallenge[i] = byte(i + 0x40*s.challengeCount)
		}
		return s.send(s.lastChallenge, true, cmd), nil
	case cmd[0] == 0x80 && ins == 0x20:
		return s.verify(cmd), nil
	case cmd[0] == 0x80 && ins == 0x54:
		return s.match(cmd), nil
	}
	return reply(nil, 0x6D, 0x00), nil
}

func (s *simCard) selectApplet(cmd []byte) []byte {
	// the command with 5 bytes selects the card manager with the empty AID
	if len(cmd) == 5 {
		return s.send([]byte{0x6F, 0x00}, true, cmd)
	}
	aid := cmd[5:]
	s.selectedNhso = bytes.Equal(aid, aidNhsoApplet)
	switch {
	case bytes.Equal(aid, aidNhsoApplet) && !s.noNhsoApplet:
		if s.staleSelect {
			// the applet of the Department of Provincial Administration
			return s.send(appletFCI([]byte{0xA0, 0, 0, 0, 0x54, 0x48, 0, 1}), false, cmd)
		}
		return s.send(appletFCI(aid), false, cmd)
	}
	return reply(nil, 0x6A, 0x82)
}

func (s *simCard) verify(cmd []byte) []byte {
	s.verifyCount++
	if len(cmd) != 0x25 {
		return reply(nil, 0x6A, 0x87)
	}
	// the registered card answered 6300 to 80 20 00 01, the PIN id belongs to P1
	if cmd[2] != 0x01 || cmd[3] != 0x00 || s.rejectWithoutCount {
		return reply(nil, 0x63, 0x00)
	}
	if s.triesLeft <= 0 {
		// the PIN is locked, even the correct PIN does not pass
		return reply(nil, 0x69, 0x83)
	}
	expected, err := referencePinBlock([]byte(s.pin), s.lastChallenge)
	if err != nil {
		return reply(nil, 0x6F, 0x00)
	}
	if !bytes.Equal(cmd[5:], expected) {
		s.triesLeft--
		// 63 CX, X is the number of the remaining tries
		return reply(nil, 0x63, 0xC0|s.triesLeft)
	}
	s.pinVerified = true
	return reply(nil, 0x90, 0x00)
}

func (s *simCard) match(cmd []byte) []byte {
	if !s.pinVerified {
		return reply(nil, 0x69, 0x85)
	}
	data := cmd[5:]
	s.matchChunks = append(s.matchChunks, data)
	// the signature of the sim card is the reversed chunk
	payload := reverse(data[6:])
	header := byte(1)
	if s.badMatchHeader {
		header = 0
	}
	return s.send(append([]byte{1, header, 0, 0, byte(len(payload) >> 8), byte(len(payload)), 0}, payload...), false, cmd)
}

// send answers the whole data or splits it when the card needs GET RESPONSE, and answers 6CXX when Le is not match
func (s *simCard) send(full []byte, hasLe bool, cmd []byte) []byte {
	if hasLe && s.split && int(cmd[4]) != len(full) {
		return reply(nil, 0x6C, len(full))
	}
	if s.split && len(full) > 4 {
		s.pending = full[4:]
		return reply(append([]byte{}, full[:4]...), 0x61, len(s.pending))
	}
	return reply(full, 0x90, 0x00)
}

func (s *simCard) getResponse(cmd []byte) []byte {
	if s.pending == nil {
		return reply(nil, 0x6B, 0x00)
	}
	le := int(cmd[4])
	if le == 0 {
		le = 256
	}
	size := smaller(le, len(s.pending))
	head := append([]byte{}, s.pending[:size]...)
	s.pending = s.pending[size:]
	if len(s.pending) == 0 {
		return reply(head, 0x90, 0x00)
	}
	return reply(head, 0x61, len(s.pending))
}

// cplc is the Card Production Life Cycle data, the chip number is at the offset 13
func (s *simCard) cplc() []byte {
	cplc := make([]byte, 45)
	cplc[0] = 0x9F
	cplc[1] = 0x7F
	cplc[2] = 0x2A
	for i := 3; i < len(cplc); i++ {
		cplc[i] = byte(i * 3)
	}
	chip, _ := hex.DecodeString(testChipNo)
	copy(cplc[13:21], chip)
	return cplc
}

// fakeServer is the NHSO server for the test, it keeps every request as "method url body".
type fakeServer struct {
	loginStatus   int
	confirmStatus int
	// the linkage proxy answers the empty token
	emptyToken bool
	// the number of the first requests that the SRM Portal still not ready
	tokenPending int
	unreachable  bool
	requests     []string
	opened       []string
}

func testOptions(server *fakeServer) *Options {
	opts := &Options{
		// the trailing slash must be removed
		Lk2BaseUrl:    "https://lk2.example/",
		PortalBaseUrl: "https://portal.example",
		OpenURL: func(url string) error {
			server.opened = append(server.opened, url)
			return nil
		},
	}
	server.transport(opts)
	return opts
}

func (f *fakeServer) transport(opts *Options) {
	opts.Client = &http.Client{Transport: f}
}

func (f *fakeServer) RoundTrip(r *http.Request) (*http.Response, error) {
	request := r.Method + " " + r.URL.Scheme + "://" + r.Host + r.URL.RequestURI()
	if r.Body != nil {
		body, _ := io.ReadAll(r.Body)
		if len(body) > 0 {
			request += " " + string(body)
		}
	}
	f.requests = append(f.requests, request)
	if f.unreachable {
		return nil, errors.New("connection refused")
	}
	if f.loginStatus == 0 {
		f.loginStatus = 200
	}
	if f.confirmStatus == 0 {
		f.confirmStatus = 200
	}
	status := 200
	answer := ""
	token := "LK2-TOKEN"
	if f.emptyToken {
		token = ""
	}
	switch {
	case strings.HasSuffix(r.URL.Path, "/api/center/login/"):
		status = f.loginStatus
		answer = `{"random":"` + testRandom + `"}`
	case strings.HasSuffix(r.URL.Path, "/api/center/login/confirm"):
		status = f.confirmStatus
		answer = `{"token":"` + token + `"}`
	case strings.HasSuffix(r.URL.Path, "/api/scard/access-token"):
		if f.tokenPending > 0 {
			f.tokenPending--
			answer = `{"error":"not ready"}`
		} else {
			answer = testToken
		}
	default:
		status = 404
		answer = "not found"
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(answer)), Header: http.Header{}, Request: r}, nil
}

func reply(data []byte, sw1 int, sw2 int) []byte {
	out := make([]byte, len(data)+2)
	copy(out, data)
	out[len(out)-2] = byte(sw1)
	out[len(out)-1] = byte(sw2)
	return out
}

func appletFCI(aid []byte) []byte {
	return append([]byte{0x6F, byte(len(aid))}, aid...)
}

func reverse(data []byte) []byte {
	out := make([]byte, len(data))
	for i := range data {
		out[i] = data[len(data)-1-i]
	}
	return out
}

func headers(log []string) []string {
	out := make([]string, len(log))
	for i, cmd := range log {
		out[i] = cmd[:10]
	}
	return out
}

func indexOf(log []string, cmd string) int {
	for i, c := range log {
		if c == cmd {
			return i
		}
	}
	return -1
}

func equalStrings(a []string, b []string) bool {
	return len(a) == len(b) && strings.Join(a, "|") == strings.Join(b, "|")
}

func smaller(a int, b int) int {
	if a < b {
		return a
	}
	return b
}

func randomHex(size int) string {
	bytes := make([]byte, size)
	for i := range bytes {
		bytes[i] = byte(i*7 + 3)
	}
	return hex.EncodeToString(bytes)
}
