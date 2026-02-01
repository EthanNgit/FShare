package main

import (
	"fmt"
	"os"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "install":
			if !isAdmin() {
				fmt.Println("Administrator privileges are required to install the application.")
				fmt.Println("Requesting administrator privileges...")
				if err := runAsAdmin(); err != nil {
					fmt.Println("Failed to obtain administrator privileges:", err)
					os.Exit(1)
				}
			}
			if err := installApp(); err != nil {
				fmt.Println(err)
				os.Exit(1)
			}
			return
		case "uninstall":
			if !isAdmin() {
				fmt.Println("Administrator privileges are required to uninstall the application.")
				fmt.Println("Requesting administrator privileges...")
				if err := runAsAdmin(); err != nil {
					fmt.Println("Failed to obtain administrator privileges:", err)
					os.Exit(1)
				}
			}
			if err := uninstallApp(); err != nil {
				fmt.Println(err)
				os.Exit(1)
			}
			return
		default:
			var log = fmt.Sprintf("Invalid argument provided \"%s\"", os.Args[1])
			fmt.Println(log)
			return
		}
	}

	var log = fmt.Sprintf("No arguments provided. Usage: %s [install|uninstall]", os.Args[0])
	fmt.Println(log)
}

func runAsAdmin() error {
	verb := "runas"
	exe, _ := os.Executable()
	cwd, _ := os.Getwd()
	args := strings.Join(os.Args[1:], " ")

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
	return nil
}

func addToStartup() error {
	return nil
}

func installApp() error {
	// Placeholder for installation logic
	fmt.Println("Starting installation...")

	fmt.Println("Registering context menu...")
	if err := registerContextMenu(); err != nil {
		return fmt.Errorf("failed to register context menu: %v", err)
	}

	fmt.Println("Adding process to Windows startup...")
	if err := addToStartup(); err != nil {
		return fmt.Errorf("failed to add to startup: %v", err)
	}

	fmt.Println("Installation completed successfully.")

	return nil
}

func unregisterContextMenu() error {
	return nil
}

func removeFromStartup() error {
	return nil
}

func uninstallApp() error {
	fmt.Println("Starting uninstallation...")

	fmt.Println("Unregistering context menu...")
	if err := unregisterContextMenu(); err != nil {
		return fmt.Errorf("failed to unregister context menu: %v", err)
	}

	fmt.Println("Removing process from Windows startup...")
	if err := removeFromStartup(); err != nil {
		return fmt.Errorf("failed to remove from startup: %v", err)
	}

	fmt.Println("Uninstallation completed successfully.")

	return nil
}
