package server

import (
	"sync/atomic"

	"github.com/somprasongd/go-nhso-srm-login/pkg/model"
	"github.com/somprasongd/go-nhso-srm-login/pkg/srm"
)

// loginGate lets one login run on a connection at a time.
type loginGate struct {
	running atomic.Bool
}

// loginOnce answers the login request of one connection. The request that comes while the login of
// the same connection is still running is answered busy and never reaches the card: the page that
// sends its PIN twice, by the double click or the retry timer, must not make the card verify the
// same PIN twice, because the card is locked after 3 wrong PINs.
func (g *loginGate) loginOnce(pin string, login func(pin string) model.Message) model.Message {
	switch {
	case pin == "":
		return model.Message{Event: model.EventSrmError, Payload: model.SrmError{
			Message: "กรุณากรอก PIN ของบัตร", Reason: "no_pin"}}
	case !g.running.CompareAndSwap(false, true):
		return model.Message{Event: model.EventSrmError, Payload: model.SrmError{
			Message: "มีการล็อกอินของหน้าเว็บนี้ทำงานอยู่ กรุณารอให้เสร็จก่อน", Reason: string(srm.ReasonBusy)}}
	}
	defer g.running.Store(false)
	return login(pin)
}
