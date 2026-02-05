package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"database/sql"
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
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/atotto/clipboard"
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

func init() {
	isInstalled = checkInstalled()
}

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
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "install":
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
			return
		case "uninstall":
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
			return
		case "share":
			if len(os.Args) < 3 {
				fmt.Println("No file path provided to share")
				return
			}
			url, err := handleShare(os.Args[2])
			if err != nil {
				fmt.Println("Error sharing file:", err)
				os.Exit(1)
			}
			copyToClipboard(url)
			return
		case "daemon":
			if err := runDaemonWithTray(); err != nil {
				fmt.Println("Daemon error:", err)
			}
			return
		default:
			var log = fmt.Sprintf("Invalid argument provided \"%s\"", os.Args[1])
			fmt.Println(log)
			return
		}
	}

	var log = fmt.Sprintf("No arguments provided. Usage: %s [install|uninstall|daemon]", os.Args[0])
	fmt.Println(log)
}

func runAsAdmin(command string) error {
	verb := "runas"
	exe, _ := os.Executable()
	cwd, _ := os.Getwd()
	args := command

	verbPtr, _ := syscall.UTF16PtrFromString(verb)
	exePtr, _ := syscall.UTF16PtrFromString(exe)
	cwdPtr, _ := syscall.UTF16PtrFromString(cwd)
	argPtr, _ := syscall.UTF16PtrFromString(args)

	var showCmd int32 = 1

	err := windows.ShellExecute(0, verbPtr, exePtr, argPtr, cwdPtr, showCmd)

	return err
}

func isAdmin() bool {
	_, err := os.Open("\\\\.\\PHYSICALDRIVE0")
	return err == nil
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

	key, _, err := registry.CreateKey(registry.CLASSES_ROOT, `*\shell\GetShareLink`, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()

	key.SetStringValue("", "Get Shareable Link")
	key.SetStringValue("Icon", exePath)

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
	command := fmt.Sprintf(`"%s" daemon`, exePath)
	return key.SetStringValue(APP_NAME, command)
}

func createCloudflaredConfig(tunnelID, hostname, port string) error {
	appDataDir := filepath.Join(os.Getenv("APPDATA"), "Fshare")
	if err := os.MkdirAll(appDataDir, 0755); err != nil {
		return err
	}

	configFile := filepath.Join(appDataDir, "tunnel.txt")
	configData := fmt.Sprintf("tunnel_id=%s\nhostname=%s\nport=%s\n", tunnelID, hostname, port)
	return os.WriteFile(configFile, []byte(configData), 0644)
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

	// Start the daemon
	fmt.Println("\nStarting daemon...")
	go runDaemon()
	time.Sleep(2 * time.Second)

	return nil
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

	fmt.Println()
	fmt.Println("Uninstallation completed!")
	fmt.Print("Press Enter to exit...")
	bufio.NewReader(os.Stdin).ReadString('\n')

	return nil
}

func openDB() (*sql.DB, error) {
	dbPath := filepath.Join(os.Getenv("APPDATA"), "Fshare", "fshare.db")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0755); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		return nil, err
	}
	_, err = db.Exec(`
        CREATE TABLE IF NOT EXISTS links(
            id TEXT PRIMARY KEY,
            path TEXT NOT NULL,
            mime TEXT,
            created_at INTEGER,
            hits INTEGER DEFAULT 0
        );
    `)
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func copyToClipboard(s string) error {
	return clipboard.WriteAll(s)
}

func handleShare(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return "", fmt.Errorf("invalid file")
	}

	db, err := openDB()
	if err != nil {
		return "", err
	}
	defer db.Close()

	id := generateID()
	mimeType := mime.TypeByExtension(filepath.Ext(path))

	_, err = db.Exec(
		`INSERT INTO links(id, path, mime, created_at) VALUES(?,?,?,?)`,
		id, path, mimeType, time.Now().Unix(),
	)
	if err != nil {
		return "", err
	}

	// Read hostname from config
	configFile := filepath.Join(os.Getenv("APPDATA"), "Fshare", "tunnel.txt")
	data, err := os.ReadFile(configFile)
	if err != nil {
		return "http://localhost:8080/" + id, nil
	}

	config := make(map[string]string)
	for _, line := range strings.Split(string(data), "\n") {
		parts := strings.SplitN(line, "=", 2)
		if len(parts) == 2 {
			config[parts[0]] = strings.TrimSpace(parts[1])
		}
	}

	hostname := config["hostname"]
	if hostname == "" {
		return "http://localhost:8080/" + id, nil
	}

	return "https://" + hostname + "/" + id, nil
}

