package config

import (
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"
)

type App struct {
	Label       string
	Description string
	Icon        string
}

type values struct {
	Listen      string
	HTTPSPort   int `toml:"https-port"`
	Refresh     string
	Portless    string
	Title       string
	CookiePath  string `toml:"cookie-path"`
	Hide        []string
	LogFormat   string `toml:"log-format"`
	NoTailscale bool   `toml:"no-tailscale"`
	Apps        map[string]App
}

type Config struct {
	values
	Interval time.Duration
}

func Load(args []string, output io.Writer) (Config, error) {
	hostname, _ := os.Hostname()
	v := values{Listen: "127.0.0.1:7777", HTTPSPort: 443, Refresh: "3s", Portless: "portless", Title: hostname, CookiePath: "rewrite", LogFormat: "text"}
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return Config{}, err
		}
		dir = filepath.Join(home, ".config")
	}
	path := filepath.Join(dir, "portless-gateway", "config.toml")
	data, err := os.ReadFile(path)
	if err == nil {
		if err := toml.Unmarshal(data, &v); err != nil {
			return Config{}, fmt.Errorf("%s: %w", path, err)
		}
	} else if !os.IsNotExist(err) {
		return Config{}, err
	}
	flags := flag.NewFlagSet("portless-gateway", flag.ContinueOnError)
	flags.SetOutput(output)
	flags.Usage = func() {
		_, _ = fmt.Fprintln(output, "Usage: portless-gateway <up|serve|down|status|doctor|version|service install|service uninstall> [options]")
		flags.PrintDefaults()
	}
	flags.StringVar(&v.Listen, "listen", v.Listen, "HTTP listen address")
	flags.IntVar(&v.HTTPSPort, "https-port", v.HTTPSPort, "Tailscale HTTPS port")
	flags.StringVar(&v.Refresh, "refresh", v.Refresh, "Route cache interval")
	flags.StringVar(&v.Portless, "portless", v.Portless, "Portless executable")
	flags.StringVar(&v.Title, "title", v.Title, "Dashboard title")
	flags.StringVar(&v.CookiePath, "cookie-path", v.CookiePath, "Application cookie paths (rewrite or keep)")
	hide := flags.String("hide", strings.Join(v.Hide, ","), "Comma-separated app names to hide")
	flags.StringVar(&v.LogFormat, "log-format", v.LogFormat, "Log format (text or json)")
	flags.BoolVar(&v.NoTailscale, "no-tailscale", v.NoTailscale, "Disable Tailscale publication")
	var envErr error
	flags.VisitAll(func(f *flag.Flag) {
		key := "PGW_" + strings.ToUpper(strings.ReplaceAll(f.Name, "-", "_"))
		if val, ok := os.LookupEnv(key); ok {
			if err := f.Value.Set(val); err != nil && envErr == nil {
				envErr = fmt.Errorf("%s: %w", key, err)
			}
		}
	})
	if envErr != nil {
		return Config{}, envErr
	}
	if err := flags.Parse(args); err != nil {
		return Config{}, err
	}
	if flags.NArg() > 0 {
		return Config{}, fmt.Errorf("unexpected arguments: %v", flags.Args())
	}
	_, port, err := net.SplitHostPort(v.Listen)
	p, portErr := strconv.Atoi(port)
	if err != nil || portErr != nil || p < 0 || p > 65535 {
		return Config{}, fmt.Errorf("invalid listen address %q", v.Listen)
	}
	interval, err := time.ParseDuration(v.Refresh)
	switch {
	case err != nil || interval <= 0:
		return Config{}, fmt.Errorf("invalid refresh interval %q", v.Refresh)
	case v.HTTPSPort < 1 || v.HTTPSPort > 65535:
		return Config{}, fmt.Errorf("invalid HTTPS port %d", v.HTTPSPort)
	case v.CookiePath != "rewrite" && v.CookiePath != "keep":
		return Config{}, fmt.Errorf("invalid cookie-path %q", v.CookiePath)
	case v.LogFormat != "text" && v.LogFormat != "json":
		return Config{}, fmt.Errorf("invalid log-format %q", v.LogFormat)
	case v.Portless == "":
		return Config{}, fmt.Errorf("portless executable must not be empty")
	}
	v.Hide = nil
	for _, name := range strings.Split(*hide, ",") {
		if name = strings.TrimSpace(name); name != "" {
			v.Hide = append(v.Hide, name)
		}
	}
	return Config{values: v, Interval: interval}, nil
}
