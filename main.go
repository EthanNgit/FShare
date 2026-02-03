package main

import (
	"database/sql"
	"fmt"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/atotto/clipboard"
	_ "github.com/mattn/go-sqlite3"
)

var (
	appDataDir  string
	sharesFile  string
	configFile  string
	isInstalled bool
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
			if err := installApp(); err != nil {
				os.Exit(1)
			}
			return
		case "uninstall":
			if !isAdmin() {
				if err := runAsAdmin("uninstall"); err != nil {
					os.Exit(1)
				}
				return
			}
			if err := uninstallApp(); err != nil {
				fmt.Println(err)
				os.Exit(1)
			}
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
			runDaemon()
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

func installApp() error {
	if err := registerContextMenu(); err != nil {
		return fmt.Errorf("failed to register context menu: %v", err)
	}

	if err := addToStartup(); err != nil {
		return fmt.Errorf("failed to add to startup: %v", err)
	}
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
	if err := unregisterContextMenu(); err != nil {
		return fmt.Errorf("failed to unregister context menu: %v", err)
	}

	if err := removeFromStartup(); err != nil {
		return fmt.Errorf("failed to remove from startup: %v", err)
	}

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

	return "http://localhost:8080/" + id, nil
}

func runDaemon() error {
	db, err := openDB()
	if err != nil {
		return err
	}
	defer db.Close()

	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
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

	return http.ListenAndServe("127.0.0.1:8080", nil)
}

func generateID() string {
	const charset = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	b := make([]byte, 8)
	for i := range b {
		b[i] = charset[time.Now().UnixNano()%int64(len(charset))]
	}
	return string(b)
}