func runDaemon() error {
	server, cleanup, err := createDaemonServer()
	if err != nil {
		return err
	}
	defer cleanup()

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		<-sigChan
		_ = server.Shutdown(context.Background())
		cleanup()
		os.Exit(0)
	}()

	return server.ListenAndServe()
}

func runDaemonWithTray() error {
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

func resolveCloudflaredPath() string {
	defaultPath := `C:\Program Files (x86)\cloudflared\cloudflared.exe`
	if _, err := os.Stat(defaultPath); err == nil {
		return defaultPath
	}
	return "cloudflared"
}

func startCloudflaredTunnel() {
	configFile := filepath.Join(os.Getenv("APPDATA"), "Fshare", "tunnel.txt")
	data, err := os.ReadFile(configFile)
	if err != nil {
		return
	}

	config := make(map[string]string)
	for _, line := range strings.Split(string(data), "\n") {
		parts := strings.SplitN(line, "=", 2)
		if len(parts) == 2 {
			config[parts[0]] = strings.TrimSpace(parts[1])
		}
	}

	tunnelID := config["tunnel_id"]
	if tunnelID == "" {
		return
	}

	time.Sleep(500 * time.Millisecond)

	logFile := filepath.Join(os.Getenv("APPDATA"), "Fshare", "cloudflared.log")
	f, _ := os.OpenFile(logFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if f != nil {
		defer f.Close()
	}

	cloudflaredPath := resolveCloudflaredPath()
	cmd := exec.Command(cloudflaredPath, "tunnel", "run", tunnelID)
	if f != nil {
		cmd.Stdout = f
		cmd.Stderr = f
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cloudflaredCmd = cmd
	if err := cmd.Start(); err != nil {
		return
	}
	_ = assignCloudflaredToJob(cmd)
}

func monitorCloudflared() {
	for {
		time.Sleep(1 * time.Second)
		if cloudflaredCmd == nil || cloudflaredCmd.Process == nil {
			continue
		}

		err := cloudflaredCmd.Wait()
		if err == nil || err.Error() != "signal: terminated" {
			time.Sleep(2 * time.Second)
			startCloudflaredTunnel()
		}
	}
}

func stopCloudflared() {
	if cloudflaredCmd != nil && cloudflaredCmd.Process != nil {
		_ = cloudflaredCmd.Process.Kill()
	}
}

func ensureCloudflaredJob() (windows.Handle, error) {
	if cloudflaredJob != 0 {
		return cloudflaredJob, nil
	}

	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, err
	}

	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE

	_, err = windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	)
	if err != nil {
		windows.CloseHandle(job)
		return 0, err
	}

	cloudflaredJob = job
	return cloudflaredJob, nil
}

func assignCloudflaredToJob(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}

	job, err := ensureCloudflaredJob()
	if err != nil {
		return err
	}

	proc, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(proc)

	return windows.AssignProcessToJobObject(job, proc)
}

func closeCloudflaredJob() {
	if cloudflaredJob != 0 {
		windows.CloseHandle(cloudflaredJob)
		cloudflaredJob = 0
	}
}

func generateID() string {
	const charset = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	b := make([]byte, 8)
	for i := range b {
		var randByte [1]byte
		for {
			if _, err := rand.Read(randByte[:]); err != nil {
				continue
			}
			if int(randByte[0]) < len(charset) {
				b[i] = charset[randByte[0]%byte(len(charset))]
				break
			}
		}
	}
	return string(b)
}
