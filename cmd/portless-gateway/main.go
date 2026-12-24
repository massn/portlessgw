package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/massn/portlessgw/internal/config"
	"github.com/massn/portlessgw/internal/proxy"
	"github.com/massn/portlessgw/internal/routes"
	"github.com/massn/portlessgw/internal/service"
	"github.com/massn/portlessgw/internal/tailscale"
)

var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 || args[0] == "help" {
		args = []string{"--help"}
	}
	if args[0] == "version" && len(args) == 1 {
		fmt.Println(version)
		return nil
	}
	command := args[0]
	options := args[1:]
	if strings.HasPrefix(command, "-") {
		options = args
	}
	if command == "service" && len(options) > 0 && (options[0] == "install" || options[0] == "uninstall") {
		command += " " + options[0]
		options = options[1:]
	}
	cfg, err := config.Load(options, os.Stderr)
	if err != nil {
		return err
	}
	switch command {
	case "serve", "up":
		return start(ctx, cfg, command == "up" && !cfg.NoTailscale)
	case "down":
		return tailscale.Down(ctx, "")
	case "status":
		return status(ctx, cfg)
	case "doctor":
		return doctor(ctx, cfg)
	case "service install", "service uninstall":
		return service.Manage(ctx, command == "service install", options)
	default:
		return fmt.Errorf("unknown command %q; see portless-gateway --help", command)
	}
}

func start(ctx context.Context, cfg config.Config, publish bool) (err error) {
	var logHandler slog.Handler = slog.NewTextHandler(os.Stderr, nil)
	if cfg.LogFormat == "json" {
		logHandler = slog.NewJSONHandler(os.Stderr, nil)
	}
	logger := slog.New(logHandler)
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.Listen)
	if err != nil {
		return err
	}
	defer func() { _ = listener.Close() }()
	addr := listener.Addr().(*net.TCPAddr)
	localAddr := dialAddress(addr.String())
	configuredHost, _, _ := net.SplitHostPort(cfg.Listen)
	trust := configuredHost == "127.0.0.1"
	if !trust {
		logger.Warn("listen address is not 127.0.0.1; Tailscale identity headers will be stripped", "listen", addr.String())
	}
	publicURL := "http://" + localAddr + "/"
	if publish {
		publication, err := tailscale.Publish(ctx, cfg.HTTPSPort, net.JoinHostPort("127.0.0.1", strconv.Itoa(addr.Port)))
		if err != nil {
			return err
		}
		defer func() {
			cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			err = errors.Join(err, tailscale.Down(cleanup, publication.Owner))
		}()
		publicURL = publication.URL()
	}
	stop, cancel := context.WithCancel(context.Background())
	defer cancel()
	cache := routes.New(routes.CLI(cfg.Portless), cfg.Interval, addr.Port, cfg.Hide)
	handler := proxy.Handler{Routes: cache, RewriteCookies: cfg.CookiePath == "rewrite", TrustServe: trust && publish,
		Stop: stop, Logger: logger, Dashboard: dashboard(cfg, cache, publicURL, stop)}
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 90 * time.Second, ErrorLog: slog.NewLogLogger(logHandler, slog.LevelError)}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	logger.Info("gateway listening", "listen", addr.String(), "url", publicURL)
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		cancel()
		shutdown, closeCtx := context.WithTimeout(context.Background(), 10*time.Second)
		defer closeCtx()
		if err := server.Shutdown(shutdown); err != nil {
			return errors.Join(err, server.Close())
		}
		return nil
	}
}

func dialAddress(addr string) string {
	host, port, _ := net.SplitHostPort(addr)
	switch host {
	case "", "0.0.0.0":
		host = "127.0.0.1"
	case "::":
		host = "::1"
	}
	return net.JoinHostPort(host, port)
}

func status(ctx context.Context, cfg config.Config) error {
	state, public, err := tailscale.OwnedStatus(ctx)
	if state == "" {
		state = "unknown"
	}
	fmt.Println("Serve:", state)
	if public != "" {
		fmt.Println("Public URL:", public)
	}
	fmt.Println("Listen:", cfg.Listen)
	client := http.Client{Timeout: 6 * time.Second, Transport: &http.Transport{}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+dialAddress(cfg.Listen)+"/_gw/api/routes", nil)
	if reqErr != nil {
		return errors.Join(err, reqErr)
	}
	resp, reqErr := client.Do(req)
	if reqErr != nil {
		fmt.Println("Gateway: unreachable")
		return errors.Join(err, reqErr)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return errors.Join(err, fmt.Errorf("gateway API: %s", resp.Status))
	}
	var data struct {
		Routes []json.RawMessage
		Error  string
		Listen string
	}
	if decodeErr := json.NewDecoder(resp.Body).Decode(&data); decodeErr != nil {
		return errors.Join(err, decodeErr)
	}
	fmt.Printf("Gateway: running at %s\nRoutes: %d\n", data.Listen, len(data.Routes))
	if data.Error != "" {
		fmt.Println("Portless:", data.Error)
	}
	return err
}

func doctor(ctx context.Context, cfg config.Config) error {
	var problems []error
	check := func(label, detail string, err error) {
		if err != nil {
			problems = append(problems, err)
			fmt.Printf("%s: %s\n", label, err)
			return
		}
		fmt.Printf("%s: %s\n", label, detail)
	}
	probe, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	out, err := exec.CommandContext(probe, cfg.Portless, "--version").CombinedOutput()
	check("Portless", strings.TrimSpace(string(out)), err)
	if err == nil {
		list, err := routes.CLI(cfg.Portless).List(probe)
		check("Portless JSON", fmt.Sprintf("%d routes", len(list)), err)
	}
	if !cfg.NoTailscale {
		out, err := exec.CommandContext(probe, "tailscale", "version").CombinedOutput()
		first, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
		check("Tailscale", first, err)
		if err == nil {
			network, err := tailscale.Status(probe)
			if err == nil && network.BackendState != "Running" {
				err = fmt.Errorf("the Tailscale state is %s", network.BackendState)
			}
			check("Tailscale connection", network.Self.DNSName, err)
			if err == nil {
				if len(network.CertDomains) == 0 {
					err = errors.New("enable HTTPS certificates in the Tailscale DNS settings")
				}
				check("Serve HTTPS", "certificate domain available", err)
				state, _, err := tailscale.OwnedStatus(probe)
				check("Gateway Serve", state, err)
			}
		}
	}
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.Listen)
	if err == nil {
		_ = listener.Close()
	}
	check("Listen "+cfg.Listen, "available", err)
	if len(problems) > 0 {
		return fmt.Errorf("doctor found %d issue(s)", len(problems))
	}
	return nil
}
