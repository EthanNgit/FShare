package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func createCloudflaredConfig(cfg TunnelConfig) error {
	return saveTunnelConfig(cfg)
}

func resolveCloudflaredPath() (string, bool) {
	appManagedPath := filepath.Join(getAppDataDir(), "bin", "cloudflared.exe")
	if _, err := os.Stat(appManagedPath); err == nil {
		return appManagedPath, true
	}

	return "", false
}

func cloudflaredDownloadURL() (string, error) {
	switch runtime.GOARCH {
	case "amd64":
		return "https://github.com/cloudflare/cloudflared/releases/latest/download/cloudflared-windows-amd64.exe", nil
	case "386":
		return "https://github.com/cloudflare/cloudflared/releases/latest/download/cloudflared-windows-386.exe", nil
	case "arm64":
		return "https://github.com/cloudflare/cloudflared/releases/latest/download/cloudflared-windows-arm64.exe", nil
	default:
		return "", fmt.Errorf("unsupported architecture: %s", runtime.GOARCH)
	}
}

func installCloudflaredForFshare() (string, error) {
	url, err := cloudflaredDownloadURL()
	if err != nil {
		return "", err
	}

	binDir := filepath.Join(getAppDataDir(), "bin")
	if err := os.MkdirAll(binDir, 0755); err != nil {
		return "", err
	}

	finalPath := filepath.Join(binDir, "cloudflared.exe")
	tempPath := finalPath + ".download"

	client := &http.Client{Timeout: 45 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("failed to download cloudflared, status: %s", resp.Status)
	}

	f, err := os.OpenFile(tempPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0755)
	if err != nil {
		return "", err
	}

	_, copyErr := io.Copy(f, resp.Body)
	closeErr := f.Close()
	if copyErr != nil {
		_ = os.Remove(tempPath)
		return "", copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tempPath)
		return "", closeErr
	}

	if err := os.Rename(tempPath, finalPath); err != nil {
		_ = os.Remove(tempPath)
		return "", err
	}

	return finalPath, nil
}

func cloudflaredVersion(path string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, path, "--version")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	output, err := cmd.CombinedOutput()
	if err != nil {
		return ""
	}

	line := strings.TrimSpace(string(output))
	if idx := strings.IndexByte(line, '\n'); idx >= 0 {
		line = strings.TrimSpace(line[:idx])
	}
	return line
}

func ensureCloudflaredAvailable() (InstallMetadata, error) {
	path, installedByFshare := resolveCloudflaredPath()
	if path == "" {
		installedPath, err := installCloudflaredForFshare()
		if err != nil {
			return InstallMetadata{}, fmt.Errorf("cloudflared not found and automatic install failed: %w", err)
		}
		path = installedPath
		installedByFshare = true
	}

	meta := InstallMetadata{
		CloudflaredInstalledByFshare: installedByFshare,
		CloudflaredPath:              path,
		CloudflaredVersion:           cloudflaredVersion(path),
	}

	if err := saveInstallMetadata(meta); err != nil {
		return InstallMetadata{}, err
	}

	return meta, nil
}

func verifyCloudflaredAuth(cloudflaredPath string, cfg TunnelConfig) error {
	if cfg.Mode == tunnelModeToken {
		return verifyCloudflaredToken(cloudflaredPath, cfg.Token)
	}

	return fmt.Errorf("unsupported tunnel mode: %s", cfg.Mode)
}

func verifyCloudflaredToken(cloudflaredPath, token string) error {
	token = strings.TrimSpace(token)
	if token == "" {
		return fmt.Errorf("tunnel token is required")
	}

	if looksLikeTunnelID(token) {
		return fmt.Errorf("value looks like a tunnel ID, not a tunnel token")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, cloudflaredPath, "tunnel", "run", "--token", token)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	output, err := cmd.CombinedOutput()
	outputText := strings.ToLower(strings.TrimSpace(string(output)))

	if strings.Contains(outputText, "provided tunnel token is not valid") ||
		strings.Contains(outputText, "invalid tunnel token") ||
		strings.Contains(outputText, "failed to decode token") {
		return fmt.Errorf("provided tunnel token is invalid. ensure you pasted the token, not the tunnel ID")
	}

	if ctx.Err() == context.DeadlineExceeded {
		// Process stayed alive during the precheck window, which is enough to treat token as valid.
		return nil
	}

	if err != nil {
		detail := strings.TrimSpace(string(output))
		if len(detail) > 300 {
			detail = detail[:300]
		}
		if detail == "" {
			detail = err.Error()
		}
		return fmt.Errorf("unable to validate tunnel token. details: %s", detail)
	}

	return nil
}

