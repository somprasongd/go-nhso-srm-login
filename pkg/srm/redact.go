package srm

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

// The messages of the errors are shown to the user and written to the logs, so they must never
// hold a token or a citizen id.

var (
	// a citizen id, with or without the dashes
	pidInText = regexp.MustCompile(`\d{13}|\d-\d{4}-\d{5}-\d{2}-\d`)
	// a long run without a space is likely a token, a signature or a key
	secretInText = regexp.MustCompile(`[A-Za-z0-9_+/=.%~-]{20,}`)
	// a field name that is safe to show
	fieldName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]{0,31}$`)
)

// redact removes the secrets of this login and anything that looks like one.
func redact(text string, secrets ...string) string {
	for _, secret := range secrets {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, "…")
		}
	}
	return secretInText.ReplaceAllString(pidInText.ReplaceAllString(text, "…"), "…")
}

// shape describes an answer that was not expected without showing any value of it,
// so the form of the answer can be learned from the message of a real login.
func shape(body string) string {
	data := strings.TrimSpace(body)
	if data == "" {
		return "คำตอบว่าง"
	}
	object := map[string]json.RawMessage{}
	if json.Unmarshal([]byte(data), &object) == nil {
		names := make([]string, 0, len(object))
		for name := range object {
			if !fieldName.MatchString(name) {
				name = "?"
			}
			names = append(names, name)
		}
		sort.Strings(names)
		if len(names) > 10 {
			names = append(names[:10], "...")
		}
		return "คำตอบเป็น JSON มี field: " + strings.Join(names, ", ")
	}
	kind := "ข้อความ"
	if strings.HasPrefix(data, "<") {
		kind = "หน้า HTML"
	}
	return fmt.Sprintf("คำตอบเป็น%s %d ไบต์", kind, len(body))
}

// stringField is the text of a field of a JSON object, "" when it is missing or not a text.
func stringField(body string, name string) string {
	object := map[string]interface{}{}
	if json.Unmarshal([]byte(strings.TrimSpace(body)), &object) != nil {
		return ""
	}
	value, _ := object[name].(string)
	return value
}

// withoutURL drops the url of the error of net/http, the url has the token and the citizen id.
func withoutURL(err error) error {
	var e *url.Error
	if errors.As(err, &e) {
		return e.Err
	}
	return err
}
