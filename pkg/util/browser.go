package util

import (
	"os/exec"
	"runtime"
)

// OpenURL opens the url in the default web browser.
func OpenURL(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	// do not wait the web browser here, but still have to wait it to not leave the zombie process
	go cmd.Wait()
	return nil
}
