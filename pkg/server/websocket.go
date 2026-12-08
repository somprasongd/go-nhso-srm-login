package server

import (
	"encoding/json"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/somprasongd/go-nhso-srm-login/pkg/model"
)

// writeWait is the time allowed to write a message to the client.
const writeWait = 10 * time.Second

// readLimit is the largest message from the client, the login message is only a few bytes.
const readLimit = 4096

type connection struct {
	ws *websocket.Conn
	// the broadcast and the answer of the login can be written at the same time
	writeMutex sync.Mutex
	gate       loginGate
}

func (c *connection) write(payload []byte) error {
	c.writeMutex.Lock()
	defer c.writeMutex.Unlock()
	c.ws.SetWriteDeadline(time.Now().Add(writeWait))
	return c.ws.WriteMessage(websocket.TextMessage, payload)
}

// subscriber is the connected clients, they change while the broadcast runs.
type subscriber struct {
	mu      sync.Mutex
	clients map[*connection]bool
}

func (s *subscriber) register(c *connection) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.clients == nil {
		s.clients = make(map[*connection]bool)
	}
	s.clients[c] = true
}

func (s *subscriber) unregister(c *connection) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.clients, c)
}

type ws struct {
	subscriber
	upgrader websocket.Upgrader
	// nil ignores the login request
	login func(pin string) model.Message
}

// NewWS returns the WebSocket server of /ws. login answers the "srm-login" request, nil ignores it.
// allowOrigin reports whether the web page of the Origin header may connect.
func NewWS(login func(pin string) model.Message, allowOrigin func(origin string) bool) *ws {
	return &ws{
		upgrader: websocket.Upgrader{
			ReadBufferSize:  1024,
			WriteBufferSize: 1024,
			// the policy of the agent is checked here, not the same origin policy of the browser
			CheckOrigin: func(r *http.Request) bool { return allowOrigin(r.Header.Get("Origin")) },
		},
		login: login,
	}
}

// replyLogin answers the "srm-login" request of this client, the other messages are ignored.
// It blocks while the login runs, so the caller runs it apart from the read loop.
func (s *ws) replyLogin(c *connection, message []byte) {
	var msg model.Message
	if s.login == nil || json.Unmarshal(message, &msg) != nil || msg.Event != model.EventSrmLogin {
		return
	}
	pin := ""
	if payload, ok := msg.Payload.(map[string]any); ok {
		pin, _ = payload["pin"].(string)
	}
	// the answer has the token, so it is sent to only this client
	reply := c.gate.loginOnce(pin, s.login)
	m, _ := json.Marshal(reply)
	if err := c.write(m); err != nil {
		log.Printf("websocket: send the login answer: %v", err)
	}
}

func (s *ws) Handler(w http.ResponseWriter, r *http.Request) {
	// the origin that is not allowed is refused with 403 by the upgrader
	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Println(err)
		return
	}
	c := &connection{ws: conn}
	s.register(c)
	defer s.unregister(c)
	defer conn.Close()
	conn.SetReadLimit(readLimit)
	for {
		// the reading goes on while the login runs, so the client that goes away is noticed
		_, message, err := conn.ReadMessage()
		if err != nil {
			log.Println("read failed:", err)
			break
		}
		go s.replyLogin(c, message)
	}
}

// Broadcast sends the message to every client.
func (s *ws) Broadcast(msg model.Message) {
	m, _ := json.Marshal(msg)
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.clients {
		// the connection that can not be written is closed by its read loop
		if err := c.write(m); err != nil {
			log.Printf("websocket: send the broadcast: %v", err)
		}
	}
}

// Close ends the connection of every client.
func (s *ws) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.clients {
		_ = c.ws.Close()
	}
}
