package tailscale

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func run(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "tailscale", args...).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("tailscale %s: %w\n%s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return out, nil
}

type Network struct {
	BackendState string
	Self         struct{ DNSName string }
	CertDomains  []string
}

func Status(ctx context.Context) (Network, error) {
	var status Network
	out, err := run(ctx, "status", "--json", "--peers=false")
	if err == nil {
		err = json.Unmarshal(out, &status)
	}
	return status, err
}

type webServer struct {
	Handlers map[string]struct{ Proxy string }
}

type serveConfig struct {
	TCP         map[string]struct{ HTTPS bool }
	Web         map[string]webServer
	AllowFunnel map[string]bool
	Foreground  map[string]struct {
		TCP map[string]json.RawMessage
		Web map[string]webServer
	}
}

func current(ctx context.Context) (serveConfig, error) {
	var cfg serveConfig
	out, err := run(ctx, "serve", "status", "--json")
	if err == nil {
		err = json.Unmarshal(out, &cfg)
	}
	return cfg, err
}

type Publication struct {
	Owner, Host, Target string
	Port                int
}

func (p Publication) key() string { return net.JoinHostPort(p.Host, strconv.Itoa(p.Port)) }
func (p Publication) URL() string {
	if p.Port == 443 {
		return "https://" + p.Host + "/"
	}
	return "https://" + p.key() + "/"
}
func (p Publication) flag() string { return "--https=" + strconv.Itoa(p.Port) }

func statePath() (string, error) {
	dir := os.Getenv("XDG_STATE_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(dir, "portless-gateway", "serve.json"), nil
}

func locked(work func(string) error) error {
	path, err := statePath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	return work(path)
}

func load(path string) (Publication, error) {
	var p Publication
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &p)
	}
	return p, err
}

func save(path string, p Publication) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".serve-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	if err := json.NewEncoder(f).Encode(p); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func Publish(ctx context.Context, port int, addr string) (Publication, error) {
	var p Publication
	err := locked(func(path string) error {
		if old, err := load(path); err == nil {
			return fmt.Errorf("found an existing Serve ownership record for %s; run portless-gateway down first", old.URL())
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		status, err := Status(ctx)
		if err != nil {
			return err
		}
		host := strings.TrimSuffix(status.Self.DNSName, ".")
		if status.BackendState != "Running" || !strings.HasSuffix(host, ".ts.net") {
			return fmt.Errorf("no Tailscale connection or tailnet DNS name")
		}
		var token [16]byte
		if _, err := rand.Read(token[:]); err != nil {
			return err
		}
		p = Publication{Owner: hex.EncodeToString(token[:]), Host: host, Port: port, Target: "http://" + addr}
		cfg, err := current(ctx)
		if err != nil {
			return err
		}
		key := p.key()
		for endpoint, allowed := range cfg.AllowFunnel {
			_, endpointPort, _ := net.SplitHostPort(endpoint)
			if allowed && endpointPort == strconv.Itoa(port) {
				return fmt.Errorf("port %d is in use by Tailscale Funnel for HTTPS", port)
			}
		}
		if _, exists := cfg.Web[key].Handlers["/"]; exists {
			return fmt.Errorf("found an existing Tailscale Serve root at %s", p.URL())
		}
		if tcp, exists := cfg.TCP[strconv.Itoa(port)]; exists && !tcp.HTTPS {
			return fmt.Errorf("port %d is already in use by Tailscale", port)
		}
		for _, foreground := range cfg.Foreground {
			if _, exists := foreground.TCP[strconv.Itoa(port)]; exists {
				return fmt.Errorf("foreground Tailscale Serve already uses port %d", port)
			}
			if _, exists := foreground.Web[key].Handlers["/"]; exists {
				return fmt.Errorf("foreground Tailscale Serve root already exists at %s", p.URL())
			}
		}
		if err := save(path, p); err != nil {
			return err
		}
		out, err := run(ctx, "serve", "--bg", p.flag(), p.Target)
		if err == nil {
			actual, statusErr := current(ctx)
			if statusErr != nil {
				return statusErr
			}
			if actual.Web[key].Handlers["/"].Proxy == p.Target {
				return nil
			}
			err = fmt.Errorf("failed to publish %s with Tailscale Serve\n%s", p.URL(), strings.TrimSpace(string(out)))
		}
		recovery, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		return errors.Join(err, remove(recovery, path, p))
	})
	return p, err
}

func remove(ctx context.Context, path string, p Publication) error {
	cfg, err := current(ctx)
	if err != nil {
		return err
	}
	handler, exists := cfg.Web[p.key()].Handlers["/"]
	if exists && handler.Proxy == p.Target && cfg.TCP[strconv.Itoa(p.Port)].HTTPS {
		if _, err := run(ctx, "serve", "--bg", p.flag(), "--set-path=/", p.Target, "off"); err != nil {
			return err
		}
	}
	return os.Remove(path)
}

// Down removes the recorded root handler. An owner token scopes shutdown to the process that published it.
func Down(ctx context.Context, owner string) error {
	return locked(func(path string) error {
		p, err := load(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if owner != "" && p.Owner != owner {
			return nil
		}
		return remove(ctx, path, p)
	})
}

func OwnedStatus(ctx context.Context) (string, string, error) {
	path, err := statePath()
	if err != nil {
		return "", "", err
	}
	p, err := load(path)
	if errors.Is(err, os.ErrNotExist) {
		return "inactive", "", nil
	}
	if err != nil {
		return "", "", err
	}
	cfg, err := current(ctx)
	if err != nil {
		return "unknown", p.URL(), err
	}
	if cfg.Web[p.key()].Handlers["/"].Proxy == p.Target {
		return "active", p.URL(), nil
	}
	return "missing or changed", "", nil
}
