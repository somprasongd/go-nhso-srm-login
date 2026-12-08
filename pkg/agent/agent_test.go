package agent

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somprasongd/go-nhso-srm-login/pkg/model"
	"github.com/somprasongd/go-nhso-srm-login/pkg/srm"
	"github.com/somprasongd/go-thai-smartcard/v6/pkg/apdu"
	"github.com/somprasongd/go-thai-smartcard/v6/pkg/transport"
)

// testAtr is the ATR of the Thai ID card that cmd/record of go-thai-smartcard captured.
var testAtr = []byte{0x3B, 0x79, 0x96, 0x00, 0x00, 0x54, 0x48, 0x20, 0x4E, 0x49, 0x44, 0x20, 0x31, 0x38}

// testOptions makes the agent login with the NHSO server stub, it does not call the real NHSO server.
// onLogin runs when the stub gets the first request, while the login waits for its answer.
func testOptions(t *testing.T, onLogin func()) *srm.Options {
	t.Helper()
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/api/center/login/"):
			if onLogin != nil {
				onLogin()
			}
			io.WriteString(w, `{"random":"00112233445566778899aabbccddeeff"}`)
		case strings.HasSuffix(r.URL.Path, "/api/center/login/confirm"):
			io.WriteString(w, `{"token":"LK2-TOKEN"}`)
		default:
			io.WriteString(w, "access-token=ACCESS\nrefresh-token=REFRESH\n")
		}
	}))
	t.Cleanup(stub.Close)
	return &srm.Options{Lk2BaseUrl: stub.URL, PortalBaseUrl: stub.URL, OpenBrowser: false}
}

// agentWithCard starts the agent with the card that is in the reader, and waits until the agent
// has read it. The other tests of the card use the reader, the agent and the messages of it.
func agentWithCard(t *testing.T, reader *fakeReader, onLogin func()) (*Agent, chan model.Message) {
	t.Helper()
	ag, broadcast := startAgent(t, reader, testOptions(t, onLogin))
	nextMessage(t, broadcast)
	return ag, broadcast
}

// TestLoginWithCard runs the whole loop of Start with the fake reader: no card, the card is
// inserted, the login, and the card is removed.
func TestLoginWithCard(t *testing.T) {
	reader := &fakeReader{}
	ag, broadcast := startAgent(t, reader, testOptions(t, nil))

	// there is no card to login
	if e := errorOf(t, ag.LoginMessage("123456")); e.Reason != "no_card" {
		t.Errorf("no card reply = %+v", e)
	}

	// the citizen id and the name are read from the card by go-thai-smartcard
	card := &fakeCard{activated: true}
	reader.insert(card)
	msg := nextMessage(t, broadcast)
	wantCard := model.SrmCard{Pid: "1234567890123", FullName: "นายสมชาย ใจดี", Activated: true, ReaderName: "Test Reader"}
	if msg.Event != model.EventSrmCard || msg.Payload.(model.SrmCard) != wantCard {
		t.Fatalf("first message = %+v, want %+v", msg, wantCard)
	}
	// the card is not held while the web page waits for the user to type the PIN
	if card.disconnectCount() != 1 || reader.connectCount() != 1 {
		t.Errorf("after the read: connects %d disconnects %d, want 1 and 1", reader.connectCount(), card.disconnectCount())
	}

	msg = ag.LoginMessage("123456")
	want := model.Message{Event: model.EventSrmToken, Payload: model.SrmToken{
		Pid: "1234567890123", FullName: "นายสมชาย ใจดี", AccessToken: "ACCESS", RefreshToken: "REFRESH"}}
	// the payload is the same type, so the messages must be the same json
	got, _ := json.Marshal(msg)
	expected, _ := json.Marshal(want)
	if string(got) != string(expected) {
		t.Errorf("reply = %s, want %s", got, expected)
	}
	if len(card.blocks) != 1 {
		t.Fatalf("the card got %d PIN blocks, want 1", len(card.blocks))
	}
	// the PIN block must be made from the PIN and the challenge of the card
	block, err := srm.PinBlock([]byte("123456"), card.challenge)
	if err != nil || !bytes.Equal(card.blocks[0], block) {
		t.Errorf("PIN block = %x, want %x %v", card.blocks[0], block, err)
	}
	// the card is released when the login is done
	if card.disconnectCount() != 2 || reader.connectCount() != 2 {
		t.Errorf("after the login: connects %d disconnects %d, want 2 and 2", reader.connectCount(), card.disconnectCount())
	}

	// the card is taken out, then there is no card to login again
	reader.remove()
	if msg = nextMessage(t, broadcast); msg.Event != model.EventSrmRemoved {
		t.Errorf("after removed = %+v, want %s", msg, model.EventSrmRemoved)
	}
	if e := errorOf(t, ag.LoginMessage("123456")); e.Reason != "no_card" {
		t.Errorf("reply after removed = %+v", e)
	}
}

