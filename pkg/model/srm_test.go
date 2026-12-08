package model

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTriesLeftOfTheWrongPin(t *testing.T) {
	data, err := json.Marshal(Message{Event: EventSrmError, Payload: SrmError{Message: "m", Reason: "pin_wrong"}})
	if err != nil || !strings.Contains(string(data), `"tries_left":0`) {
		t.Errorf("%s %v, want tries_left 0", data, err)
	}
	data, err = json.Marshal(SrmError{Message: "m", Reason: "server_error"})
	if err != nil || string(data) != `{"message":"m","reason":"server_error"}` {
		t.Errorf("%s %v, want no tries_left", data, err)
	}
}
