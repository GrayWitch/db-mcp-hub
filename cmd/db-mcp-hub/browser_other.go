//go:build !windows

package main

import (
	"fmt"
	"os/exec"
	"runtime"
)

func openBrowser(targetURL string) error {
	if err := validateBrowserURL(targetURL); err != nil {
		return err
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", targetURL)
	default:
		cmd = exec.Command("xdg-open", targetURL)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("无法打开浏览器，请手动访问 %s：%w", targetURL, err)
	}
	go cmd.Wait()
	return nil
}
