package util

import (
	"strings"
	"testing"
)

func TestGetEnvList(t *testing.T) {
	tests := []struct{ value, want string }{
		{"", ""},
		{"https://hospital.example", "https://hospital.example"},
		// the spaces around each item are removed, the empty items are dropped
		{" https://a.example , https://b.example,, ", "https://a.example|https://b.example"},
	}
	for _, tt := range tests {
		t.Setenv("SMC_TEST_LIST", tt.value)
		if got := strings.Join(GetEnvList("SMC_TEST_LIST", ","), "|"); got != tt.want {
			t.Errorf("GetEnvList(%q) = %q, want %q", tt.value, got, tt.want)
		}
	}
}
