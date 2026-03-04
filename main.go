package main

import (
	"context"
	"fmt"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/getlantern/systray"
	_ "github.com/mattn/go-sqlite3"
)

var (
	appDataDir     string
	sharesFile     string
	configFile     string
	isInstalled    bool
	cloudflaredCmd *exec.Cmd
	cloudflaredJob windows.Handle
)

const (
	APP_NAME = "Fshare"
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
			handleInstall()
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
		handleInstall()
	}

	if err := runDaemonWithTray(); err != nil {
		fmt.Println("Daemon error:", err)
	}
}

func handleInstall() {
	if !isAdmin() {
		if err := runAsAdmin("install"); err != nil {
			os.Exit(1)
		}
		return
	}

	ensureConsole()
	if err := installApp(); err != nil {
		fmt.Println("Installation failed:", err)
		fmt.Println("\nPress Enter to exit...")
		fmt.Scanln()
		os.Exit(1)
	}
	fmt.Println("Installation completed successfully!")
	fmt.Println("\nPress Enter to exit...")
	fmt.Scanln()
	os.Exit(0)
}

func installApp() error {
	// Prompt for tunnel configuration
	fmt.Println("\n=== Cloudflare Tunnel Configuration ===")
	fmt.Print("Enter your Cloudflare Tunnel ID: ")
	var tunnelID string
	fmt.Scanln(&tunnelID)

	fmt.Print("Enter your tunnel hostname (e.g., example.yourdomain.com): ")
	var hostname string
	fmt.Scanln(&hostname)

	fmt.Print("Enter local port (default 8080): ")
	var port string
	fmt.Scanln(&port)
	if port == "" {
		port = "8080"
	}

	// Create tunnel config
	if err := createCloudflaredConfig(tunnelID, hostname, port); err != nil {
		return fmt.Errorf("failed to create tunnel config: %v", err)
	}

	if err := registerContextMenu(); err != nil {
		return fmt.Errorf("failed to register context menu: %v", err)
	}

	if err := addToStartup(); err != nil {
		return fmt.Errorf("failed to add to startup: %v", err)
	}
	return nil
}

func handleUninstall() {
	if !isAdmin() {
		if err := runAsAdmin("uninstall"); err != nil {
			os.Exit(1)
		}
		return
	}

	ensureConsole()
	if err := uninstallApp(); err != nil {
		fmt.Println("Uninstallation failed:", err)
		fmt.Println("\nPress Enter to exit...")
		fmt.Scanln()
		os.Exit(1)
	}
	fmt.Println("Uninstallation completed successfully!")
	fmt.Println("\nPress Enter to exit...")
	fmt.Scanln()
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
	detachConsole()
	server, cleanup, err := createDaemonServer()
	if err != nil {
		return err
	}

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		<-sigChan
		systray.Quit()
	}()

	go func() {
		err := server.ListenAndServe()
		if err != nil && err != http.ErrServerClosed {
			// Ignore server errors here; tray exit will clean up.
		}
	}()

	systray.Run(func() {
		systray.SetIcon(trayIcon)
		systray.SetTooltip("Fshare running")
		mQuit := systray.AddMenuItem("Quit", "Stop Fshare")
		go func() {
			<-mQuit.ClickedCh
			systray.Quit()
		}()
	}, func() {
		_ = server.Shutdown(context.Background())
		cleanup()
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

	go startCloudflaredTunnel()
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

func detachConsole() {
	kernel32 := syscall.NewLazyDLL("kernel32.dll")
	freeConsole := kernel32.NewProc("FreeConsole")
	freeConsole.Call()
}
