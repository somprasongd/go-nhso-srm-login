package agent

import (
	"errors"
	"log"
	"time"

	"github.com/somprasongd/go-nhso-srm-login/pkg/model"
	"github.com/somprasongd/go-nhso-srm-login/pkg/srm"
)

// the daemon may be busy with the other request, so wait for a while
var loginQueueTimeout = 5 * time.Second

// the login takes about 10 seconds, but the web browser may be slow to open
var loginTimeout = 90 * time.Second

// loginRequest is the request that waits for the inserted card to login.
type loginRequest struct {
	pin   string
	reply chan loginAnswer
	// closed when the web page stops waiting, so the PIN is not sent to the card
	cancel chan struct{}
}

type loginAnswer struct {
	result *srm.LoginResult
	err    error
}

// Login asks the agent that started by Start to login NHSO SRM with the inserted card.
//
// The PIN is sent to the card only one time per request, the card will be locked after 3 wrong PINs,
// so the web page must not call it again automatically with the same PIN.
// It returns srm.NoCard when there is no card in the reader.
func (a *Agent) Login(pin string) (*srm.LoginResult, error) {
	req := &loginRequest{pin: pin, reply: make(chan loginAnswer, 1), cancel: make(chan struct{})}
	defer close(req.cancel)
	select {
	case a.login <- req:
	case <-time.After(loginQueueTimeout):
		return nil, srm.Busy
	}
	select {
	case answer := <-req.reply:
		return answer.result, answer.err
	case <-time.After(loginTimeout):
		return nil, srm.Timeout
	}
}

// LoginMessage is the same as Login but returns the message to send back to the web page that requested it,
// the event is srm-token or srm-error.
func (a *Agent) LoginMessage(pin string) model.Message {
	result, err := a.Login(pin)
	if err != nil {
		return errorMessage(err)
	}
	return tokenMessage(result)
}

// tokenMessage is the message of the login result.
func tokenMessage(result *srm.LoginResult) model.Message {
	return model.Message{Event: model.EventSrmToken, Payload: model.SrmToken{
		Pid:          result.Pid,
		FullName:     result.FullName,
		AccessToken:  result.AccessToken,
		RefreshToken: result.RefreshToken,
	}}
}

// errorMessage is the message of the error, the reason tells the web page how to show it.
func errorMessage(err error) model.Message {
	var e *srm.Error
	reason := model.SrmError{Message: err.Error(), Reason: string(srm.ReasonOf(err))}
	if errors.As(err, &e) {
		reason.TriesLeft = e.TriesLeft
	}
	return model.Message{Event: model.EventSrmError, Payload: reason}
}

// serveLogin logins with the inserted card, it is called one request at a time by the loop of Start.
// The card is open only for the time of this login, see insertedCard.
func (a *Agent) serveLogin(inserted *insertedCard, req *loginRequest) {
	select {
	case <-req.cancel:
		// the web page went away, so do not send the PIN to the card
		return
	default:
	}
	var result *srm.LoginResult
	var err error
	if inserted.readErr != nil {
		err = inserted.readErr
	} else if err = inserted.open(); err == nil {
		defer inserted.release()
		result, err = (&session{inserted: inserted}).login([]byte(req.pin), a.Srm)
	}
	if err != nil {
		log.Printf("SRM login error %s", err)
	}
	req.reply <- loginAnswer{result: result, err: err}
}
