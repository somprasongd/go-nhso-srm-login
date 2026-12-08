package agent

import (
	"context"
	"errors"
	"log"
	"sync/atomic"
	"time"

	"github.com/somprasongd/go-nhso-srm-login/pkg/model"
	"github.com/somprasongd/go-nhso-srm-login/pkg/srm"
	"github.com/somprasongd/go-thai-smartcard/v6/pkg/smc"
	"github.com/somprasongd/go-thai-smartcard/v6/pkg/transport"
)

// connectRetries and connectRetryDelay are the same as go-thai-smartcard: the
// card may be held for a moment by the handle that is closing, or by the
// smart card service that probes a new card, and such a holder lets go quickly.
const (
	connectRetries    = 10
	connectRetryDelay = 25 * time.Millisecond
)

// Agent logins to NHSO SRM with the inserted card for the web page.
// It reads the card with go-thai-smartcard and logins with pkg/srm.
type Agent struct {
	// nil is the PC/SC transport of the machine, the test sets its own one
	Transport transport.Transport
	// nil is every attached reader
	ReaderName *string
	// nil is srm.DefaultOptions()
	Srm *srm.Options

	// the login requests that wait for the inserted card
	login chan *loginRequest
	// a login is waiting or running
	busy atomic.Bool
}

func New() *Agent {
	return &Agent{login: make(chan *loginRequest, 8)}
}

// Start waits for the card then serves the login request of the web page until the card is
// removed, the same way as smc.StartDaemonCtx of go-thai-smartcard.
// It blocks until ctx is done or the reader fails such as it is unplugged,
// so the caller must call it again when the error is not ctx.Err().
func (a *Agent) Start(ctx context.Context, broadcast chan model.Message) error {
	t, err := a.transport()
	if err != nil {
		return err
	}
	defer t.Close()
	if a.Srm == nil {
		a.Srm = srm.DefaultOptions()
	}

	// the session must be closed however the loop ends, the session that is left open makes
	// the reader report that the card is locked until the card is removed
	var current *insertedCard
	defer func() {
		if current != nil {
			current.release()
		}
	}()

	for {
		reader, err := a.waitPresent(ctx, t)
		if err != nil {
			return err
		}

		log.Printf("Connecting to card with %s", reader)
		inserted := readCard(t, reader)
		current = inserted
		if inserted.readErr != nil {
			log.Printf("read card error %s", inserted.readErr)
			broadcastMessage(broadcast, errorMessage(inserted.readErr))
		} else {
			broadcastMessage(broadcast, model.Message{Event: model.EventSrmCard, Payload: model.SrmCard{
				Pid:        inserted.identity.Pid,
				FullName:   inserted.identity.FullName,
				Activated:  inserted.activated,
				ReaderName: reader,
			}})
		}

		log.Println("Waiting for a Card Removed")
		err = a.waitRemoval(ctx, t, inserted)
		inserted.release()
		if err != nil {
			return err
		}
		broadcastMessage(broadcast, model.Message{Event: model.EventSrmRemoved, Payload: model.SrmCard{ReaderName: reader}})
	}
}

// transport returns the transport to read the card, it is created when the agent has none.
func (a *Agent) transport() (transport.Transport, error) {
	if a.Transport != nil {
		// the caller owns it and closes it
		return &borrowedTransport{Transport: a.Transport}, nil
	}
	return smc.NewTransport()
}

// borrowedTransport is the transport of the caller, Close does nothing because it is not ours.
type borrowedTransport struct {
	transport.Transport
}

func (t *borrowedTransport) Close() error { return nil }

// readers returns the readers to watch.
func (a *Agent) readers(t transport.Transport) ([]string, error) {
	if a.ReaderName != nil {
		return []string{*a.ReaderName}, nil
	}
	readers, err := t.ListReaders()
	if err != nil {
		return nil, err
	}
	if len(readers) == 0 {
		return nil, smc.ErrNoReaders
	}
	return readers, nil
}

// cardEvent is the answer of one bounded wait of the transport.
type cardEvent struct {
	index int
	err   error
}

// waitPresent waits for a card and answers the login request that there is no card.
// The wait of the transport is bounded, so the readers are listed again on each idle
// window to see the reader that is plugged in after the agent started.
func (a *Agent) waitPresent(ctx context.Context, t transport.Transport) (string, error) {
	for {
		readers, err := a.readers(t)
		if err != nil {
			return "", err
		}

		// the transport keeps the reader state between the waits, so two waits must never
		// run at the same time: the next one starts only after this one has answered
		event := make(chan cardEvent, 1)
		go func() {
			index, err := t.WaitCardPresent(ctx, readers)
			event <- cardEvent{index, err}
		}()
		waiting := true
		var e cardEvent
		for waiting {
			select {
			case e = <-event:
				waiting = false
			case req := <-a.login:
				req.reply <- loginAnswer{err: srm.NoCard}
			}
		}
		switch {
		case errors.Is(e.err, transport.ErrCardTimeout):
			// nothing happened in this window
			continue
		case e.err != nil:
			return "", e.err
		case e.index < 0 || e.index >= len(readers):
			// the backend answered nothing useful, go round
			continue
		}
		log.Println("Card inserted")
		return readers[e.index], nil
	}
}

