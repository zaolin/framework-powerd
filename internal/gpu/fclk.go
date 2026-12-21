package gpu

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	fclkPerfFile       = "power_dpm_force_performance_level"
	fclkDPMFile        = "pp_dpm_fclk"
	fclkStartupDelay   = 30 * time.Second
	fclkVerifyTimeout  = 2 * time.Second
	fclkVerifyInterval = 100 * time.Millisecond
)

var errFCLKUnsupported = errors.New("gpu: FCLK control is not supported by this GPU")

type fclkController struct {
	mu           sync.Mutex
	devicePath   string
	mode         string
	index        *int
	now          func() time.Time
	startedAt    time.Time
	startupDelay time.Duration
	readFile     func(path string) ([]byte, error)
	writeFile    func(path, content string) error
	sleep        func(time.Duration)
	stats        FCLKStats
	lastLogged   string
	pending      *fclkSelection
}

type fclkSelection struct {
	mode  string
	index *int
}

type fclkTable struct {
	states             []FCLKState
	deepSleepActiveMHz *int
}

type fclkSnapshot struct {
	performanceLevel   string
	activeIndex        *int
	activeFrequencyMHz *int
	states             []FCLKState
}

func newFCLKController(devicePath, mode string, index *int) *fclkController {
	if mode == "" {
		mode = "auto"
	}
	if mode != "fixed" {
		index = nil
	}
	c := &fclkController{
		devicePath:   devicePath,
		mode:         mode,
		index:        cloneInt(index),
		now:          time.Now,
		startupDelay: fclkStartupDelay,
		readFile:     os.ReadFile,
		writeFile: func(path, content string) error {
			return os.WriteFile(path, []byte(content), 0o644)
		},
		sleep: time.Sleep,
	}
	c.startedAt = c.now()
	c.stats = FCLKStats{
		ConfiguredMode:  c.mode,
		ConfiguredIndex: cloneInt(c.index),
	}
	return c
}

func cloneInt(value *int) *int {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}

func (c *fclkController) perfPath() string {
	return filepath.Join(c.devicePath, fclkPerfFile)
}

func (c *fclkController) dpmPath() string {
	return filepath.Join(c.devicePath, fclkDPMFile)
}

func parseFCLKFrequency(rest string) (mhz int, active bool, err error) {
	rest = strings.TrimSpace(rest)
	active = strings.HasSuffix(rest, "*")
	if active {
		rest = strings.TrimSpace(strings.TrimSuffix(rest, "*"))
	}
	fields := strings.Fields(rest)
	if len(fields) != 1 {
		return 0, false, fmt.Errorf("gpu: malformed FCLK frequency %q", rest)
	}
	frequency := fields[0]
	if len(frequency) <= len("mhz") || !strings.EqualFold(frequency[len(frequency)-len("mhz"):], "mhz") {
		return 0, false, fmt.Errorf("gpu: unsupported FCLK frequency %q", frequency)
	}
	mhz, err = strconv.Atoi(frequency[:len(frequency)-len("mhz")])
	if err != nil || mhz < 0 {
		return 0, false, fmt.Errorf("gpu: invalid FCLK frequency %q", frequency)
	}
	return mhz, active, nil
}

// parseFCLKTable parses pp_dpm_fclk. Numeric entries are selectable; S entries
// are deep sleep and only contribute their active frequency for telemetry.
func parseFCLKTable(content string) (fclkTable, error) {
	seen := map[int]bool{}
	var table fclkTable
	for lineNo, raw := range strings.Split(content, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			return fclkTable{}, fmt.Errorf("gpu: malformed FCLK table line %d: %q", lineNo+1, line)
		}
		key := strings.TrimSpace(parts[0])
		mhz, active, err := parseFCLKFrequency(parts[1])
		if err != nil {
			return fclkTable{}, err
		}
		if strings.EqualFold(key, "S") {
			if active {
				frequency := mhz
				table.deepSleepActiveMHz = &frequency
			}
			continue
		}
		index, err := strconv.Atoi(key)
		if err != nil || index < 0 {
			return fclkTable{}, fmt.Errorf("gpu: invalid FCLK state index %q", key)
		}
		if seen[index] {
			return fclkTable{}, fmt.Errorf("gpu: duplicate FCLK state index %d", index)
		}
		seen[index] = true
		table.states = append(table.states, FCLKState{
			Index:        index,
			FrequencyMHz: mhz,
			Active:       active,
		})
	}
	if len(table.states) == 0 {
		return fclkTable{}, errors.New("gpu: FCLK table has no numeric states")
	}
	return table, nil
}

