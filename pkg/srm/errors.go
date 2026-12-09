package srm

import (
	"errors"
	"fmt"
)

// Reason of the Error, use it to show the message to the user properly.
type Reason string

const (
	ReasonPinWrong      Reason = "pin_wrong"
	ReasonPinBlocked    Reason = "pin_blocked"
	ReasonPinRejected   Reason = "pin_rejected"
	ReasonNotActivated  Reason = "card_not_activated"
	ReasonNotRegistered Reason = "card_not_registered"
	ReasonNoCard        Reason = "no_card"
	ReasonBusy          Reason = "busy"
	ReasonCard          Reason = "card_error"
	ReasonTransport     Reason = "card_comm_error"
	ReasonServer        Reason = "server_error"
	ReasonTokenFile     Reason = "token_file_error"
	ReasonInvalidPin    Reason = "invalid_pin"
	ReasonCanceled      Reason = "canceled"
)

// Error is the error of the SRM login.
type Error struct {
	Reason    Reason
	Message   string
	TriesLeft int
	// HTTP status code when the NHSO server answered with the error
	StatusCode int
	Err        error
}

func (e *Error) Error() string {
	return e.Message
}

func (e *Error) Unwrap() error {
	return e.Err
}

// error of the card such as the unexpected status word, the card is still connected
func cardError(format string, a ...interface{}) error {
	return &Error{Reason: ReasonCard, Message: fmt.Sprintf(format, a...)}
}

// error of the communication such as the card was removed, it is not the error of the card status
func transportError(err error) error {
	return &Error{Reason: ReasonTransport, Message: "การสื่อสารกับบัตรล้มเหลว กรุณาเสียบบัตรให้แน่นแล้วลองใหม่", Err: err}
}

// the caller stopped the login, err is the error of its context
func canceledError(err error) error {
	return &Error{Reason: ReasonCanceled, Message: "ยกเลิกการล็อกอินแล้ว", Err: err}
}

// NoCard is returned when login is requested but there is no card in the reader.
var NoCard = &Error{Reason: ReasonNoCard, Message: "ไม่มีบัตรในเครื่องอ่าน กรุณาเสียบบัตรประชาชน"}

// Busy is returned when there is another login request waiting.
var Busy = &Error{Reason: ReasonBusy, Message: "มีการล็อกอินอื่นทำงานอยู่ กรุณารอสักครู่แล้วลองใหม่"}

// Timeout is returned when the daemon does not answer the login request in time.
var Timeout = &Error{Reason: ReasonBusy, Message: "agent ไม่ตอบคำขอล็อกอิน กรุณาตรวจสอบว่า agent ยังทำงานอยู่"}

// ReasonOf gets the reason of the error, it is ReasonServer when err is not the Error of this package.
func ReasonOf(err error) Reason {
	var e *Error
	if errors.As(err, &e) {
		return e.Reason
	}
	return ReasonServer
}
