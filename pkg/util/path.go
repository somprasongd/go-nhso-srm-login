package util

import (
	"os"
	"regexp"
)

// windowsVariable is %NAME% in a path, the way a login entry of Windows names
// a directory of the user.
var windowsVariable = regexp.MustCompile(`%([A-Za-z0-9_]+)%`)

// ExpandPath expands $NAME, ${NAME} and %NAME% in a path, so that a login entry
// that is written once for every user can name a directory of its own.
func ExpandPath(path string) string {
	return windowsVariable.ReplaceAllStringFunc(os.ExpandEnv(path), func(variable string) string {
		if value, ok := os.LookupEnv(variable[1 : len(variable)-1]); ok {
			return value
		}
		return variable
	})
}
