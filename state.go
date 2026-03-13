package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	tunnelModeID    = "tunnel_id"
	tunnelModeToken = "token"
)

type TunnelConfig struct {
	Mode     string
	TunnelID string
	Hostname string
	Port     string
	Token    string
}

type InstallMetadata struct {
	CloudflaredInstalledByFshare bool   `json:"cloudflaredInstalledByFshare"`
	CloudflaredPath              string `json:"cloudflaredPath"`
	CloudflaredVersion           string `json:"cloudflaredVersion"`
}

type RuntimeStatus struct {
	TunnelState     string `json:"tunnelState"`
	Message         string `json:"message"`
	CloudflaredPath string `json:"cloudflaredPath,omitempty"`
	LastError       string `json:"lastError,omitempty"`
	UpdatedAt       string `json:"updatedAt"`
}

func getAppDataDir() string {
	return filepath.Join(os.Getenv("APPDATA"), "Fshare")
}

func getTunnelConfigPath() string {
	return filepath.Join(getAppDataDir(), "tunnel.txt")
}

func getInstallMetadataPath() string {
	return filepath.Join(getAppDataDir(), "install.json")
}

func getStatusPath() string {
	return filepath.Join(getAppDataDir(), "status.json")
}

func getDaemonPIDPath() string {
	return filepath.Join(getAppDataDir(), "daemon.pid")
}

func writeDaemonPID(pid int) error {
	if err := os.MkdirAll(getAppDataDir(), 0755); err != nil {
		return err
	}

	return os.WriteFile(getDaemonPIDPath(), []byte(strconv.Itoa(pid)), 0644)
}

func readDaemonPID() (int, error) {
	data, err := os.ReadFile(getDaemonPIDPath())
	if err != nil {
		return 0, err
	}

	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		return 0, err
	}

	if pid <= 0 {
		return 0, fmt.Errorf("invalid daemon pid")
	}

	return pid, nil
}

func clearDaemonPID() {
	_ = os.Remove(getDaemonPIDPath())
}

func validateTunnelConfig(cfg TunnelConfig) error {
	if cfg.Mode == "" {
		cfg.Mode = tunnelModeID
	}

	switch cfg.Mode {
	case tunnelModeID:
		if strings.TrimSpace(cfg.TunnelID) == "" {
			return fmt.Errorf("tunnel ID is required in tunnel_id mode")
		}
	case tunnelModeToken:
		if strings.TrimSpace(cfg.Token) == "" {
			return fmt.Errorf("token is required in token mode")
		}
	default:
		return fmt.Errorf("unknown tunnel mode: %s", cfg.Mode)
	}

	return nil
}

func saveTunnelConfig(cfg TunnelConfig) error {
	if cfg.Port == "" {
		cfg.Port = "8080"
	}

	if err := validateTunnelConfig(cfg); err != nil {
		return err
	}

	if err := os.MkdirAll(getAppDataDir(), 0755); err != nil {
		return err
	}

	configData := fmt.Sprintf(
		"mode=%s\ntunnel_id=%s\nhostname=%s\nport=%s\ntoken=%s\n",
		cfg.Mode,
		cfg.TunnelID,
		cfg.Hostname,
		cfg.Port,
		cfg.Token,
	)

	return os.WriteFile(getTunnelConfigPath(), []byte(configData), 0644)
}

func loadTunnelConfig() (TunnelConfig, error) {
	data, err := os.ReadFile(getTunnelConfigPath())
	if err != nil {
		return TunnelConfig{}, err
	}

	values := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		values[strings.TrimSpace(parts[0])] = strings.TrimSpace(parts[1])
	}

	cfg := TunnelConfig{
		Mode:     values["mode"],
		TunnelID: values["tunnel_id"],
		Hostname: values["hostname"],
		Port:     values["port"],
		Token:    values["token"],
	}

	if cfg.Mode == "" {
		if cfg.Token != "" {
			cfg.Mode = tunnelModeToken
		} else {
			cfg.Mode = tunnelModeID
		}
	}
	if cfg.Port == "" {
		cfg.Port = "8080"
	}

	if err := validateTunnelConfig(cfg); err != nil {
		return TunnelConfig{}, err
	}

	return cfg, nil
}

func loadInstallMetadata() (InstallMetadata, error) {
	data, err := os.ReadFile(getInstallMetadataPath())
	if err != nil {
		return InstallMetadata{}, err
	}

	var meta InstallMetadata
	if err := json.Unmarshal(data, &meta); err != nil {
		return InstallMetadata{}, err
	}

	return meta, nil
}

func saveInstallMetadata(meta InstallMetadata) error {
	if err := os.MkdirAll(getAppDataDir(), 0755); err != nil {
		return err
	}

	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}

	return os.WriteFile(getInstallMetadataPath(), data, 0644)
}

func writeRuntimeStatus(state, message, cloudflaredPath, lastError string) {
	if err := os.MkdirAll(getAppDataDir(), 0755); err != nil {
		return
	}

	status := RuntimeStatus{
		TunnelState:     state,
		Message:         message,
		CloudflaredPath: cloudflaredPath,
		LastError:       lastError,
		UpdatedAt:       time.Now().Format(time.RFC3339),
	}

	data, err := json.MarshalIndent(status, "", "  ")
	if err != nil {
		return
	}

	_ = os.WriteFile(getStatusPath(), data, 0644)
}

func promptYesNo(prompt string, defaultYes bool) bool {
	defaultHint := "[y/N]"
	if defaultYes {
		defaultHint = "[Y/n]"
	}

	fmt.Printf("%s %s: ", prompt, defaultHint)
	var input string
	_, _ = fmt.Scanln(&input)
	input = strings.ToLower(strings.TrimSpace(input))

	if input == "" {
		return defaultYes
	}

	return input == "y" || input == "yes"
}
