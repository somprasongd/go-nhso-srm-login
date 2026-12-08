package srm

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/somprasongd/go-nhso-srm-login/pkg/util"
)

const (
	defaultLk2BaseUrl    = "https://linkageproxy.nhso.go.th"
	defaultPortalBaseUrl = "https://srmportal.nhso.go.th"
	// office id and client id that the NHSO Single Sign-On program sends
	officeID  = 154
	clientID  = "srm-portal"
	briefSize = 200
)

// Options of the SRM login.
type Options struct {
	Lk2BaseUrl    string
	PortalBaseUrl string
	// same as the NHSO Single Sign-On program, open the SRM portal page in the web browser before getting the access token
	OpenBrowser bool
	// write the whole answer of the SRM Portal to this file such as token.txt, "" is not write
	TokenFile string
	// nil is the http client with the timeout 15 seconds
	Client *http.Client
	// nil is open in the default web browser
	OpenURL func(url string) error

	// waiting time after open the browser before ask the access token
	portalWait time.Duration
	// waiting time before ask the access token again
	retryDelay time.Duration
}

// DefaultOptions reads the options from the environment.
func DefaultOptions() *Options {
	return &Options{
		Lk2BaseUrl:    util.GetEnv("SMC_SRM_LK2_BASE", defaultLk2BaseUrl),
		PortalBaseUrl: util.GetEnv("SMC_SRM_PORTAL_BASE", defaultPortalBaseUrl),
		OpenBrowser:   util.GetEnvBool("SMC_SRM_OPEN_BROWSER", true),
		TokenFile:     util.GetEnv("SMC_SRM_TOKEN_FILE", ""),
		portalWait:    7 * time.Second,
		retryDelay:    3 * time.Second,
	}
}

// LoginResult is the token from the NHSO SRM Portal.
type LoginResult struct {
	Pid          string
	FullName     string
	AccessToken  string
	RefreshToken string
	// the whole answer of the SRM Portal, it is the content of token.txt
	Raw string
	// the file that Raw was written to
	TokenFile string
}

// Login logs in to the NHSO SRM with the card, it is the same steps as the NHSO Single Sign-On program.
//
// The PIN is sent to the card only one time and is cleared when return,
// the card will be locked after 3 wrong PINs so never call it again with the same PIN automatically.
// atr is the ATR of the card such as scard.CardStatus.Atr
// and identity is the card holder data that read from the card, see agent.ReadIdentity.
func Login(c Channel, atr []byte, identity Identity, pin []byte, opts *Options) (result *LoginResult, err error) {
	// the PIN must not stay in the memory
	defer func() {
		for i := range pin {
			pin[i] = 0
		}
	}()
	if opts == nil {
		opts = DefaultOptions()
	}
	if opts.portalWait <= 0 {
		opts.portalWait = 7 * time.Second
	}
	if opts.retryDelay <= 0 {
		opts.retryDelay = 3 * time.Second
	}
	if !pidPattern.MatchString(identity.Pid) {
		return nil, cardError("อ่านเลขประจำตัวประชาชนจากบัตรไม่ได้")
	}

	cplc, err := ReadCplc(c)
	if err != nil {
		return nil, err
	}
	random, err := requestRandom(opts, identity.Pid, chipNumber(cplc))
	if err != nil {
		return nil, err
	}
	// check that the NHSO applet is activated before risk the user's PIN
	activated, err := IsActivated(c)
	if err != nil {
		return nil, err
	}
	if !activated {
		return nil, &Error{Reason: ReasonNotActivated, Message: "applet สปสช. บนบัตรยังไม่เปิดใช้งาน บัตรนี้ยังไม่ลงทะเบียนกับ สปสช."}
	}
	challenge, err := readChallenge(c)
	if err != nil {
		return nil, err
	}
	if err := verifyPin(c, pin, challenge); err != nil {
		return nil, err
	}
	cryptogram, err := match(c, decodeHex(random))
	if err != nil {
		return nil, err
	}
	// the NHSO Single Sign-On program reads the chip data again before send it to the server
	cplc, err = ReadCplc(c)
	if err != nil {
		return nil, err
	}
	envelope, err := buildEnvelope(atr, cplc, cryptogram)
	if err != nil {
		return nil, err
	}
	token, err := requestToken(opts, identity.Pid, random, envelope)
	if err != nil {
		return nil, err
	}
	if token == "" {
		return nil, &Error{Reason: ReasonServer, Message: "ไม่ได้รับ token จาก สปสช."}
	}
	raw, err := requestAccessToken(opts, identity.Pid, token)
	if err != nil {
		return nil, err
	}
	accessToken, refreshToken := ParseToken(raw)
	result = &LoginResult{
		Pid:          identity.Pid,
		FullName:     identity.FullName,
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		Raw:          raw,
	}
	if opts.TokenFile != "" {
		result.TokenFile = opts.TokenFile
		// the login is success even the file can not be written, so return the result with the error
		if err := WriteTokenFile(opts.TokenFile, raw); err != nil {
			return result, &Error{Reason: ReasonTokenFile, Message: "ล็อกอินสำเร็จ แต่บันทึกไฟล์ token.txt ไม่ได้ " + err.Error(), Err: err}
		}
	}
	return result, nil
}

