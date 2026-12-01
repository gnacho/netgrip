package modules

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
)

const pushTimeout = 30 * time.Second

// var so tests can point at a temporary file.
var pushConfigPath = "/etc/netgrip/push-config.json"

type PushConfig struct {
	ServerURL string `json:"server_url"`
	RouterID  string `json:"router_id"`
	Token     string `json:"token"`
}

type PushResult struct {
	Ok         bool   `json:"ok"`
	SnapshotID string `json:"snapshot_id,omitempty"`
	Error      string `json:"error,omitempty"`
}

// pushNetPulseEnvPath is injectable so tests can point at a temporary file.
var pushNetPulseEnvPath = func() string { return prodNetPulsePaths().env }

func readPushConfigFile() PushConfig {
	data, err := os.ReadFile(pushConfigPath)
	if err != nil {
		return PushConfig{}
	}
	var cfg PushConfig
	_ = json.Unmarshal(data, &cfg)
	return cfg
}

// GetPushConfig returns the push settings, filled from the embedded NetPulse
// agent when the card has never been saved (#721). Both talk to the same
// server with the same token, and the agent already knows the slug, so the
// card no longer asks again for what NetGrip already has.
func GetPushConfig() PushConfig {
	cfg := readPushConfigFile()
	if cfg.ServerURL != "" && cfg.RouterID != "" {
		return cfg
	}
	np, err := ReadNetPulseConfig(pushNetPulseEnvPath())
	if err != nil {
		return cfg
	}
	if cfg.ServerURL == "" {
		cfg.ServerURL = np.Server
	}
	if cfg.RouterID == "" {
		cfg.RouterID = np.Slug
	}
	if cfg.Token == "" {
		cfg.Token = np.Token
	}
	return cfg
}

func SetPushConfig(cfg PushConfig) error {
	cfg.ServerURL = strings.TrimRight(cfg.ServerURL, "/")
	data, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	os.MkdirAll("/etc/netgrip", 0755)
	return os.WriteFile(pushConfigPath, data, 0600)
}

// CreateAndPushSnapshot (#553): crea un snapshot fresco y lo empuja a
// NetPulse por el camino existente. Es la respuesta al evento SSE
// "config_backup" de netpulse#1462: un backup standalone, independiente del
// flujo de upgrade. Devuelve el resultado del push (o del propio create).
func CreateAndPushSnapshot() PushResult {
	if _, err := createSnapshotFn(); err != nil {
		return PushResult{Error: fmt.Sprintf("create snapshot: %s", err)}
	}
	return pushLatestFn()
}

// Inyectables en tests (mismo patrón que netPulseMQTTEnvPath).
var (
	createSnapshotFn = CreateSnapshot
	pushLatestFn     = PushLatestSnapshot
)

func PushLatestSnapshot() PushResult {
	cfg := GetPushConfig()
	if cfg.ServerURL == "" || cfg.RouterID == "" {
		return PushResult{Error: "push not configured: set server URL and router ID first"}
	}

	snaps := ListSnapshots()
	if len(snaps) == 0 {
		return PushResult{Error: "no snapshots available"}
	}
	// ListSnapshots returns newest first (#945): taking the last one pushed
	// the oldest copy, which only went unnoticed while there was just one.
	latest := snaps[0]

	data, err := ExportSnapshot(latest.ID)
	if err != nil {
		return PushResult{Error: fmt.Sprintf("export snapshot: %s", err)}
	}

	configs := make([]string, len(uciConfigs))
	copy(configs, uciConfigs)
	configsStr := strings.Join(configs, ",")

	req, err := http.NewRequest("POST", cfg.ServerURL+"/api/config-backup", bytes.NewReader(data))
	if err != nil {
		return PushResult{Error: fmt.Sprintf("build request: %s", err)}
	}
	req.Header.Set("Content-Type", "application/gzip")
	req.Header.Set("X-Router-ID", cfg.RouterID)
	req.Header.Set("X-Snapshot-ID", latest.ID)
	req.Header.Set("X-Configs", configsStr)
	req.Header.Set("X-Executor-Token", GetExecutorToken())
	if cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.Token)
	}

	client := &http.Client{Timeout: pushTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return PushResult{Error: fmt.Sprintf("push failed: %s", err)}
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return PushResult{Error: fmt.Sprintf("server returned %d", resp.StatusCode)}
	}

	return PushResult{Ok: true, SnapshotID: latest.ID}
}
