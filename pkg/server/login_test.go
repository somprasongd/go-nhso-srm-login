package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/somprasongd/go-nhso-srm-login/pkg/model"
)

var allowedOrigins = []string{"https://hospital.example"}

func TestAllowOrigin(t *testing.T) {
	tests := []struct {
		origins []string
		origin  string
		want    bool
	}{
		{nil, "https://any.example", true},
		{[]string{"*"}, "https://any.example", true},
		{[]string{"https://hospital.example"}, "https://hospital.example", true},
		{[]string{"https://hospital.example", "http://127.0.0.1:9899"}, "http://127.0.0.1:9899", true},
		// the origin is the scheme, the host and the port
		{[]string{"https://hospital.example"}, "https://hospital.example:8443", false},
		{[]string{"https://hospital.example"}, "https://evil.example", false},
		// the program that connects without the Origin such as curl
		{[]string{"https://hospital.example"}, "", true},
	}
	for _, tt := range tests {
		if got := (ServerConfig{AllowedOrigins: tt.origins}).AllowOrigin(tt.origin); got != tt.want {
			t.Errorf("AllowOrigin(%v, %q) = %v, want %v", tt.origins, tt.origin, got, tt.want)
		}
	}
}

func TestOriginList(t *testing.T) {
	tests := []struct {
		origins []string
		want    []string
	}{
		{nil, []string{"*"}},
		{[]string{"https://hospital.example"}, []string{"https://hospital.example"}},
		{[]string{"https://hospital.example", "*"}, []string{"*"}},
	}
	for _, tt := range tests {
		got := (ServerConfig{AllowedOrigins: tt.origins}).originList()
		if strings.Join(got, "|") != strings.Join(tt.want, "|") {
			t.Errorf("originList(%v) = %v, want %v", tt.origins, got, tt.want)
		}
	}
}

func TestLoginOnce(t *testing.T) {
	var mutex sync.Mutex
	pins := []string{}
	release := make(chan struct{})
	login := func(pin string) model.Message {
		mutex.Lock()
		pins = append(pins, pin)
		mutex.Unlock()
		if pin == "slow" {
			<-release
		}
		return model.Message{Event: model.EventSrmToken, Payload: model.SrmToken{AccessToken: "ACCESS"}}
	}
	called := func() []string {
		mutex.Lock()
		defer mutex.Unlock()
		return append([]string{}, pins...)
	}
	var gate loginGate

	// the empty PIN never reaches the login function
	if e := errorOf(t, gate.loginOnce("", login)); e.Reason != "no_pin" || len(called()) != 0 {
		t.Errorf("empty PIN reply = %+v, login was called with %v", e, called())
	}

	// while a login is running, the next request of the same connection is answered busy
	done := make(chan model.Message, 1)
	go func() { done <- gate.loginOnce("slow", login) }()
	waitFor(t, func() bool { return len(called()) == 1 })
	if e := errorOf(t, gate.loginOnce("123456", login)); e.Reason != "busy" || len(called()) != 1 {
		t.Errorf("reply while running = %+v, login was called with %v", e, called())
	}
	close(release)
	if msg := <-done; msg.Event != model.EventSrmToken {
		t.Errorf("reply of the first request = %+v", msg)
	}

	// after the answer the next request can login again
	if msg := gate.loginOnce("123456", login); msg.Event != model.EventSrmToken || len(called()) != 2 {
		t.Errorf("reply = %+v, login was called with %v", msg, called())
	}
}

