package agent

import (
	"errors"
	"fmt"
	"testing"

	"github.com/somprasongd/go-nhso-srm-login/pkg/model"
	"github.com/somprasongd/go-nhso-srm-login/pkg/srm"
)

func TestTokenMessage(t *testing.T) {
	msg := tokenMessage(&srm.LoginResult{Pid: "1234567890123", FullName: "สมชาย ใจดี", AccessToken: "ACCESS", RefreshToken: "REFRESH"})

	want := model.SrmToken{Pid: "1234567890123", FullName: "สมชาย ใจดี", AccessToken: "ACCESS", RefreshToken: "REFRESH"}
	if msg.Event != model.EventSrmToken || msg.Payload.(model.SrmToken) != want {
		t.Errorf("message = %+v, want event %s with %+v", msg, model.EventSrmToken, want)
	}
}

func TestErrorMessage(t *testing.T) {
	tests := []struct {
		err  error
		want model.SrmError
	}{
		{&srm.Error{Reason: srm.ReasonPinWrong, Message: "PIN ไม่ถูกต้อง", TriesLeft: 2},
			model.SrmError{Message: "PIN ไม่ถูกต้อง", Reason: "pin_wrong", TriesLeft: 2}},
		{srm.NoCard, model.SrmError{Message: srm.NoCard.Message, Reason: "no_card"}},
		// the error that wraps the error of the srm package
		{fmt.Errorf("read card: %w", srm.Busy),
			model.SrmError{Message: "read card: " + srm.Busy.Message, Reason: "busy"}},
		// the other error is told as the server error
		{errors.New("the daemon is stopped"),
			model.SrmError{Message: "the daemon is stopped", Reason: "server_error"}},
	}
	for _, tt := range tests {
		msg := errorMessage(tt.err)
		if msg.Event != model.EventSrmError || msg.Payload.(model.SrmError) != tt.want {
			t.Errorf("message of %v = %+v, want %+v", tt.err, msg, tt.want)
		}
	}
}
