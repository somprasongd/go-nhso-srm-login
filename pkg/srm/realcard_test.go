package srm

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/somprasongd/go-thai-smartcard/v6/pkg/smc"
	"github.com/somprasongd/go-thai-smartcard/v6/pkg/transport"
	"github.com/somprasongd/go-thai-smartcard/v6/pkg/util"
)

// TestRealCardDryRun reads the real card in the reader until the challenge only,
// it does not send the PIN to the card and does not call the NHSO server.
//
// Run with SMC_REAL_CARD=1 go test ./pkg/srm -run TestRealCardDryRun -v
func TestRealCardDryRun(t *testing.T) {
	if os.Getenv("SMC_REAL_CARD") != "1" {
		t.Skip("set SMC_REAL_CARD=1 to run with the real card")
	}
	card, atr := connectRealCard(t)

	// the citizen id and the name are read with go-thai-smartcard
	personal := smc.NewPersonalReader(card, util.GetResponseCommand(atr))
	if err := personal.Select(); err != nil {
		t.Fatalf("select the personal applet error %v", err)
	}
	pid := personal.ReadCID()
	rawName := personal.ReadRawName()
	if len(pid) != 13 || len(rawName) == 0 {
		t.Fatalf("the personal data is not read, pid length %d name length %d", len(pid), len(rawName))
	}
	// do not show the pid and the name
	t.Logf("atr=%x pid=%c-xxxx-xxxxx-xx-x%s nameLength=%d", atr, pid[0], pid[10:], len(rawName))

	cplc, err := ReadCplc(card)
	if err != nil {
		t.Fatalf("read the chip data error %v", err)
	}
	chipNo := chipNumber(cplc)
	t.Logf("cplcLength=%d chipNoLast4=%s", len(cplc), chipNo[len(chipNo)-4:])

	activated, err := IsActivated(card)
	if err != nil {
		t.Fatalf("check activated error %v", err)
	}
	if err := selectApplet(card, aidNhsoApplet); err != nil {
		t.Fatalf("select the NHSO applet error %v", err)
	}
	adm, err := readAdmInfo(card)
	if err != nil {
		t.Fatalf("read the applet status error %v", err)
	}
	challenge, err := readChallenge(card)
	if err != nil {
		t.Fatalf("read the challenge error %v", err)
	}
	again, err := readChallenge(card)
	if err != nil {
		t.Fatalf("read the challenge again error %v", err)
	}
	// the PIN block is only calculated here, it is not sent to the card
	block, err := PinBlock([]byte("000000"), challenge)
	if err != nil {
		t.Fatalf("PIN block error %v", err)
	}
	t.Logf("activated=%v appletStatusLength=%d version=%d.%d byte2=%d authorize=%d challengeLength=%d challengeChanged=%v pinBlockLength=%d",
		activated, len(adm), adm[0], adm[1], adm[2], adm[3], len(challenge), string(challenge) != string(again), len(block))
}

// connectRealCard waits for the card in any reader and opens the session,
// the session and the reader are closed when the test ends.
func connectRealCard(t *testing.T) (transport.Card, []byte) {
	t.Helper()
	reader, err := smc.NewTransport()
	if err != nil {
		t.Fatalf("open the card reader error %v", err)
	}
	t.Cleanup(func() { _ = reader.Close() })
	readers, err := reader.ListReaders()
	if err != nil || len(readers) == 0 {
		t.Fatalf("list readers %v %v", readers, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	index, err := reader.WaitCardPresent(ctx, readers)
	if err != nil {
		t.Fatalf("no card in the readers %v: %v", readers, err)
	}
	card, err := reader.Connect(readers[index])
	if err != nil {
		t.Fatalf("connect to the card in %s error %v", readers[index], err)
	}
	// this runs before the reader is closed
	t.Cleanup(func() { _ = card.Disconnect() })
	status, err := card.Status()
	if err != nil {
		t.Fatalf("get the card status error %v", err)
	}
	return card, status.Atr
}
