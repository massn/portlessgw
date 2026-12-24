package ui

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"html/template"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/massn/portlessgw/internal/config"
	"github.com/massn/portlessgw/internal/routes"
)

//go:embed assets/*
var assets embed.FS
var page = template.Must(template.ParseFS(assets, "assets/index.html"))

type Handler struct {
	Routes              *routes.Cache
	Title, URL, Version string
	Apps                map[string]config.App
	Interval            time.Duration
	Stop                context.Context
}

type card struct {
	Name, Label, Description, Icon, State, Age string
	Port, Hue                                  int
	Reachable, Alias, Reserved                 bool
	Started                                    *time.Time `json:",omitempty"`
}

type dashboard struct {
	Title, URL, Listen, Version, Error string
	Routes                             []card
	Updated                            time.Time
	Running                            int
}

func (h Handler) data(r *http.Request) dashboard {
	s := h.Routes.Get(r.Context())
	d := dashboard{Title: h.Title, URL: h.URL, Version: h.Version, Error: s.Error, Updated: s.Updated, Routes: make([]card, 0, len(s.Routes))}
	if addr, ok := r.Context().Value(http.LocalAddrContextKey).(fmt.Stringer); ok {
		d.Listen = addr.String()
	}
	for _, route := range s.Routes {
		name := route.Name()
		settings := h.Apps[name]
		label := settings.Label
		if label == "" {
			label = name
		}
		first := []rune(label)[0]
		hash := fnv.New32a()
		_, _ = hash.Write([]byte(name))
		c := card{Name: name, Label: label, Description: settings.Description, Icon: string(unicode.ToUpper(first)), Port: route.Port,
			Hue: int(hash.Sum32()%24) * 15, Alias: route.PID == 0, Reachable: route.Reachable, Reserved: name == routes.Reserved, State: "No response"}
		switch settings.Icon {
		case "chart":
			c.Icon = "▥"
		case "code":
			c.Icon = "‹›"
		default:
			if len([]rune(settings.Icon)) == 1 {
				c.Icon = settings.Icon
			}
		}
		if route.Reachable {
			c.State = "Running"
			d.Running++
		}
		if c.Reserved {
			c.State = "Reserved path"
		}
		if started := route.Started(); !started.IsZero() {
			c.Started = &started
			age := time.Since(started)
			switch {
			case age < time.Minute:
				c.Age = "just started"
			case age < time.Hour:
				c.Age = fmt.Sprintf("%dm uptime", int(age.Minutes()))
			case age < 24*time.Hour:
				c.Age = fmt.Sprintf("%dh uptime", int(age.Hours()))
			default:
				c.Age = fmt.Sprintf("%dd uptime", int(age.Hours()/24))
			}
		}
		d.Routes = append(d.Routes, c)
	}
	return d
}

func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	const csp = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; manifest-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'"
	w.Header().Set("Content-Security-Policy", csp)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	switch r.URL.Path {
	case "/":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = page.ExecuteTemplate(w, "index.html", h.data(r))
	case "/_gw/healthz":
		_, _ = fmt.Fprintln(w, "ok")
	case "/_gw/api/routes":
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(h.data(r))
	case "/_gw/events":
		if r.Method == http.MethodHead {
			w.Header().Set("Content-Type", "text/event-stream")
			return
		}
		h.events(w, r)
	case "/_gw/style.css", "/_gw/app.js", "/_gw/icon.svg", "/_gw/manifest.webmanifest":
		file := strings.TrimPrefix(r.URL.Path, "/_gw/")
		data, _ := assets.ReadFile("assets/" + file)
		kind := map[string]string{"style.css": "text/css; charset=utf-8", "app.js": "text/javascript; charset=utf-8", "icon.svg": "image/svg+xml", "manifest.webmanifest": "application/manifest+json"}
		w.Header().Set("Content-Type", kind[file])
		if r.Method == http.MethodGet {
			_, _ = w.Write(data)
		}
	default:
		http.NotFound(w, r)
	}
}

func (h Handler) events(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	controller := http.NewResponseController(w)
	ticker := time.NewTicker(h.Interval)
	defer ticker.Stop()
	var stop <-chan struct{}
	if h.Stop != nil {
		stop = h.Stop.Done()
	}
	var last time.Time
	for {
		d := h.data(r)
		if d.Updated != last {
			last = d.Updated
			data, err := json.Marshal(d)
			if err != nil {
				return
			}
			_ = controller.SetWriteDeadline(time.Now().Add(5 * time.Second))
			_, err = fmt.Fprintf(w, "data: %s\n\n", data)
			if err != nil || controller.Flush() != nil {
				return
			}
			_ = controller.SetWriteDeadline(time.Time{})
		}
		select {
		case <-r.Context().Done():
			return
		case <-stop:
			return
		case <-ticker.C:
		}
	}
}
