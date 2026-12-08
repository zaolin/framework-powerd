package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zaolin/framework-powerd/internal/config"
	"github.com/zaolin/framework-powerd/internal/power"
	"github.com/zaolin/framework-powerd/internal/sysinfo"
)

func newConfigTestServer(t *testing.T) (*Server, *config.Store) {
	t.Helper()
	cfg := config.DefaultConfig()
	store := config.NewStore(filepath.Join(t.TempDir(), "config.json"), cfg)
	server := NewServer(
		testPowerManager(t), power.NewPowerMonitor(), "", nil, nil, nil, nil, nil, nil,
		sysinfo.SystemInfo{}, nil, nil,
	)
	server.SetConfigStore(store)
	return server, store
}

func TestHandleConfigGet(t *testing.T) {
	server, store := newConfigTestServer(t)
	cfg := store.Get()
	cfg.Server.JWTSecret = "secret"
	// Update directly is not possible; use a fresh store with the secret.
	store = config.NewStore(storePathForTest(t), &cfg)
	server.SetConfigStore(store)

	req := httptest.NewRequest(http.MethodGet, "/config", nil)
	w := httptest.NewRecorder()
	server.HandleConfig(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	var response struct {
		Config map[string]any `json:"config"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	serverCfg, _ := response.Config["server"].(map[string]any)
	if serverCfg["jwt_secret"] != "" {
		t.Errorf("jwt secret leaked: %v", serverCfg["jwt_secret"])
	}
}

func storePathForTest(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "config.json")
}

func TestHandleConfigPut(t *testing.T) {
	server, _ := newConfigTestServer(t)
	body := bytes.NewBufferString(`{"power":{"platform_profile":"balanced"}}`)
	req := httptest.NewRequest(http.MethodPut, "/config", body)
	w := httptest.NewRecorder()
	server.HandleConfig(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", w.Code, w.Body.String())
	}
	var response struct {
		Config          map[string]any `json:"config"`
		RestartRequired bool           `json:"restart_required"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.RestartRequired {
		t.Error("platform profile change should be hot-applied")
	}
	powerCfg, _ := response.Config["power"].(map[string]any)
	if powerCfg["platform_profile"] != "balanced" {
		t.Errorf("profile = %v, want balanced", powerCfg["platform_profile"])
	}
}

func TestHandleConfigPutRestartRequired(t *testing.T) {
	server, _ := newConfigTestServer(t)
	body := bytes.NewBufferString(`{"fan":{"start_temp_c":70}}`)
	req := httptest.NewRequest(http.MethodPut, "/config", body)
	w := httptest.NewRecorder()
	server.HandleConfig(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", w.Code, w.Body.String())
	}
	var response struct {
		RestartRequired bool `json:"restart_required"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if !response.RestartRequired {
		t.Error("fan curve change must require a restart")
	}
}

func TestHandleConfigRejectsUnknownFields(t *testing.T) {
	server, _ := newConfigTestServer(t)
	body := bytes.NewBufferString(`{"unknown":{"value":1}}`)
	req := httptest.NewRequest(http.MethodPut, "/config", body)
	w := httptest.NewRecorder()
	server.HandleConfig(w, req)
	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", w.Code)
	}
}

func TestHandleRestart(t *testing.T) {
	server := NewServer(
		testPowerManager(t), power.NewPowerMonitor(), "", nil, nil, nil, nil, nil, nil,
		sysinfo.SystemInfo{}, nil, nil,
	)
	called := make(chan struct{})
	server.SetRestartFunc(func() { close(called) })

	req := httptest.NewRequest(http.MethodPost, "/daemon/restart", nil)
	w := httptest.NewRecorder()
	server.HandleRestart(w, req)
	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202", w.Code)
	}
	select {
	case <-called:
	case <-time.After(time.Second):
		t.Fatal("restart callback was not called")
	}
}

func TestHandleRestartUnavailable(t *testing.T) {
	server := NewServer(
		testPowerManager(t), power.NewPowerMonitor(), "", nil, nil, nil, nil, nil, nil,
		sysinfo.SystemInfo{}, nil, nil,
	)
	req := httptest.NewRequest(http.MethodPost, "/daemon/restart", nil)
	w := httptest.NewRecorder()
	server.HandleRestart(w, req)
	if w.Code != http.StatusNotImplemented {
		t.Errorf("status = %d, want 501", w.Code)
	}
}

func TestHandleStatusIncludesConfig(t *testing.T) {
	server, store := newConfigTestServer(t)
	cfg := store.Get()
	cfg.Server.JWTSecret = "secret"
	store = config.NewStore(storePathForTest(t), &cfg)
	server.SetConfigStore(store)

	req := httptest.NewRequest(http.MethodGet, "/status", nil)
	w := httptest.NewRecorder()
	server.HandleStatus(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	var response map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	configBlock, ok := response["config"].(map[string]any)
	if !ok {
		t.Fatal("status response must contain the config block")
	}
	serverCfg, _ := configBlock["server"].(map[string]any)
	if serverCfg["jwt_secret"] != "" {
		t.Errorf("status config leaked JWT secret: %v", serverCfg["jwt_secret"])
	}
}

func TestHandleRestartOnlyOnce(t *testing.T) {
	server := NewServer(
		testPowerManager(t), power.NewPowerMonitor(), "", nil, nil, nil, nil, nil, nil,
		sysinfo.SystemInfo{}, nil, nil,
	)
	var calls atomic.Int32
	server.SetRestartFunc(func() { calls.Add(1) })

	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodPost, "/daemon/restart", nil)
		w := httptest.NewRecorder()
		server.HandleRestart(w, req)
		if w.Code != http.StatusAccepted {
			t.Fatalf("status = %d, want 202", w.Code)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Errorf("restart calls = %d, want 1", got)
	}
}
