package srm

import (
	"bytes"
	"encoding/hex"
	"errors"
	"regexp"

	"github.com/somprasongd/go-nhso-srm-login/pkg/apdu"
)

// Channel sends an APDU to the card and returns the answer with the status word at the end,
// transport.Card of go-thai-smartcard can be used.
type Channel interface {
	Transmit(cmd []byte) ([]byte, error)
}

// aidNhsoApplet is the NHSO applet that used to authenticate the card holder.
var aidNhsoApplet = []byte{0xA0, 0x00, 0x00, 0x00, 0x84, 0x06, 0x00, 0x02}

var pidPattern = regexp.MustCompile(`^\d{13}$`)

// validPin keeps a text that can not be the PIN away from the card, which would count it as a try.
func validPin(pin []byte) bool {
	if len(pin) < 4 || len(pin) > 16 {
		return false
	}
	for _, c := range pin {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// matchChunkSize is the maximum size of the random that send to the card each time
const matchChunkSize = 0xA0

// Identity is the card holder data that read from the card, see agent.ReadIdentity.
type Identity struct {
	// citizen id 13 digits
	Pid      string
	FullName string
}

// IsActivated reports whether the NHSO applet on the card is ready to login with a PIN.
// It returns false when the applet is missing or not activated yet, which is known from the
// answer of the applet. Any other error is returned, such as the card can not be talked to
// or the Channel answers an error of its own.
func IsActivated(c Channel) (bool, error) {
	activated, err := isActivated(c)
	if ReasonOf(err) == ReasonCard {
		return false, nil
	}
	return activated, err
}

func isActivated(c Channel) (bool, error) {
	if err := selectApplet(c, aidNhsoApplet); err != nil {
		return false, err
	}
	adm, err := readAdmInfo(c)
	if err != nil {
		return false, err
	}
	// the NHSO Single Sign-On program shows "Cannot PIN Function" when this byte is 0
	return adm[3] != 0, nil
}

// ReadCplc reads the Card Production Life Cycle data of the chip.
func ReadCplc(c Channel) ([]byte, error) {
	// some cards need to select the card manager before read it
	if _, err := ok(c, apdu.SrmCMD.SelectCardManager); err != nil {
		return nil, err
	}
	tlv, err := ok(c, apdu.SrmCMD.ReadCplc)
	if err != nil {
		return nil, err
	}
	if len(tlv) < 21 || tlv[0] != 0x9F || tlv[1] != 0x7F {
		return nil, cardError("อ่านข้อมูลชิปจากบัตรไม่ได้")
	}
	return tlv, nil
}

// chipNumber is 8 bytes at offset 13 of the CPLC as the lower case hex string.
func chipNumber(cplc []byte) string {
	return hex.EncodeToString(cplc[13:21])
}

func readAdmInfo(c Channel) ([]byte, error) {
	adm, err := ok(c, apdu.SrmCMD.ReadAdmInfo)
	if err != nil {
		return nil, err
	}
	if len(adm) < 4 {
		return nil, cardError("อ่านสถานะ applet สปสช. จากบัตรไม่ได้")
	}
	return adm, nil
}

func readChallenge(c Channel) ([]byte, error) {
	challenge, err := ok(c, apdu.SrmCMD.ReadChallenge)
	if err == nil {
		return challenge, nil
	}
	if ReasonOf(err) != ReasonCard {
		// the card was removed or can not communicate, it is not because the command is not supported
		return nil, err
	}
	// the old card does not support 80 B4
	return ok(c, apdu.SrmCMD.ReadChallengeOld)
}

// verifyPin sends the PIN to the card only one time, the caller must not call it again with the same PIN
// because the card will be locked after 3 wrong PINs.
//
// The command is 80 20 01 00 20 then the PIN block: the PIN id is in P1 and P2 is 0, as the NHSO
// program sends it. A registered card answers 6300 to 80 20 00 01.
func verifyPin(c Channel, pin []byte, challenge []byte) error {
	block, err := PinBlock(pin, challenge)
	if err != nil {
		return &Error{Reason: ReasonCard, Message: "ไม่สามารถเข้ารหัส PIN ได้", Err: err}
	}
	_, sw, err := send(c, append([]byte{0x80, 0x20, 0x01, 0x00, 0x20}, block...))
	if err != nil {
		// the error of the card layer may quote the command, which holds the PIN block
		var e *Error
		if errors.As(err, &e) {
			clean := *e
			clean.Err = nil
			return &clean
		}
		return err
	}
	switch {
	case sw == 0x9000:
		return nil
	case sw == 0x6983:
		return &Error{Reason: ReasonPinBlocked, Message: "PIN ถูกบล็อก กรุณาติดต่อ สปสช."}
	case sw == 0x6300:
		// the card does not tell how many tries are left, so it is not known whether the PIN is wrong or blocked
		message := "บัตรปฏิเสธ PIN (SW=6300) อาจเป็นเพราะ PIN ไม่ถูกต้องหรือบัตรถูกบล็อก " +
			"และไม่ทราบว่าเหลือโอกาสอีกกี่ครั้ง กรุณาอย่าลองซ้ำ ตรวจสอบกับ สปสช. ก่อน"
		return &Error{Reason: ReasonPinRejected, Message: message}
	case sw>>8 == 0x63:
		// 63 CX, X is the number of the remaining tries
		return &Error{Reason: ReasonPinWrong, Message: "PIN ไม่ถูกต้อง", TriesLeft: sw & 0x0F}
	}
	return cardError("ยืนยัน PIN กับบัตรไม่สำเร็จ SW=%04X", sw)
}

// match lets the card sign the random of NHSO, it must be called after the PIN is verified.
// The answer has the 7 bytes header, the second byte must be 1, following with the signature.
func match(c Channel, random []byte) ([]byte, error) {
	cryptogram := []byte{}
	for offset, seq := 0, 0; offset < len(random); offset, seq = offset+matchChunkSize, seq+1 {
		size := len(random) - offset
		if size > matchChunkSize {
			size = matchChunkSize
		}
		request := []byte{0x01, 0x00, byte(seq), 0x00, byte(size >> 8), byte(size)}
		if offset+size >= len(random) {
			request[3] = 0x01
		}
		request = append(request, random[offset:offset+size]...)
		resp, err := ok(c, append([]byte{0x80, 0x54, 0x00, 0x00, byte(len(request))}, request...))
		if err != nil {
			return nil, err
		}
		if len(resp) < 7 || resp[1] != 0x01 {
			return nil, cardError("บัตรไม่ยอมรับ random ของ สปสช.")
		}
		cryptogram = append(cryptogram, resp[7:]...)
	}
	return cryptogram, nil
}

func selectApplet(c Channel, aid []byte) error {
	cmd := append([]byte{0x00, 0xA4, 0x04, 0x00, byte(len(aid))}, aid...)
	fci, err := ok(c, cmd)
	if err != nil {
		return err
	}
	// some cards answer 9000 with the previous applet when select the applet that does not exist
	length := -1
	if len(fci) >= 2 {
		length = int(fci[1])
	}
	if length < 0 || fci[0] != 0x6F || len(fci) < 2+length || !bytes.Equal(fci[2:2+length], aid) {
		return cardError("เลือก applet บนบัตรไม่สำเร็จ")
	}
	return nil
}

// ok sends the APDU and requires the status 9000, returns only the data.
func ok(c Channel, cmd []byte) ([]byte, error) {
	data, sw, err := send(c, cmd)
	if err != nil {
		return nil, err
	}
	if sw != 0x9000 {
		return nil, cardError("บัตรตอบ SW=%04X", sw)
	}
	return data, nil
}

// send sends the APDU and returns the data with the status word.
// It handles 61XX by GET RESPONSE and 6CXX by sending the command again with the length that the card wants.
func send(c Channel, cmd []byte) ([]byte, int, error) {
	resp, err := c.Transmit(cmd)
	if err != nil {
		// the Channel may answer with the error of this package, then its reason is kept
		var e *Error
		if errors.As(err, &e) {
			return nil, 0, err
		}
		return nil, 0, transportError(err)
	}
	data := []byte{}
	for guard := 0; ; guard++ {
		if len(resp) < 2 {
			return nil, 0, cardError("บัตรตอบกลับไม่ครบ")
		}
		sw1, sw2 := int(resp[len(resp)-2]), int(resp[len(resp)-1])
		data = append(data, resp[:len(resp)-2]...)
		switch {
		case sw1 == 0x61 && guard < 16:
			le := sw2
			if le == 0 {
				le = 256
			}
			resp, err = c.Transmit([]byte{0x00, 0xC0, 0x00, 0x00, byte(le)})
		case sw1 == 0x6C && guard < 16 && len(cmd) == 5:
			// the command has Le as the last byte
			retry := append([]byte{}, cmd...)
			retry[4] = byte(sw2)
			resp, err = c.Transmit(retry)
		default:
			return data, sw1<<8 | sw2, nil
		}
		if err != nil {
			return nil, 0, transportError(err)
		}
	}
}

// decodeHex converts the hex text to bytes the same way as the NHSO library,
// the character that is not a hex digit is 0 and the odd character at the end is ignored.
func decodeHex(text string) []byte {
	out := make([]byte, 0, len(text)/2)
	for i := 0; i+1 < len(text); i += 2 {
		high, low := hexValue(text[i]), hexValue(text[i+1])
		switch {
		case high < 0:
			out = append(out, 0)
		case low < 0:
			out = append(out, byte(high))
		default:
			out = append(out, byte(high<<4|low))
		}
	}
	return out
}

func hexValue(c byte) int {
	switch {
	case '0' <= c && c <= '9':
		return int(c - '0')
	case 'a' <= c && c <= 'f':
		return int(c-'a') + 10
	case 'A' <= c && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}
