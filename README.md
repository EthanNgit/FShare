# Fshare

Fshare is a small Windows tray app (~20mb background memory usage) that generates shareable links to share with friends using local files and a Cloudflare Tunnel.

## Features

- System tray app with a simple Quit menu
- Right-click context menu entry for files
- Cloudflare Tunnel integration
- Self hosted HTTP server for file delivery

## Requirements

- Windows 10/11
- Go (for building)
- Cloudflare Tunnel (cloudflared) available in PATH

## Setup

1. Build the app:

```
go build
```

2. Install and Run (creates context menu + startup entry):

```
.\fshare.exe
```

You will be prompted for:

- Cloudflare Tunnel ID
- Tunnel hostname
- Local port (default 8080)

## Usage

- Right-click any file and choose "Get Shareable Link".
- The shareable URL is copied to your clipboard.

## Uninstall

```
.\fshare.exe uninstall
```

## Notes

- System does not store files, it stores paths to the files, so if files move, the sharable link will not work.
- System is self hosted; Sharable links only work so long as host machine is on with system running.
- If cloudflared is not available in PATH, the tunnel will not start.