func readFCLKSnapshot(devicePath string) (fclkSnapshot, error) {
	return readFCLKSnapshotWith(devicePath, os.ReadFile)
}

func readFCLKSnapshotWith(devicePath string, readFile func(string) ([]byte, error)) (fclkSnapshot, error) {
	content, err := readFile(filepath.Join(devicePath, fclkDPMFile))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fclkSnapshot{}, errFCLKUnsupported
		}
		return fclkSnapshot{}, fmt.Errorf("gpu: read %s: %w", fclkDPMFile, err)
	}
	table, err := parseFCLKTable(string(content))
	if err != nil {
		return fclkSnapshot{}, err
	}
	levelData, err := readFile(filepath.Join(devicePath, fclkPerfFile))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fclkSnapshot{}, fmt.Errorf("%w: missing %s", errFCLKUnsupported, fclkPerfFile)
		}
		return fclkSnapshot{}, fmt.Errorf("gpu: read %s: %w", fclkPerfFile, err)
	}
	level := strings.TrimSpace(string(levelData))
	if level == "" {
		return fclkSnapshot{}, fmt.Errorf("gpu: %s is empty", fclkPerfFile)
	}

	snap := fclkSnapshot{
		performanceLevel: level,
		states:           table.states,
	}
	for _, state := range table.states {
		if state.Active {
			index := state.Index
			frequency := state.FrequencyMHz
			snap.activeIndex = &index
			snap.activeFrequencyMHz = &frequency
			break
		}
	}
	if snap.activeFrequencyMHz == nil && table.deepSleepActiveMHz != nil {
		frequency := *table.deepSleepActiveMHz
		snap.activeFrequencyMHz = &frequency
	}
	return snap, nil
}

func (c *fclkController) readSnapshotLocked() (fclkSnapshot, error) {
	return readFCLKSnapshotWith(c.devicePath, c.readFile)
}

func highestFCLKState(states []FCLKState) (FCLKState, bool) {
	var highest FCLKState
	found := false
	for _, state := range states {
		if !found || state.Index > highest.Index {
			highest = state
			found = true
		}
	}
	return highest, found
}

func findFCLKState(states []FCLKState, index int) (FCLKState, bool) {
	for _, state := range states {
		if state.Index == index {
			return state, true
		}
	}
	return FCLKState{}, false
}

func (c *fclkController) recordLocked(snap fclkSnapshot, supported, pending bool, lastErr string) {
	stats := FCLKStats{
		Supported:       supported,
		ConfiguredMode:  c.mode,
		ConfiguredIndex: cloneInt(c.index),
		Pending:         pending,
		Retrying:        c.pending != nil,
		LastError:       lastErr,
		LastUpdate:      c.now(),
	}
	if supported {
		stats.PerformanceLevel = snap.performanceLevel
		stats.ActiveIndex = cloneInt(snap.activeIndex)
		stats.ActiveFrequencyMHz = cloneInt(snap.activeFrequencyMHz)
		stats.States = append([]FCLKState(nil), snap.states...)
	}
	c.stats = stats
}

func (c *fclkController) recordReadErrorLocked(err error, pending, reportUnsupported bool) {
	if errors.Is(err, errFCLKUnsupported) && !reportUnsupported {
		c.recordLocked(fclkSnapshot{}, false, pending, "")
		return
	}
	c.recordLocked(fclkSnapshot{}, false, pending, err.Error())
}

func (c *fclkController) setPendingLocked(mode string, index *int) {
	c.pending = &fclkSelection{mode: mode}
	if mode == "fixed" {
		c.pending.index = cloneInt(index)
	}
}

// SetMode applies an explicit selection. A failed hardware write is retried by
// Reconcile only when restoring the prior state could not be verified.
func (c *fclkController) SetMode(mode string, index *int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.setModeLocked(mode, index, false)
}

// SetModeRetry applies a rollback target and keeps it pending even when the
// local restore succeeded, because the persisted configuration still names
// this target.
func (c *fclkController) SetModeRetry(mode string, index *int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.setModeLocked(mode, index, true)
}

