# Fshare

Fshare is a self-hosted small Windows tray app (~20mb background memory usage) that generates shareable links to share with friends using local files through a cloudflare tunnel.

## Features

- System tray app with a simple Quit menu
- Right-click context menu entry for files
- Cloudflare Tunnel integration
- Self hosted HTTP server for file delivery

## Requirements

- Windows 10/11
- Go (for building)

## Setup

1. Build the app:

```
go build
```

2. Install and Run (creates context menu + startup entry):

```
.\fshare.exe
```

You will provide:

- Tunnel token
- Tunnel hostname
- Local port (default 8080)

After successful setup, Fshare starts immediately and appears in the system tray.

## Usage

- Right-click any file and choose "Get Shareable Link".
- The shareable URL is copied to your clipboard.

## Uninstall

```
.\fshare.exe uninstall
```

Uninstall removes:

- Context menu integration
- Startup registration
- App data under `%APPDATA%\Fshare` (database, logs, tunnel config, status, app-managed cloudflared)

## Notes

- System does not store files, it stores paths to the files, so if files move, the sharable link will not work.
- System is self hosted; Sharable links only work so long as host machine is on with system running.
