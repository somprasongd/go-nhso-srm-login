package agent

import (
	"context"
	"log"

	"github.com/somprasongd/go-nhso-srm-login/pkg/srm"
)

// session is the card of one login.
//
// The card may be reset while the login waits for the NHSO server: another program that wants
// the card may reset it to get it back, and after a reset every answer of the card is an error
// until the card is connected again. So the session connects the card again and sends the
// command once more, but never after the PIN was sent: the PIN must go to the card only one
// time per request, the card is locked after 3 wrong PINs.
type session struct {
	inserted *insertedCard
	// the PIN was sent to the card
	pinSent bool
}

func (s *session) Transmit(cmd []byte) ([]byte, error) {
	if s.inserted.card == nil {
		// the card was gone when it was connected again
		return nil, s.inserted.readErr
	}
	if cmd[0] == 0x80 && cmd[1] == 0x20 {
		s.pinSent = true
	}
	resp, err := s.inserted.card.Transmit(cmd)
	if err == nil || s.pinSent {
		return resp, err
	}
	log.Printf("the card does not answer (%v), connect it again and send the command once more", err)
	if err := s.inserted.reconnect(); err != nil {
		return nil, err
	}
	return s.inserted.card.Transmit(cmd)
}

// login sends the PIN to the card only one time and clears it, see srm.LoginContext.
func (s *session) login(ctx context.Context, pin []byte, opts *srm.Options) (*srm.LoginResult, error) {
	return srm.LoginContext(ctx, s, s.inserted.atr, s.inserted.identity, pin, opts)
}