func (c *fclkController) setModeLocked(mode string, index *int, retryOnFailure bool) error {
	if mode != "auto" && mode != "highest" && mode != "fixed" {
		return fmt.Errorf("gpu: unknown FCLK mode %q", mode)
	}
	if mode == "fixed" && (index == nil || *index < 0) {
		return errors.New("gpu: a non-negative FCLK state is required for fixed mode")
	}
	previousPending := c.pending

	before, err := c.readSnapshotLocked()
	if err != nil {
		if retryOnFailure {
			c.setPendingLocked(mode, index)
		}
		c.recordReadErrorLocked(err, false, true)
		return err
	}

	targetIndex, err := resolveFCLKTarget(before, mode, index)
	if err != nil {
		if retryOnFailure {
			c.setPendingLocked(mode, index)
		}
		c.recordLocked(before, true, false, err.Error())
		return err
	}

	after, applyErr, restoreFailed, settled := c.applyTargetLocked(before, mode, targetIndex)
	if applyErr != nil {
		switch {
		case restoreFailed || retryOnFailure:
			c.setPendingLocked(mode, index)
		case previousPending != nil && !fclkSnapshotSatisfies(after, previousPending.mode, previousPending.index):
			c.pending = previousPending
		default:
			c.pending = nil
		}
		c.recordLocked(after, true, false, applyErr.Error())
		return applyErr
	}

	c.mode = mode
	if mode == "fixed" {
		c.index = cloneInt(index)
	} else {
		c.index = nil
	}
	c.pending = nil
	if !settled {
		c.setPendingLocked(mode, index)
		c.recordLocked(after, true, false, fclkInactiveError(targetIndex, after).Error())
		return nil
	}
	c.recordLocked(after, true, false, "")
	return nil
}

func fclkActiveLabel(snap fclkSnapshot) string {
	if snap.activeIndex == nil {
		return "unknown"
	}
	return strconv.Itoa(*snap.activeIndex)
}

func (c *fclkController) pollTargetLocked(match func(fclkSnapshot) bool) (fclkSnapshot, bool, error) {
	snap, err := c.readSnapshotLocked()
	if err != nil {
		return snap, false, err
	}
	if match(snap) {
		return snap, true, nil
	}
	for waited := time.Duration(0); waited < fclkVerifyTimeout; waited += fclkVerifyInterval {
		c.sleep(fclkVerifyInterval)
		snap, err = c.readSnapshotLocked()
		if err != nil {
			return snap, false, err
		}
		if match(snap) {
			return snap, true, nil
		}
	}
	return snap, false, nil
}

func (c *fclkController) failTargetLocked(before fclkSnapshot, primary error) (fclkSnapshot, error, bool, bool) {
	after, restoreErr := c.restoreLocked(before)
	if restoreErr != nil {
		if actual, err := c.readSnapshotLocked(); err == nil {
			after = actual
		}
	}
	return after, errors.Join(primary, restoreErr), restoreErr != nil, false
}

func fclkInactiveError(targetIndex int, after fclkSnapshot) error {
	return fmt.Errorf("gpu: FCLK state %d accepted but not active yet (level %q, active %s)", targetIndex, after.performanceLevel, fclkActiveLabel(after))
}

func (c *fclkController) applyTargetLocked(before fclkSnapshot, mode string, targetIndex int) (fclkSnapshot, error, bool, bool) {
	if mode == "auto" {
		if before.performanceLevel == "auto" {
			return before, nil, false, true
		}
		if err := c.writeFile(c.perfPath(), "auto\n"); err != nil {
			return c.failTargetLocked(before, fmt.Errorf("gpu: restore FCLK auto mode: %w", err))
		}
		after, settled, err := c.pollTargetLocked(func(snap fclkSnapshot) bool {
			return snap.performanceLevel == "auto"
		})
		if err != nil {
			return c.failTargetLocked(before, fmt.Errorf("gpu: verify FCLK auto mode: %w", err))
		}
		if !settled {
			return c.failTargetLocked(before, fmt.Errorf("gpu: FCLK auto mode was not applied (level %q)", after.performanceLevel))
		}
		return after, nil, false, true
	}

	if c.pending == nil && before.performanceLevel == "manual" &&
		before.activeIndex != nil && *before.activeIndex == targetIndex {
		return before, nil, false, true
	}

	if before.performanceLevel != "manual" {
		if err := c.writeFile(c.perfPath(), "manual\n"); err != nil {
			return c.failTargetLocked(before, fmt.Errorf("gpu: enable manual FCLK control: %w", err))
		}
	}
	if err := c.writeFile(c.dpmPath(), strconv.Itoa(targetIndex)+"\n"); err != nil {
		return c.failTargetLocked(before, fmt.Errorf("gpu: select FCLK state %d: %w", targetIndex, err))
	}

	after, settled, err := c.pollTargetLocked(func(snap fclkSnapshot) bool {
		return snap.performanceLevel == "manual" &&
			snap.activeIndex != nil && *snap.activeIndex == targetIndex
	})
	if err != nil {
		return c.failTargetLocked(before, fmt.Errorf("gpu: verify FCLK state %d: %w", targetIndex, err))
	}
	if after.performanceLevel != "manual" {
		return c.failTargetLocked(before, fmt.Errorf("gpu: FCLK state %d was not applied (level %q, active %s)", targetIndex, after.performanceLevel, fclkActiveLabel(after)))
	}
	// The kernel write accepted the requested limits, but the star reports the
	// measured clock and may need longer than the synchronous poll window to
	// settle. Reconcile continues checking and reapplying without rolling back
	// a valid request as an HTTP error.
	return after, nil, false, settled
}

