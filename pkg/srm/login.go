package srm

import (
	"bytes"
	"context"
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

// The NHSO servers, for a program that makes its own Options.
const (
	DefaultLk2BaseUrl    = "https://linkageproxy.nhso.go.th"
	DefaultPortalBaseUrl = "https://srmportal.nhso.go.th"
)

const (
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
		Lk2BaseUrl:    util.GetEnv("SMC_SRM_LK2_BASE", DefaultLk2BaseUrl),
		PortalBaseUrl: util.GetEnv("SMC_SRM_PORTAL_BASE", DefaultPortalBaseUrl),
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
//
// The PIN must be 4 to 16 digits, any other text is refused before the card is asked.
// A result without an error always has the access token.
func Login(c Channel, atr []byte, identity Identity, pin []byte, opts *Options) (*LoginResult, error) {
	return LoginContext(context.Background(), c, atr, identity, pin, opts)
}

// LoginContext is Login that stops when ctx is done: the request to the NHSO server and the
// waiting for the SRM Portal are canceled, and the PIN is not sent to the card when ctx is
// already done at that step. The error has ReasonCanceled and wraps ctx.Err().
func LoginContext(ctx context.Context, c Channel, atr []byte, identity Identity, pin []byte, opts *Options) (result *LoginResult, err error) {
	// the PIN must not stay in the memory
	defer func() {
		for i := range pin {
			pin[i] = 0
		}
	}()
	// a request that was canceled is not the error of the NHSO server
	defer func() {
		if err != nil && ctx.Err() != nil && ReasonOf(err) == ReasonServer {
			err = canceledError(ctx.Err())
		}
	}()
	if opts == nil {
		opts = DefaultOptions()
	}
	// the options of the caller are not changed, it may use them for another login
	own := *opts
	opts = &own
	if opts.portalWait <= 0 {
		opts.portalWait = 7 * time.Second
	}
	if opts.retryDelay <= 0 {
		opts.retryDelay = 3 * time.Second
	}
	if !pidPattern.MatchString(identity.Pid) {
		return nil, cardError("อ่านเลขประจำตัวประชาชนจากบัตรไม่ได้")
	}
	if !validPin(pin) {
		return nil, &Error{Reason: ReasonInvalidPin, Message: "PIN ต้องเป็นตัวเลข 4 ถึง 16 หลัก"}
	}
	if ctx.Err() != nil {
		return nil, canceledError(ctx.Err())
	}

	cplc, err := ReadCplc(c)
	if err != nil {
		return nil, err
	}
	random, err := requestRandom(ctx, opts, identity.Pid, chipNumber(cplc))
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
	// the last chance to stop without using one try of the PIN
	if ctx.Err() != nil {
		return nil, canceledError(ctx.Err())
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
	token, err := requestToken(ctx, opts, identity.Pid, random, envelope)
	if err != nil {
		return nil, err
	}
	raw, err := requestAccessToken(ctx, opts, identity.Pid, token)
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
func requestRandom(ctx context.Context, opts *Options, pid string, chipNo string) (string, error) {
	id, err := parsePid(pid)
	if err != nil {
		return "", err
	}
	body, err := postJSON(ctx, opts, trimSlash(opts.Lk2BaseUrl)+"/api/center/login/", loginBody{LoginType: 1, PersonalID: id, ChipNo: chipNo}, pid)
	var e *Error
	if errors.As(err, &e) && e.StatusCode == http.StatusNotFound {
		return "", &Error{Reason: ReasonNotRegistered, Message: "ไม่พบผู้ใช้งานในระบบ สปสช. บัตรนี้ยังไม่ลงทะเบียน", StatusCode: e.StatusCode, Err: err}
	}
	if err != nil {
		return "", err
	}
	random := stringField(body, "random")
	if random == "" {
		return "", &Error{Reason: ReasonServer, Message: "ไม่ได้รับ random จาก สปสช. (" + shape(body) + ")"}
	}
	return random, nil
}

// requestToken sends the signature of the card to the linkage proxy and gets the token for the SRM Portal.
func requestToken(ctx context.Context, opts *Options, pid string, random string, envelope string) (string, error) {
	id, err := parsePid(pid)
	if err != nil {
		return "", err
	}
	body, err := postJSON(ctx, opts, trimSlash(opts.Lk2BaseUrl)+"/api/center/login/confirm", confirmBody{
		LoginType:  1,
		PersonalID: id,
		OfficeID:   officeID,
		Random:     random,
		Envelope:   envelope,
	}, pid, random, envelope)
	if err != nil {
		return "", err
	}
	token := stringField(body, "token")
	if token == "" {
		return "", &Error{Reason: ReasonServer, Message: "ไม่ได้รับ token จาก สปสช. (" + shape(body) + ")"}
	}
	return token, nil
}

// requestAccessToken asks the SRM Portal for the access token, returns the whole answer to write token.txt.
func requestAccessToken(ctx context.Context, opts *Options, pid string, token string) (string, error) {
	portal := trimSlash(opts.PortalBaseUrl)
	attempts := 1
	if opts.OpenBrowser {
		authenURL := portal + "/api/scard/authen?client_id=" + clientID +
			"&redirect_uri=" + url.QueryEscape(portal+"/secure") +
			"&response_type=code&lk2_token=" + url.QueryEscape(token) + "&pid=" + pid
		if err := openURL(opts, authenURL); err != nil {
			log.Printf("can not open the SRM Portal in the web browser %s", redact(err.Error(), token, pid))
		}
		// the portal may not be ready, ask again
		attempts = 4
	}
	// the url has the token so it must not be in the error message
	accessTokenURL := portal + "/api/scard/access-token?pid=" + pid + "&lk2_token=" + url.QueryEscape(token)
	for attempt := 0; attempt < attempts; attempt++ {
		if opts.OpenBrowser {
			wait := opts.retryDelay
			if attempt == 0 {
				wait = opts.portalWait
			}
			select {
			case <-time.After(wait):
			case <-ctx.Done():
				return "", canceledError(ctx.Err())
			}
		}
		body, err := get(ctx, opts, accessTokenURL, token, pid)
		if err != nil {
			var e *Error
			if attempt < attempts-1 && errors.As(err, &e) && e.Reason == ReasonServer && e.StatusCode != 0 {
				continue
			}
			return "", err
		}
		if hasAccessToken(body) {
			return body, nil
		}
		if attempt == attempts-1 {
			// the answer may hold a token in a form that is not known, so only describe it
			return "", &Error{Reason: ReasonServer, Message: "SRM Portal ไม่ได้คืน access token (" + shape(body) + ")"}
		}
	}
	return "", &Error{Reason: ReasonServer, Message: "SRM Portal ไม่ได้คืน access token"}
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

// postJSON returns the body of the answer, the secrets are removed from the error message.
func postJSON(ctx context.Context, opts *Options, link string, body interface{}, secrets ...string) (string, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return "", &Error{Reason: ReasonServer, Message: "ไม่สามารถสร้างคำขอไป สปสช. ได้", Err: err}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, link, bytes.NewReader(payload))
	if err != nil {
		return "", badURLError(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	return do(opts, req, secrets)
}

// get keeps the line breaks of the answer because it is the content of token.txt.
func get(ctx context.Context, opts *Options, link string, secrets ...string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return "", badURLError(err)
	}
	req.Header.Set("Accept", "application/json")
	return do(opts, req, secrets)
}

func do(opts *Options, req *http.Request, secrets []string) (string, error) {
	resp, err := opts.client().Do(req)
	if err != nil {
		return "", &Error{Reason: ReasonServer, Message: "ติดต่อเซิร์ฟเวอร์ สปสช. ไม่ได้", Err: withoutURL(err)}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return "", &Error{Reason: ReasonServer, StatusCode: resp.StatusCode,
			Message: brief("เซิร์ฟเวอร์ สปสช. ตอบผิดพลาด HTTP " + strconv.Itoa(resp.StatusCode) + ": " + redact(string(data), secrets...))}
	}
	if err != nil {
		return "", &Error{Reason: ReasonServer, Message: "ติดต่อเซิร์ฟเวอร์ สปสช. ไม่ได้", Err: withoutURL(err)}
	}
	return string(data), nil
}

func badURLError(err error) error {
	// do not show the url because it may have the token
	return &Error{Reason: ReasonServer, Message: "URL ของ สปสช. ที่ตั้งค่าไว้ไม่ถูกต้อง", Err: withoutURL(err)}
}

// brief makes the message short and on one line to show to the user
func brief(text string) string {
	oneLine := []rune(strings.Join(strings.Fields(text), " "))
	if len(oneLine) > briefSize {
		return string(oneLine[:briefSize]) + "..."
	}
	return string(oneLine)
}

func trimSlash(link string) string {
	return strings.TrimRight(strings.TrimSpace(link), "/")
}
