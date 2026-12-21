package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zaolin/framework-powerd/internal/config"
	"github.com/zaolin/framework-powerd/internal/gpu"
	"github.com/zaolin/framework-powerd/internal/power"
	"github.com/zaolin/framework-powerd/internal/sysinfo"
)

type fclkCall struct {
	mode  string
	state *int
}

type fakeGPUMonitor struct {
	stats       gpu.Stats
	calls       []fclkCall
	err         error
	health      string
	healthCalls int
	retrying    bool
	skipApply   bool
}

func (f *fakeGPUMonitor) GetStats() gpu.Stats {
	return f.stats
}

func (f *fakeGPUMonitor) SetFCLKMode(mode string, state *int) error {
	copied := fclkCall{mode: mode}
	if state != nil {
		value := *state
		copied.state = &value
	}
	f.calls = append(f.calls, copied)
	if f.err != nil {
		f.retrying = true
		return f.err
	}
	f.retrying = false
	f.stats.FCLK.Supported = true
	f.stats.FCLK.ConfiguredMode = mode
	f.stats.FCLK.ConfiguredIndex = copied.state
	if mode == "auto" {
		f.stats.FCLK.PerformanceLevel = "auto"
	} else {
		f.stats.FCLK.PerformanceLevel = "manual"
	}
	return nil
}

func (f *fakeGPUMonitor) FCLKSelection() (string, *int) {
	mode := f.stats.FCLK.ConfiguredMode
	if mode == "" {
		mode = "auto"
	}
	return mode, f.stats.FCLK.ConfiguredIndex
}

func (f *fakeGPUMonitor) FCLKRetrying() bool {
	return f.retrying
}

func (f *fakeGPUMonitor) FCLKHealth() string {
	f.healthCalls++
	if f.health != "" {
		return f.health
	}
	if f.err != nil {
		return "error"
	}
	if f.stats.FCLK.Supported {
		return f.stats.FCLK.ConfiguredMode
	}
	return "unsupported"
}

func fclkAPIServer(t *testing.T, monitor *fakeGPUMonitor) (*Server, *config.Store) {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.GPU.Enabled = true
	cfg.GPU.FCLKMode = "auto"
	store := config.NewStore(filepath.Join(t.TempDir(), "config.json"), cfg)
	store.SetApply(func(_, updated config.Config) error {
		if monitor == nil || monitor.skipApply {
			return nil
		}
		return monitor.SetFCLKMode(updated.GPU.GetFCLKMode(), updated.GPU.FCLKIndex)
	})
	pm := testPowerManager(t)
	server := NewServer(pm, power.NewPowerMonitor(), "", nil, nil, nil, nil, nil, monitor, sysinfo.SystemInfo{}, nil, nil)
	server.SetConfigStore(store)
	return server, store
}

func TestHandleGPUFCLKMode_WrongMethod(t *testing.T) {
	monitor := &fakeGPUMonitor{}
	server, _ := fclkAPIServer(t, monitor)
	req := httptest.NewRequest(http.MethodGet, "/gpu/fclk-mode", nil)
	w := httptest.NewRecorder()
	server.HandleGPUFCLKMode(w, req)
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", w.Code)
	}
}

func TestHandleGPUFCLKMode_Disabled(t *testing.T) {
	server := NewServer(testPowerManager(t), power.NewPowerMonitor(), "", nil, nil, nil, nil, nil, nil, sysinfo.SystemInfo{}, nil, nil)
	req := httptest.NewRequest(http.MethodPost, "/gpu/fclk-mode", strings.NewReader(`{"mode":"auto"}`))
	w := httptest.NewRecorder()
	server.HandleGPUFCLKMode(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", w.Code)
	}
}

