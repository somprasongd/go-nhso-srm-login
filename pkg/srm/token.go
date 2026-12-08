package srm

import (
	"encoding/json"
	"os"
	"path/filepath"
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

func parseTokenJSON(data string) (string, string) {
	var object map[string]string
	if err := json.Unmarshal([]byte(data), &object); err != nil {
		return "", ""
	}
	accessToken := ""
	for _, key := range []string{"access_token", "accessToken", "access-token"} {
		if object[key] != "" {
			accessToken = object[key]
			break
		}
	}
	refreshToken := ""
	for _, key := range []string{"refresh_token", "refreshToken", "refresh-token"} {
		if object[key] != "" {
			refreshToken = object[key]
			break
		}
	}
	return accessToken, refreshToken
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
