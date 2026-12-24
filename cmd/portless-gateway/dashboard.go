package main

import (
	"context"

	"github.com/massn/portlessgw/internal/config"
	"github.com/massn/portlessgw/internal/routes"
	"github.com/massn/portlessgw/internal/ui"
)

func dashboard(cfg config.Config, cache *routes.Cache, publicURL string, stop context.Context) ui.Handler {
	return ui.Handler{Routes: cache, Title: cfg.Title, URL: publicURL, Version: version, Apps: cfg.Apps, Interval: cfg.Interval, Stop: stop}
}