func TestWebSocketLogin(t *testing.T) {
	pins := make(chan string, 4)
	login := func(pin string) model.Message {
		pins <- pin
		return model.Message{Event: model.EventSrmError, Payload: model.SrmError{Message: "PIN ไม่ถูกต้อง", Reason: "pin_wrong", TriesLeft: 2}}
	}
	allow := (ServerConfig{AllowedOrigins: allowedOrigins}).AllowOrigin
	s := NewWS(login, allow)
	defer s.Close()
	httpServer := httptest.NewServer(http.HandlerFunc(s.Handler))
	defer httpServer.Close()

	// the web page that is not allowed can not connect, so it can not make the card verify the PIN
	header := http.Header{}
	header.Set("Origin", "https://evil.example")
	if _, _, err := websocket.DefaultDialer.Dial(wsURL(httpServer.URL), header); err == nil {
		t.Error("the origin that is not allowed could connect")
	}

	// the web page that is allowed
	conn := dialWS(t, httpServer.URL, "https://hospital.example")
	defer conn.Close()
	sendWS(t, conn, `{"event":"srm-login","payload":{"pin":"123456"}}`)
	msg := readWS(t, conn)
	e := errorOf(t, msg)
	if e.Message != "PIN ไม่ถูกต้อง" || e.Reason != "pin_wrong" || e.TriesLeft != 2 {
		t.Errorf("reply = %+v", e)
	}
	if pin := receivePin(t, pins); pin != "123456" {
		t.Errorf("login pin = %q, want 123456", pin)
	}

	// the empty PIN does not go to the login function
	sendWS(t, conn, `{"event":"srm-login","payload":{}}`)
	if e := errorOf(t, readWS(t, conn)); e.Reason != "no_pin" {
		t.Errorf("empty PIN reply = %+v", e)
	}

	// the other events and the unknown message are ignored
	sendWS(t, conn, `{"event":"other","payload":{}}`)
	sendWS(t, conn, `not json`)
	sendWS(t, conn, `{"event":"srm-login","payload":{"pin":"654321"}}`)
	if e := errorOf(t, readWS(t, conn)); e.Reason != "pin_wrong" {
		t.Errorf("reply = %+v", e)
	}
	if pin := receivePin(t, pins); pin != "654321" {
		t.Errorf("login pin = %q, want 654321", pin)
	}

	// the broadcast still works on the same connection
	s.Broadcast(model.Message{Event: model.EventSrmCard, Payload: model.SrmCard{Pid: "1234567890123", Activated: true}})
	if msg := readWS(t, conn); msg.Event != model.EventSrmCard {
		t.Errorf("broadcast = %+v", msg)
	}
	conn.Close()
	httpServer.Close()
}

