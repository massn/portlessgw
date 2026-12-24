package proxy

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/massn/portlessgw/internal/routes"
)

type fixed []routes.Route

func (f fixed) List(context.Context) ([]routes.Route, error) { return f, nil }

func TestLocation(t *testing.T) {
	route := routes.Route{Hostname: "app.localhost", URL: "https://app.localhost:1355", Port: 1234}
	for _, tc := range []struct{ in, want string }{
		{"/login?q=%2F#next", "/app/login?q=%2F#next"},
		{"https://app.localhost:1355", "/app/"},
		{"http://127.0.0.1:1234/a%2fb", "/app/a%2fb"},
		{"http://app.localhost/login", "/app/login"},
		{"https://app.localhost:13550/login", "https://app.localhost:13550/login"},
		{"//elsewhere/login", "//elsewhere/login"}, {"next", "next"},
	} {
		t.Run("F3.1 "+tc.in, func(t *testing.T) {
			if got := location(tc.in, route); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestGateway(t *testing.T) {
	app := func(label string) *httptest.Server {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/events":
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = fmt.Fprint(w, "data: ready\n\n")
				w.(http.Flusher).Flush()
				<-r.Context().Done()
			case "/ws":
				conn, rw, err := http.NewResponseController(w).Hijack()
				if err != nil {
					return
				}
				defer func() { _ = conn.Close() }()
				_, _ = fmt.Fprint(rw, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Accept: s3pPLMBiTxaQ9kYGzzhZRbK+xOo=\r\n\r\n")
				_ = rw.Flush()
				var frame [7]byte
				if _, err := io.ReadFull(rw, frame[:]); err == nil && frame[6]^frame[2] == 'x' {
					_, _ = conn.Write([]byte{0x81, 1, 'x'})
				}
			default:
				w.Header().Add("Set-Cookie", "session=abc; path=/; Secure")
				if r.URL.Path == "/redirect" {
					w.Header().Set("Location", "/login")
					w.WriteHeader(302)
					return
				}
				_, _ = fmt.Fprintf(w, "%s %s %s %s %s", label, r.Host, r.RequestURI, r.Header.Get("X-Forwarded-Prefix"), r.Header.Get("Tailscale-User-Login"))
			}
		}))
		t.Cleanup(server.Close)
		return server
	}
	first, second := app("one"), app("two")
	port := func(s *httptest.Server) int { return s.Listener.Addr().(*net.TCPAddr).Port }
	cache := routes.New(fixed{{Hostname: "one.localhost", Port: port(first)}, {Hostname: "two.localhost", Port: port(second)}}, time.Hour, 0, nil)
	gateway := httptest.NewServer(Handler{Routes: cache, Dashboard: http.HandlerFunc(http.NotFound), RewriteCookies: true})
	defer gateway.Close()
	client := gateway.Client()
	client.Timeout = 3 * time.Second
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	for _, tc := range []struct {
		name, path, ref, cookie, body, loc string
		code                               int
	}{
		{"F2.1 preserve path and query", "/one/a%2Fb?k=%2F", "", "", "one one.localhost /a%2Fb?k=%2F /one ", "", 200},
		{"F2.1 encoded boundary", "/one%2Fa/b", "", "", "one one.localhost /a/b /one ", "", 200},
		{"F2.2 trailing slash", "/one?a=b", "", "", "", "/one/?a=b", 308},
		{"F2.5 referer before cookie", "/asset", "/two/", "one", "two two.localhost /asset /two ", "", 200},
		{"F2.5 cookie", "/asset", "https://external.example/two/", "one", "one one.localhost /asset /one ", "", 200},
		{"F2.5 unknown", "/asset", "", "missing", "", "", 404},
		{"F2.7 reserved", "/_gw/absent", "", "one", "", "", 404},
		{"F3.1 redirect", "/one/redirect", "", "", "", "/one/login", 302},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, _ := http.NewRequest("GET", gateway.URL+tc.path, nil)
			req.Header.Set("Referer", tc.ref)
			req.Header.Set("Tailscale-User-Login", "untrusted")
			if tc.cookie != "" {
				req.AddCookie(selection(tc.cookie))
			}
			res, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = res.Body.Close() }()
			body, _ := io.ReadAll(res.Body)
			if res.StatusCode != tc.code || res.Header.Get("Location") != tc.loc || tc.body != "" && string(body) != tc.body {
				t.Fatalf("response: %d %q %s", res.StatusCode, res.Header.Get("Location"), body)
			}
			if tc.code == 200 {
				cookies := res.Cookies()
				if len(cookies) != 2 || cookies[0].Path != "/"+strings.Fields(tc.body)[0]+"/" || cookies[1].Name != cookieName || !cookies[1].HttpOnly {
					t.Fatalf("F2.6/F3.2: %v", cookies)
				}
			}
		})
	}
	t.Run("F2.4 SSE", func(t *testing.T) {
		r, err := client.Get(gateway.URL + "/one/events")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.Body.Close() }()
		line, err := bufio.NewReader(r.Body).ReadString('\n')
		if err != nil || line != "data: ready\n" {
			t.Fatalf("SSE: %q, %v", line, err)
		}
	})
	t.Run("F2.4 WebSocket", func(t *testing.T) {
		conn, err := net.DialTimeout("tcp", gateway.Listener.Addr().String(), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close() }()
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		if _, err := fmt.Fprintf(conn, "GET /two/ws HTTP/1.1\r\nHost: %s\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n\r\n", gateway.Listener.Addr()); err != nil {
			t.Fatal(err)
		}
		wire := bufio.NewReader(conn)
		got, err := http.ReadResponse(wire, nil)
		if err != nil || got.StatusCode != 101 {
			t.Fatalf("WebSocket: %v, %v", got, err)
		}
		_, _ = conn.Write([]byte{0x81, 0x81, 1, 2, 3, 4, 'x' ^ 1})
		var frame [3]byte
		if _, err := io.ReadFull(wire, frame[:]); err != nil || frame != [3]byte{0x81, 1, 'x'} {
			t.Fatalf("frame: %v, %v", frame, err)
		}
	})
}

func BenchmarkProxy(b *testing.B) {
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer app.Close()
	port := app.Listener.Addr().(*net.TCPAddr).Port
	cache := routes.New(fixed{{Hostname: "app.localhost", Port: port}}, time.Hour, 0, nil)
	cache.Get(context.Background())
	handler := Handler{Routes: cache}
	samples := make([]time.Duration, 0, 32768)
	for b.Loop() {
		req := httptest.NewRequest(http.MethodGet, "/app/check?example=1", nil)
		res := httptest.NewRecorder()
		start := time.Now()
		handler.ServeHTTP(res, req)
		elapsed := time.Since(start)
		if res.Code != http.StatusNoContent {
			b.Fatalf("unexpected status: %d", res.Code)
		}
		if len(samples) < cap(samples) {
			samples = append(samples, elapsed)
		}
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
	b.ReportMetric(float64(samples[(len(samples)-1)*99/100].Nanoseconds()), "p99-ns")
}