type loginBody struct {
	LoginType  int    `json:"loginType"`
	PersonalID int64  `json:"personalID"`
	ChipNo     string `json:"chipNo"`
}

type confirmBody struct {
	LoginType  int    `json:"loginType"`
	PersonalID int64  `json:"personalID"`
	OfficeID   int    `json:"officeID"`
	Random     string `json:"random"`
	Envelope   string `json:"envelope"`
}

// requestRandom asks the linkage proxy for the random that the card must sign.
func requestRandom(opts *Options, pid string, chipNo string) (string, error) {
	id, err := parsePid(pid)
	if err != nil {
		return "", err
	}
	answer := map[string]string{}
	err = postJSON(opts, trimSlash(opts.Lk2BaseUrl)+"/api/center/login/", loginBody{LoginType: 1, PersonalID: id, ChipNo: chipNo}, &answer)
	var e *Error
	if errors.As(err, &e) && e.StatusCode == http.StatusNotFound {
		return "", &Error{Reason: ReasonNotRegistered, Message: "ไม่พบผู้ใช้งานในระบบ สปสช. บัตรนี้ยังไม่ลงทะเบียน", StatusCode: e.StatusCode, Err: err}
	}
	if err != nil {
		return "", err
	}
	if answer["random"] == "" {
		return "", &Error{Reason: ReasonServer, Message: "ไม่ได้รับ random จาก สปสช."}
	}
	return answer["random"], nil
}

// requestToken sends the signature of the card to the linkage proxy and gets the token for the SRM Portal.
func requestToken(opts *Options, pid string, random string, envelope string) (string, error) {
	id, err := parsePid(pid)
	if err != nil {
		return "", err
	}
	answer := map[string]string{}
	err = postJSON(opts, trimSlash(opts.Lk2BaseUrl)+"/api/center/login/confirm", confirmBody{
		LoginType:  1,
		PersonalID: id,
		OfficeID:   officeID,
		Random:     random,
		Envelope:   envelope,
	}, &answer)
	if err != nil {
		return "", err
	}
	return answer["token"], nil
}

// requestAccessToken asks the SRM Portal for the access token, returns the whole answer to write token.txt.
func requestAccessToken(opts *Options, pid string, token string) (string, error) {
	portal := trimSlash(opts.PortalBaseUrl)
	attempts := 1
	if opts.OpenBrowser {
		authenURL := portal + "/api/scard/authen?client_id=" + clientID +
			"&redirect_uri=" + url.QueryEscape(portal+"/secure") +
			"&response_type=code&lk2_token=" + url.QueryEscape(token) + "&pid=" + pid
		if err := openURL(opts, authenURL); err != nil {
			log.Printf("can not open the SRM Portal in the web browser %s", err)
		}
		// the portal may not be ready, ask again
		attempts = 4
	}
	// the url has the token so it must not be in the error message
	accessTokenURL := portal + "/api/scard/access-token?pid=" + pid + "&lk2_token=" + url.QueryEscape(token)
	for attempt := 0; attempt < attempts; attempt++ {
		if opts.OpenBrowser {
			if attempt == 0 {
				time.Sleep(opts.portalWait)
			} else {
				time.Sleep(opts.retryDelay)
			}
		}
		body, err := get(opts, accessTokenURL)
		if err != nil {
			var e *Error
			if attempt < attempts-1 && errors.As(err, &e) && e.Reason == ReasonServer && e.StatusCode != 0 {
				continue
			}
			return "", err
		}
		if hasToken(body) {
			return body, nil
		}
		if attempt == attempts-1 {
			return "", &Error{Reason: ReasonServer, Message: "SRM Portal ไม่ได้คืน access token: " + brief(body)}
		}
	}
	return "", &Error{Reason: ReasonServer, Message: "SRM Portal ไม่ได้คืน access token"}
}

