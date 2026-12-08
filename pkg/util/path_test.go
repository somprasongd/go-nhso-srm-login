package util

import (
	"path/filepath"
	"testing"
)

func TestExpandPath(t *testing.T) {
	home := filepath.Join("home", "user")
	t.Setenv("NHSO_TEST_HOME", home)
	tests := []struct{ path, want string }{
		{"plain/agent.log", "plain/agent.log"},
		{"$NHSO_TEST_HOME/agent.log", home + "/agent.log"},
		{"${NHSO_TEST_HOME}/agent.log", home + "/agent.log"},
		{"%NHSO_TEST_HOME%\\agent.log", home + "\\agent.log"},
		// a variable that is not set is left as it is, so that the error names it
		{"%NHSO_TEST_NOT_SET%/agent.log", "%NHSO_TEST_NOT_SET%/agent.log"},
	}
	for _, tt := range tests {
		if got := ExpandPath(tt.path); got != tt.want {
			t.Errorf("ExpandPath(%q) = %q, want %q", tt.path, got, tt.want)
		}
	}
}
