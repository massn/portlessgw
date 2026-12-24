package proxy

import (
	"bufio"

	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"github.com/massn/portlessgw/internal/routes"
)

const cookieName = "pgw_app"

type Handler struct {
	Routes         *routes.Cache
	Dashboard      http.Handler
	RewriteCookies bool
	TrustServe     bool
	Stop           context.Context
	Logger         *slog.Logger
}

func split(path string) (name, rest string, hasSlash bool) {
	name, rest, hasSlash = strings.Cut(strings.TrimPrefix(path, "/"), "/")
	return name, "/" + rest, hasSlash
}

func fallback(req *http.Request, entries map[string]routes.Entry) (routes.Entry, bool) {
	if ref, err := url.Parse(req.Referer()); err == nil && ref.User == nil &&
		(ref.Host == "" || strings.EqualFold(ref.Host, req.Host)) {
		name, _, _ := split(ref.Path)
		if entry, ok := entries[name]; ok {
			return entry, true
		}
	}
	if cookie, err := req.Cookie(cookieName); err == nil {
		entry, ok := entries[cookie.Value]
		return entry, ok
	}
	return routes.Entry{}, false
}

func (h Handler) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	start := time.Now()
	record := &response{ResponseWriter: w}
	var app string
	defer func() {
		if record.status == 0 {
			record.status = http.StatusOK
		}
		if h.Logger != nil {
			h.Logger.Info("request", "app", app, "status", record.status, "duration", time.Since(start).String())
		}
	}()
	name, rest, slash := split(req.URL.Path)
	if req.URL.Path == "/" || name == routes.Reserved {
		h.Dashboard.ServeHTTP(record, req)
		return
	}
	entries := h.Routes.Get(req.Context()).ByName
	entry, ok := entries[name]
	path, raw := req.URL.Path, req.URL.RawPath
	if ok {
		app = name
		if !slash {
			destination := &url.URL{Path: "/" + name + "/", RawQuery: req.URL.RawQuery, ForceQuery: req.URL.ForceQuery}
			http.SetCookie(record, selection(app))
			http.Redirect(record, req, destination.String(), http.StatusPermanentRedirect)
			return
		}
		path = rest
		escaped := strings.TrimPrefix(req.URL.EscapedPath(), "/")
		plainSlash := strings.IndexByte(escaped, '/')
		encodedSlash := strings.Index(strings.ToLower(escaped), "%2f")
		switch {
		case encodedSlash >= 0 && (plainSlash < 0 || encodedSlash < plainSlash):
			raw = "/" + escaped[encodedSlash+3:]
		case plainSlash >= 0:
			raw = escaped[plainSlash:]
		default:
			raw = ""
		}
	} else {
		entry, ok = fallback(req, entries)
		if !ok {
			http.NotFound(record, req)
			return
		}
		app = entry.Name()
	}
	h.forward(record, req, entry.Route, path, raw)
}

func selection(app string) *http.Cookie {
	return &http.Cookie{Name: cookieName, Value: app, Path: "/", SameSite: http.SameSiteLaxMode, HttpOnly: true}
}

var transport = func() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	t.MaxIdleConnsPerHost = 16
	return t
}()

func (h Handler) forward(w http.ResponseWriter, req *http.Request, route routes.Route, path, raw string) {
	backend := &url.URL{Scheme: "http", Host: route.Address()}
	prefix := "/" + route.Name()
	isUpgrade := req.Header.Get("Upgrade") != ""
	if isUpgrade && h.Stop != nil {
		ctx, cancel := context.WithCancel(req.Context())
		defer cancel()
		unregister := context.AfterFunc(h.Stop, cancel)
		defer unregister()
		req = req.WithContext(ctx)
	}
	p := httputil.ReverseProxy{
		Transport:     transport,
		FlushInterval: -1,
		Rewrite: func(p *httputil.ProxyRequest) {
			p.SetURL(backend)
			p.Out.URL.Path, p.Out.URL.RawPath = path, raw
			p.Out.URL.RawQuery = p.In.URL.RawQuery
			p.Out.Host = route.Hostname
			peer, _, _ := net.SplitHostPort(p.In.RemoteAddr)
			fromServe := h.TrustServe && peer == "127.0.0.1"
			if fromServe {
				p.Out.Header["X-Forwarded-For"] = append([]string(nil), p.In.Header.Values("X-Forwarded-For")...)
			} else {
				for key := range p.Out.Header {
					if strings.HasPrefix(strings.ToLower(key), "tailscale-user-") {
						p.Out.Header.Del(key)
					}
				}
			}
			p.SetXForwarded()
			if fromServe && p.In.Header.Get("X-Forwarded-Proto") == "https" {
				p.Out.Header.Set("X-Forwarded-Proto", "https")
			}
			p.Out.Header.Set("X-Forwarded-Prefix", prefix)
		},
		ModifyResponse: func(res *http.Response) error {
			if loc := res.Header.Get("Location"); loc != "" {
				res.Header.Set("Location", location(loc, route))
			}
			cookies := res.Header.Values("Set-Cookie")
			res.Header.Del("Set-Cookie")
			for _, line := range cookies {
				parts := strings.Split(line, ";")
				key, _, _ := strings.Cut(parts[0], "=")
				if strings.TrimSpace(key) == cookieName {
					continue
				}
				if h.RewriteCookies {
					for i := 1; i < len(parts); i++ {
						key, value, _ := strings.Cut(strings.TrimSpace(parts[i]), "=")
						if strings.EqualFold(strings.TrimSpace(key), "Path") && strings.TrimSpace(value) == "/" {
							parts[i] = " Path=" + prefix + "/"
						}
					}
				}
				res.Header.Add("Set-Cookie", strings.Join(parts, ";"))
			}
			res.Header.Add("Set-Cookie", selection(route.Name()).String())
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			if h.Logger != nil && !errors.Is(err, context.Canceled) {
				h.Logger.Warn("upstream", "app", route.Name(), "error", err)
			}
			http.Error(w, "Upstream unavailable", http.StatusBadGateway)
		},
	}
	p.ServeHTTP(w, req)
}

func location(value string, route routes.Route) string {
	target, err := url.Parse(value)
	if err != nil || target.User != nil {
		return value
	}
	if target.IsAbs() {
		matches := false
		for _, base := range []string{route.URL, "http://" + route.Hostname, "http://" + route.Address()} {
			local, err := url.Parse(base)
			if err == nil && local.Host != "" && strings.EqualFold(local.Host, target.Host) && strings.EqualFold(local.Scheme, target.Scheme) {
				matches = true
				break
			}
		}
		if !matches {
			return value
		}
		target.Scheme, target.Host = "", ""
		if target.Path == "" {
			target.Path = "/"
		}
	} else if target.Host != "" || !strings.HasPrefix(value, "/") || strings.HasPrefix(value, "//") {
		return value
	}
	prefix := "/" + route.Name()
	if target.RawPath != "" {
		target.RawPath = prefix + target.RawPath
	}
	target.Path = prefix + target.Path
	return target.String()
}

type response struct {
	http.ResponseWriter
	status int
}

func (w *response) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *response) WriteHeader(status int) {
	if status >= 200 || status == 101 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}
func (w *response) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(data)
}
func (w *response) ReadFrom(r io.Reader) (int64, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return io.Copy(w.ResponseWriter, r)
}
func (w *response) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(w.ResponseWriter).Hijack()
	if err == nil {
		w.status = http.StatusSwitchingProtocols
	}
	return conn, rw, err
}
