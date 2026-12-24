# Contributing

Use Go 1.24 or newer. Run `go vet ./...` and `go test -race ./...` before opening a pull request. For integration with a real Portless process, install Portless 0.19 and run `scripts/e2e.sh`. The integration test uses a temporary Portless state directory and two local ports.

Describe the behavior change and how you verified it. Use Conventional Commits for changes that should appear in release notes.
