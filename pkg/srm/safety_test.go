package srm

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

var (
	longLk2Token = fakeJWT("lk2")
	longAccess   = fakeJWT("access")
)

// fakeJWT has the form of a token of the test. It is built here so that no secret scanner
// takes a value of the source for a real token.
func fakeJWT(subject string) string {
	encode := base64.RawURLEncoding.EncodeToString
	return encode([]byte(`{"alg":"none"}`)) + "." + encode([]byte(`{"sub":"`+subject+`"}`)) + "." + encode([]byte("not-a-signature-"+subject))
}

// answers is a NHSO server that gives the answer of the test at each path.
type answers struct {
	random, confirm, access answer
	// called at the access token request
	onAccess func(r *http.Request) error
}

type answer struct {
	status int
	body   string
}

func (a *answers) RoundTrip(r *http.Request) (*http.Response, error) {
	var got, fallback answer
	switch {
	case strings.HasSuffix(r.URL.Path, "/api/center/login/"):
		got, fallback = a.random, answer{200, `{"random":"` + testRandom + `"}`}
	case strings.HasSuffix(r.URL.Path, "/api/center/login/confirm"):
		got, fallback = a.confirm, answer{200, `{"token":"` + longLk2Token + `"}`}
	default:
		if a.onAccess != nil {
			if err := a.onAccess(r); err != nil {
				return nil, err
			}
		}
		got, fallback = a.access, answer{200, testToken}
	}
	if got.status == 0 {
		got = fallback
	}
	return &http.Response{StatusCode: got.status, Body: io.NopCloser(strings.NewReader(got.body)), Header: http.Header{}, Request: r}, nil
}

func answerOptions(a *answers) *Options {
	return &Options{Lk2BaseUrl: "https://lk2.example", PortalBaseUrl: "https://portal.example", Client: &http.Client{Transport: a}}
}

func login(a *answers) (*LoginResult, error) {
	return Login(newSimCard(), testAtr, testIdentity, []byte("123456"), answerOptions(a))
}

func TestJSONAnswersWithOtherTypes(t *testing.T) {
	result, err := login(&answers{
		random:  answer{200, `{"random":"` + testRandom + `","expire":60}`},
		confirm: answer{200, `{"token":"` + longLk2Token + `","ok":true}`},
		access:  answer{200, `{"access_token":"` + longAccess + `","expires_in":3600,"refresh_token":"REFRESH"}`},
	})
	if err != nil {
		t.Fatalf("login error %v", err)
	}
	if result.AccessToken != longAccess || result.RefreshToken != "REFRESH" {
		t.Errorf("token = %q %q", result.AccessToken, result.RefreshToken)
	}
}

func TestSuccessAlwaysHasAccessToken(t *testing.T) {
	accepted := []string{
		testToken,
		"ACCESS#REFRESH",
		longAccess,
		`{"accessToken":"ACCESS"}`,
	}
	for _, body := range accepted {
		if result, err := login(&answers{access: answer{200, body}}); err != nil || result.AccessToken == "" {
			t.Errorf("answer %q: result %+v error %v, want the token", body, result, err)
		}
	}
	refused := []string{
		"",
		"OK",
		"Service Unavailable",
		"error: invalid access_token",
		"<html><body>access_token is required</body></html>",
		"access-token=\nrefresh-token=REFRESH\n",
		`{"error":"no access_token"}`,
		`{"data":{"access_token":"` + longAccess + `"}}`,
		`{"access_token":12345}`,
	}
	for _, body := range refused {
		result, err := login(&answers{access: answer{200, body}})
		if result != nil || ReasonOf(err) != ReasonServer {
			t.Errorf("answer %q: result %+v error %v, want %s", body, result, err, ReasonServer)
		}
	}
}

func TestMessagesNeverHoldSecrets(t *testing.T) {
	echo := `{"message":"bad request","token":"` + longLk2Token + `","pid":"` + testIdentity.Pid + `"}`
	cases := map[string]*answers{
		"random not found":       {random: answer{200, `{"other":"` + longLk2Token + `"}`}},
		"random http error":      {random: answer{400, echo}},
		"confirm without token":  {confirm: answer{200, `{"accessToken":"` + longAccess + `"}`}},
		"confirm http error":     {confirm: answer{500, echo}},
		"confirm not JSON":       {confirm: answer{200, longLk2Token}},
		"portal unknown form":    {access: answer{200, `{"data":{"access_token":"` + longAccess + `"}}`}},
		"portal http error":      {access: answer{401, "invalid lk2_token " + longLk2Token + " of 1-2345-67890-12-3"}},
		"portal can not connect": {onAccess: func(*http.Request) error { return errors.New("connection refused") }},
	}
	for name, server := range cases {
		_, err := login(server)
		if err == nil {
			t.Errorf("%s: no error", name)
			continue
		}
		// the message of the error and of every error it wraps
		for e := err; e != nil; e = errors.Unwrap(e) {
			for _, secret := range []string{longLk2Token, longAccess, testIdentity.Pid, "1-2345-67890-12-3", "lk2_token="} {
				if strings.Contains(e.Error(), secret) {
					t.Errorf("%s: the message holds %q: %s", name, secret, e.Error())
				}
			}
		}
	}
}