// TestUserTypesThePinSlowly: another program resets the card while the user types the PIN,
// which is what the NHSO Single Sign-On program did with a card that was held open.
// The agent does not hold the card, so the login connects the card again and works.
func TestUserTypesThePinSlowly(t *testing.T) {
	card := &fakeCard{activated: true}
	reader := &fakeReader{card: card}
	ag, broadcast := agentWithCard(t, reader, nil)
	card.reset()

	msg := ag.LoginMessage("123456")

	if msg.Event != model.EventSrmToken {
		t.Fatalf("reply = %+v, want the token", msg)
	}
	if reader.connectCount() != 2 || len(card.blocks) != 1 {
		t.Errorf("connects %d PIN blocks %d, want 2 and 1", reader.connectCount(), len(card.blocks))
	}

	// the session of the login is closed, so the card is not held after the login either
	reader.remove()
	if msg = nextMessage(t, broadcast); msg.Event != model.EventSrmRemoved {
		t.Errorf("after removed = %+v, want %s", msg, model.EventSrmRemoved)
	}
	if card.disconnectCount() != 2 {
		t.Errorf("the card was disconnected %d times, want 2", card.disconnectCount())
	}
}

// TestCardResetWhileWaitingForTheServer: the card is reset while the login waits for the NHSO
// server, the command is sent again after the card is connected again, and the PIN once.
func TestCardResetWhileWaitingForTheServer(t *testing.T) {
	card := &fakeCard{activated: true}
	reader := &fakeReader{card: card}
	ag, _ := agentWithCard(t, reader, card.reset)

	msg := ag.LoginMessage("123456")

	if msg.Event != model.EventSrmToken {
		t.Fatalf("reply = %+v, want the token", msg)
	}
	// read when inserted, the login, and again after the reset
	if reader.connectCount() != 3 || len(card.blocks) != 1 {
		t.Errorf("connects %d PIN blocks %d, want 3 and 1", reader.connectCount(), len(card.blocks))
	}
}

func TestCardResetAfterThePin(t *testing.T) {
	// after the PIN was sent the command is never sent again, the PIN must go to the card once
	card := &fakeCard{activated: true, resetAfterPin: true}
	reader := &fakeReader{card: card}
	ag, _ := agentWithCard(t, reader, nil)

	msg := ag.LoginMessage("123456")

	if e := errorOf(t, msg); e.Reason != "card_comm_error" {
		t.Errorf("reply = %+v, want the error of the card", e)
	}
	if len(card.blocks) != 1 || reader.connectCount() != 2 {
		t.Errorf("PIN blocks %d connects %d, want 1 and 2", len(card.blocks), reader.connectCount())
	}
}

func TestOtherCardWhileWaitingForTheServer(t *testing.T) {
	// the card holder that the web page was told must be the card holder that logins
	card := &fakeCard{activated: true}
	other := &fakeCard{activated: true, pid: "9876543210987"}
	reader := &fakeReader{card: card}
	ag, _ := agentWithCard(t, reader, func() {
		card.reset()
		// another card is in the reader before the agent saw the card going out
		reader.insert(other)
	})

	msg := ag.LoginMessage("123456")

	if e := errorOf(t, msg); e.Reason != "no_card" || !strings.Contains(e.Message, "ไม่ใช่ใบเดิม") {
		t.Errorf("reply = %+v, want the error of the other card", e)
	}
	if len(card.blocks) != 0 || len(other.blocks) != 0 {
		t.Errorf("a card got the PIN: %d %d", len(card.blocks), len(other.blocks))
	}
}

