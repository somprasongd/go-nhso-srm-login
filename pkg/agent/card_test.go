package agent

import (
	"context"
	"errors"
	"testing"

	"github.com/somprasongd/go-nhso-srm-login/pkg/srm"
)

func TestReadCardAndLogin(t *testing.T) {
	card := &fakeCard{activated: true}
	reader := &fakeReader{card: card}

	holder, err := ReadCard(reader, "Test Reader")
	if err != nil {
		t.Fatalf("read error %v", err)
	}
	if holder.Identity().Pid != "1234567890123" || !holder.Activated() {
		t.Errorf("holder = %+v activated %v", holder.Identity(), holder.Activated())
	}
	// the card is not held between the calls
	if card.disconnectCount() != reader.connectCount() || len(card.blocks) != 0 {
		t.Errorf("connects %d disconnects %d PIN blocks %d", reader.connectCount(), card.disconnectCount(), len(card.blocks))
	}

	pin := []byte("123456")
	result, err := holder.Login(context.Background(), pin, testOptions(t, card.reset))

	if err != nil || result.AccessToken != "ACCESS" {
		t.Fatalf("login = %+v %v", result, err)
	}
	// the card was reset while the login waited, it was connected again and got the PIN once
	if len(card.blocks) != 1 || card.disconnectCount() != reader.connectCount() {
		t.Errorf("PIN blocks %d connects %d disconnects %d", len(card.blocks), reader.connectCount(), card.disconnectCount())
	}
	if string(pin) == "123456" {
		t.Error("the PIN was not cleared")
	}
}

func TestReadCardWithoutCard(t *testing.T) {
	if holder, err := ReadCard(&fakeReader{}, "Test Reader"); holder != nil || err == nil {
		t.Errorf("holder %v error %v, want an error", holder, err)
	}
}

func TestCardLoginAfterTheCardWasChanged(t *testing.T) {
	reader := &fakeReader{card: &fakeCard{activated: true}}
	holder, err := ReadCard(reader, "Test Reader")
	if err != nil {
		t.Fatalf("read error %v", err)
	}
	other := &fakeCard{activated: true, pid: "9876543210987"}
	reader.insert(other)
	pin := []byte("123456")

	_, err = holder.Login(context.Background(), pin, testOptions(t, nil))

	if srm.ReasonOf(err) != srm.ReasonNoCard || len(other.blocks) != 0 || string(pin) == "123456" {
		t.Errorf("error %v PIN blocks %d pin %q", err, len(other.blocks), pin)
	}
}

func TestOnlyOneLoginAtATime(t *testing.T) {
	card := &fakeCard{activated: true}
	reader := &fakeReader{card: card}
	holder, err := ReadCard(reader, "Test Reader")
	if err != nil {
		t.Fatalf("read error %v", err)
	}
	var second error
	// the second request comes while the first one waits for the server
	_, err = holder.Login(context.Background(), []byte("123456"), testOptions(t, func() {
		_, second = holder.Login(context.Background(), []byte("123456"), nil)
	}))

	if err != nil || !errors.Is(second, srm.Busy) || len(card.blocks) != 1 {
		t.Errorf("first %v second %v PIN blocks %d", err, second, len(card.blocks))
	}
}

func TestAgentRefusesTheSecondLogin(t *testing.T) {
	card := &fakeCard{activated: true}
	var ag *Agent
	var second error
	ag, _ = agentWithCard(t, &fakeReader{card: card}, func() {
		_, second = ag.Login("123456")
	})

	_, err := ag.Login("123456")

	if err != nil || !errors.Is(second, srm.Busy) || len(card.blocks) != 1 {
		t.Errorf("first %v second %v PIN blocks %d", err, second, len(card.blocks))
	}
}

func TestAgentLoginCanceled(t *testing.T) {
	card := &fakeCard{activated: true}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ag, _ := agentWithCard(t, &fakeReader{card: card}, cancel)

	_, err := ag.LoginContext(ctx, "123456")

	if srm.ReasonOf(err) != srm.ReasonCanceled {
		t.Errorf("error = %v, want %s", err, srm.ReasonCanceled)
	}
}
