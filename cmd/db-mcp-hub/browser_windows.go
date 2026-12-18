//go:build windows

package main

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

const securityMandatoryMediumRID = 0x2000

func isLowIntegrity() bool {
	token := windows.GetCurrentProcessToken()
	var needed uint32
	err := windows.GetTokenInformation(token, windows.TokenIntegrityLevel, nil, 0, &needed)
	if !errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) || needed == 0 {
		return false
	}
	buf := make([]byte, needed)
	if err := windows.GetTokenInformation(token, windows.TokenIntegrityLevel, &buf[0], needed, &needed); err != nil {
		return false
	}
	tml := (*windows.Tokenmandatorylabel)(unsafe.Pointer(&buf[0]))
	if tml.Label.Sid == nil {
		return false
	}
	count := tml.Label.Sid.SubAuthorityCount()
	if count == 0 {
		return false
	}
	return tml.Label.Sid.SubAuthority(uint32(count-1)) < securityMandatoryMediumRID
}

func openBrowser(targetURL string) error {
	if err := validateBrowserURL(targetURL); err != nil {
		return err
	}
	if windows.GetCurrentProcessToken().IsElevated() {
		return fmt.Errorf("当前进程以管理员权限运行，已禁止以高权限打开浏览器；请手动访问 %s", targetURL)
	}
	if isLowIntegrity() {
		return fmt.Errorf("当前程序运行在 Windows 低完整性（Low Integrity）受限目录中，无法拉起浏览器（可能会触发 Edge 提权或被系统拦截）；请将程序移至普通目录后重新运行，或手动访问 %s", targetURL)
	}
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return fmt.Errorf("无法打开浏览器，请手动访问 %s：%w", targetURL, err)
	}
	file, err := windows.UTF16PtrFromString(targetURL)
	if err != nil {
		return fmt.Errorf("无法打开浏览器，请手动访问 %s：%w", targetURL, err)
	}
	if err := windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL); err != nil {
		if errors.Is(err, windows.ERROR_ELEVATION_REQUIRED) || errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return fmt.Errorf("打开浏览器被系统权限策略拦截或需要提权（%w）；请手动访问 %s", err, targetURL)
		}
		return fmt.Errorf("无法打开浏览器，请手动访问 %s：%w", targetURL, err)
	}
	return nil
}