func TestOtherCardBeforeTheLogin(t *testing.T) {
	// the card was changed while nobody held it, the login must find the card holder of the web page
	card := &fakeCard{activated: true}
	other := &fakeCard{activated: true, pid: "9876543210987"}
	reader := &fakeReader{card: card}
	ag, _ := agentWithCard(t, reader, nil)
	reader.insert(other)

	msg := ag.LoginMessage("123456")

	if e := errorOf(t, msg); e.Reason != "no_card" || !strings.Contains(e.Message, "ไม่ใช่ใบเดิม") {
		t.Errorf("reply = %+v, want the error of the other card", e)
	}
	if len(card.blocks) != 0 || len(other.blocks) != 0 {
		t.Errorf("a card got the PIN: %d %d", len(card.blocks), len(other.blocks))
	}
}

func TestCardRemovedWhileWaitingForTheServer(t *testing.T) {
	card := &fakeCard{activated: true}
	reader := &fakeReader{card: card}
	ag, _ := agentWithCard(t, reader, func() {
		card.reset()
		reader.remove()
	})

	msg := ag.LoginMessage("123456")

	// the agent may see that the card is gone before it serves the request
	if e := errorOf(t, msg); e.Reason != "no_card" && e.Reason != "card_comm_error" {
		t.Errorf("reply = %+v", e)
	}
	if len(card.blocks) != 0 {
		t.Errorf("the card got %d PIN blocks, want 0", len(card.blocks))
	}
}

func TestWrongPinIsSentOnce(t *testing.T) {
	card := &fakeCard{activated: true, triesLeft: 2}
	ag, _ := agentWithCard(t, &fakeReader{card: card}, nil)

	msg := ag.LoginMessage("123456")

	if e := errorOf(t, msg); e.Reason != "pin_wrong" || e.TriesLeft != 2 || e.Message != "PIN ไม่ถูกต้อง" {
		t.Errorf("reply = %+v", e)
	}
	if len(card.blocks) != 1 {
		t.Errorf("the card got %d PIN blocks, want 1", len(card.blocks))
	}
}

func TestNotActivatedCardDoesNotGetPin(t *testing.T) {
	card := &fakeCard{activated: false}
	reader := &fakeReader{card: card}
	ag, broadcast := startAgent(t, reader, testOptions(t, nil))

	msg := nextMessage(t, broadcast)
	if msg.Event != model.EventSrmCard || msg.Payload.(model.SrmCard).Activated {
		t.Errorf("card message = %+v, want not activated", msg)
	}

	msg = ag.LoginMessage("123456")

	if e := errorOf(t, msg); e.Reason != "card_not_activated" {
		t.Errorf("reply = %+v", e)
	}
	if len(card.blocks) != 0 {
		t.Errorf("the card got %d PIN blocks, want 0", len(card.blocks))
	}
}

func TestCardThatCanNotBeRead(t *testing.T) {
	tests := []struct {
		name string
		card *fakeCard
		want string
	}{
		// the card does not have the personal applet, so the citizen id can not be read
		{"no personal applet", &fakeCard{activated: true, noPersonalApplet: true}, "card_error"},
		{"the card does not answer", &fakeCard{activated: true, broken: true}, "card_comm_error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reader := &fakeReader{card: tt.card}
			ag, broadcast := startAgent(t, reader, testOptions(t, nil))

			msg := nextMessage(t, broadcast)
			if msg.Event != model.EventSrmError {
				t.Fatalf("first message = %+v, want %s", msg, model.EventSrmError)
			}

			// the login request that comes while this card is inserted gets the same error,
			// it must not wait until the card is removed and must not send the PIN
			if e := errorOf(t, ag.LoginMessage("123456")); e.Reason != tt.want {
				t.Errorf("reply = %+v, want %s", e, tt.want)
			}
			if len(tt.card.blocks) != 0 {
				t.Errorf("the card got %d PIN blocks, want 0", len(tt.card.blocks))
			}
		})
	}
}