func TestHandleGPUFCLKMode_Validation(t *testing.T) {
	monitor := &fakeGPUMonitor{}
	server, store := fclkAPIServer(t, monitor)

	for _, body := range []string{
		``,
		`{"mode":""}`,
		`{"mode":"manual"}`,
		`{"mode":"fixed"}`,
		`{"mode":"fixed","state":-1}`,
		`{"mode":"auto","state":7}`,
		`{"mode":"highest","state":7}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/gpu/fclk-mode", strings.NewReader(body))
		w := httptest.NewRecorder()
		server.HandleGPUFCLKMode(w, req)
		if w.Code != http.StatusBadRequest {
			t.Errorf("body %q: status = %d, want 400 (response %s)", body, w.Code, w.Body.String())
		}
	}
	if len(monitor.calls) != 0 {
		t.Errorf("invalid requests reached GPU monitor: %+v", monitor.calls)
	}
	if got := store.View().GPU.GetFCLKMode(); got != "auto" {
		t.Errorf("config mode = %q, want auto", got)
	}
}

func TestHandleGPUFCLKMode_PersistsAndApplies(t *testing.T) {
	monitor := &fakeGPUMonitor{}
	server, store := fclkAPIServer(t, monitor)

	req := httptest.NewRequest(http.MethodPost, "/gpu/fclk-mode", strings.NewReader(`{"mode":"fixed","state":0}`))
	w := httptest.NewRecorder()
	server.HandleGPUFCLKMode(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	if len(monitor.calls) != 1 || monitor.calls[0].mode != "fixed" || monitor.calls[0].state == nil || *monitor.calls[0].state != 0 {
		t.Fatalf("monitor calls = %+v", monitor.calls)
	}
	var response map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response["mode"] != "fixed" || response["state"] != float64(0) {
		t.Errorf("response = %v", response)
	}
	saved := store.View().GPU
	if saved.GetFCLKMode() != "fixed" || saved.FCLKIndex == nil || *saved.FCLKIndex != 0 {
		t.Fatalf("saved GPU config = %+v", saved)
	}

	req = httptest.NewRequest(http.MethodPost, "/gpu/fclk-mode", strings.NewReader(`{"mode":"highest"}`))
	w = httptest.NewRecorder()
	server.HandleGPUFCLKMode(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("highest status = %d, body %s", w.Code, w.Body.String())
	}
	if len(monitor.calls) != 2 || monitor.calls[1].mode != "highest" || monitor.calls[1].state != nil {
		t.Fatalf("monitor calls = %+v", monitor.calls)
	}
	saved = store.View().GPU
	if saved.GetFCLKMode() != "highest" || saved.FCLKIndex != nil {
		t.Fatalf("saved GPU config after highest = %+v", saved)
	}
}

func TestHandleGPUFCLKMode_FailureDoesNotPersist(t *testing.T) {
	monitor := &fakeGPUMonitor{err: errors.New("SMU rejected state")}
	server, store := fclkAPIServer(t, monitor)

	req := httptest.NewRequest(http.MethodPost, "/gpu/fclk-mode", strings.NewReader(`{"mode":"fixed","state":7}`))
	w := httptest.NewRecorder()
	server.HandleGPUFCLKMode(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
	if got := store.View().GPU.GetFCLKMode(); got != "auto" {
		t.Errorf("config mode = %q, want auto", got)
	}
	if store.View().GPU.FCLKIndex != nil {
		t.Errorf("config index = %v, want nil", *store.View().GPU.FCLKIndex)
	}
}

func TestHandleGPUFCLKMode_RetriesPendingSameTarget(t *testing.T) {
	monitor := &fakeGPUMonitor{skipApply: true, retrying: true}
	server, _ := fclkAPIServer(t, monitor)

	req := httptest.NewRequest(http.MethodPost, "/gpu/fclk-mode", strings.NewReader(`{"mode":"auto"}`))
	w := httptest.NewRecorder()
	server.HandleGPUFCLKMode(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	if len(monitor.calls) != 1 || monitor.calls[0].mode != "auto" {
		t.Fatalf("pending target was not retried: %+v", monitor.calls)
	}
	if monitor.retrying {
		t.Fatal("fake remained retrying after successful retry")
	}
}

func TestHandleStatus_IncludesFCLKHealth(t *testing.T) {
	monitor := &fakeGPUMonitor{
		health: "error",
		stats: gpu.Stats{
			FCLK: gpu.FCLKStats{
				Supported:      true,
				ConfiguredMode: "fixed",
				LastError:      "SMU rejected state",
			},
		},
	}
	server, _ := fclkAPIServer(t, monitor)

	req := httptest.NewRequest(http.MethodGet, "/status", nil)
	w := httptest.NewRecorder()
	server.HandleStatus(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	var response struct {
		GPU struct {
			FCLK gpu.FCLKStats `json:"fclk"`
		} `json:"gpu"`
		Health HealthResponse `json:"health"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if !response.GPU.FCLK.Supported || response.GPU.FCLK.LastError == "" {
		t.Errorf("gpu.fclk = %+v", response.GPU.FCLK)
	}
	if response.Health.Monitors.GPUFCLK != "error" {
		t.Errorf("health gpu_fclk = %q, want error", response.Health.Monitors.GPUFCLK)
	}
	if response.Health.Status != "degraded" {
		t.Errorf("health status = %q, want degraded", response.Health.Status)
	}
}