// waitRemoval waits for the card to be removed and serves the login request while it is inserted.
func (a *Agent) waitRemoval(ctx context.Context, t transport.Transport, inserted *insertedCard) error {
	// only the reader of this card, the other readers are empty and would answer the removal at once
	watch := []string{inserted.reader}
	for {
		removed := make(chan error, 1)
		go func() {
			_, err := t.WaitCardRemove(ctx, watch)
			removed <- err
		}()
		waiting := true
		var err error
		for waiting {
			// the removal is checked first, so the card that was taken out does not get the next PIN
			select {
			case err = <-removed:
				waiting = false
				continue
			default:
			}
			select {
			case err = <-removed:
				waiting = false
			case req := <-a.login:
				a.serveLogin(inserted, req)
			}
		}
		if !errors.Is(err, transport.ErrCardTimeout) {
			return err
		}
	}
}

// broadcastMessage sends the message to every web page.
func broadcastMessage(broadcast chan model.Message, msg model.Message) {
	if broadcast != nil {
		broadcast <- msg
	}
}

// insertedCard is the inserted card that serves the login request until it is removed.
//
// The card is open only while a command is sent to it: the session of go-thai-smartcard holds a
// PC/SC transaction, and a transaction that is held while nothing is sent to the card keeps the
// other programs that use the card waiting, or makes them reset the card to get it back.
// On the development machine the NHSO Single Sign-On program that was still running reset the
// card after about 5 seconds of such a transaction, and without the transaction the same card
// answered after any idle time.
type insertedCard struct {
	reader string
	t      transport.Transport
	// the open session, nil while the agent does not talk to the card
	card      transport.Card
	atr       []byte
	identity  srm.Identity
	activated bool
	// the error when the card can not be read, every login request gets it
	readErr error
}

// readCard connects to the card in reader, reads the card holder and checks that the NHSO applet
// is activated, then closes the session. It does not send the PIN to the card.
// It always returns the insertedCard: the card that can not be read has readErr,
// so the login request gets the error instead of waiting until the card is removed.
func readCard(t transport.Transport, reader string) *insertedCard {
	inserted := &insertedCard{reader: reader, t: t}
	if err := inserted.open(); err != nil {
		return inserted
	}
	activated, err := srm.IsActivated(inserted.card)
	if err != nil {
		inserted.fail(err)
		return inserted
	}
	inserted.activated = activated
	inserted.release()
	return inserted
}

// open connects the card and reads the card holder.
//
// The first call learns who the card holder is. The next calls are for the login, they must find
// the same card holder that the web page was told: the card is not held between the requests,
// so it could have been taken out and another card could be in the reader.
// When the card can not be opened, the error is kept for every login request until the card is removed.
func (c *insertedCard) open() error {
	card, err := connect(c.t, c.reader)
	if err != nil {
		return c.fail(connectError(err)).readErr
	}
	c.card = card
	status, err := card.Status()
	if err != nil {
		return c.fail(&srm.Error{Reason: srm.ReasonTransport,
			Message: "การสื่อสารกับบัตรล้มเหลว กรุณาเสียบบัตรให้แน่นแล้วลองใหม่", Err: err}).readErr
	}
	identity, err := ReadIdentity(card, status.Atr)
	if err != nil {
		return c.fail(err).readErr
	}
	if c.identity.Pid != "" && identity.Pid != c.identity.Pid {
		// no_card so that srm.IsActivated passes it on and the web page asks for the card again
		return c.fail(&srm.Error{Reason: srm.ReasonNoCard,
			Message: "บัตรในเครื่องอ่านไม่ใช่ใบเดิม กรุณาถอดบัตรแล้วเสียบใหม่"}).readErr
	}
	c.atr = status.Atr
	c.identity = identity
	return nil
}

// fail is the card that can not be used: the session is closed and the error is kept for every login request.
func (c *insertedCard) fail(err error) *insertedCard {
	c.release()
	c.readErr = err
	return c
}

// release closes the session of the card, nothing is done when it is already closed.
func (c *insertedCard) release() {
	if c.card != nil {
		if err := c.card.Disconnect(); err != nil {
			log.Printf("Error disconnecting card: %v", err)
		}
		c.card = nil
	}
}

// reconnect connects the card again after it was reset, see session.
// open makes sure that the card holder is the one that the web page was told.
func (c *insertedCard) reconnect() error {
	c.release()
	return c.open()
}

// connect opens the session with the card, the busy answer is retried for a moment
// because it is transient, the same as go-thai-smartcard does.
func connect(t transport.Transport, reader string) (transport.Card, error) {
	for attempt := 0; ; attempt++ {
		card, err := t.Connect(reader)
		if err == nil || !errors.Is(err, transport.ErrCardBusy) || attempt >= connectRetries {
			return card, err
		}
		time.Sleep(connectRetryDelay)
	}
}

// connectError is the message of the card that can not be opened.
func connectError(err error) error {
	if errors.Is(err, transport.ErrCardBusy) {
		return &srm.Error{Reason: srm.ReasonTransport,
			Message: "บัตรถูกใช้งานอยู่โดยโปรแกรมอื่น กรุณาปิดโปรแกรมนั้นแล้วถอดบัตรกลับมาเสียบใหม่", Err: err}
	}
	return &srm.Error{Reason: srm.ReasonTransport,
		Message: "เชื่อมต่อกับบัตรไม่ได้ กรุณาถอดบัตรกลับมาเสียบใหม่", Err: err}
}