func (c *fclkController) writeRestoreLocked(before fclkSnapshot) error {
	if before.performanceLevel != "manual" {
		if err := c.writeFile(c.perfPath(), before.performanceLevel+"\n"); err != nil {
			return fmt.Errorf("gpu: restore performance level %q: %w", before.performanceLevel, err)
		}
		return nil
	}
	if err := c.writeFile(c.perfPath(), "manual\n"); err != nil {
		return fmt.Errorf("gpu: restore manual performance level: %w", err)
	}
	if before.activeIndex != nil {
		if err := c.writeFile(c.dpmPath(), strconv.Itoa(*before.activeIndex)+"\n"); err != nil {
			return fmt.Errorf("gpu: restore FCLK state %d: %w", *before.activeIndex, err)
		}
	}
	return nil
}

func fclkRestoreMatches(after, before fclkSnapshot) bool {
	if after.performanceLevel != before.performanceLevel {
		return false
	}
	if before.performanceLevel == "manual" && before.activeIndex != nil {
		return after.activeIndex != nil && *after.activeIndex == *before.activeIndex
	}
	return true
}

func (c *fclkController) restoreLocked(before fclkSnapshot) (fclkSnapshot, error) {
	if err := c.writeRestoreLocked(before); err != nil {
		return before, err
	}
	after, settled, err := c.pollTargetLocked(func(snap fclkSnapshot) bool {
		return fclkRestoreMatches(snap, before)
	})
	if err != nil {
		return before, fmt.Errorf("gpu: verify FCLK restore: %w", err)
	}
	if !settled {
		return after, fmt.Errorf("gpu: FCLK restore was not applied (level %q, active %s)", after.performanceLevel, fclkActiveLabel(after))
	}
	return after, nil
}

func fclkSnapshotSatisfies(snap fclkSnapshot, mode string, index *int) bool {
	if mode == "auto" {
		return snap.performanceLevel == "auto"
	}
	if mode == "highest" {
		state, ok := highestFCLKState(snap.states)
		return ok && snap.performanceLevel == "manual" &&
			snap.activeIndex != nil && *snap.activeIndex == state.Index
	}
	return mode == "fixed" && snap.performanceLevel == "manual" &&
		snap.activeIndex != nil && index != nil && *snap.activeIndex == *index
}

func resolveFCLKTarget(snap fclkSnapshot, mode string, index *int) (int, error) {
	if mode == "auto" {
		return -1, nil
	}
	if mode == "highest" {
		state, ok := highestFCLKState(snap.states)
		if !ok {
			return -1, errors.New("gpu: FCLK table has no numeric states")
		}
		return state.Index, nil
	}
	if _, ok := findFCLKState(snap.states, *index); !ok {
		return -1, fmt.Errorf("gpu: FCLK state %d is not available", *index)
	}
	return *index, nil
}

func (c *fclkController) pendingMatchesConfiguredLocked() bool {
	if c.pending.mode != c.mode {
		return false
	}
	if c.mode != "fixed" {
		return true
	}
	return c.pending.index != nil && c.index != nil && *c.pending.index == *c.index
}

