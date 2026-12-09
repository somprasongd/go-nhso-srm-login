package model

import "encoding/json"

// Events between the web page and the agent.
//
// The agent broadcasts EventSrmCard, EventSrmRemoved and EventSrmError to every client.
// The client sends EventSrmLogin with the PIN then gets EventSrmToken or EventSrmError back,
// those are sent to only that client because they are the answer of its request.
const (
	EventSrmCard    = "srm-card"
	EventSrmRemoved = "srm-removed"
	EventSrmError   = "srm-error"
	EventSrmLogin   = "srm-login"
	EventSrmToken   = "srm-token"
)

// SrmCard is the inserted card that is read and ready to serve the login request, send with EventSrmCard.
type SrmCard struct {
	// citizen id 13 digits
	Pid      string `json:"pid"`
	FullName string `json:"full_name"`
	// false when the NHSO applet on the card is not activated, so it can not login
	Activated  bool   `json:"activated"`
	ReaderName string `json:"reader_name"`
}

// SrmToken is the token of the NHSO SRM that got from the card login, send with EventSrmToken.
type SrmToken struct {
	Pid          string `json:"pid"`
	FullName     string `json:"full_name"`
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token,omitempty"`
}

// SrmError is the error of the agent, send with EventSrmError.
type SrmError struct {
	Message string `json:"message"`
	// such as pin_wrong, pin_blocked, pin_rejected, card_not_activated, card_not_registered, no_card and server_error
	Reason    string `json:"reason"`
	TriesLeft int    `json:"tries_left,omitempty"`
}

// MarshalJSON keeps tries_left of the wrong PIN even when it is 0, the page must be able
// to tell "no try left" from "not about the PIN".
func (e SrmError) MarshalJSON() ([]byte, error) {
	type plain SrmError
	if e.Reason != "pin_wrong" {
		return json.Marshal(plain(e))
	}
	return json.Marshal(struct {
		plain
		TriesLeft int `json:"tries_left"`
	}{plain(e), e.TriesLeft})
}
