package apdu

// Commands of the NHSO applet A000000084060002 that used to login SRM portal of NHSO,
// see pkg/srm
type srmCommand struct {
	// select card manager with the empty AID, some cards need it before read the CPLC
	SelectCardManager []byte
	ReadCplc          []byte
	// the byte at index 3 of the answer is 0 when the card is not activated to login with the PIN
	ReadAdmInfo []byte
	// challenge 32 bytes for encrypt the PIN
	ReadChallenge []byte
	// for the old cards that 80 B4 is not supported
	ReadChallengeOld []byte
}

var SrmCMD *srmCommand

func init() {
	SrmCMD = &srmCommand{
		SelectCardManager: []byte{0x00, 0xA4, 0x04, 0x00, 0x00},
		ReadCplc:          []byte{0x80, 0xCA, 0x9F, 0x7F, 0x00},
		ReadAdmInfo:       []byte{0x80, 0x00, 0x00, 0x00, 0x00},
		ReadChallenge:     []byte{0x80, 0xB4, 0x00, 0x00, 0x00},
		ReadChallengeOld:  []byte{0x80, 0x84, 0x00, 0x00, 0x00},
	}
}
