package agent

import (
	"context"
	"sync"

	"github.com/somprasongd/go-nhso-srm-login/pkg/srm"
	"github.com/somprasongd/go-thai-smartcard/v6/pkg/transport"
)

// Card is the card of one reader, for a program that watches the readers itself instead of
// running Agent, such as a program that reads the card for other work too.
//
// The card is open only while a command is sent to it, so it may wait for the PIN for any time.
// A card that was reset while the login waits for the NHSO server is connected again, but never
// after the PIN was sent.
//
// The program must not use the card of this reader for other work while ReadCard or Login runs.
// Read the card again after it was taken out, or after an error with srm.ReasonTransport or
// srm.ReasonNoCard.
type Card struct {
	// what was read by ReadCard, a Login of another goroutine does not change it
	identity  srm.Identity
	activated bool

	mu       sync.Mutex
	inserted *insertedCard
}

// ReadCard reads the card holder in reader and checks the NHSO applet. It never sends the PIN.
// t stays the transport of the caller, and it must stay open while the Card is used.
func ReadCard(t transport.Transport, reader string) (*Card, error) {
	inserted := readCard(t, reader)
	if inserted.readErr != nil {
		return nil, inserted.readErr
	}
	return &Card{identity: inserted.identity, activated: inserted.activated, inserted: inserted}, nil
}

// Identity is the card holder.
func (c *Card) Identity() srm.Identity {
	return c.identity
}

// Activated is false when the NHSO applet on the card is not ready, so the card can not login.
func (c *Card) Activated() bool {
	return c.activated
}

// Login sends the PIN to the card only one time and clears it, see srm.LoginContext.
// It returns srm.Busy when another Login of this Card is running.
func (c *Card) Login(ctx context.Context, pin []byte, opts *srm.Options) (*srm.LoginResult, error) {
	defer func() {
		for i := range pin {
			pin[i] = 0
		}
	}()
	if !c.mu.TryLock() {
		return nil, srm.Busy
	}
	defer c.mu.Unlock()
	if c.inserted.readErr != nil {
		return nil, c.inserted.readErr
	}
	if err := c.inserted.open(); err != nil {
		return nil, err
	}
	defer c.inserted.release()
	return (&session{inserted: c.inserted}).login(ctx, pin, opts)
}