func TestLoginWhenNobodyServes(t *testing.T) {
	// the daemon is dead or busy, the web page must not wait forever
	queueTimeout, timeout := loginQueueTimeout, loginTimeout
	loginQueueTimeout, loginTimeout = 20*time.Millisecond, 20*time.Millisecond
	defer func() { loginQueueTimeout, loginTimeout = queueTimeout, timeout }()

	ag := New()
	if _, err := ag.Login("123456"); err != srm.Timeout {
		t.Errorf("no daemon error = %v, want %v", err, srm.Timeout)
	}

	// the queue is full, so it can not wait
	ag = New()
	for i := 0; i < cap(ag.login); i++ {
		ag.login <- &loginRequest{cancel: make(chan struct{})}
	}
	if _, err := ag.Login("123456"); err != srm.Busy {
		t.Errorf("full queue error = %v, want %v", err, srm.Busy)
	}
}

func TestServeSkippedRequests(t *testing.T) {
	card := &fakeCard{activated: true}
	// the web page stopped waiting before the request is served, so the PIN must not be sent
	req := &loginRequest{pin: "123456", reply: make(chan loginAnswer, 1), cancel: make(chan struct{})}
	close(req.cancel)
	(&Agent{}).serveLogin(&insertedCard{card: card.open()}, req)

	select {
	case answer := <-req.reply:
		t.Errorf("the cancelled request got the answer %+v", answer)
	default:
	}
	if len(card.commands) != 0 || len(card.blocks) != 0 {
		t.Errorf("the cancelled request sent the commands %v", card.commands)
	}

	// the card that can not be read answers the error, it does not login
	req = &loginRequest{pin: "123456", reply: make(chan loginAnswer, 1), cancel: make(chan struct{})}
	defer close(req.cancel)
	(&Agent{}).serveLogin(&insertedCard{readErr: srm.NoCard}, req)

	answer := <-req.reply
	if answer.result != nil || answer.err != srm.NoCard {
		t.Errorf("unreadable card answer = %+v, want %v", answer, srm.NoCard)
	}
	if len(card.commands) != 0 {
		t.Errorf("the unreadable card got the commands %v", card.commands)
	}
}

func TestStopReleasesTheCard(t *testing.T) {
	// the session of the card is closed when the agent stops with the card inserted
	card := &fakeCard{activated: true}
	ag := New()
	ag.Transport = &fakeReader{card: card}
	ag.Srm = &srm.Options{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- ag.Start(ctx, make(chan model.Message, 4)) }()
	waitFor(t, card.statusAsked)
	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Start error = %v, want %v", err, context.Canceled)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Start did not stop")
	}
	if card.disconnectCount() != 1 {
		t.Errorf("the card was disconnected %d times, want 1", card.disconnectCount())
	}
}

// startAgent runs the loop of Start with the fake reader until the test ends.
func startAgent(t *testing.T, reader *fakeReader, opts *srm.Options) (*Agent, chan model.Message) {
	t.Helper()
	ag := New()
	ag.Transport = reader
	ag.Srm = opts
	ctx, cancel := context.WithCancel(context.Background())
	// the agent blocks when nobody reads the broadcast, so the test must read every message
	broadcast := make(chan model.Message, 32)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = ag.Start(ctx, broadcast)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return ag, broadcast
}

// nextMessage reads the next message that the agent broadcasts.
func nextMessage(t *testing.T, broadcast chan model.Message) model.Message {
	t.Helper()
	select {
	case msg := <-broadcast:
		return msg
	case <-time.After(5 * time.Second):
		t.Fatal("the agent sent no message")
		return model.Message{}
	}
}

