package srm

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	accessTokenKey  = "access_token"
	refreshTokenKey = "refresh_token"
)

// ParseToken gets the access token and the refresh token from the answer of the SRM Portal.
// It supports "access-token=..\nrefresh-token=..", JSON and "ACCESS#REFRESH".
// When there is only the access token in the answer the refresh token is "".
func ParseToken(raw string) (accessToken string, refreshToken string) {
	data := strings.TrimSpace(strings.ReplaceAll(raw, "\ufeff", ""))
	if strings.HasPrefix(data, "{") {
		return parseTokenJSON(data)
	}
	keyValue := map[string]string{}
	for _, part := range splitToken(data) {
		key, value := cutToken(part, "=")
		if key == "" {
			key, value = cutToken(part, ":")
		}
		if key != "" {
			keyValue[tokenKey(key)] = value
		}
	}
	if token, ok := keyValue[accessTokenKey]; ok {
		return token, keyValue[refreshTokenKey]
	}
	if token, ok := keyValue[refreshTokenKey]; ok {
		return "", token
	}
	// no key, the first part is the access token and the second part is the refresh token
	parts := splitToken(data)
	if len(parts) > 0 {
		if len(parts) > 1 {
			return parts[0], parts[1]
		}
		return parts[0], ""
	}
	return "", ""
}

// parseTokenJSON ignores the other fields, such as the number of seconds that the token lives.
func parseTokenJSON(data string) (string, string) {
	accessToken := ""
	for _, key := range []string{"access_token", "accessToken", "access-token"} {
		if accessToken = stringField(data, key); accessToken != "" {
			break
		}
	}
	refreshToken := ""
	for _, key := range []string{"refresh_token", "refreshToken", "refresh-token"} {
		if refreshToken = stringField(data, key); refreshToken != "" {
			break
		}
	}
	return accessToken, refreshToken
}

// the characters of a bearer token (RFC 6750)
var tokenPattern = regexp.MustCompile(`^[A-Za-z0-9._~+/=-]+$`)

// hasAccessToken reports whether the answer of the SRM Portal really holds an access token.
// ParseToken reads an answer without a key as the token itself, so any text such as an error
// page would be a token: without a key only "ACCESS#REFRESH" and a JWT are accepted.
func hasAccessToken(raw string) bool {
	data := strings.TrimSpace(strings.ReplaceAll(raw, "\ufeff", ""))
	if data == "" || strings.HasPrefix(data, "<") {
		return false
	}
	accessToken, _ := ParseToken(data)
	if !tokenPattern.MatchString(accessToken) {
		return false
	}
	switch {
	case strings.Contains(tokenKey(data), "access_token") || strings.Contains(tokenKey(data), "accesstoken"):
		return true
	case strings.Count(data, "#") == 1:
		access, refresh := cut(data, "#")
		return tokenPattern.MatchString(access) && tokenPattern.MatchString(refresh)
	}
	return strings.HasPrefix(data, "eyJ") && strings.Count(data, ".") == 2 && tokenPattern.MatchString(data)
}

// splitToken splits the answer by the line break, &, , and # then trims the quotes of each part.
func splitToken(data string) []string {
	parts := []string{}
	for _, field := range strings.FieldsFunc(data, func(r rune) bool {
		return r == '\n' || r == '\r' || r == '&' || r == ',' || r == '#'
	}) {
		field = strings.TrimSpace(field)
		field = strings.Trim(field, `"'`)
		if field != "" {
			parts = append(parts, field)
		}
	}
	return parts
}

// cutToken splits "key=value" or "key:value" at the first separator and trims the quotes,
// the key is "" when there is no separator.
func cutToken(part string, separator string) (string, string) {
	key, value := cut(part, separator)
	key = strings.Trim(strings.TrimSpace(strings.Trim(strings.TrimSpace(key), `"'`)), "{}")
	value = strings.Trim(strings.TrimSpace(value), `"'`)
	return key, value
}

func cut(text string, separator string) (string, string) {
	index := strings.Index(text, separator)
	if index < 0 {
		return "", text
	}
	return text[:index], text[index+len(separator):]
}

func tokenKey(key string) string {
	return strings.ReplaceAll(strings.ToLower(key), "-", "_")
}

// WriteTokenFile writes the content of token.txt, the file can be read only by the owner.
// It writes to the temporary file first then moves to replace the old file.
func WriteTokenFile(path string, content string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "token-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	// the token can be used to access the system as the card holder, so only the owner can read it
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.WriteString(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
