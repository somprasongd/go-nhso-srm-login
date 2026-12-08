package agent_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/somprasongd/go-nhso-srm-login/pkg/agent"
	"github.com/somprasongd/go-nhso-srm-login/pkg/model"
	"github.com/somprasongd/go-nhso-srm-login/pkg/server"
	"github.com/somprasongd/go-nhso-srm-login/pkg/srm"
	"github.com/somprasongd/go-thai-smartcard/v6/pkg/smc"
)

// TestLoginWithRealCard runs the agent and the web server with the real card in the reader,
// then asks the login from the web page the same way a browser does.
//
// It never sends the PIN to the card: it checks first that the card is not activated and skips
// the test when it is. The NHSO server is the stub of this test, so the real NHSO server is not
// called and the card holder data does not leave this computer.
//
// Run with SMC_REAL_CARD=1 go test ./pkg/agent -run TestLoginWithRealCard -v
func TestLoginWithRealCard(t *testing.T) {
	if os.Getenv("SMC_REAL_CARD") != "1" {
		t.Skip("set SMC_REAL_CARD=1 to run with the real card")
	}
	activated, err := isCardActivated()
	if err != nil {
		t.Skipf("can not read the card: %v", err)
	}
	if activated {
		t.Skip("the card is activated, this test does not send the PIN to the card")
	}

	// the NHSO server stub, it does not keep the body because it has the card holder data
	var mutex sync.Mutex
	requests := []string{}
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mutex.Lock()
		requests = append(requests, r.Method+" "+r.URL.Path)
		mutex.Unlock()
		if r.Body != nil {
			_, _ = io.ReadAll(r.Body)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"random":"00112233445566778899aabbccddeeff"}`)
	}))
	defer stub.Close()

	// the same as cmd/agent, but the NHSO server is the stub
	ag := agent.New()
	ag.Srm = &srm.Options{Lk2BaseUrl: stub.URL, PortalBaseUrl: stub.URL, OpenBrowser: false}
	allow := server.ServerConfig{AllowedOrigins: []string{"https://hospital.example"}}.AllowOrigin
	ws := server.NewWS(ag.LoginMessage, allow)
	defer ws.Close()
	httpServer := httptest.NewServer(http.HandlerFunc(ws.Handler))
	defer httpServer.Close()
	broadcast := make(chan model.Message)
	go func() {
		for msg := range broadcast {
			ws.Broadcast(msg)
		}
	}()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = ag.Start(ctx, broadcast) }()

	conn := dial(t, httpServer.URL, "https://hospital.example")
	defer conn.Close()
	// one goroutine reads every message, so waiting for nothing does not break the connection
	messages := readAll(conn)

	// the agent reads the card holder with go-thai-smartcard and tells every web page
	msg := readUntil(t, messages, model.EventSrmCard)
	card := model.SrmCard{}
	data, _ := json.Marshal(msg.Payload)
	if err := json.Unmarshal(data, &card); err != nil || len(card.Pid) != 13 || card.FullName == "" || card.ReaderName == "" {
		// do not show the message because it has the citizen id and the name
		t.Fatalf("card message is not complete: error %v, pid length %d, name length %d, reader %q",
			err, len(card.Pid), len(card.FullName), card.ReaderName)
	}
	// do not show the pid and the name
	t.Logf("card message: pid=%s nameLength=%d activated=%v reader=%q",
		maskPID(card.Pid), len(card.FullName), card.Activated, card.ReaderName)
	if card.Activated {
		t.Fatal("the card became activated, do not send the PIN")
	}

	// the login that the web page asks for, the PIN is not sent to the card because the card is not activated
	send(t, conn, `{"event":"srm-login","payload":{"pin":"000000"}}`)
	msg = readUntil(t, messages, model.EventSrmError)
	e := model.SrmError{}
	data, _ = json.Marshal(msg.Payload)
	if err := json.Unmarshal(data, &e); err != nil || e.Reason != "card_not_activated" {
		t.Errorf("reply = %s, want %s", data, srm.ReasonNotActivated)
	}

	// the card is released after every request, the reader must not take that as a removal
	assertQuiet(t, messages, 2*time.Second)

	// like the user who waits before trying again, the login connects the card once more
	time.Sleep(8 * time.Second)
	send(t, conn, `{"event":"srm-login","payload":{"pin":"000000"}}`)
	msg = readUntil(t, messages, model.EventSrmError)
	e = model.SrmError{}
	data, _ = json.Marshal(msg.Payload)
	if err := json.Unmarshal(data, &e); err != nil || e.Reason != "card_not_activated" {
		t.Errorf("second reply = %s, want %s", data, srm.ReasonNotActivated)
	}
	assertQuiet(t, messages, time.Second)

	mutex.Lock()
	defer mutex.Unlock()
	if len(requests) != 2 || requests[0] != "POST /api/center/login/" || requests[1] != "POST /api/center/login/" {
		t.Errorf("the stub got %v, want the login request twice", requests)
	}
}

// isCardActivated reads the status of the NHSO applet without the PIN
// and releases the card before the agent connects to it.
func isCardActivated() (bool, error) {
	reader, err := smc.NewTransport()
	if err != nil {
		return false, err
	}
	defer reader.Close()
	readers, err := reader.ListReaders()
	if err != nil || len(readers) == 0 {
		return false, fmt.Errorf("list readers %v %v", readers, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	index, err := reader.WaitCardPresent(ctx, readers)
	if err != nil {
		return false, fmt.Errorf("no card in %v: %v", readers, err)
	}
	card, err := reader.Connect(readers[index])
	if err != nil {
		return false, fmt.Errorf("connect to the card in %s: %v", readers[index], err)
	}
	defer card.Disconnect()
	return srm.IsActivated(card)
}

// maskPID hides the digits of the citizen id that identify the person.
func maskPID(pid string) string {
	if len(pid) != 13 {
		return "?"
	}
	return pid[:1] + "-xxxx-xxxxx-xx-x" + pid[10:]
}

func dial(t *testing.T, url string, origin string) *websocket.Conn {
	t.Helper()
	header := http.Header{}
	header.Set("Origin", origin)
	conn, _, err := websocket.DefaultDialer.Dial(strings.Replace(url, "http://", "ws://", 1)+"/ws", header)
	if err != nil {
		t.Fatalf("dial error %v", err)
	}
	return conn
}

func send(t *testing.T, conn *websocket.Conn, message string) {
	t.Helper()
	conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if err := conn.WriteMessage(websocket.TextMessage, []byte(message)); err != nil {
		t.Fatalf("write error %v", err)
	}
}

// readAll reads the messages of the connection until it is closed.
func readAll(conn *websocket.Conn) <-chan model.Message {
	messages := make(chan model.Message, 16)
	go func() {
		defer close(messages)
		for {
			conn.SetReadDeadline(time.Now().Add(60 * time.Second))
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var msg model.Message
			if json.Unmarshal(data, &msg) != nil {
				continue
			}
			messages <- msg
		}
	}()
	return messages
}

// readUntil reads the messages until the event comes, the other messages are dropped.
func readUntil(t *testing.T, messages <-chan model.Message, event string) model.Message {
	t.Helper()
	select {
	case msg, open := <-messages:
		if !open {
			t.Fatalf("the web page was disconnected before %s", event)
		}
		// the answer of a login may come after the broadcast of the card, so the other events are dropped
		if msg.Event != event {
			t.Fatalf("got %s before %s", msg.Event, event)
		}
		return msg
	case <-time.After(60 * time.Second):
		t.Fatalf("no %s message from the agent", event)
		return model.Message{}
	}
}

// assertQuiet checks that the agent sends nothing for a while.
func assertQuiet(t *testing.T, messages <-chan model.Message, d time.Duration) {
	t.Helper()
	select {
	case msg, open := <-messages:
		if open {
			t.Fatalf("the agent sent %s, want nothing for %v", msg.Event, d)
		}
		t.Fatal("the web page was disconnected")
	case <-time.After(d):
	}
}
