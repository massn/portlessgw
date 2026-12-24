package routes

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	for _, tc := range []struct {
		name, json string
		count      int
	}{
		{"F1.1 empty", `{"routes":[]}`, 0},
		{"F1.1 missing optional timestamp", `{"routes":[{"hostname":"a.localhost","port":8080,"pid":0}]}`, 1},
		{"F1.1 timestamp", `{"routes":[{"hostname":"a.localhost","port":8080,"registeredAt":1700000000000}]}`, 1},
		{"F1.1 legacy text", "No active routes.", -1},
		{"F1.1 unexpected shape", `{"routes":null}`, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parse([]byte(tc.json))
			if (err != nil) != (tc.count < 0) || err == nil && len(got) != tc.count {
				t.Fatalf("parse = %#v, %v", got, err)
			}
		})
	}
}

type source func(context.Context) ([]Route, error)

func (s source) List(ctx context.Context) ([]Route, error) { return s(ctx) }

func TestRefresh(t *testing.T) {
	var calls atomic.Int32
	ttl := time.Hour
	c := New(source(func(context.Context) ([]Route, error) {
		if calls.Add(1) != 1 {
			return nil, errors.New("portless offline")
		}
		return []Route{{Hostname: "app.localhost", Port: 1}, {Hostname: "self.localhost", Port: 2}, {Hostname: "hidden.localhost", Port: 3}, {Hostname: "_gw.localhost", Port: 4}}, nil
	}), ttl, 2, []string{"hidden"})
	var group sync.WaitGroup
	for range 24 {
		group.Add(1)
		go func() {
			defer group.Done()
			s := c.Get(context.Background())
			if len(s.Routes) != 2 || len(s.ByName) != 1 || s.Error != "" {
				t.Errorf("F1.2/F1.4: %#v", s)
			}
		}()
	}
	group.Wait()
	if calls.Load() != 1 {
		t.Fatalf("F1.2: called %d times", calls.Load())
	}
	expired := *c.current.Load()
	expired.Updated = time.Now().Add(-2 * ttl)
	c.current.Store(&expired)
	s := c.Get(context.Background())
	if len(s.ByName) != 1 || s.Error != "portless offline" {
		t.Fatalf("F1.3: %#v", s)
	}
}
