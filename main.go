package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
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

func runDaemon() {
	// Create a log file for the daemon
	logFile, err := os.OpenFile(filepath.Join(os.TempDir(), "fshare_daemon.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err == nil {
		defer logFile.Close()
		log.SetOutput(logFile)
	}

	log.Println("Daemon started")

	// Main daemon loop - prints "Hello world" every 10 seconds
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			log.Println("Hello world")
		}
	}
}