func looksLikeTunnelID(value string) bool {
	if len(value) != 36 {
		return false
	}

	for i, c := range value {
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
			if !isHex {
				return false
			}
		}
	}

	return true
}

func detectCloudflaredPermanentError() string {
	logFile := filepath.Join(getAppDataDir(), "cloudflared.log")
	data, err := os.ReadFile(logFile)
	if err != nil || len(data) == 0 {
		return ""
	}

	if len(data) > 4096 {
		data = data[len(data)-4096:]
	}

	recent := strings.ToLower(string(data))
	switch {
	case strings.Contains(recent, "provided tunnel token is not valid"):
		return "Cloudflared token is invalid. Update the token and restart Fshare."
	case strings.Contains(recent, "failed to decode token"):
		return "Cloudflared token could not be decoded. Update the token and restart Fshare."
	case strings.Contains(recent, "tunnel credentials file") && strings.Contains(recent, "not found"):
		return "Cloudflared tunnel credentials are missing. Run cloudflared tunnel login and reconfigure Fshare."
	default:
		return ""
	}
}

func startCloudflaredTunnel() error {
	cfg, err := loadTunnelConfig()
	if err != nil {
		writeRuntimeStatus("failed", "Tunnel configuration is missing or invalid", "", err.Error())
		return err
	}

	meta, err := ensureCloudflaredAvailable()
	if err != nil {
		writeRuntimeStatus("failed", "Cloudflared setup failed", "", err.Error())
		return err
	}

	if err := verifyCloudflaredAuth(meta.CloudflaredPath, cfg); err != nil {
		writeRuntimeStatus("failed", "Cloudflared authentication check failed", meta.CloudflaredPath, err.Error())
		return err
	}

	logFile := filepath.Join(getAppDataDir(), "cloudflared.log")
	f, err := os.OpenFile(logFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		writeRuntimeStatus("failed", "Unable to open cloudflared log file", meta.CloudflaredPath, err.Error())
		return err
	}

	args := []string{"tunnel", "run"}
	if cfg.Mode == tunnelModeToken {
		args = append(args, "--token", cfg.Token)
	} else {
		args = append(args, cfg.TunnelID)
	}

	cmd := exec.Command(meta.CloudflaredPath, args...)
	cmd.Stdout = f
	cmd.Stderr = f
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}

	if err := cmd.Start(); err != nil {
		_ = f.Close()
		writeRuntimeStatus("failed", "Failed to start cloudflared tunnel", meta.CloudflaredPath, err.Error())
		return err
	}

	if err := assignCloudflaredToJob(cmd); err != nil {
		_ = f.Close()
		writeRuntimeStatus("failed", "Cloudflared started but process management failed", meta.CloudflaredPath, err.Error())
		return err
	}

	cloudflaredStopping = false
	cloudflaredCmd = cmd
	writeRuntimeStatus("running", "Cloudflared tunnel is running", meta.CloudflaredPath, "")

	go func(currentCmd *exec.Cmd, handle *os.File) {
		err := currentCmd.Wait()
		_ = handle.Close()
		if cloudflaredCmd == currentCmd {
			cloudflaredCmd = nil
		}
		select {
		case cloudflaredExitCh <- err:
		default:
		}
	}(cmd, f)

	return nil
}

func monitorCloudflared() {
	for err := range cloudflaredExitCh {
		if cloudflaredStopping {
			continue
		}

		if permanentMsg := detectCloudflaredPermanentError(); permanentMsg != "" {
			writeRuntimeStatus("failed", permanentMsg, "", permanentMsg)
			continue
		}

		message := "Cloudflared tunnel exited unexpectedly"
		if err != nil {
			writeRuntimeStatus("restarting", message, "", err.Error())
		} else {
			writeRuntimeStatus("restarting", message, "", "")
		}

		time.Sleep(2 * time.Second)
		_ = startCloudflaredTunnel()
	}
}

func stopCloudflared() {
	cloudflaredStopping = true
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
