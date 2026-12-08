package util

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOpenLogAppends(t *testing.T) {
	// the directory of a log in the home directory of a user does not exist yet
	path := filepath.Join(t.TempDir(), "nhso-srm-login", "agent.log")
	for _, line := range []string{"first\n", "second\n"} {
		f, err := OpenLog(path)
		if err != nil {
			t.Fatalf("OpenLog: %v", err)
		}
		if _, err := f.WriteString(line); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "first\nsecond\n" {
		t.Errorf("log = %q, %v, want both lines", got, err)
	}
}

func TestOpenLogRotatesALargeLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.log")
	if err := os.WriteFile(path, make([]byte, MaxLogSize), 0600); err != nil {
		t.Fatal(err)
	}
	// the log rotated before is replaced, two logs are kept at the most
	if err := os.WriteFile(path+".old", []byte("older log"), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := OpenLog(path)
	if err != nil {
		t.Fatalf("OpenLog: %v", err)
	}
	f.Close()
	if info, err := os.Stat(path); err != nil || info.Size() != 0 {
		t.Errorf("new log has %d bytes, %v, want an empty one", info.Size(), err)
	}
	old, err := os.ReadFile(path + ".old")
	if err != nil || len(old) != MaxLogSize {
		t.Errorf("the old log has %d bytes, %v, want the rotated %d bytes", len(old), err, MaxLogSize)
	}
}
