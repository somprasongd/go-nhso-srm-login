package server

import (
	"log"

	"github.com/somprasongd/go-nhso-srm-login/pkg/model"
	socketio "github.com/somprasongd/go-socketio-v4"
	"github.com/somprasongd/go-socketio-v4/engineio"
)

type socketIO struct {
	*socketio.Server
	ns *socketio.Namespace
}

// NewSocketIO returns the socket.io v4 server, it speaks the same events as the WebSocket.
// login answers the "srm-login" request, nil ignores it.
// allowedOrigins is the list for engineio.Options.AllowedOrigins, "*" is any origin.
func NewSocketIO(login func(pin string) model.Message, allowedOrigins []string) *socketIO {
	srv := socketio.New(&engineio.Options{AllowedOrigins: allowedOrigins})
	ns := srv.DefaultNamespace()
	s := &socketIO{Server: srv, ns: ns}

	ns.OnConnect(func(c *socketio.Socket) {
		c.SetData(&loginGate{})
		log.Println("socket.io connected:", c.ID())
	})
	ns.OnDisconnect(func(c *socketio.Socket, reason string) {
		log.Println("socket.io closed", reason)
	})
	if login != nil {
		ns.OnEvent(model.EventSrmLogin, func(c *socketio.Socket, args []any, ack func(response ...any)) {
			pin := ""
			if len(args) > 0 {
				if payload, ok := args[0].(map[string]any); ok {
					pin, _ = payload["pin"].(string)
				}
			}
			// the login takes seconds, run it apart from the read loop of this client
			go func() {
				// the answer has the token, so it is sent to only this client
				var reply model.Message
				if gate, ok := c.GetData().(*loginGate); ok {
					reply = gate.loginOnce(pin, login)
				} else {
					reply = login(pin)
				}
				if err := c.Emit(reply.Event, reply.Payload); err != nil {
					log.Printf("socket.io: send the login answer: %v", err)
				}
			}()
		})
	}
	return s
}

// Broadcast sends the message to every client.
func (s *socketIO) Broadcast(msg model.Message) {
	s.ns.Emit(msg.Event, msg.Payload)
}

// Close ends every session of the clients.
func (s *socketIO) Close() {
	s.EngineIO().Close()
}
