package util

import (
	"os"
	"path/filepath"
)

// MaxLogSize is the size above which the log file is renamed to NAME.old when
// the agent starts: the agent runs for months and nothing else rotates it.
const MaxLogSize = 5 << 20

// OpenLog opens the log file for appending and creates its directory. A log
// that grew past MaxLogSize is rotated first, which fails while another agent
// still has that log open.
func OpenLog(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	if info, err := os.Stat(path); err == nil && info.Size() >= MaxLogSize {
		if err := os.Rename(path, path+".old"); err != nil {
			return nil, err
		}
	}
	return os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
}
