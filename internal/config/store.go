package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"

	"github.com/zaolin/framework-powerd/internal/persist"
)

// ApplyFunc applies hot-reloadable settings to the running daemon.
type ApplyFunc func(old, new Config) error

// RollbackFunc restores hot-reloadable settings after a failed apply or write.
// It receives the failed new configuration and the persisted target.
type RollbackFunc func(failed, target Config) error

// Store owns the file-backed configuration and the pending restart state.
type Store struct {
	mu             sync.Mutex
	path           string
	cfg            Config
	apply          ApplyFunc
	rollback       RollbackFunc
	saveJSON       func(string, any, os.FileMode) error
	restartPending bool
}

// NewStore creates a configuration store backed by path.
func NewStore(path string, cfg *Config) *Store {
	return &Store{path: path, cfg: cfg.Clone(), saveJSON: persist.SaveJSONMode}
}

// SetApply registers the runtime applier for hot-reloadable settings.
func (s *Store) SetApply(apply ApplyFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.apply = apply
}

// SetRollback registers a rollback applier. Without one, rollback uses apply.
func (s *Store) SetRollback(rollback RollbackFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rollback = rollback
}

func (s *Store) rollbackConfig(failed, target Config) error {
	if s.rollback != nil {
		return s.rollback(failed, target)
	}
	if s.apply != nil {
		return s.apply(failed, target)
	}
	return nil
}

// Get returns a deep copy of the file-backed configuration.
func (s *Store) Get() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.Clone()
}

// RestartPending reports whether a saved change still needs a daemon restart.
func (s *Store) RestartPending() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.restartPending
}

// View returns a deep copy without credentials.
func (s *Store) View() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.Sanitized()
}

// Update merges a partial configuration, validates it, applies hot settings,
// and writes the file atomically. Returns the stored config and whether a
// restart is required.
func (s *Store) Update(partial json.RawMessage) (Config, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	base := s.cfg
	if data, err := os.ReadFile(s.path); err == nil {
		onDisk := DefaultConfig()
		if err := json.Unmarshal(data, onDisk); err != nil {
			return s.cfg.Clone(), false, fmt.Errorf("existing configuration is invalid: %w", err)
		}
		base = *onDisk
	} else if !os.IsNotExist(err) {
		return s.cfg.Clone(), false, err
	}
	merged, err := mergeConfig(base, partial)
	if err != nil {
		return s.cfg.Clone(), false, err
	}
	if merged.Server.JWTSecret != base.Server.JWTSecret {
		return s.cfg.Clone(), false, fmt.Errorf("server.jwt_secret cannot be changed through the API")
	}
	if merged.Server.Address != base.Server.Address || merged.Server.Port != base.Server.Port {
		return s.cfg.Clone(), false, fmt.Errorf("server.address and server.port are read-only through the API")
	}
	if merged.GPU.GetFCLKMode() != "fixed" {
		merged.GPU.FCLKIndex = nil
	}
	if err := merged.Validate(); err != nil {
		return s.cfg.Clone(), false, err
	}

	restart := merged.RestartRequired(s.cfg)
	priorPending := s.restartPending
	if restart {
		s.restartPending = true
	}
	if s.apply != nil {
		if err := s.apply(s.cfg, merged); err != nil {
			rollbackErr := s.rollbackConfig(merged, s.cfg)
			s.restartPending = priorPending
			return s.cfg.Clone(), s.restartPending, errors.Join(err, rollbackErr)
		}
	}
	if err := s.saveJSON(s.path, &merged, 0o600); err != nil {
		if rollbackErr := s.rollbackConfig(merged, s.cfg); rollbackErr != nil {
			s.restartPending = priorPending
			return s.cfg.Clone(), s.restartPending, errors.Join(err, rollbackErr)
		}
		s.restartPending = priorPending
		return s.cfg.Clone(), s.restartPending, err
	}

	s.cfg = merged
	return merged.Clone(), s.restartPending, nil
}

func mergeConfig(current Config, partial json.RawMessage) (Config, error) {
	baseJSON, err := json.Marshal(current)
	if err != nil {
		return Config{}, err
	}
	var base map[string]any
	if err := json.Unmarshal(baseJSON, &base); err != nil {
		return Config{}, err
	}

	var patch map[string]any
	decoder := json.NewDecoder(bytes.NewReader(partial))
	if err := decoder.Decode(&patch); err != nil {
		return Config{}, fmt.Errorf("invalid config JSON: %w", err)
	}
	if len(patch) == 0 {
		return current.Clone(), nil
	}
	mergeMaps(base, patch)

	mergedJSON, err := json.Marshal(base)
	if err != nil {
		return Config{}, err
	}
	var merged Config
	decoder = json.NewDecoder(bytes.NewReader(mergedJSON))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&merged); err != nil {
		return Config{}, fmt.Errorf("invalid config: %w", err)
	}
	return merged, nil
}

func mergeMaps(base, patch map[string]any) {
	for key, value := range patch {
		if nestedPatch, ok := value.(map[string]any); ok {
			if nestedBase, ok := base[key].(map[string]any); ok {
				mergeMaps(nestedBase, nestedPatch)
				continue
			}
		}
		base[key] = value
	}
}