func waitFor(t *testing.T, condition func() bool) {
	t.Helper()
	for i := 0; i < 5000; i++ {
		if condition() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("the condition did not become true")
}

func errorOf(t *testing.T, msg model.Message) model.SrmError {
	t.Helper()
	if msg.Event != model.EventSrmError {
		t.Fatalf("got %+v, want %s", msg, model.EventSrmError)
	}
	e, ok := msg.Payload.(model.SrmError)
	if !ok {
		t.Fatalf("payload = %T, want model.SrmError", msg.Payload)
	}
	return e
}

// fakeReader is one card reader for the test, the card is inserted and removed by the test.
// It waits by polling its state, so like the real transport it may be asked before anything happens.
type fakeReader struct {
	mu       sync.Mutex
	card     *fakeCard
	connects int
}

func (r *fakeReader) ListReaders() ([]string, error) {
	return []string{"Test Reader"}, nil
}

func (r *fakeReader) Connect(string) (transport.Card, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.card == nil {
		return nil, errors.New("SCARD_E_NO_SMARTCARD")
	}
	r.connects++
	return r.card.open(), nil
}

func (r *fakeReader) WaitCardPresent(ctx context.Context, _ []string) (int, error) {
	for {
		r.mu.Lock()
		present := r.card != nil
		r.mu.Unlock()
		if present {
			return 0, nil
		}
		select {
		case <-ctx.Done():
			return -1, ctx.Err()
		case <-time.After(time.Millisecond):
		}
	}
}

func (r *fakeReader) WaitCardRemove(ctx context.Context, _ []string) (int, error) {
	for {
		r.mu.Lock()
		present := r.card != nil
		r.mu.Unlock()
		if !present {
			return 0, nil
		}
		select {
		case <-ctx.Done():
			return -1, ctx.Err()
		case <-time.After(time.Millisecond):
		}
	}
}

func (r *fakeReader) Close() error { return nil }

func (r *fakeReader) insert(card *fakeCard) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.card = card
}

func (r *fakeReader) remove() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.card = nil
}

func (r *fakeReader) connectCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.connects
}

// fakeCard is a Thai ID card for the test. It answers the personal applet the way
// go-thai-smartcard reads it, and the NHSO applet the way pkg/srm uses it.
type fakeCard struct {
	// the citizen id on the card, the card of the other tests has the other one
	pid       string
	activated bool
	// the remaining tries that the card answers after the wrong PIN, 0 is the correct PIN
	triesLeft int
	// the card does not have the applet of the personal data
	noPersonalApplet bool
	// the card was taken out or is broken, it answers nothing
	broken bool
	// the card is reset right after the PIN was sent
	resetAfterPin bool

	challenge []byte
	// the PIN blocks that the card got, one for each verify
	blocks   [][]byte
	commands []string
	// the data that the next GET RESPONSE returns
	field []byte

	mu          sync.Mutex
	statusCalls int
	disconnects int
	sessions    []*cardSession
}

// cardSession is one open session of the card. Another program may reset the card,
// the sessions that were open are dead then: they answer nothing until the card is connected again.
type cardSession struct {
	card *fakeCard
	dead bool
}

func (c *fakeCard) open() *cardSession {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := &cardSession{card: c}
	c.sessions = append(c.sessions, s)
	return s
}

// reset is another program that resets the card to get it back.
func (c *fakeCard) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, s := range c.sessions {
		s.dead = true
	}
}

func (s *cardSession) Status() (transport.Status, error) {
	s.card.mu.Lock()
	s.card.statusCalls++
	dead, broken := s.dead, s.card.broken
	s.card.mu.Unlock()
	switch {
	case dead:
		return transport.Status{}, errors.New("SCARD_W_RESET_CARD")
	case broken:
		return transport.Status{}, errors.New("SCARD_W_REMOVED_CARD")
	}
	return transport.Status{Atr: testAtr}, nil
}

func (s *cardSession) Disconnect() error {
	s.card.mu.Lock()
	defer s.card.mu.Unlock()
	s.card.disconnects++
	return nil
}

func (s *cardSession) Transmit(cmd []byte) ([]byte, error) {
	s.card.mu.Lock()
	dead, broken := s.dead, s.card.broken
	s.card.mu.Unlock()
	switch {
	case dead:
		return nil, errors.New("SCARD_W_RESET_CARD")
	case broken:
		return nil, errors.New("SCARD_W_REMOVED_CARD")
	}
	return s.card.transmit(cmd)
}

