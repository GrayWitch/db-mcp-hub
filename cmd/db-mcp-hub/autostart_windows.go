//go:build desktop && windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"
)

const (
	autostartRegistryPath = `Software\Microsoft\Windows\CurrentVersion\Run`
	autostartValueName    = "DB MCP Hub"
)

func autostartEnabled() bool {
	value, ok, err := readAutostartValue()
	if err != nil || !ok || value == "" {
		return false
	}
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	return commandTargetsExecutable(value, exe)
}

func setAutostart(enabled bool) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("定位当前程序失败: %w", err)
	}
	existing, ok, err := readAutostartValue()
	if err != nil {
		return fmt.Errorf("读取登录启动项失败: %w", err)
	}
	if ok && existing != "" && !commandTargetsExecutable(existing, exe) {
		return fmt.Errorf("登录启动项“%s”已被其他路径占用，为避免覆盖或删除其他条目未做修改：%s", autostartValueName, existing)
	}
	if !enabled {
		if !ok || existing == "" {
			return nil
		}
		key, err := registry.OpenKey(registry.CURRENT_USER, autostartRegistryPath, registry.SET_VALUE)
		if err != nil {
			return fmt.Errorf("打开登录启动注册表项失败: %w", err)
		}
		defer key.Close()
		if err := key.DeleteValue(autostartValueName); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("删除登录启动项失败: %w", err)
		}
		return nil
	}
	cwd, _ := os.Getwd()
	args := prepareAutostartArgs(os.Args[1:], cwd)
	commandLine := buildAutostartCommand(exe, args)
	key, _, err := registry.CreateKey(registry.CURRENT_USER, autostartRegistryPath, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("打开登录启动注册表项失败: %w", err)
	}
	defer key.Close()
	if err := key.SetStringValue(autostartValueName, commandLine); err != nil {
		return fmt.Errorf("写入登录启动项失败: %w", err)
	}
	return nil
}

func readAutostartValue() (string, bool, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, autostartRegistryPath, registry.QUERY_VALUE)
	if err != nil {
		if os.IsNotExist(err) {
			return "", false, nil
		}
		return "", false, err
	}
	defer key.Close()
	value, _, err := key.GetStringValue(autostartValueName)
	if err != nil {
		if os.IsNotExist(err) {
			return "", false, nil
		}
		return "", false, err
	}
	return value, true, nil
}

func buildAutostartCommand(exe string, args []string) string {
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, quoteWindowsArg(exe))
	for _, arg := range args {
		parts = append(parts, quoteWindowsArg(arg))
	}
	return strings.Join(parts, " ")
}

func quoteWindowsArg(arg string) string {
	if arg == "" {
		return `""`
	}
	if !strings.ContainsAny(arg, " \t\n\v\"") {
		return arg
	}
	var b strings.Builder
	b.WriteByte('"')
	backslashes := 0
	for _, r := range arg {
		switch r {
		case '\\':
			backslashes++
		case '"':
			b.WriteString(strings.Repeat("\\", backslashes*2+1))
			b.WriteByte('"')
			backslashes = 0
		default:
			b.WriteString(strings.Repeat("\\", backslashes))
			backslashes = 0
			b.WriteRune(r)
		}
	}
	b.WriteString(strings.Repeat("\\", backslashes*2))
	b.WriteByte('"')
	return b.String()
}

func prepareAutostartArgs(args []string, cwd string) []string {
	out := make([]string, 0, len(args)+1)
	inserted := false
	afterDash := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !afterDash && arg == "--" {
			if !inserted {
				out = append(out, "--no-browser")
				inserted = true
			}
			afterDash = true
			out = append(out, arg)
			continue
		}
		if !afterDash && isNoBrowserFlag(arg) {
			continue
		}
		if !afterDash && (arg == "--config" || arg == "-config") {
			out = append(out, arg)
			if i+1 < len(args) {
				i++
				out = append(out, absoluteConfigPath(args[i], cwd))
			}
			continue
		}
		if !afterDash {
			if prefix, ok := configAssignmentPrefix(arg); ok {
				out = append(out, prefix+absoluteConfigPath(arg[len(prefix):], cwd))
				continue
			}
		}
		out = append(out, arg)
	}
	if !inserted {
		out = append(out, "--no-browser")
	}
	return out
}

func isNoBrowserFlag(arg string) bool {
	if arg == "--no-browser" || arg == "-no-browser" {
		return true
	}
	return strings.HasPrefix(arg, "--no-browser=") || strings.HasPrefix(arg, "-no-browser=")
}

func configAssignmentPrefix(arg string) (string, bool) {
	for _, prefix := range []string{"--config=", "-config="} {
		if strings.HasPrefix(arg, prefix) {
			return prefix, true
		}
	}
	return "", false
}

func absoluteConfigPath(path, cwd string) string {
	if path == "" || cwd == "" || filepath.IsAbs(path) {
		return path
	}
	return filepath.Clean(filepath.Join(cwd, path))
}

func commandTargetsExecutable(command, exe string) bool {
	target, ok := firstCommandArg(command)
	if !ok || target == "" {
		return false
	}
	return strings.EqualFold(filepath.Clean(target), filepath.Clean(exe))
}

func firstCommandArg(command string) (string, bool) {
	s := strings.TrimLeft(command, " \t")
	if s == "" {
		return "", false
	}
	if s[0] == '"' {
		end := strings.IndexByte(s[1:], '"')
		if end < 0 {
			return "", false
		}
		return s[1 : 1+end], true
	}
	if i := strings.IndexAny(s, " \t\r\n"); i >= 0 {
		return s[:i], true
	}
	return s, true
}
