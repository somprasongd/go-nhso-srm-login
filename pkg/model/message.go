package model

// Message is the message between the agent and the web page, it is the same as go-thai-smartcard.
type Message struct {
	Event   string `json:"event"`
	Payload any    `json:"payload,omitempty"`
}