// statusAsked reports whether the agent has asked the status of the card, so it is connected.
func (c *fakeCard) statusAsked() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.statusCalls > 0
}

// disconnectCount is how many times the agent closed a session of the card.
func (c *fakeCard) disconnectCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.disconnects
}

func (c *fakeCard) transmit(cmd []byte) ([]byte, error) {
	c.commands = append(c.commands, hex.EncodeToString(cmd))
	switch {
	case cmd[0] == 0x00 && cmd[1] == 0xC0:
		// GET RESPONSE returns the data of the field that was asked before
		data := c.field
		c.field = nil
		return reply(data, 0x90, 0x00), nil
	case cmd[1] == 0xB0:
		// the commands of the personal applet
		if c.noPersonalApplet {
			return reply(nil, 0x6A, 0x82), nil
		}
		switch {
		case bytes.Equal(cmd, apdu.PersonalCMD.Cid):
			pid := c.pid
			if pid == "" {
				pid = "1234567890123"
			}
			return c.askField([]byte(pid)), nil
		case bytes.Equal(cmd, apdu.PersonalCMD.NameThai):
			// the name on the card is TIS-620
			return c.askField(tis620("นาย#สมชาย##ใจดี")), nil
		}
		return reply(nil, 0x6A, 0x82), nil
	case bytes.Equal(cmd, apdu.PersonalCMD.Select):
		if c.noPersonalApplet {
			return reply(nil, 0x6A, 0x82), nil
		}
		return reply(nil, 0x90, 0x00), nil

	case cmd[0] == 0x00 && cmd[1] == 0xA4:
		// the card manager is selected with the empty AID
		if len(cmd) == 5 {
			return reply([]byte{0x6F, 0x00}, 0x90, 0x00), nil
		}
		aid := cmd[5:]
		return reply(append([]byte{0x6F, byte(len(aid))}, aid...), 0x90, 0x00), nil
	case cmd[0] == 0x80 && cmd[1] == 0xCA:
		// the Card Production Life Cycle data, 45 bytes
		cplc := make([]byte, 45)
		cplc[0], cplc[1], cplc[2] = 0x9F, 0x7F, 0x2A
		return reply(cplc, 0x90, 0x00), nil
	case cmd[0] == 0x80 && cmd[1] == 0x00:
		activated := byte(0)
		if c.activated {
			activated = 1
		}
		return reply([]byte{0, 15, 8, activated}, 0x90, 0x00), nil
	case cmd[0] == 0x80 && cmd[1] == 0xB4:
		c.challenge = make([]byte, 32)
		for i := range c.challenge {
			c.challenge[i] = byte(i + 0x40)
		}
		return reply(c.challenge, 0x90, 0x00), nil
	case cmd[0] == 0x80 && cmd[1] == 0x20:
		c.blocks = append(c.blocks, cmd[5:])
		if c.resetAfterPin {
			c.reset()
			return reply(nil, 0x90, 0x00), nil
		}
		if c.triesLeft > 0 {
			// 63 CX, X is the number of the remaining tries
			return reply(nil, 0x63, 0xC0|c.triesLeft), nil
		}
		return reply(nil, 0x90, 0x00), nil
	case cmd[0] == 0x80 && cmd[1] == 0x54:
		// 7 bytes header, the second byte must be 1, then the signature
		return reply(append([]byte{1, 1, 0, 0, 0, 0, 0}, cmd[11:]...), 0x90, 0x00), nil
	}
	return reply(nil, 0x6D, 0x00), nil
}

// askField is the answer of the card to the command that reads a field: the data is ready for GET RESPONSE.
func (c *fakeCard) askField(data []byte) []byte {
	c.field = data
	return reply(nil, 0x61, len(data))
}

func reply(data []byte, sw1 int, sw2 int) []byte {
	return append(append([]byte{}, data...), byte(sw1), byte(sw2))
}

// tis620 encodes the Thai text as the bytes on the card.
func tis620(text string) []byte {
	out := []byte{}
	for _, r := range text {
		if r >= 0xE01 {
			out = append(out, byte(r-0xD60))
		} else {
			out = append(out, byte(r))
		}
	}
	return out
}
