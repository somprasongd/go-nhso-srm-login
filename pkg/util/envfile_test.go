package util

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeEnvFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "agent.env")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

// unsetDuring removes the variables for the test, whatever the machine has set, and
// puts them back when it ends.
func unsetDuring(t *testing.T, names ...string) {
	t.Helper()
	for _, name := range names {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
}

func TestLoadEnvFile(t *testing.T) {
	unsetDuring(t, "SMC_ALLOWED_ORIGINS", "SMC_SRM_OPEN_BROWSER", "SMC_AGENT_LOG")
	// as a hand edit in Notepad leaves it: a comment, spaces and CRLF
	path := writeEnvFile(t, "# web pages that may connect\r\nSMC_ALLOWED_ORIGINS = \"https://hospital.example.com,http://127.0.0.1:9899\"\r\n\r\nSMC_SRM_OPEN_BROWSER=false\r\nSMC_AGENT_LOG=\r\n")
	if err := LoadEnvFile(path); err != nil {
		t.Fatalf("LoadEnvFile: %v", err)
	}
	for name, want := range map[string]string{
		"SMC_ALLOWED_ORIGINS":  "https://hospital.example.com,http://127.0.0.1:9899",
		"SMC_SRM_OPEN_BROWSER": "false",
		// a value that is left empty is set, it is not skipped
		"SMC_AGENT_LOG": "",
	} {
		if got, ok := os.LookupEnv(name); !ok || got != want {
			t.Errorf("%s = %q, set %v, want %q", name, got, ok, want)
		}
	}
}

func TestLoadEnvFileKeepsTheEnvironment(t *testing.T) {
	unsetDuring(t, "SMC_AGENT_LISTEN")
	// the environment wins, so a caller can override the file
	t.Setenv("SMC_AGENT_LISTEN", "127.0.0.1:9999")
	path := writeEnvFile(t, "SMC_AGENT_LISTEN=0.0.0.0:9899\n")
	if err := LoadEnvFile(path); err != nil {
		t.Fatalf("LoadEnvFile: %v", err)
	}
	if got := os.Getenv("SMC_AGENT_LISTEN"); got != "127.0.0.1:9999" {
		t.Errorf("SMC_AGENT_LISTEN = %q, want the value of the environment", got)
	}
}

func TestLoadEnvFileReportsTheLine(t *testing.T) {
	tests := []struct{ content, wantError string }{
		{"SMC_AGENT_LISTEN 127.0.0.1:9899\n", ":1: expected NAME=value"},
		{"=value\n", ":1: expected NAME=value"},
		{"SMC_SRM_OPEN_BROWSER=false\nSMC_ALLOWED_ORIGINS https://hospital.example.com\n", ":2: expected NAME=value"},
	}
	for _, tt := range tests {
		path := writeEnvFile(t, tt.content)
		err := LoadEnvFile(path)
		if err == nil || !strings.HasSuffix(err.Error(), tt.wantError) {
			t.Errorf("LoadEnvFile(%q) error = %v, want one that ends with %q", tt.content, err, tt.wantError)
		}
	}
	// a missing file is an error too, the agent must not run with defaults that nobody chose
	if err := LoadEnvFile(filepath.Join(t.TempDir(), "missing.env")); err == nil {
		t.Error("LoadEnvFile of a missing file returned no error")
	}
}

// The packages install packaging/agent.env: its default must not leave the agent open to
// every web page.
func TestPackagedSettingsAllowTheTestPageOnly(t *testing.T) {
	unsetDuring(t, "SMC_ALLOWED_ORIGINS", "SMC_AGENT_LISTEN", "SMC_SRM_OPEN_BROWSER", "SMC_SRM_TOKEN_FILE")
	if err := LoadEnvFile(filepath.Join("..", "..", "packaging", "agent.env")); err != nil {
		t.Fatalf("LoadEnvFile: %v", err)
	}
	if got := GetEnvList("SMC_ALLOWED_ORIGINS", ","); len(got) != 1 || got[0] != "http://127.0.0.1:9899" {
		t.Errorf("SMC_ALLOWED_ORIGINS = %q, want the test page only", got)
	}
	for _, name := range []string{"SMC_AGENT_LISTEN", "SMC_SRM_OPEN_BROWSER", "SMC_SRM_TOKEN_FILE"} {
		if _, set := os.LookupEnv(name); set {
			t.Errorf("%s is set in packaging/agent.env, want it commented out", name)
		}
	}
}