func hasToken(body string) bool {
	return strings.Contains(body, "access-token") || strings.Contains(body, "access_token") || strings.Contains(body, "accessToken")
}

// buildEnvelope is the plain hex text of the ATR, the chip data and the signature of the card,
// there is no encryption.
func buildEnvelope(atr []byte, cplc []byte, cryptogram []byte) (string, error) {
	// the length of each part is 2 hex digits, so it can not be longer than 255 bytes
	if len(cryptogram) > 0xFF {
		return "", &Error{Reason: ReasonServer, Message: "ได้รับ random จาก สปสช. ยาวเกินที่บัตรรองรับ"}
	}
	count := 1 + len(atr) + 1 + len(cplc) + 3 + len(cryptogram)
	return fmt.Sprintf("5341534d0001%04x%02x%s%02x%s0101%02x%s",
		count, len(atr), hex.EncodeToString(atr), len(cplc), hex.EncodeToString(cplc), len(cryptogram), hex.EncodeToString(cryptogram)), nil
}

func parsePid(pid string) (int64, error) {
	if !pidPattern.MatchString(pid) {
		return 0, cardError("อ่านเลขประจำตัวประชาชนจากบัตรไม่ได้")
	}
	var id int64
	_, err := fmt.Sscanf(pid, "%d", &id)
	return id, err
}

func (opts *Options) client() *http.Client {
	if opts.Client == nil {
		return &http.Client{Timeout: 15 * time.Second}
	}
	return opts.Client
}

func openURL(opts *Options, target string) error {
	if opts.OpenURL == nil {
		return util.OpenURL(target)
	}
	return opts.OpenURL(target)
}

func postJSON(opts *Options, link string, body interface{}, answer interface{}) error {
	payload, err := json.Marshal(body)
	if err != nil {
		return &Error{Reason: ReasonServer, Message: "ไม่สามารถสร้างคำขอไป สปสช. ได้", Err: err}
	}
	req, err := http.NewRequest(http.MethodPost, link, bytes.NewReader(payload))
	if err != nil {
		return badURLError(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := opts.client().Do(req)
	if err != nil {
		// the error has the url but this message has not
		return &Error{Reason: ReasonServer, Message: "ติดต่อเซิร์ฟเวอร์ สปสช. ไม่ได้", Err: err}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return &Error{Reason: ReasonServer, StatusCode: resp.StatusCode,
			Message: brief("เซิร์ฟเวอร์ สปสช. ตอบผิดพลาด HTTP " + strconv.Itoa(resp.StatusCode) + ": " + string(data))}
	}
	if err != nil {
		return &Error{Reason: ReasonServer, Message: "ติดต่อเซิร์ฟเวอร์ สปสช. ไม่ได้", Err: err}
	}
	if err := json.Unmarshal(data, answer); err != nil {
		return &Error{Reason: ReasonServer, Message: "คำตอบจาก สปสช. ไม่ถูกต้อง " + brief(string(data)), Err: err}
	}
	return nil
}

func get(opts *Options, link string) (string, error) {
	req, err := http.NewRequest(http.MethodGet, link, nil)
	if err != nil {
		return "", badURLError(err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := opts.client().Do(req)
	if err != nil {
		return "", &Error{Reason: ReasonServer, Message: "ติดต่อเซิร์ฟเวอร์ สปสช. ไม่ได้", Err: err}
	}
	defer resp.Body.Close()
	// keep the line breaks of the answer because it is the content of token.txt
	data, err := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return "", &Error{Reason: ReasonServer, StatusCode: resp.StatusCode,
			Message: brief("เซิร์ฟเวอร์ สปสช. ตอบผิดพลาด HTTP " + strconv.Itoa(resp.StatusCode) + ": " + string(data))}
	}
	if err != nil {
		return "", &Error{Reason: ReasonServer, Message: "ติดต่อเซิร์ฟเวอร์ สปสช. ไม่ได้", Err: err}
	}
	return string(data), nil
}

func badURLError(err error) error {
	// do not show the url because it may have the token
	return &Error{Reason: ReasonServer, Message: "URL ของ สปสช. ที่ตั้งค่าไว้ไม่ถูกต้อง", Err: err}
}

// brief makes the message short and on one line to show to the user
func brief(text string) string {
	oneLine := strings.Join(strings.Fields(text), " ")
	if len(oneLine) > briefSize {
		return oneLine[:briefSize] + "..."
	}
	return oneLine
}

func trimSlash(link string) string {
	return strings.TrimRight(strings.TrimSpace(link), "/")
}
