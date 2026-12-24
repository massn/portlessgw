package service

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

const name = "portless-gateway"

func Manage(ctx context.Context, install bool, args []string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	var path string
	switch runtime.GOOS {
	case "darwin":
		path = filepath.Join(home, "Library", "LaunchAgents", name+".plist")
	case "linux":
		configDir := os.Getenv("XDG_CONFIG_HOME")
		if configDir == "" {
			configDir = filepath.Join(home, ".config")
		}
		path = filepath.Join(configDir, "systemd", "user", name+".service")
	default:
		return fmt.Errorf("user services are unsupported on %s", runtime.GOOS)
	}
	if !install {
		return uninstall(ctx, path)
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return err
	}
	command := append([]string{exe, "up"}, args...)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	content := systemd(command)
	if runtime.GOOS == "darwin" {
		content = launchd(command)
	}
	_, err = f.WriteString(content)
	if err = errors.Join(err, f.Close()); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	if runtime.GOOS == "darwin" {
		err = run(ctx, "launchctl", "bootstrap", domain(), path)
	} else if err = run(ctx, "systemctl", "--user", "daemon-reload"); err == nil {
		err = run(ctx, "systemctl", "--user", "enable", "--now", name+".service")
	}
	if err != nil {
		return errors.Join(err, uninstall(ctx, path))
	}
	return nil
}

func uninstall(ctx context.Context, path string) error {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if runtime.GOOS == "darwin" {
		if err := run(ctx, "launchctl", "bootout", domain(), path); err != nil {
			if run(ctx, "launchctl", "print", domain()+"/"+name) == nil {
				return err
			}
		}
		return os.Remove(path)
	}
	if err := run(ctx, "systemctl", "--user", "disable", "--now", name+".service"); err != nil {
		return err
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	return run(ctx, "systemctl", "--user", "daemon-reload")
}

func domain() string { return "gui/" + strconv.Itoa(os.Getuid()) }

func run(ctx context.Context, command string, args ...string) error {
	out, err := exec.CommandContext(ctx, command, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %w: %s", command, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func environment() []string {
	var env []string
	for _, v := range os.Environ() {
		if strings.HasPrefix(v, "PGW_") || strings.HasPrefix(v, "XDG_CONFIG_HOME=") ||
			strings.HasPrefix(v, "XDG_STATE_HOME=") || strings.HasPrefix(v, "PATH=") ||
			strings.HasPrefix(v, "PORTLESS_") {
			env = append(env, v)
		}
	}
	return env
}

func launchd(args []string) string {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>Label</key><string>portless-gateway</string><key>RunAtLoad</key><true/><key>ProgramArguments</key><array>`)
	write := func(tag, value string) {
		fmt.Fprintf(&b, "<%s>", tag)
		_ = xml.EscapeText(&b, []byte(value))
		fmt.Fprintf(&b, "</%s>", tag)
	}
	for _, arg := range args {
		write("string", arg)
	}
	b.WriteString("</array><key>EnvironmentVariables</key><dict>")
	for _, value := range environment() {
		key, val, _ := strings.Cut(value, "=")
		write("key", key)
		write("string", val)
	}
	b.WriteString("</dict></dict></plist>\n")
	return b.String()
}

func systemd(args []string) string {
	quote := func(value string) string {
		return strconv.Quote(strings.ReplaceAll(value, "%", "%%"))
	}
	var b strings.Builder
	b.WriteString("[Unit]\nDescription=Portless Gateway\n\n[Service]\nType=simple\nExecStart=:")
	// The ':' prefix disables systemd's environment expansion in arguments.
	for i, arg := range args {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(quote(arg))
	}
	b.WriteByte('\n')
	for _, value := range environment() {
		b.WriteString("Environment=" + quote(value) + "\n")
	}
	b.WriteString("\n[Install]\nWantedBy=default.target\n")
	return b.String()
}
