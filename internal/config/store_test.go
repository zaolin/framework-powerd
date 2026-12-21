package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/zaolin/framework-powerd/internal/persist"
)

func storeTestConfig(t *testing.T) *Store {
	t.Helper()
	cfg := DefaultConfig()
	path := filepath.Join(t.TempDir(), "config.json")
	return NewStore(path, cfg)
}

func TestStoreUpdateHotSettings(t *testing.T) {
	store := storeTestConfig(t)
	applied := 0
	store.SetApply(func(Config, Config) error {
		applied++
		return nil
	})

	updated, restart, err := store.Update(json.RawMessage(`{
		"power": {"platform_profile": "balanced"},
		"led": {"mode": "white"}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if restart {
		t.Error("hot settings must not require a restart")
	}
	if updated.Power.PlatformProfile != "balanced" || updated.LED.Mode != "white" {
		t.Errorf("unexpected updated config: %+v", updated)
	}
	if applied != 1 {
		t.Errorf("apply calls = %d, want 1", applied)
	}

	data, err := os.ReadFile(store.path)
	if err != nil {
		t.Fatal(err)
	}
	var written Config
	if err := json.Unmarshal(data, &written); err != nil {
		t.Fatal(err)
	}
	if written.Power.PlatformProfile != "balanced" {
		t.Errorf("written profile = %q, want balanced", written.Power.PlatformProfile)
	}
	info, err := os.Stat(store.path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("config mode = %o, want 600", info.Mode().Perm())
	}
}

func TestStoreRestartRequired(t *testing.T) {
	store := storeTestConfig(t)
	_, restart, err := store.Update(json.RawMessage(`{"fan":{"start_temp_c":70}}`))
	if err != nil {
		t.Fatal(err)
	}
	if !restart {
		t.Error("fan curve change must require a restart")
	}
}

func TestStoreRejectsCredentialsAndEndpointChanges(t *testing.T) {
	store := storeTestConfig(t)
	for _, patch := range []string{
		`{"server":{"jwt_secret":"new"}}`,
		`{"server":{"address":"0.0.0.0"}}`,
		`{"server":{"port":9000}}`,
	} {
		if _, _, err := store.Update(json.RawMessage(patch)); err == nil {
			t.Errorf("patch %s must be rejected", patch)
		}
	}
}

func TestStoreRejectsInvalidAndUnknownFields(t *testing.T) {
	store := storeTestConfig(t)
	for _, patch := range []string{
		`{"led":{"mode":"blink"}}`,
		`{"does_not_exist":true}`,
	} {
		if _, _, err := store.Update(json.RawMessage(patch)); err == nil {
			t.Errorf("patch %s must be rejected", patch)
		}
	}
}

func TestStoreRollsBackApplyOnWriteFailure(t *testing.T) {
	store := storeTestConfig(t)
	store.saveJSON = func(string, any, os.FileMode) error {
		return errors.New("disk full")
	}
	calls := 0
	store.SetApply(func(Config, Config) error {
		calls++
		return nil
	})

	if _, _, err := store.Update(json.RawMessage(`{"power":{"platform_profile":"balanced"}}`)); err == nil {
		t.Fatal("write failure must be returned")
	}
	if calls != 2 {
		t.Errorf("apply calls = %d, want apply and rollback", calls)
	}
	if got := store.Get().Power.PlatformProfile; got != "performance" {
		t.Errorf("effective profile = %q, want unchanged performance", got)
	}
}

func TestStoreViewHidesJWTSecret(t *testing.T) {
	store := storeTestConfig(t)
	cfg := store.Get()
	cfg.Server.JWTSecret = "secret"
	store.cfg = cfg

	view := store.View()
	if view.Server.JWTSecret != "" {
		t.Errorf("sanitized JWT secret = %q, want empty", view.Server.JWTSecret)
	}
}

func TestResolvePathExplicit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "config.json")
	if got := ResolvePath(path); got != path {
		t.Errorf("ResolvePath = %q, want %q", got, path)
	}
}

func TestStorePendingRestartSurvivesHotUpdate(t *testing.T) {
	store := storeTestConfig(t)
	if _, restart, err := store.Update(json.RawMessage(`{"fan":{"start_temp_c":70}}`)); err != nil || !restart {
		t.Fatalf("first update = restart %v, err %v", restart, err)
	}
	if _, restart, err := store.Update(json.RawMessage(`{"power":{"platform_profile":"balanced"}}`)); err != nil || !restart {
		t.Fatalf("hot update must preserve pending restart = %v, err %v", restart, err)
	}
	if !store.RestartPending() {
		t.Error("store must retain pending restart state")
	}
}

func TestStoreUsesRollbackFuncOnWriteFailure(t *testing.T) {
	store := storeTestConfig(t)
	store.saveJSON = func(string, any, os.FileMode) error {
		return errors.New("disk full")
	}
	applyCalls := 0
	rollbackCalls := 0
	var failed, target Config
	store.SetApply(func(Config, Config) error {
		applyCalls++
		return nil
	})
	store.SetRollback(func(f, t Config) error {
		rollbackCalls++
		failed = f
		target = t
		return nil
	})

	if _, _, err := store.Update(json.RawMessage(`{"led":{"mode":"white"}}`)); err == nil {
		t.Fatal("write failure must be returned")
	}
	if applyCalls != 1 || rollbackCalls != 1 {
		t.Fatalf("apply calls = %d, rollback calls = %d, want 1/1", applyCalls, rollbackCalls)
	}
	if failed.LED.Mode != "white" || target.LED.Mode != "off" {
		t.Fatalf("rollback args failed=%q target=%q, want white/off", failed.LED.Mode, target.LED.Mode)
	}
}

func TestStoreApplyFailureRollsBack(t *testing.T) {
	store := storeTestConfig(t)
	calls := 0
	store.SetApply(func(old, new Config) error {
		calls++
		if new.Power.PlatformProfile == "balanced" {
			return errors.New("apply failed")
		}
		return nil
	})
	if _, _, err := store.Update(json.RawMessage(`{"power":{"platform_profile":"balanced"}}`)); err == nil {
		t.Fatal("apply failure must be returned")
	}
	if calls != 2 {
		t.Errorf("apply calls = %d, want apply and rollback", calls)
	}
	if got := store.Get().Power.PlatformProfile; got != "performance" {
		t.Errorf("profile = %q, want unchanged performance", got)
	}
}

func TestStoreMinimalFileKeepsDefaults(t *testing.T) {
	store := storeTestConfig(t)
	minimal := []byte(`{"server":{"address":"localhost","port":8080}}`)
	if err := os.WriteFile(store.path, minimal, 0o600); err != nil {
		t.Fatal(err)
	}
	updated, _, err := store.Update(json.RawMessage(`{"led":{"mode":"white"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if !updated.NVMe.Enabled || !updated.NetworkAudit.Enabled || !updated.Metrics.Persist {
		t.Errorf("defaults lost after minimal-file update: %+v", updated)
	}
}

func TestStoreReloadsManualFileEdits(t *testing.T) {
	store := storeTestConfig(t)
	cfg := store.Get()
	cfg.Fan.StartTempC = 70
	if err := persist.SaveJSONMode(store.path, &cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	updated, _, err := store.Update(json.RawMessage(`{"power":{"platform_profile":"balanced"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if updated.Fan.StartTempC != 70 {
		t.Errorf("manual fan edit = %d, want 70", updated.Fan.StartTempC)
	}
}

func TestStoreRejectsInvalidExistingFile(t *testing.T) {
	store := storeTestConfig(t)
	if err := os.WriteFile(store.path, []byte(`{not json`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Update(json.RawMessage(`{"led":{"mode":"white"}}`)); err == nil {
		t.Fatal("invalid existing file must be reported instead of overwritten")
	}
}

func TestStoreAllowsManualReadOnlyFieldEditOnDisk(t *testing.T) {
	store := storeTestConfig(t)
	cfg := store.Get()
	cfg.Server.Port = 9090
	if err := persist.SaveJSONMode(store.path, &cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, restart, err := store.Update(json.RawMessage(`{"led":{"mode":"white"}}`)); err != nil {
		t.Errorf("manual port edit must not block unrelated writes: %v", err)
	} else if !restart {
		t.Error("manual port edit must require a restart")
	}
}