// Reconcile applies a persisted non-auto selection after the startup delay and
// repairs drift on later polls. Auto mode is only observed, never rewritten.
func (c *fclkController) Reconcile() {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.now()
	if c.pending != nil {
		if now.Sub(c.startedAt) < c.startupDelay && c.pendingMatchesConfiguredLocked() {
			snap, err := c.readSnapshotLocked()
			if err != nil {
				c.recordReadErrorLocked(err, false, true)
				c.logErrorLocked(err)
				return
			}
			c.recordLocked(snap, true, false, c.stats.LastError)
			return
		}
		before, err := c.readSnapshotLocked()
		if err != nil {
			c.recordReadErrorLocked(err, false, true)
			c.logErrorLocked(err)
			return
		}
		targetIndex, err := resolveFCLKTarget(before, c.pending.mode, c.pending.index)
		if err != nil {
			c.recordLocked(before, true, false, err.Error())
			c.logErrorLocked(err)
			return
		}
		after, applyErr, _, settled := c.applyTargetLocked(before, c.pending.mode, targetIndex)
		if applyErr != nil {
			c.recordLocked(after, true, false, applyErr.Error())
			c.logErrorLocked(applyErr)
			return
		}
		if !settled {
			waitErr := fclkInactiveError(targetIndex, after)
			c.recordLocked(after, true, false, waitErr.Error())
			c.logErrorLocked(waitErr)
			return
		}
		c.mode = c.pending.mode
		c.index = cloneInt(c.pending.index)
		c.pending = nil
		c.recordLocked(after, true, false, "")
		c.logRecoveredLocked()
		return
	}

	if c.mode == "auto" {
		snap, err := c.readSnapshotLocked()
		if err != nil {
			c.recordReadErrorLocked(err, false, false)
			return
		}
		c.recordLocked(snap, true, false, "")
		return
	}

	if now.Sub(c.startedAt) < c.startupDelay {
		snap, err := c.readSnapshotLocked()
		if err != nil {
			c.recordReadErrorLocked(err, true, false)
			return
		}
		c.recordLocked(snap, true, true, "")
		return
	}

	before, err := c.readSnapshotLocked()
	if err != nil {
		c.recordReadErrorLocked(err, false, true)
		c.logErrorLocked(err)
		return
	}
	targetIndex, err := resolveFCLKTarget(before, c.mode, c.index)
	if err != nil {
		c.recordLocked(before, true, false, err.Error())
		c.logErrorLocked(err)
		return
	}

	after, applyErr, _, settled := c.applyTargetLocked(before, c.mode, targetIndex)
	if applyErr != nil {
		c.recordLocked(after, true, false, applyErr.Error())
		c.logErrorLocked(applyErr)
		return
	}
	if !settled {
		c.setPendingLocked(c.mode, c.index)
		waitErr := fclkInactiveError(targetIndex, after)
		c.recordLocked(after, true, false, waitErr.Error())
		c.logErrorLocked(waitErr)
		return
	}
	c.recordLocked(after, true, false, "")
	c.logRecoveredLocked()
}

func (c *fclkController) logRecoveredLocked() {
	if c.lastLogged != "" {
		log.Printf("[GPU] FCLK control recovered")
		c.lastLogged = ""
	}
}

func (c *fclkController) logErrorLocked(err error) {
	if c.lastLogged == err.Error() {
		return
	}
	log.Printf("[GPU] FCLK control failed: %v", err)
	c.lastLogged = err.Error()
}

func (c *fclkController) GetStats() FCLKStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	stats := c.stats
	stats.ConfiguredIndex = cloneInt(stats.ConfiguredIndex)
	stats.ActiveIndex = cloneInt(stats.ActiveIndex)
	stats.ActiveFrequencyMHz = cloneInt(stats.ActiveFrequencyMHz)
	stats.States = append([]FCLKState(nil), stats.States...)
	return stats
}

// Selection returns the effective target owned by the controller: a pending
// target awaiting verification or rollback takes precedence until it is
// confirmed or another target replaces it.
func (c *fclkController) Selection() (string, *int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pending != nil {
		return c.pending.mode, cloneInt(c.pending.index)
	}
	return c.mode, cloneInt(c.index)
}

// Retrying reports whether a target is awaiting verification or a verified
// rollback retry.
func (c *fclkController) Retrying() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pending != nil
}

func (c *fclkController) Health() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case c.stats.Pending:
		return "waiting"
	case c.pending != nil || c.stats.LastError != "":
		return "error"
	case !c.stats.Supported:
		return "unsupported"
	case c.mode == "auto":
		return "auto"
	case c.mode == "highest":
		return "highest"
	case c.mode == "fixed":
		return "fixed"
	default:
		return "error"
	}
}
