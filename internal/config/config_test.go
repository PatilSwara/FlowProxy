package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestValidConfig(t *testing.T) {
	yamlContent := `
server:
  listen_addr: ":8080"
  read_timeout: 5s
  idle_timeout: 120s
  shutdown_timeout: 15s

proxy:
  request_timeout: 30s

backends:
  - url: "http://localhost:8081"
  - url: "http://localhost:8082"

rate_limit:
  enabled: true
  rate: 10
  burst: 20
  sweep_interval: 60s
  stale_threshold: 300s

health_check:
  enabled: true
  interval: 5s
  timeout: 2s
  path: "/"
  failure_threshold: 3
  recovery_threshold: 2

logging:
  level: "info"
  format: "json"
`
	tmpDir := t.TempDir()
	configFile := filepath.Join(tmpDir, "config.yaml")
	if err := os.WriteFile(configFile, []byte(yamlContent), 0644); err != nil {
		t.Fatalf("failed to write test config file: %v", err)
	}

	cfg, err := Load(configFile)
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}

	if cfg.Server.ListenAddr != ":8080" {
		t.Errorf("expected listen_addr ':8080', got '%s'", cfg.Server.ListenAddr)
	}
	if len(cfg.Backends) != 2 {
		t.Errorf("expected 2 backends, got %d", len(cfg.Backends))
	}
	if cfg.Proxy.RequestTimeout != 30*time.Second {
		t.Errorf("expected request_timeout 30s, got %v", cfg.Proxy.RequestTimeout)
	}
}

func TestInvalidConfig(t *testing.T) {
	tests := []struct {
		name        string
		yamlContent string
		wantErrMsg  string
	}{
		{
			name: "missing listen addr",
			yamlContent: `
server:
  read_timeout: 5s
  idle_timeout: 120s
  shutdown_timeout: 15s
proxy: {request_timeout: 30s}
backends: [{url: "http://localhost:8081"}]
`,
			wantErrMsg: "server.listen_addr is required",
		},
		{
			name: "invalid listen addr",
			yamlContent: `
server:
  listen_addr: "8080"
  read_timeout: 5s
  idle_timeout: 120s
  shutdown_timeout: 15s
proxy: {request_timeout: 30s}
backends: [{url: "http://localhost:8081"}]
`,
			wantErrMsg: "server.listen_addr is invalid",
		},
		{
			name: "no backends",
			yamlContent: `
server:
  listen_addr: ":8080"
  read_timeout: 5s
  idle_timeout: 120s
  shutdown_timeout: 15s
proxy: {request_timeout: 30s}
backends: []
`,
			wantErrMsg: "at least one backend must be configured",
		},
		{
			name: "invalid backend url",
			yamlContent: `
server:
  listen_addr: ":8080"
  read_timeout: 5s
  idle_timeout: 120s
  shutdown_timeout: 15s
proxy: {request_timeout: 30s}
backends:
  - url: "not a url"
`,
			wantErrMsg: "invalid backend url",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			configFile := filepath.Join(tmpDir, "config.yaml")
			if err := os.WriteFile(configFile, []byte(tt.yamlContent), 0644); err != nil {
				t.Fatalf("failed to write test config file: %v", err)
			}

			_, err := Load(configFile)
			if err == nil {
				t.Fatalf("expected error containing '%s', got nil", tt.wantErrMsg)
			}
			if !strings.Contains(err.Error(), tt.wantErrMsg) {
				t.Errorf("expected error to contain '%s', got '%s'", tt.wantErrMsg, err.Error())
			}
		})
	}
}

func TestDuplicateBackendsDeduplicated(t *testing.T) {
	yamlContent := `
server:
  listen_addr: ":8080"
  read_timeout: 5s
  idle_timeout: 120s
  shutdown_timeout: 15s
proxy:
  request_timeout: 30s
backends:
  - url: "http://localhost:8081"
  - url: "http://localhost:8081/"
  - url: "http://localhost:8082"
`
	tmpDir := t.TempDir()
	configFile := filepath.Join(tmpDir, "config.yaml")
	if err := os.WriteFile(configFile, []byte(yamlContent), 0644); err != nil {
		t.Fatalf("failed to write test config file: %v", err)
	}

	cfg, err := Load(configFile)
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}

	if len(cfg.Backends) != 2 {
		t.Errorf("expected 2 unique backends, got %d", len(cfg.Backends))
	}
}
