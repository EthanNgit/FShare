package main

import (
	"context"
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/getlantern/systray"
	_ "github.com/mattn/go-sqlite3"
)

var (
	appDataDir          string
	sharesFile          string
	configFile          string
	isInstalled         bool
	cloudflaredCmd      *exec.Cmd
	cloudflaredJob      windows.Handle
	cloudflaredExitCh   = make(chan error, 1)
	cloudflaredStopping bool
)

const (
	APP_NAME    = "Fshare"
	APP_VERSION = "v1.2"
)

func checkInstalled() bool {
	key, err := registry.OpenKey(registry.CLASSES_ROOT, `*\shell\GetShareLink`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	key.Close()

	key, err = registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Run`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer key.Close()

	_, _, err = key.GetStringValue(APP_NAME)
	return err == nil
}

func main() {
	// Handle command-line arguments
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "install":
			// Handles installation through cmd window
			if !handleInstall() {
				return
			}
			if err := runDaemonWithTray(); err != nil {
				fmt.Println("Daemon error:", err)
				waitForConsoleExit()
			}
			return
		case "uninstall":
			// Handles uninstallation through cmd window
			// Return early to avoid reinstallation
			handleUninstall()
			return
		case "share":
			if len(os.Args) < 3 {
				fmt.Println("No file path provided to share")
				os.Exit(1)
			}

			url, err := handleShare(os.Args[2])
			if err != nil {
				fmt.Println("Error sharing file:", err)
				os.Exit(1)
			}

			copyToClipboard(url)
			return
		default:
			var log = fmt.Sprintf("Invalid argument provided \"%s\"", os.Args[1])
			fmt.Println(log)
			os.Exit(1)
		}
	}

	// Default behavior
	isInstalled = checkInstalled()
	if !isInstalled {
		if !handleInstall() {
			return
		}
	}

	if err := runDaemonWithTray(); err != nil {
		fmt.Println("Daemon error:", err)
	}
}

func handleInstall() bool {
	if !isAdmin() {
		if err := runAsAdmin("install"); err != nil {
			fmt.Println("Failed to start elevated installer:", err)
			waitForConsoleExit()
			os.Exit(1)
		}
		return false
	}

	ensureConsole()
	if err := installApp(); err != nil {
		fmt.Println("Installation failed:", err)
		fmt.Println("Rolling back partial installation artifacts...")
		if cleanupErr := cleanupAfterFailedInstall(); cleanupErr != nil {
			fmt.Println("Rollback warning:", cleanupErr)
		}
		writeRuntimeStatus("failed", "Installation failed", "", err.Error())
		waitForConsoleExit()
		os.Exit(1)
	}

	fmt.Println("Installation completed successfully.")
	fmt.Println("Fshare is starting now and will appear in the system tray.")
	fmt.Println("If it does not appear, check %APPDATA%\\Fshare\\status.json and cloudflared.log.")
	return true
}

func installApp() error {
	fmt.Println("\n=== Cloudflare Tunnel Configuration ===")

	cfg := TunnelConfig{Mode: tunnelModeToken, Port: "8080"}
	fmt.Println("Enter your Cloudflare Tunnel token (NOT the tunnel ID).")
	fmt.Println("Tip: copy only the token value from the cloudflared service install command.")
	fmt.Print("Token: ")
	fmt.Scanln(&cfg.Token)

	fmt.Print("Enter your tunnel hostname (for generated links, e.g., example.yourdomain.com): ")
	fmt.Scanln(&cfg.Hostname)

	fmt.Print("Enter local port (default 8080): ")
	fmt.Scanln(&cfg.Port)
	if strings.TrimSpace(cfg.Port) == "" {
		cfg.Port = "8080"
	}

	if err := createCloudflaredConfig(cfg); err != nil {
		return fmt.Errorf("failed to create tunnel config: %v", err)
	}

	meta, err := ensureCloudflaredAvailable()
	if err != nil {
		return fmt.Errorf("failed to setup cloudflared: %v", err)
	}

	if err := verifyCloudflaredAuth(meta.CloudflaredPath, cfg); err != nil {
		return fmt.Errorf("cloudflared precheck failed: %v", err)
	}

	if err := registerContextMenu(); err != nil {
		return fmt.Errorf("failed to register context menu: %v", err)
	}

	if err := addToStartup(); err != nil {
		return fmt.Errorf("failed to add to startup: %v", err)
	}

	writeRuntimeStatus("ready", "Installation completed. Starting application.", meta.CloudflaredPath, "")
	return nil
}

func handleUninstall() {
	if !isAdmin() {
		if err := runAsAdmin("uninstall"); err != nil {
			fmt.Println("Failed to start elevated uninstaller:", err)
			waitForConsoleExit()
			os.Exit(1)
		}
		return
	}

	ensureConsole()
	if err := uninstallApp(); err != nil {
		fmt.Println("Uninstallation failed:", err)
		waitForConsoleExit()
		os.Exit(1)
	}
	fmt.Println("Uninstallation completed successfully!")
	waitForConsoleExit()
	os.Exit(0)
}

func uninstallApp() error {
	fmt.Println("=== Fshare Uninstallation ===")
	fmt.Println()

	fmt.Println("Unregistering context menu...")
	if err := unregisterContextMenu(); err != nil {
		return fmt.Errorf("failed to unregister context menu: %v", err)
	}

	fmt.Println("Removing daemon from Windows startup...")
	if err := removeFromStartup(); err != nil {
		return fmt.Errorf("failed to remove from startup: %v", err)
	}

	fmt.Println("Stopping running Fshare daemon (if active)...")
	if err := stopRunningDaemonForUninstall(); err != nil {
		return fmt.Errorf("failed to stop running daemon: %v", err)
	}

	fmt.Println("Removing application data...")
	if err := removeAppDataWithRetry(getAppDataDir(), 12, 250*time.Millisecond); err != nil {
		return fmt.Errorf("failed to remove app data directory: %v", err)
	}

	fmt.Println("Fshare registry entries and local data were removed.")

	return nil
}

func ensureConsole() {
	kernel32 := syscall.NewLazyDLL("kernel32.dll")
	getConsoleWindow := kernel32.NewProc("GetConsoleWindow")
	allocConsole := kernel32.NewProc("AllocConsole")

	ret, _, _ := getConsoleWindow.Call()
	if ret != 0 {
		return
	}

	_, _, _ = allocConsole.Call()

	if out, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0); err == nil {
		os.Stdout = out
		os.Stderr = out
	}
	if in, err := os.OpenFile("CONIN$", os.O_RDONLY, 0); err == nil {
		os.Stdin = in
	}
}

func registerContextMenu() error {
	exePath, _ := os.Executable()
	exePath = filepath.Clean(exePath)
	iconPath := filepath.Join(filepath.Dir(exePath), "fshare.ico")

	key, _, err := registry.CreateKey(registry.CLASSES_ROOT, `*\shell\GetShareLink`, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()

	key.SetStringValue("", "Get Shareable Link")
	key.SetStringValue("Icon", iconPath)

	cmdKey, _, err := registry.CreateKey(registry.CLASSES_ROOT, `*\shell\GetShareLink\command`, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer cmdKey.Close()

	command := fmt.Sprintf(`"%s" share "%%1"`, exePath)
	cmdKey.SetStringValue("", command)

	return nil
}

func addToStartup() error {
	exePath, _ := os.Executable()
	exePath = filepath.Clean(exePath)

	key, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Run`, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()

	// Run the daemon mode on startup
	command := fmt.Sprintf(`"%s"`, exePath)
	return key.SetStringValue(APP_NAME, command)
}

func unregisterContextMenu() error {
	registry.DeleteKey(registry.CLASSES_ROOT, `*\shell\GetShareLink\command`)
	return registry.DeleteKey(registry.CLASSES_ROOT, `*\shell\GetShareLink`)
}

func removeFromStartup() error {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Run`, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()

	return key.DeleteValue(APP_NAME)
}

func runDaemonWithTray() error {
	writeRuntimeStatus("starting", "Starting Fshare daemon", "", "")
	if err := writeDaemonPID(os.Getpid()); err != nil {
		writeRuntimeStatus("failed", "Failed to write daemon PID", "", err.Error())
		return err
	}

	server, cleanup, err := createDaemonServer()
	if err != nil {
		clearDaemonPID()
		writeRuntimeStatus("failed", "Failed to start Fshare daemon", "", err.Error())
		return err
	}

	detachConsole()

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		<-sigChan
		systray.Quit()
	}()

	go func() {
		err := server.ListenAndServe()
		if err != nil && err != http.ErrServerClosed {
			writeRuntimeStatus("failed", "HTTP server stopped unexpectedly", "", err.Error())
		}
	}()

	systray.Run(func() {
		systray.SetIcon(trayIcon)
		systray.SetTooltip(APP_NAME + " " + APP_VERSION)

		mVersion := systray.AddMenuItem(APP_NAME+" "+APP_VERSION, "")
		mVersion.Disable()

		mStatus := systray.AddMenuItem("Tunnel: Starting...", "Current tunnel health")
		mStatus.Disable()

		systray.AddSeparator()

		mQuit := systray.AddMenuItem("Quit", "Stop Fshare")

		go pollTrayStatus(mStatus)

		go func() {
			<-mQuit.ClickedCh
			systray.Quit()
		}()
	}, func() {
		_ = server.Shutdown(context.Background())
		cleanup()
		clearDaemonPID()
	})

	return nil
}

func createDaemonServer() (*http.Server, func(), error) {
	db, err := openDB()
	if err != nil {
		return nil, nil, err
	}

	cleanup := func() {
		stopCloudflared()
		closeCloudflaredJob()
		_ = db.Close()
	}

	if err := startCloudflaredTunnel(); err != nil {
		return nil, nil, fmt.Errorf("unable to start cloudflared tunnel: %w", err)
	}
	go monitorCloudflared()

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/")
		if id == "" {
			w.Write([]byte("Fshare running"))
			return
		}

		var path, mimeType string
		err := db.QueryRow(`SELECT path, mime FROM links WHERE id=?`, id).Scan(&path, &mimeType)
		if err != nil {
			http.NotFound(w, r)
			return
		}

		file, err := os.Open(path)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer file.Close()

		if mimeType == "" {
			mimeType = mime.TypeByExtension(filepath.Ext(path))
		}
		if mimeType != "" {
			w.Header().Set("Content-Type", mimeType)
		}

		// For non-media files, force download:
		if !strings.HasPrefix(mimeType, "image/") && !strings.HasPrefix(mimeType, "video/") {
			w.Header().Set("Content-Disposition", "attachment")
		}

		info, _ := file.Stat()
		http.ServeContent(w, r, filepath.Base(path), info.ModTime(), file)
	})

	server := &http.Server{Addr: "127.0.0.1:8080", Handler: mux}
	return server, cleanup, nil
}

func pollTrayStatus(item *systray.MenuItem) {
	for {
		label := trayStatusLabel()
		item.SetTitle(label)
		time.Sleep(3 * time.Second)
	}
}

func trayStatusLabel() string {
	data, err := os.ReadFile(getStatusPath())
	if err != nil {
		return "Tunnel: Unknown"
	}

	var s RuntimeStatus
	if err := json.Unmarshal(data, &s); err != nil {
		return "Tunnel: Unknown"
	}

	switch s.TunnelState {
	case "running":
		return "Tunnel: Healthy"
	case "starting":
		return "Tunnel: Starting..."
	case "restarting":
		return "Tunnel: Restarting..."
	case "failed":
		msg := s.Message
		if len(msg) > 50 {
			msg = msg[:50] + "..."
		}
		return "Tunnel: Error - " + msg
	default:
		return "Tunnel: Unknown"
	}
}

func detachConsole() {
	kernel32 := syscall.NewLazyDLL("kernel32.dll")
	freeConsole := kernel32.NewProc("FreeConsole")
	freeConsole.Call()
}

func waitForConsoleExit() {
	fmt.Println("\nPress Enter to close...")
	var discard string
	_, _ = fmt.Scanln(&discard)
}

func cleanupAfterFailedInstall() error {
	_ = stopRunningDaemonForUninstall()
	_ = unregisterContextMenu()
	_ = removeFromStartup()

	if err := removeAppDataWithRetry(getAppDataDir(), 12, 200*time.Millisecond); err != nil {
		return fmt.Errorf("failed to remove app data after install failure: %w", err)
	}

	return nil
}

func stopRunningDaemonForUninstall() error {
	pid, err := readDaemonPID()
	if err != nil {
		return nil
	}

	if pid == os.Getpid() {
		return nil
	}

	proc, err := os.FindProcess(pid)
	if err != nil {
		clearDaemonPID()
		return nil
	}

	if err := proc.Kill(); err != nil {
		return err
	}

	for i := 0; i < 20; i++ {
		if _, statErr := os.Stat(getDaemonPIDPath()); os.IsNotExist(statErr) {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}

	clearDaemonPID()
	return nil
}

func removeAppDataWithRetry(path string, attempts int, delay time.Duration) error {
	var lastErr error

	for i := 0; i < attempts; i++ {
		if err := os.RemoveAll(path); err == nil {
			return nil
		} else {
			lastErr = err
		}
		time.Sleep(delay)
	}

	return lastErr
}