func TestMessageDescribesTheUnknownAnswer(t *testing.T) {
	_, err := login(&answers{access: answer{200, `{"data":{},"status":"ok"}`}})
	if err == nil || !strings.Contains(err.Error(), "data, status") {
		t.Errorf("error = %v, want the field names of the answer", err)
	}
}

func TestInvalidPinNeverReachesTheCard(t *testing.T) {
	for _, pin := range []string{"", "123", "12345678901234567", "12a456", "１２３４"} {
		card := newSimCard()
		_, err := Login(card, testAtr, testIdentity, []byte(pin), answerOptions(&answers{}))
		if ReasonOf(err) != ReasonInvalidPin || len(card.log) != 0 {
			t.Errorf("pin %q: error %v commands %v, want %s and no command", pin, err, card.log, ReasonInvalidPin)
		}
	}
}

func TestCanceledBeforeThePin(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	card := newSimCard()
	pin := []byte("123456")

	_, err := LoginContext(ctx, card, testAtr, testIdentity, pin, answerOptions(&answers{}))

	if ReasonOf(err) != ReasonCanceled || !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want %s", err, ReasonCanceled)
	}
	if card.verifyCount != 0 || string(pin) == "123456" {
		t.Errorf("verify %d pin %q, want no verify and the PIN cleared", card.verifyCount, pin)
	}
}

func TestCanceledWhileTheServerAnswers(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	server := &answers{onAccess: func(r *http.Request) error {
		cancel()
		return r.Context().Err()
	}}

	_, err := LoginContext(ctx, newSimCard(), testAtr, testIdentity, []byte("123456"), answerOptions(server))

	if ReasonOf(err) != ReasonCanceled || !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want %s", err, ReasonCanceled)
	}
}

func TestCanceledWhileWaitingForThePortal(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	opts := answerOptions(&answers{})
	opts.OpenBrowser = true
	opts.OpenURL = func(string) error { return nil }
	opts.portalWait = time.Hour

	_, err := LoginContext(ctx, newSimCard(), testAtr, testIdentity, []byte("123456"), opts)

	if ReasonOf(err) != ReasonCanceled || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error = %v, want %s", err, ReasonCanceled)
	}
}

func TestOptionsOfTheCallerAreNotChanged(t *testing.T) {
	opts := answerOptions(&answers{})
	if _, err := Login(newSimCard(), testAtr, testIdentity, []byte("123456"), opts); err != nil {
		t.Fatalf("login error %v", err)
	}
	if opts.portalWait != 0 || opts.retryDelay != 0 {
		t.Errorf("the options were changed: %+v", opts)
	}
}

// brokenAtVerify fails the VERIFY command with an error that quotes it, as the card layer does.
type brokenAtVerify struct {
	*simCard
}

func (c brokenAtVerify) Transmit(cmd []byte) ([]byte, error) {
	if cmd[1] == 0x20 {
		return nil, errors.New("transmit 8020010020deadbeef failed")
	}
	return c.simCard.Transmit(cmd)
}

func TestErrorOfVerifyDoesNotQuoteThePinBlock(t *testing.T) {
	_, err := Login(brokenAtVerify{newSimCard()}, testAtr, testIdentity, []byte("123456"), answerOptions(&answers{}))

	if ReasonOf(err) != ReasonTransport {
		t.Fatalf("error = %v, want %s", err, ReasonTransport)
	}
	for e := err; e != nil; e = errors.Unwrap(e) {
		if strings.Contains(e.Error(), "8020010020") {
			t.Errorf("the error quotes the command: %s", e.Error())
		}
	}
}

// blockedAtVerify answers that the PIN method is blocked.
type blockedAtVerify struct {
	*simCard
}

func (c blockedAtVerify) Transmit(cmd []byte) ([]byte, error) {
	if cmd[1] == 0x20 {
		return []byte{0x69, 0x83}, nil
	}
	return c.simCard.Transmit(cmd)
}

func TestBlockedMethodIsPinBlocked(t *testing.T) {
	_, err := Login(blockedAtVerify{newSimCard()}, testAtr, testIdentity, []byte("123456"), answerOptions(&answers{}))
	if ReasonOf(err) != ReasonPinBlocked {
		t.Errorf("error = %v, want %s", err, ReasonPinBlocked)
	}
}
