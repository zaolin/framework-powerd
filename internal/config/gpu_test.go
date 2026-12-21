package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestGPUConfig_FCLKDefaults(t *testing.T) {
	cfg := DefaultConfig().GPU
	if got := cfg.GetFCLKMode(); got != "auto" {
		t.Errorf("FCLK mode = %q, want auto", got)
	}
	if cfg.FCLKIndex != nil {
		t.Errorf("FCLK index = %v, want nil", *cfg.FCLKIndex)
	}
	if err := cfg.Validate(); err != nil {
		t.Errorf("default GPU config rejected: %v", err)
	}
}

func TestGPUConfig_FCLKValidate(t *testing.T) {
	zero := 0
	seven := 7
	negative := -1

	for _, tc := range []struct {
		name string
		cfg  GPUConfig
		ok   bool
	}{
		{"auto disabled", GPUConfig{FCLKMode: "auto"}, true},
		{"highest enabled", GPUConfig{Enabled: true, FCLKMode: "highest"}, true},
		{"fixed zero enabled", GPUConfig{Enabled: true, FCLKMode: "fixed", FCLKIndex: &zero}, true},
		{"fixed seven enabled", GPUConfig{Enabled: true, FCLKMode: "fixed", FCLKIndex: &seven}, true},
		{"unknown mode", GPUConfig{Enabled: true, FCLKMode: "manual"}, false},
		{"auto with index", GPUConfig{Enabled: true, FCLKMode: "auto", FCLKIndex: &seven}, false},
		{"highest with index", GPUConfig{Enabled: true, FCLKMode: "highest", FCLKIndex: &seven}, false},
		{"fixed missing index", GPUConfig{Enabled: true, FCLKMode: "fixed"}, false},
		{"fixed negative index", GPUConfig{Enabled: true, FCLKMode: "fixed", FCLKIndex: &negative}, false},
		{"negative index in auto", GPUConfig{Enabled: true, FCLKMode: "auto", FCLKIndex: &negative}, false},
		{"highest disabled", GPUConfig{FCLKMode: "highest"}, false},
		{"fixed disabled", GPUConfig{FCLKMode: "fixed", FCLKIndex: &zero}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.cfg.Validate()
			if tc.ok && err != nil {
				t.Fatalf("Validate() = %v, want nil", err)
			}
			if !tc.ok && err == nil {
				t.Fatal("Validate() = nil, want error")
			}
		})
	}
}

func TestGPUConfig_FCLKParsingAndClone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	content := `{
		"server": {"port": 8080},
		"gpu": {"enabled": true, "fclk_mode": "fixed", "fclk_index": 0}
	}`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.GPU.GetFCLKMode() != "fixed" || cfg.GPU.FCLKIndex == nil || *cfg.GPU.FCLKIndex != 0 {
		t.Fatalf("gpu config = %+v", cfg.GPU)
	}
	clone := cfg.Clone()
	*clone.GPU.FCLKIndex = 4
	if *cfg.GPU.FCLKIndex != 0 {
		t.Fatal("Clone shares the FCLK index pointer")
	}

	plain := filepath.Join(t.TempDir(), "plain.json")
	if err := os.WriteFile(plain, []byte(`{"server":{"port":8080}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(plain)
	if err != nil {
		t.Fatalf("Load plain: %v", err)
	}
	if cfg.GPU.GetFCLKMode() != "auto" || cfg.GPU.FCLKIndex != nil {
		t.Fatalf("default GPU config = %+v", cfg.GPU)
	}

	withIndex := filepath.Join(t.TempDir(), "with-index.json")
	if err := os.WriteFile(withIndex, []byte(`{
		"server": {"port": 8080},
		"gpu": {"enabled": true, "fclk_mode": "highest", "fclk_index": 7}
	}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(withIndex)
	if err != nil {
		t.Fatalf("Load with non-fixed index: %v", err)
	}
	if cfg.GPU.FCLKIndex != nil {
		t.Fatalf("non-fixed index was not normalised: %+v", cfg.GPU)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("normalised config rejected: %v", err)
	}
}

func TestConfigValidateIncludesGPU(t *testing.T) {
	cfg := DefaultConfig()
	cfg.GPU.Enabled = true
	cfg.GPU.FCLKMode = "fixed"
	if err := cfg.Validate(); err == nil {
		t.Fatal("Config.Validate accepted fixed FCLK without a state")
	}
}

func TestStoreFCLKModeIsHotAndClearsIndex(t *testing.T) {
	cfg := DefaultConfig()
	cfg.GPU.Enabled = true
	store := NewStore(filepath.Join(t.TempDir(), "config.json"), cfg)
	applied := 0
	store.SetApply(func(Config, Config) error {
		applied++
		return nil
	})

	updated, restart, err := store.Update(json.RawMessage(`{
		"gpu": {"fclk_mode": "fixed", "fclk_index": 7}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if restart {
		t.Error("FCLK mode must be hot-applied")
	}
	if updated.GPU.GetFCLKMode() != "fixed" || updated.GPU.FCLKIndex == nil || *updated.GPU.FCLKIndex != 7 {
		t.Fatalf("updated GPU config = %+v", updated.GPU)
	}
	if applied != 1 {
		t.Fatalf("apply calls = %d, want 1", applied)
	}

	updated, restart, err = store.Update(json.RawMessage(`{
		"gpu": {"fclk_mode": "auto"}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if restart {
		t.Error("switching back to auto must not require restart")
	}
	if updated.GPU.GetFCLKMode() != "auto" || updated.GPU.FCLKIndex != nil {
		t.Fatalf("auto GPU config = %+v", updated.GPU)
	}
	if applied != 2 {
		t.Fatalf("apply calls = %d, want 2", applied)
	}

	if _, _, err := store.Update(json.RawMessage(`{"gpu":{"fclk_mode":"fixed"}}`)); err == nil {
		t.Fatal("fixed mode without a fresh state must not reuse a cleared index")
	}
}
