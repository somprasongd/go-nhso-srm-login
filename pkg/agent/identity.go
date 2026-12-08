package agent

import (
	"strings"

	"github.com/somprasongd/go-nhso-srm-login/pkg/srm"
	gtsmodel "github.com/somprasongd/go-thai-smartcard/v6/pkg/model"
	"github.com/somprasongd/go-thai-smartcard/v6/pkg/smc"
	"github.com/somprasongd/go-thai-smartcard/v6/pkg/transport"
	"github.com/somprasongd/go-thai-smartcard/v6/pkg/util"
)

// ReadIdentity reads the citizen id and the full name from the card with go-thai-smartcard,
// atr is the ATR of the card such as transport.Status.Atr.
func ReadIdentity(card transport.Card, atr []byte) (srm.Identity, error) {
	identity := srm.Identity{}
	reader := smc.NewPersonalReader(card, util.GetResponseCommand(atr))
	if err := reader.Select(); err != nil {
		return identity, &srm.Error{Reason: srm.ReasonTransport,
			Message: "การสื่อสารกับบัตรล้มเหลว กรุณาเสียบบัตรให้แน่นแล้วลองใหม่", Err: err}
	}
	// the functions of the reader return "" when they can not read
	identity.Pid = reader.ReadCID()
	if len(identity.Pid) != 13 || strings.Trim(identity.Pid, "0123456789") != "" {
		return identity, &srm.Error{Reason: srm.ReasonCard, Message: "อ่านข้อมูลจากบัตรไม่ได้ ไม่ใช่บัตรประชาชนหรือเสียบบัตรไม่สนิท"}
	}
	identity.FullName = fullName(reader.ReadRawName())
	return identity, nil
}

// fullName changes "prefix#firstname#middlename#lastname" to "prefixfirstname lastname"
// the same as model.NewNameFromRaw of go-thai-smartcard, but the name that is not complete
// is shown as it is instead of an empty name.
func fullName(raw string) string {
	if strings.Count(raw, "#") >= 3 {
		return gtsmodel.NewNameFromRaw(raw).FullName
	}
	return strings.TrimSpace(strings.ReplaceAll(raw, "#", " "))
}
