# Portless Gateway

<img src="internal/ui/assets/icon.svg" width="64" height="64" alt="Portless Gateway logo">

[日本語](README.ja.md)

Open your development apps from a phone or laptop on the same Tailscale network (your *tailnet*). Visit the development machine’s HTTPS address for a dashboard, or follow a link like `https://devbox.example.ts.net/demo/` straight to an app. Access follows your tailnet policy.

## How a request reaches your app

```mermaid
flowchart LR
    subgraph Tailnet["Tailscale network (tailnet)"]
        Device["Phone or laptop"]
        subgraph Dev["Development machine"]
            Serve["Tailscale Serve"]
            Gateway["Portless Gateway"]
            App["Demo app"]
            Portless["Portless"]
        end
    end
    Device -->|"HTTPS /demo/"| Serve
    Serve -->|"HTTP /demo/"| Gateway
    Gateway -->|"HTTP / on the app's local port"| App
    Portless -.->|"Registered name and port"| Gateway
```

Start the app with **Portless**, which assigns it a port and registers a local name such as `demo.localhost`. The dotted arrow shows where **Portless Gateway** gets the name and port. The solid arrows show a browser request: **Tailscale Serve** forwards it to the gateway, which serves the dashboard at `/` and proxies `/demo/` to the demo app.

| What you want to open | Example address |
| --- | --- |
| Demo app locally on the development machine | `demo.localhost` |
| Dashboard from a tailnet device | `https://devbox.example.ts.net/` |
| Demo app from a tailnet device | `https://devbox.example.ts.net/demo/` |

Portless Gateway is an independent project.

## Quick Start

Before you start:

- On the development machine (macOS or Linux, amd64 or arm64), install Go 1.24+, Portless 0.19 with Node.js 24+, and the Tailscale 1.80+ CLI.
- Connect the development machine and the device you’ll browse from to the same tailnet.
- Enable HTTPS certificates in the tailnet’s DNS settings. [Tailscale Serve setup](https://tailscale.com/docs/features/tailscale-serve)

1. Build the gateway.

   ```sh
   git clone https://github.com/massn/portlessgw.git
   cd portlessgw
   go build -o ./portless-gateway ./cmd/portless-gateway
   ```

2. Start an app through Portless. For a quick test, run this demo and leave it running.

   ```sh
   portless run --name demo --no-worktree node -e '
     require("node:http")
       .createServer((req, res) => res.end("Hello from Portless!"))
       .listen(Number(process.env.PORT), "127.0.0.1")
   '
   ```

3. In another terminal, from the `portlessgw` directory, start the gateway.

   ```sh
   ./portless-gateway up
   ```

4. On another device connected to the tailnet, open the HTTPS URL printed by `up` and select **demo**. You can also append `demo/` to that URL to open the app directly.

If Tailscale prints a URL to enable Serve, open it, finish the setup, and run `up` again. Press Ctrl+C in the gateway terminal to stop it and remove the Serve root handler it created. If a root handler already exists on the selected HTTPS port, `up` stops before publishing.

## Dashboard

The dashboard shows registered apps and whether their local ports are reachable. It refreshes automatically and supports mobile layouts, keyboard navigation, and light and dark themes.

| Light | Dark |
| --- | --- |
| ![Light dashboard](docs/screenshots/light-1280.png) | ![Dark dashboard](docs/screenshots/dark-1280.png) |

[Light on mobile](docs/screenshots/light-375.png) · [Dark on mobile](docs/screenshots/dark-375.png)

## Commands

| Command | Purpose |
| --- | --- |
| `up` | Start the gateway and publish it to the tailnet with Tailscale Serve. |
| `serve` | Preview locally at `http://127.0.0.1:7777/`. |
| `status` | Check the gateway and its Serve publication. |
| `doctor` | Check Portless, Tailscale, HTTPS availability, and the listen port. |
| `down` | Remove the gateway's recorded Serve publication after an unclean shutdown. |
| `service install` / `service uninstall` | Manage a per-user launchd or systemd service. |

## Configuration

Run `./portless-gateway --help` to see the options. Flags override `PGW_*` environment variables, which override `${XDG_CONFIG_HOME:-$HOME/.config}/portless-gateway/config.toml`.

```toml
listen = "127.0.0.1:7777"
refresh = "3s"
title = "Dev box"
hide = ["scratch"]

[apps.demo]
label = "Demo app"
description = "A local test server"
```

The dashboard data is available at `/_gw/api/routes` and the HTTP readiness check is at `/_gw/healthz`.

## Limitations

- The gateway uses registered `.localhost` routes whose apps accept HTTP on IPv4 loopback on the development machine.
- Absolute paths can drop the app prefix. The gateway then tries the same-origin Referer followed by the browser's last selected app. Include the app prefix when sharing a link so it opens the intended app.
- All apps share one browser origin, including storage and potential Service Worker scopes. Use apps that can trust one another.
- Routes without a registration timestamp show their port and status without an uptime value.
