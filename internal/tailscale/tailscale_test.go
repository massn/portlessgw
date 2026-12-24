package tailscale

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPublication(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("TS_FIXTURE", bin)
	cfg := filepath.Join(bin, "serve")
	log := filepath.Join(bin, "args")
	const other = `{"TCP":{"443":{"HTTPS":true}},"Web":{"node.test.ts.net:443":{"Handlers":{"/other":{"Proxy":"http://127.0.0.1:1234"}}}}}`
	const active = `{"TCP":{"443":{"HTTPS":true}},"Web":{"node.test.ts.net:443":{"Handlers":{"/":{"Proxy":"http://127.0.0.1:7777"},"/other":{"Proxy":"http://127.0.0.1:1234"}}}}}`
	script := `#!/bin/sh
case "$*" in
  "status --json --peers=false") printf '%s\n' '{"BackendState":"Running","Self":{"DNSName":"node.test.ts.net."}}';;
  "serve status --json") cat "$TS_FIXTURE/serve";;
  "serve --bg --https=443 http://127.0.0.1:7777") echo "$*" >> "$TS_FIXTURE/args"; printf '%s\n' '` + active + `' > "$TS_FIXTURE/serve";;
  "serve --bg --https=443 --set-path=/ http://127.0.0.1:7777 off") echo "$*" >> "$TS_FIXTURE/args"; printf '%s\n' '` + other + `' > "$TS_FIXTURE/serve";;
  *) echo "unexpected args: $*" >&2; exit 1;;
esac
`
	write := func(path, value string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte(value), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(bin, "tailscale"), script, 0700)
	write(cfg, other, 0600)
	p, err := Publish(t.Context(), 443, "127.0.0.1:7777")
	if err != nil || p.URL() != "https://node.test.ts.net/" {
		t.Fatalf("F5.1: %#v, %v", p, err)
	}
	if err := Down(t.Context(), "different-owner"); err != nil {
		t.Fatal(err)
	}
	if state, _, err := OwnedStatus(t.Context()); err != nil || state != "active" {
		t.Fatalf("status: %q, %v", state, err)
	}
	if err := Down(t.Context(), p.Owner); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(cfg)
	if err != nil || strings.TrimSpace(string(got)) != other {
		t.Fatalf("F5.3: %s, %v", got, err)
	}
	write(cfg, active, 0600)
	if _, err := Publish(t.Context(), 443, "127.0.0.1:7777"); err == nil {
		t.Fatal("F5.3: accepted existing root")
	}
	calls, err := os.ReadFile(log)
	if err != nil || strings.Count(string(calls), "\n") != 2 {
		t.Fatalf("unexpected mutations: %s, %v", calls, err)
	}
}
