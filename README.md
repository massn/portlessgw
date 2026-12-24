# Portless Gateway

<img src="internal/ui/assets/icon.svg" width="64" height="64" alt="Portless Gateway logo">

[日本語](README.ja.md)

Open your machine's Portless apps from other devices on your tailnet. The gateway lists current routes at `/` and proxies each app at `/<app>/`. This is an independent project.

## Start

```sh
npm install -g portless@0.19.0
go install github.com/massn/portlessgw/cmd/portless-gateway@latest
portless-gateway up
```

Portless 0.19 needs Node.js 24 or newer. Building the gateway needs Go 1.24 or newer. You can also build a checkout using `go build ./cmd/portless-gateway`. macOS and Linux are supported on amd64 and arm64.

Enable HTTPS certificates in your tailnet's DNS settings before using Tailscale Serve. Use Tailscale 1.80 or later and open the URL printed by `up`. If Tailscale asks you to enable Serve, follow the URL in its output, then retry. Ctrl+C shuts down the gateway and removes its Serve root handler. The gateway refuses to replace an existing root handler. [Tailscale Serve documentation](https://tailscale.com/docs/features/tailscale-serve)

Use `portless-gateway serve` to preview at `http://127.0.0.1:7777/` without Tailscale. `status` reports the gateway and its publication. `doctor` checks the installed commands, HTTPS availability, and listen port. `down` clears a recorded Serve publication, including after an unclean shutdown. `service install` and `service uninstall` manage a per-user launchd or systemd service.

## Configuration

Use `portless-gateway --help` for options. Flags override `PGW_*` variables, which override `${XDG_CONFIG_HOME:-$HOME/.config}/portless-gateway/config.toml`.

```toml
listen = "127.0.0.1:7777"
refresh = "3s"
title = "Mac mini"
hide = ["scratch"]

[apps.trading]
label = "Trading dashboard"
description = "Paper trading"
icon = "chart"
```

The dashboard supports light and dark themes, mobile layouts, keyboard navigation, and automatic updates. `/_gw/api/routes` exposes dashboard data and `/_gw/healthz` reports HTTP readiness.

| Light | Dark |
| --- | --- |
| ![Light dashboard](docs/screenshots/light-1280.png) | ![Dark dashboard](docs/screenshots/dark-1280.png) |

[Light on mobile](docs/screenshots/light-375.png) · [Dark on mobile](docs/screenshots/dark-375.png)

## Limitations

- Absolute paths may drop the app prefix. When the URL contains no app name, the gateway tries the same-origin Referer and then the most recently selected app in that browser. A shared URL or a request without a Referer can reach a different app.
- Apps share an origin, including browser storage and potential service-worker scopes. Run mutually trusted apps. Serve access follows your tailnet policy.
- The gateway proxies HTTP apps on the same machine through their registered IPv4 loopback ports. Routes with other DNS suffixes and aliases that require TLS to the upstream need a different setup.
- Portless routes without a registration timestamp display their port and status without an uptime value.
