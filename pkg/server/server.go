package server

import (
	_ "embed"
	"log"
	"net/http"

	"github.com/somprasongd/go-nhso-srm-login/pkg/model"
)

//go:embed index.html
var indexPage []byte

// ServerConfig configures Serve and Handler.
type ServerConfig struct {
	// Listen is the address to serve such as 127.0.0.1:9899. 127.0.0.1 serves only this computer,
	// the web app on the other computer needs 0.0.0.0:9899 together with AllowedOrigins.
	Listen string
	// AllowedOrigins are the origins of the web pages that may connect such as https://hospital.example.com.
	// Empty or "*" allows every web page, then any web page that the user opens can read the card holder
	// and can lock the card by sending the wrong PIN 3 times.
	// The request without the Origin header is not from a web page, it is always allowed.
	AllowedOrigins []string
	// Broadcast receives the messages to send to every client such as srm-card and srm-removed.
	// Closing it stops the sending, the agent must not send after that.
	Broadcast chan model.Message
	// Login handles the "srm-login" request, its answer is sent back to only the client that requested it.
	// nil makes the agent ignore the request.
	Login func(pin string) model.Message
}

// Serve serves the web page, the WebSocket at /ws and socket.io at /socket.io/.
// It blocks and returns the error of the listener.
func Serve(cfg ServerConfig) error {
	log.Println("Serving at http://" + cfg.Listen)
	return http.ListenAndServe(cfg.Listen, Handler(cfg))
}

// Handler returns the http handler of the agent and starts sending the broadcast messages.
func Handler(cfg ServerConfig) http.Handler {
	socketServer := NewSocketIO(cfg.Login, cfg.originList())
	webSocket := NewWS(cfg.Login, cfg.AllowOrigin)
	go func() {
		// nil channel blocks forever, closing the channel stops this goroutine
		for msg := range cfg.Broadcast {
			socketServer.Broadcast(msg)
			webSocket.Broadcast(msg)
		}
		socketServer.Close()
		webSocket.Close()
	}()

	mux := http.NewServeMux()
	mux.Handle("/socket.io/", socketServer)
	mux.Handle("/ws", http.HandlerFunc(webSocket.Handler))
	mux.HandleFunc("/", servePage(indexPage))
	return mux
}

// originList is AllowedOrigins in the form that socket.io wants, "*" is any origin.
func (c ServerConfig) originList() []string {
	for _, allowed := range c.AllowedOrigins {
		if allowed == "*" {
			return []string{"*"}
		}
	}
	if len(c.AllowedOrigins) == 0 {
		return []string{"*"}
	}
	return c.AllowedOrigins
}

// AllowOrigin reports whether the web page of the origin may connect, "" is not a web page.
func (c ServerConfig) AllowOrigin(origin string) bool {
	if origin == "" {
		return true
	}
	for _, allowed := range c.AllowedOrigins {
		if allowed == "*" || allowed == origin {
			return true
		}
	}
	return len(c.AllowedOrigins) == 0
}

// servePage writes the page with the content type, so the Thai text is right without sniffing.
func servePage(page []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(page)
	}
}
