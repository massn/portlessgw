package routes

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const Reserved = "_gw"

type Route struct {
	Hostname     string          `json:"hostname"`
	URL          string          `json:"url"`
	Port         int             `json:"port"`
	PID          int             `json:"pid"`
	RegisteredAt json.RawMessage `json:"registeredAt,omitempty"`
}

func (r Route) Name() string    { return strings.TrimSuffix(r.Hostname, ".localhost") }
func (r Route) Address() string { return "127.0.0.1:" + strconv.Itoa(r.Port) }

func (r Route) Started() time.Time {
	var stamp string
	if json.Unmarshal(r.RegisteredAt, &stamp) == nil && stamp != "" {
		if t, err := time.Parse(time.RFC3339Nano, stamp); err == nil {
			return t
		}
	}
	var n int64
	if json.Unmarshal(r.RegisteredAt, &n) == nil && n > 0 {
		if n >= 1e12 {
			return time.UnixMilli(n)
		}
		return time.Unix(n, 0)
	}
	return time.Time{}
}

type Source interface {
	List(context.Context) ([]Route, error)
}

type CLI string

func (cli CLI) List(ctx context.Context) ([]Route, error) {
	cmd := exec.CommandContext(ctx, string(cli), "list", "--json")
	out, err := cmd.Output()
	if err != nil {
		if failed, ok := err.(*exec.ExitError); ok && len(failed.Stderr) > 0 {
			return nil, fmt.Errorf("portless list: %w: %.600s", err, failed.Stderr)
		}
		return nil, fmt.Errorf("portless list: %w", err)
	}
	return parse(out)
}

func parse(data []byte) ([]Route, error) {
	var result struct{ Routes *[]Route }
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("portless list --json: %w", err)
	}
	if result.Routes == nil {
		return nil, fmt.Errorf("portless list --json: missing routes array")
	}
	return *result.Routes, nil
}

type Entry struct {
	Route
	Reachable bool `json:"reachable"`
}

type Snapshot struct {
	Routes  []Entry
	ByName  map[string]Entry
	Updated time.Time
	Error   string
}

type Cache struct {
	source     Source
	ttl        time.Duration
	ownPort    int
	hide       map[string]bool
	current    atomic.Pointer[Snapshot]
	mu         sync.Mutex
	refreshing chan struct{}
}

func New(source Source, ttl time.Duration, ownPort int, hide []string) *Cache {
	c := &Cache{source: source, ttl: ttl, ownPort: ownPort, hide: make(map[string]bool)}
	for _, name := range hide {
		c.hide[name] = true
	}
	return c
}

func (c *Cache) Get(ctx context.Context) *Snapshot {
	if s := c.current.Load(); s != nil && time.Since(s.Updated) < c.ttl {
		return s
	}
	c.mu.Lock()
	s := c.current.Load()
	if s != nil && time.Since(s.Updated) < c.ttl {
		c.mu.Unlock()
		return s
	}
	if c.refreshing == nil {
		c.refreshing = make(chan struct{})
		go c.refresh(s, c.refreshing)
	}
	done := c.refreshing
	c.mu.Unlock()
	select {
	case <-done:
		return c.current.Load()
	case <-ctx.Done():
		if s != nil {
			return s
		}
		return &Snapshot{Error: ctx.Err().Error()}
	}
}

var validName = regexp.MustCompile(`^[a-z0-9_-]+(\.[a-z0-9_-]+)*$`)

func (c *Cache) refresh(previous *Snapshot, done chan struct{}) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	routes, err := c.source.List(ctx)
	result := &Snapshot{ByName: make(map[string]Entry)}
	if err != nil {
		result.Error = err.Error()
		if previous != nil {
			result.Routes = previous.Routes
			result.ByName = previous.ByName
		}
	} else {
		seen := make(map[string]bool)
		for _, r := range routes {
			name := r.Name()
			if !validName.MatchString(name) || !strings.HasSuffix(r.Hostname, ".localhost") || r.Port < 1 || r.Port > 65535 || r.Port == c.ownPort || c.hide[name] || seen[name] {
				continue
			}
			seen[name] = true
			result.Routes = append(result.Routes, Entry{Route: r})
		}
		var group sync.WaitGroup
		dialer := net.Dialer{Timeout: 300 * time.Millisecond}
		for i := range result.Routes {
			group.Add(1)
			go func() {
				defer group.Done()
				entry := &result.Routes[i]
				conn, err := dialer.DialContext(ctx, "tcp4", entry.Address())
				if err == nil {
					entry.Reachable = true
					_ = conn.Close()
				}
			}()
		}
		group.Wait()
		sort.Slice(result.Routes, func(i, j int) bool { return result.Routes[i].Name() < result.Routes[j].Name() })
		for _, entry := range result.Routes {
			if entry.Name() != Reserved {
				result.ByName[entry.Name()] = entry
			}
		}
	}
	result.Updated = time.Now()
	c.mu.Lock()
	c.current.Store(result)
	c.refreshing = nil
	close(done)
	c.mu.Unlock()
}
