package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func createCloudflaredConfig(tunnelID, hostname, port string) error {
	appDataDir := filepath.Join(os.Getenv("APPDATA"), "Fshare")
	if err := os.MkdirAll(appDataDir, 0755); err != nil {
		return err
	}

	configFile := filepath.Join(appDataDir, "tunnel.txt")
	configData := fmt.Sprintf("tunnel_id=%s\nhostname=%s\nport=%s\n", tunnelID, hostname, port)
	return os.WriteFile(configFile, []byte(configData), 0644)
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