func TestWebSocketAnswersBusyToTheSecondLogin(t *testing.T) {
	// the login takes seconds, the PIN that is sent twice must be sent to the card only once
	release := make(chan struct{})
	calls := make(chan string, 4)
	slowLogin := func(pin string) model.Message {
		calls <- pin
		<-release
		return model.Message{Event: model.EventSrmToken, Payload: model.SrmToken{AccessToken: "ACCESS"}}
	}
	allow := (ServerConfig{AllowedOrigins: allowedOrigins}).AllowOrigin
	s := NewWS(slowLogin, allow)
	defer s.Close()
	httpServer := httptest.NewServer(http.HandlerFunc(s.Handler))
	defer httpServer.Close()

	conn := dialWS(t, httpServer.URL, "https://hospital.example")
	defer conn.Close()
	sendWS(t, conn, `{"event":"srm-login","payload":{"pin":"111111"}}`)
	sendWS(t, conn, `{"event":"srm-login","payload":{"pin":"222222"}}`)

	// the busy answer comes at once, the token comes after the first login is done
	if e := errorOf(t, readWS(t, conn)); e.Reason != "busy" {
		t.Errorf("second reply = %+v, want busy", e)
	}
	select {
	case pin := <-calls:
		if pin != "111111" && pin != "222222" {
			t.Errorf("login pin = %q", pin)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the login was not called")
	}
	if pin := receivePin(t, calls); pin != "" {
		t.Errorf("the login was called again with %q", pin)
	}
	close(release)
	if msg := readWS(t, conn); msg.Event != model.EventSrmToken {
		t.Errorf("first reply = %+v, want the token", msg)
	}
}

func TestServerWithoutLogin(t *testing.T) {
	// the agent that has no login function ignores the request and still sends the broadcast
	allow := (ServerConfig{}).AllowOrigin
	s := NewWS(nil, allow)
	defer s.Close()
	httpServer := httptest.NewServer(http.HandlerFunc(s.Handler))
	defer httpServer.Close()

	conn := dialWS(t, httpServer.URL, "http://localhost:9899")
	defer conn.Close()
	sendWS(t, conn, `{"event":"srm-login","payload":{"pin":"123456"}}`)
	s.Broadcast(model.Message{Event: model.EventSrmRemoved, Payload: model.SrmCard{}})
	if msg := readWS(t, conn); msg.Event != model.EventSrmRemoved {
		t.Errorf("got %+v, want the login request is ignored", msg)
	}
}

// TestSocketIOLogin talks to the socket.io v4 server with a small client on the polling transport,
// the same first requests that the JavaScript socket.io-client sends.
func TestSocketIOLogin(t *testing.T) {
	pins := make(chan string, 4)
	login := func(pin string) model.Message {
		pins <- pin
		return model.Message{Event: model.EventSrmToken, Payload: model.SrmToken{
			Pid: "1234567890123", FullName: "สมชาย ใจดี", AccessToken: "ACCESS", RefreshToken: "REFRESH"}}
	}
	s := NewSocketIO(login, (ServerConfig{AllowedOrigins: allowedOrigins}).originList())
	defer s.Close()
	httpServer := httptest.NewServer(http.HandlerFunc(s.ServeHTTP))
	defer httpServer.Close()

	// the web page that is not allowed is refused at the handshake
	if _, status, err := socketIORequest(httpServer.URL, "GET", "", "https://evil.example"); err != nil || status != http.StatusForbidden {
		t.Errorf("not allowed origin got status %d %v, want 403", status, err)
	}

	client := dialSocketIO(t, httpServer.URL, "https://hospital.example")

	// connect to the only namespace, the server answers with the id of the socket
	client.post(t, "40")
	if reply := client.pollUntil(t, "40"); !strings.HasPrefix(reply, `40{"sid"`) {
		t.Errorf("connect reply = %q", reply)
	}

	client.post(t, `42["srm-login",{"pin":"123456"}]`)
	event, payload := client.pollEvent(t, "srm-token")
	if event != "srm-token" || payload["access_token"] != "ACCESS" || payload["full_name"] != "สมชาย ใจดี" {
		t.Errorf("login reply = %q %v", event, payload)
	}
	if pin := receivePin(t, pins); pin != "123456" {
		t.Errorf("login pin = %q, want 123456", pin)
	}

	// the empty PIN does not go to the login function
	client.post(t, `42["srm-login",{}]`)
	if event, payload := client.pollEvent(t, "srm-error"); event != "srm-error" || payload["reason"] != "no_pin" {
		t.Errorf("empty PIN reply = %q %v", event, payload)
	}

	// the broadcast reaches the client
	s.Broadcast(model.Message{Event: model.EventSrmCard, Payload: model.SrmCard{Pid: "1234567890123", Activated: true}})
	if event, payload := client.pollEvent(t, "srm-card"); event != "srm-card" || payload["pid"] != "1234567890123" {
		t.Errorf("broadcast = %q %v", event, payload)
	}
}

func TestHandlerServesThePage(t *testing.T) {
	broadcast := make(chan model.Message)
	handler := Handler(ServerConfig{Broadcast: broadcast, Login: func(pin string) model.Message {
		return model.Message{Event: model.EventSrmError, Payload: model.SrmError{Message: "no card", Reason: "no_card"}}
	}})
	httpServer := httptest.NewServer(handler)
	defer httpServer.Close()
	// closing the channel stops sending the messages
	defer close(broadcast)

	resp, err := http.Get(httpServer.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	page, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Type"), "text/html") ||
		!strings.Contains(string(page), "NHSO SRM Login") {
		t.Errorf("GET / = %d %q %q", resp.StatusCode, resp.Header.Get("Content-Type"), page)
	}
}

func errorOf(t *testing.T, msg model.Message) model.SrmError {
	t.Helper()
	if msg.Event != model.EventSrmError {
		t.Fatalf("got %+v, want %s", msg, model.EventSrmError)
	}
	// over the socket the payload is decoded as the map, so change it to the struct
	data, _ := json.Marshal(msg.Payload)
	var e model.SrmError
	if err := json.Unmarshal(data, &e); err != nil {
		t.Fatalf("bad payload %v", msg.Payload)
	}
	return e
}

func receivePin(t *testing.T, pins chan string) string {
	t.Helper()
	select {
	case pin := <-pins:
		return pin
	case <-time.After(time.Second):
		return ""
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

func wsURL(url string) string {
	return strings.Replace(url, "http://", "ws://", 1) + "/ws"
}

func dialWS(t *testing.T, url string, origin string) *websocket.Conn {
	t.Helper()
	header := http.Header{}
	header.Set("Origin", origin)
	conn, _, err := websocket.DefaultDialer.Dial(wsURL(url), header)
	if err != nil {
		t.Fatalf("dial error %v", err)
	}
	return conn
}

func sendWS(t *testing.T, conn *websocket.Conn, message string) {
	t.Helper()
	conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if err := conn.WriteMessage(websocket.TextMessage, []byte(message)); err != nil {
		t.Fatalf("write error %v", err)
	}
}

func readWS(t *testing.T, conn *websocket.Conn) model.Message {
	t.Helper()
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, data, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read error %v", err)
	}
	var msg model.Message
	if err := json.Unmarshal(data, &msg); err != nil {
		t.Fatalf("bad message %s %v", data, err)
	}
	return msg
}

// socketIOClient is a small socket.io v4 client on the polling transport. A poll is a request that
// the server holds until it has a packet, and two polls of one session must never overlap.
type socketIOClient struct {
	t      *testing.T
	base   string
	sid    string
	origin string
	client *http.Client
}

// socketIORequest sends one request of the socket.io handshake.
func socketIORequest(url string, method string, body string, origin string) (string, int, error) {
	c := &socketIOClient{t: nil, base: url + "/socket.io/?EIO=4&transport=polling", origin: origin,
		client: &http.Client{Timeout: 5 * time.Second}}
	return c.request(method, c.base, body)
}

func dialSocketIO(t *testing.T, url string, origin string) *socketIOClient {
	t.Helper()
	c := &socketIOClient{t: t, base: url + "/socket.io/?EIO=4&transport=polling", origin: origin,
		client: &http.Client{Timeout: 5 * time.Second}}
	body, status, err := c.request("GET", c.base, "")
	if err != nil || status != http.StatusOK {
		t.Fatalf("handshake = %d %q %v", status, body, err)
	}
	// the open packet: 0{"sid":"..","upgrades":["websocket"],..}
	var open struct {
		Sid string `json:"sid"`
	}
	if err := json.Unmarshal([]byte(strings.TrimPrefix(body, "0")), &open); err != nil || open.Sid == "" {
		t.Fatalf("bad handshake %q %v", body, err)
	}
	c.sid = open.Sid
	return c
}

func (c *socketIOClient) request(method string, url string, body string) (string, int, error) {
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		return "", 0, err
	}
	if body != "" {
		req.Header.Set("Content-Type", "text/plain; charset=UTF-8")
	}
	if c.origin != "" {
		req.Header.Set("Origin", c.origin)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return string(data), resp.StatusCode, nil
}

// post sends the packets to the server, the server answers "ok".
func (c *socketIOClient) post(t *testing.T, packets string) {
	t.Helper()
	body, status, err := c.request("POST", c.base+"&sid="+c.sid, packets)
	if err != nil || status != http.StatusOK || body != "ok" {
		t.Fatalf("post %q = %d %q %v", packets, status, body, err)
	}
}

// pollUntil polls until a packet that starts with prefix comes, the other packets are skipped.
func (c *socketIOClient) pollUntil(t *testing.T, prefix string) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		body, status, err := c.request("GET", c.base+"&sid="+c.sid, "")
		if err != nil || status != http.StatusOK {
			t.Fatalf("poll = %d %q %v", status, body, err)
		}
		for _, packet := range strings.Split(body, "\x1e") {
			if strings.HasPrefix(packet, prefix) {
				return packet
			}
		}
	}
	t.Fatalf("no packet that starts with %q", prefix)
	return ""
}

// pollEvent polls until the event comes and returns its name with the payload object.
// The event packet is 42["event",{..}].
func (c *socketIOClient) pollEvent(t *testing.T, event string) (string, map[string]any) {
	t.Helper()
	packet := c.pollUntil(t, `42["`+event+`"`)
	var args []any
	if err := json.Unmarshal([]byte(strings.TrimPrefix(packet, "42")), &args); err != nil || len(args) != 2 {
		t.Fatalf("bad event packet %q %v", packet, err)
	}
	payload, _ := args[1].(map[string]any)
	return args[0].(string), payload
}
