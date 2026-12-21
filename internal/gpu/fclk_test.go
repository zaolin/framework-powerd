package gpu

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zaolin/framework-powerd/internal/config"
)

type fclkFake struct {
	device           string
	writes           []string
	failOn           map[int]error
	ignoreOn         map[int]bool
	delayReads       int
	pendingTarget    *int
	sleeps           []time.Duration
	resetPerfOnIndex bool
}

func newFCLKFake(t *testing.T, perf, table string) *fclkFake {
	t.Helper()
	f := &fclkFake{
		device:   t.TempDir(),
		failOn:   map[int]error{},
		ignoreOn: map[int]bool{},
	}
	if err := os.WriteFile(filepath.Join(f.device, fclkPerfFile), []byte(perf+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.device, fclkDPMFile), []byte(table), 0o644); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fclkFake) write(path, content string) error {
	value := strings.TrimSpace(content)
	name := filepath.Base(path)
	f.writes = append(f.writes, name+"="+value)
	if err := f.failOn[len(f.writes)]; err != nil {
		return err
	}
	if f.ignoreOn[len(f.writes)] {
		return nil
	}

	switch name {
	case fclkPerfFile:
		return os.WriteFile(path, []byte(value+"\n"), 0o644)
	case fclkDPMFile:
		target, err := strconv.Atoi(value)
		if err != nil {
			return err
		}
		if f.resetPerfOnIndex {
			if err := os.WriteFile(filepath.Join(f.device, fclkPerfFile), []byte("auto\n"), 0o644); err != nil {
				return err
			}
		}
		if f.delayReads > 0 {
			f.pendingTarget = &target
			return nil
		}
		return f.setStar(target)
	default:
		return errors.New("unexpected sysfs write: " + name)
	}
}

func (f *fclkFake) setStar(target int) error {
	path := filepath.Join(f.device, fclkDPMFile)
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	for i, line := range lines {
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			continue
		}
		rest := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(parts[1]), "*"))
		star := ""
		if idx, idxErr := strconv.Atoi(strings.TrimSpace(parts[0])); idxErr == nil && idx == target {
			star = " *"
		}
		lines[i] = strings.TrimSpace(parts[0]) + ": " + rest + star
	}
	return os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644)
}

func (f *fclkFake) read(path string) ([]byte, error) {
	if filepath.Base(path) == fclkDPMFile && f.pendingTarget != nil && f.delayReads > 0 {
		f.delayReads--
		if f.delayReads == 0 {
			if err := f.setStar(*f.pendingTarget); err != nil {
				return nil, err
			}
			f.pendingTarget = nil
		}
	}
	return os.ReadFile(path)
}

func fclkTestController(t *testing.T, fake *fclkFake, mode string, index *int) (*fclkController, *time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	c := newFCLKController(fake.device, mode, index)
	c.now = func() time.Time { return now }
	c.startedAt = now
	c.readFile = fake.read
	c.writeFile = fake.write
	c.sleep = func(d time.Duration) {
		fake.sleeps = append(fake.sleeps, d)
	}
	return c, &now
}

func intPointer(value int) *int {
	return &value
}

func assertNoFCLKWrites(t *testing.T, fake *fclkFake) {
	t.Helper()
	if len(fake.writes) != 0 {
		t.Fatalf("unexpected sysfs writes: %v", fake.writes)
	}
}

func assertFCLKWriteOrder(t *testing.T, fake *fclkFake, want ...string) {
	t.Helper()
	if strings.Join(fake.writes, ",") != strings.Join(want, ",") {
		t.Fatalf("writes = %v, want %v", fake.writes, want)
	}
}

func assertActiveFCLK(t *testing.T, stats FCLKStats, index, frequency int) {
	t.Helper()
	if stats.ActiveIndex == nil || *stats.ActiveIndex != index {
		t.Fatalf("active index = %v, want %d", stats.ActiveIndex, index)
	}
	if stats.ActiveFrequencyMHz == nil || *stats.ActiveFrequencyMHz != frequency {
		t.Fatalf("active frequency = %v, want %d", stats.ActiveFrequencyMHz, frequency)
	}
}

func TestParseFCLKStates(t *testing.T) {
	table, err := parseFCLKTable("0: 400Mhz\n1: 800MHz\n7: 2000Mhz *\n")
	if err != nil {
		t.Fatalf("parseFCLKTable: %v", err)
	}
	states := table.states
	if len(states) != 3 {
		t.Fatalf("states = %+v, want 3", states)
	}
	if states[0].Index != 0 || states[0].FrequencyMHz != 400 || states[0].Active {
		t.Errorf("state 0 = %+v", states[0])
	}
	if states[1].Index != 1 || states[1].FrequencyMHz != 800 || states[1].Active {
		t.Errorf("state 1 = %+v", states[1])
	}
	if states[2].Index != 7 || states[2].FrequencyMHz != 2000 || !states[2].Active {
		t.Errorf("state 7 = %+v", states[2])
	}
}

func TestParseFCLKStatesSkipsDeepSleep(t *testing.T) {
	table, err := parseFCLKTable("S: 19Mhz *\n0: 615Mhz\n")
	if err != nil {
		t.Fatalf("parseFCLKTable: %v", err)
	}
	if len(table.states) != 1 || table.states[0].Index != 0 || table.states[0].Active {
		t.Fatalf("states = %+v, want only numeric state 0", table.states)
	}
	if table.deepSleepActiveMHz == nil || *table.deepSleepActiveMHz != 19 {
		t.Fatalf("deep sleep frequency = %v, want 19", table.deepSleepActiveMHz)
	}
}

func TestParseFCLKStatesRejectsInvalidTables(t *testing.T) {
	for _, content := range []string{
		"",
		"S: 19Mhz *\n",
		"0: fastMhz\n",
		"S: fastMhz\n0: 400Mhz\n",
		"0: 400Mhz\n0: 800Mhz\n",
		"0 400Mhz\n",
	} {
		if _, err := parseFCLKTable(content); err == nil {
			t.Errorf("parseFCLKTable(%q) succeeded, want error", content)
		}
	}
}

func TestReadFCLKSnapshotDeepSleepFrequency(t *testing.T) {
	fake := newFCLKFake(t, "auto", "S: 19Mhz *\n0: 615Mhz\n")
	snap, err := readFCLKSnapshot(fake.device)
	if err != nil {
		t.Fatal(err)
	}
	if snap.activeIndex != nil {
		t.Fatalf("active index = %d, want nil for deep sleep", *snap.activeIndex)
	}
	if snap.activeFrequencyMHz == nil || *snap.activeFrequencyMHz != 19 {
		t.Fatalf("active frequency = %v, want 19", snap.activeFrequencyMHz)
	}
}

func TestReadFCLKSnapshotTwoStarredStates(t *testing.T) {
	fake := newFCLKFake(t, "manual", "0: 400Mhz *\n1: 800Mhz *\n")
	snap, err := readFCLKSnapshot(fake.device)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.states) != 2 || !snap.states[0].Active || !snap.states[1].Active {
		t.Fatalf("states = %+v, want both starred entries preserved", snap.states)
	}
	assertActiveFCLK(t, FCLKStats{ActiveIndex: snap.activeIndex, ActiveFrequencyMHz: snap.activeFrequencyMHz}, 0, 400)
}

func TestFCLKSetHighestUsesDetectedMaximum(t *testing.T) {
	fake := newFCLKFake(t, "auto", "0: 400Mhz *\n2: 900Mhz\n9: 2100Mhz\n")
	c, _ := fclkTestController(t, fake, "auto", nil)

	if err := c.SetMode("highest", nil); err != nil {
		t.Fatalf("SetMode: %v", err)
	}
	assertFCLKWriteOrder(t, fake, fclkPerfFile+"=manual", fclkDPMFile+"=9")

	stats := c.GetStats()
	if !stats.Supported || stats.ConfiguredMode != "highest" {
		t.Fatalf("stats = %+v", stats)
	}
	if stats.PerformanceLevel != "manual" {
		t.Errorf("performance level = %q, want manual", stats.PerformanceLevel)
	}
	assertActiveFCLK(t, stats, 9, 2100)
}

func TestFCLKNonFixedConstructorDropsStaleIndex(t *testing.T) {
	c := newFCLKController(t.TempDir(), "highest", intPointer(7))
	mode, index := c.Selection()
	if mode != "highest" || index != nil {
		t.Fatalf("selection = %q/%v, want highest with nil index", mode, index)
	}
	stats := c.GetStats()
	if stats.ConfiguredMode != "highest" || stats.ConfiguredIndex != nil {
		t.Fatalf("stats = %+v", stats)
	}
}

func TestFCLKSetFixedStateZero(t *testing.T) {
	fake := newFCLKFake(t, "auto", "0: 400Mhz\n1: 800Mhz *\n")
	c, _ := fclkTestController(t, fake, "auto", nil)

	if err := c.SetMode("fixed", intPointer(0)); err != nil {
		t.Fatalf("SetMode: %v", err)
	}
	assertFCLKWriteOrder(t, fake, fclkPerfFile+"=manual", fclkDPMFile+"=0")
	stats := c.GetStats()
	if stats.ConfiguredMode != "fixed" || stats.ConfiguredIndex == nil || *stats.ConfiguredIndex != 0 {
		t.Errorf("configured state = %s/%v", stats.ConfiguredMode, stats.ConfiguredIndex)
	}
	assertActiveFCLK(t, stats, 0, 400)
}

func TestFCLKHighestTracksTableWhileFixedStaysPinned(t *testing.T) {
	table := "0: 400Mhz\n1: 800Mhz\n"
	highestFake := newFCLKFake(t, "auto", table)
	highest, highestNow := fclkTestController(t, highestFake, "auto", nil)
	if err := highest.SetMode("highest", nil); err != nil {
		t.Fatalf("highest SetMode: %v", err)
	}

	fixedFake := newFCLKFake(t, "auto", table)
	fixed, fixedNow := fclkTestController(t, fixedFake, "auto", nil)
	if err := fixed.SetMode("fixed", intPointer(1)); err != nil {
		t.Fatalf("fixed SetMode: %v", err)
	}
	*highestNow = highestNow.Add(fclkStartupDelay)
	*fixedNow = fixedNow.Add(fclkStartupDelay)

	expanded := "0: 400Mhz *\n1: 800Mhz\n2: 1200Mhz\n"
	for _, fake := range []*fclkFake{highestFake, fixedFake} {
		if err := os.WriteFile(filepath.Join(fake.device, fclkDPMFile), []byte(expanded), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(fake.device, fclkPerfFile), []byte("auto\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		fake.writes = nil
	}

	highest.Reconcile()
	assertFCLKWriteOrder(t, highestFake, fclkPerfFile+"=manual", fclkDPMFile+"=2")
	assertActiveFCLK(t, highest.GetStats(), 2, 1200)

	fixed.Reconcile()
	assertFCLKWriteOrder(t, fixedFake, fclkPerfFile+"=manual", fclkDPMFile+"=1")
	assertActiveFCLK(t, fixed.GetStats(), 1, 800)
}

func TestFCLKFixedRejectsUnknownStateWithoutWrites(t *testing.T) {
	fake := newFCLKFake(t, "auto", "0: 400Mhz *\n1: 800Mhz\n")
	c, _ := fclkTestController(t, fake, "auto", nil)

	if err := c.SetMode("fixed", intPointer(7)); err == nil {
		t.Fatal("SetMode accepted missing state 7")
	}
	assertNoFCLKWrites(t, fake)
	stats := c.GetStats()
	if stats.ConfiguredMode != "auto" || stats.LastError == "" {
		t.Errorf("stats = %+v", stats)
	}
}

func TestFCLKAutoRestoresDynamicMode(t *testing.T) {
	fake := newFCLKFake(t, "manual", "0: 400Mhz\n7: 2000Mhz *\n")
	c, _ := fclkTestController(t, fake, "highest", nil)

	if err := c.SetMode("auto", nil); err != nil {
		t.Fatalf("SetMode: %v", err)
	}
	assertFCLKWriteOrder(t, fake, fclkPerfFile+"=auto")
	stats := c.GetStats()
	if stats.ConfiguredMode != "auto" || stats.PerformanceLevel != "auto" {
		t.Errorf("stats = %+v", stats)
	}
}

func TestFCLKFailedSecondWriteRestoresPreviousMode(t *testing.T) {
	fake := newFCLKFake(t, "auto", "0: 400Mhz *\n7: 2000Mhz\n")
	fake.failOn[2] = errors.New("SMU rejected state")
	c, _ := fclkTestController(t, fake, "auto", nil)

	if err := c.SetMode("highest", nil); err == nil {
		t.Fatal("SetMode succeeded despite failed second write")
	}
	assertFCLKWriteOrder(t, fake,
		fclkPerfFile+"=manual",
		fclkDPMFile+"=7",
		fclkPerfFile+"=auto",
	)
	data, err := os.ReadFile(filepath.Join(fake.device, fclkPerfFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(data)) != "auto" {
		t.Fatalf("performance level = %q, want restored auto", strings.TrimSpace(string(data)))
	}
	stats := c.GetStats()
	if stats.ConfiguredMode != "auto" || stats.LastError == "" || stats.Retrying {
		t.Errorf("stats = %+v", stats)
	}
	mode, index := c.Selection()
	if mode != "auto" || index != nil {
		t.Errorf("selection = %q/%v, want verified old auto", mode, index)
	}
	if c.Retrying() {
		t.Error("Retrying() = true, want false after verified restore")
	}
	if got := c.Health(); got != "error" {
		t.Errorf("health = %q, want error until next observation", got)
	}
	c.Reconcile()
	if got := c.Health(); got != "auto" {
		t.Errorf("health after reconcile = %q, want auto", got)
	}
}

func TestFCLKVerifiesDelayedClockTransition(t *testing.T) {
	fake := newFCLKFake(t, "auto", "0: 400Mhz\n4: 1600Mhz *\n7: 2000Mhz\n")
	fake.delayReads = 3
	c, _ := fclkTestController(t, fake, "auto", nil)

	if err := c.SetMode("fixed", intPointer(7)); err != nil {
		t.Fatalf("SetMode rejected an accepted transition: %v", err)
	}
	stats := c.GetStats()
	if stats.ConfiguredMode != "fixed" || stats.Retrying || stats.LastError != "" {
		t.Fatalf("stats = %+v", stats)
	}
	assertActiveFCLK(t, stats, 7, 2000)
	if len(fake.sleeps) != 2 || fake.sleeps[0] != fclkVerifyInterval {
		t.Fatalf("verification waits = %v, want two %s polls", fake.sleeps, fclkVerifyInterval)
	}
}

func TestFCLKAcceptedButInactiveStateStaysPending(t *testing.T) {
	fake := newFCLKFake(t, "manual", "0: 400Mhz\n4: 1600Mhz *\n7: 2000Mhz\n")
	fake.delayReads = 1000
	c, now := fclkTestController(t, fake, "fixed", intPointer(4))

	if err := c.SetMode("fixed", intPointer(7)); err != nil {
		t.Fatalf("SetMode returned an HTTP-style failure for an accepted write: %v", err)
	}
	stats := c.GetStats()
	if stats.ConfiguredMode != "fixed" || !stats.Retrying || stats.LastError == "" {
		t.Fatalf("stats = %+v, want accepted target still pending", stats)
	}
	assertActiveFCLK(t, stats, 4, 1600)
	if got := c.Health(); got != "error" {
		t.Fatalf("health = %q, want error until state 7 becomes active", got)
	}
	if len(fake.sleeps) != int(fclkVerifyTimeout/fclkVerifyInterval) {
		t.Fatalf("verification waits = %d, want %d", len(fake.sleeps), int(fclkVerifyTimeout/fclkVerifyInterval))
	}

	fake.delayReads = 1
	fake.writes = nil
	*now = now.Add(fclkStartupDelay)
	c.Reconcile()
	stats = c.GetStats()
	if stats.Retrying || stats.LastError != "" {
		t.Fatalf("stats after transition = %+v", stats)
	}
	assertActiveFCLK(t, stats, 7, 2000)
	assertFCLKWriteOrder(t, fake, fclkDPMFile+"=7")
}

func TestFCLKLaggingPendingStateCanBeOverridden(t *testing.T) {
	fake := newFCLKFake(t, "manual", "0: 400Mhz\n4: 1600Mhz *\n7: 2000Mhz\n")
	fake.delayReads = 1000
	c, _ := fclkTestController(t, fake, "fixed", intPointer(4))

	if err := c.SetMode("fixed", intPointer(7)); err != nil {
		t.Fatalf("SetMode fixed/7: %v", err)
	}
	if !c.Retrying() {
		t.Fatal("accepted inactive state 7 was not left pending")
	}

	fake.writes = nil
	if err := c.SetMode("fixed", intPointer(4)); err != nil {
		t.Fatalf("SetMode fixed/4 while pending 7: %v", err)
	}
	assertFCLKWriteOrder(t, fake, fclkDPMFile+"=4")
	stats := c.GetStats()
	if stats.ConfiguredMode != "fixed" || stats.ConfiguredIndex == nil || *stats.ConfiguredIndex != 4 {
		t.Fatalf("stats = %+v, want fixed/4", stats)
	}
	if stats.Retrying || stats.LastError != "" {
		t.Fatalf("stats = %+v, want settled fixed/4", stats)
	}
	assertActiveFCLK(t, stats, 4, 1600)
}

func TestFCLKNormalReconcileKeepsAcceptedTargetPending(t *testing.T) {
	fake := newFCLKFake(t, "manual", "0: 400Mhz\n4: 1600Mhz *\n7: 2000Mhz\n")
	fake.delayReads = 1000
	c, now := fclkTestController(t, fake, "fixed", intPointer(7))
	*now = now.Add(fclkStartupDelay)

	c.Reconcile()
	stats := c.GetStats()
	if !stats.Retrying || stats.LastError == "" {
		t.Fatalf("normal reconcile stats = %+v, want pending target", stats)
	}
	assertActiveFCLK(t, stats, 4, 1600)
	if got := c.Health(); got != "error" {
		t.Fatalf("health = %q, want error", got)
	}

	fake.delayReads = 1
	fake.writes = nil
	*now = now.Add(5 * time.Second)
	c.Reconcile()
	assertFCLKWriteOrder(t, fake, fclkDPMFile+"=7")
	stats = c.GetStats()
	if stats.Retrying || stats.LastError != "" {
		t.Fatalf("stats after retry = %+v", stats)
	}
	assertActiveFCLK(t, stats, 7, 2000)
}

func TestFCLKRejectedWritePreservesPendingTarget(t *testing.T) {
	fake := newFCLKFake(t, "manual", "0: 400Mhz\n4: 1600Mhz *\n7: 2000Mhz\n")
	fake.delayReads = 1000
	c, _ := fclkTestController(t, fake, "fixed", intPointer(4))
	if err := c.SetMode("fixed", intPointer(7)); err != nil {
		t.Fatalf("SetMode fixed/7: %v", err)
	}

	fake.delayReads = 0
	fake.pendingTarget = nil
	fake.writes = nil
	fake.failOn[1] = errors.New("state 4 rejected")
	if err := c.SetMode("fixed", intPointer(4)); err == nil {
		t.Fatal("rejected state 4 write succeeded")
	}
	stats := c.GetStats()
	if !stats.Retrying || stats.LastError == "" {
		t.Fatalf("stats = %+v, want preserved pending target", stats)
	}
	mode, index := c.Selection()
	if mode != "fixed" || index == nil || *index != 7 {
		t.Fatalf("selection = %q/%v, want pending fixed/7", mode, index)
	}
	assertActiveFCLK(t, stats, 4, 1600)
}

func TestFCLKNonManualLevelAfterTimeoutIsRejected(t *testing.T) {
	fake := newFCLKFake(t, "auto", "0: 400Mhz *\n4: 1600Mhz\n7: 2000Mhz\n")
	fake.resetPerfOnIndex = true
	c, _ := fclkTestController(t, fake, "auto", nil)

	if err := c.SetMode("fixed", intPointer(7)); err == nil {
		t.Fatal("SetMode succeeded although manual level was lost")
	}
	stats := c.GetStats()
	if stats.ConfiguredMode != "auto" || stats.Retrying || !strings.Contains(stats.LastError, "was not applied") {
		t.Fatalf("stats = %+v", stats)
	}
	if stats.PerformanceLevel != "auto" {
		t.Fatalf("performance level = %q, want restored auto", stats.PerformanceLevel)
	}
}

func TestFCLKRejectedVerificationStaysPending(t *testing.T) {
	fake := newFCLKFake(t, "manual", "0: 400Mhz\n5: 1600Mhz *\n7: 2000Mhz\n")
	// The index write reports success but the firmware leaves state 5 active.
	fake.ignoreOn[1] = true
	c, _ := fclkTestController(t, fake, "fixed", intPointer(5))

	if err := c.SetMode("fixed", intPointer(7)); err != nil {
		t.Fatalf("SetMode failed instead of tracking an accepted but inactive target: %v", err)
	}

	stats := c.GetStats()
	if stats.ConfiguredMode != "fixed" || stats.ConfiguredIndex == nil || *stats.ConfiguredIndex != 7 {
		t.Fatalf("configured state = %+v, want target fixed/7", stats)
	}
	if !stats.Retrying || stats.PerformanceLevel != "manual" || stats.LastError == "" {
		t.Fatalf("stats = %+v", stats)
	}
	assertActiveFCLK(t, stats, 5, 1600)
	if got := c.Health(); got != "error" {
		t.Fatalf("health = %q, want error while state 7 is not active", got)
	}
}

func TestFCLKStartupDelayAndRetry(t *testing.T) {
	fake := newFCLKFake(t, "auto", "0: 400Mhz *\n7: 2000Mhz\n")
	c, now := fclkTestController(t, fake, "fixed", intPointer(7))

	*now = now.Add(fclkStartupDelay - time.Second)
	c.Reconcile()
	assertNoFCLKWrites(t, fake)
	if stats := c.GetStats(); !stats.Pending {
		t.Errorf("pending = false before startup delay, stats %+v", stats)
	}

	fake.failOn[2] = errors.New("early boot rejection")
	*now = now.Add(time.Second)
	c.Reconcile()
	assertFCLKWriteOrder(t, fake,
		fclkPerfFile+"=manual",
		fclkDPMFile+"=7",
		fclkPerfFile+"=auto",
	)
	if stats := c.GetStats(); stats.LastError == "" || stats.Pending {
		t.Errorf("failed startup apply stats = %+v", stats)
	}

	fake.writes = nil
	fake.failOn = map[int]error{}
	*now = now.Add(5 * time.Second)
	c.Reconcile()
	assertFCLKWriteOrder(t, fake, fclkPerfFile+"=manual", fclkDPMFile+"=7")
	stats := c.GetStats()
	if stats.LastError != "" || stats.Pending || stats.ConfiguredMode != "fixed" {
		t.Errorf("retry stats = %+v", stats)
	}
	assertActiveFCLK(t, stats, 7, 2000)
}

func TestFCLKAutoStartupDoesNoWrites(t *testing.T) {
	fake := newFCLKFake(t, "manual", "0: 400Mhz *\n7: 2000Mhz\n")
	c, now := fclkTestController(t, fake, "auto", nil)

	*now = now.Add(fclkStartupDelay + time.Minute)
	c.Reconcile()
	assertNoFCLKWrites(t, fake)
	if stats := c.GetStats(); stats.ConfiguredMode != "auto" || stats.LastError != "" {
		t.Errorf("stats = %+v", stats)
	}
}

func TestFCLKUnsupportedAndHealth(t *testing.T) {
	c := newFCLKController(t.TempDir(), "auto", nil)
	c.Reconcile()
	stats := c.GetStats()
	if stats.Supported || stats.LastError != "" {
		t.Errorf("auto unsupported stats = %+v", stats)
	}
	if got := c.Health(); got != "unsupported" {
		t.Errorf("auto unsupported health = %q, want unsupported", got)
	}

	base := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	pinned := newFCLKController(t.TempDir(), "fixed", intPointer(0))
	pinned.startedAt = base
	pinned.now = func() time.Time { return base }
	pinned.Reconcile()
	if got := pinned.Health(); got != "waiting" {
		t.Errorf("pinned pending health = %q, want waiting", got)
	}
	now := base.Add(fclkStartupDelay + time.Second)
	pinned.now = func() time.Time { return now }
	pinned.Reconcile()
	if got := pinned.Health(); got != "error" {
		t.Errorf("pinned unsupported health = %q, want error", got)
	}
	if pinned.GetStats().LastError == "" {
		t.Error("pinned unsupported error must be reported")
	}
}

func TestFCLKMissingFixedIndexAtReconcileIsNeverSubstituted(t *testing.T) {
	fake := newFCLKFake(t, "auto", "0: 400Mhz *\n1: 800Mhz\n")
	c, now := fclkTestController(t, fake, "fixed", intPointer(7))
	*now = now.Add(fclkStartupDelay)

	c.Reconcile()
	assertNoFCLKWrites(t, fake)
	stats := c.GetStats()
	if !strings.Contains(stats.LastError, "state 7 is not available") {
		t.Fatalf("last error = %q, want missing state 7", stats.LastError)
	}
	if stats.ConfiguredMode != "fixed" || stats.ConfiguredIndex == nil || *stats.ConfiguredIndex != 7 {
		t.Fatalf("configuration was substituted: %+v", stats)
	}
	if got := c.Health(); got != "error" {
		t.Fatalf("health = %q, want error", got)
	}
}

func TestFCLKFailedRestoreStaysRetryingUntilConfirmed(t *testing.T) {
	fake := newFCLKFake(t, "auto", "0: 400Mhz *\n7: 2000Mhz\n")
	fake.failOn[2] = errors.New("index rejected")
	fake.failOn[3] = errors.New("restore rejected")
	c, now := fclkTestController(t, fake, "auto", nil)

	if err := c.SetMode("fixed", intPointer(7)); err == nil {
		t.Fatal("SetMode succeeded")
	}
	stats := c.GetStats()
	if !stats.Retrying || stats.LastError == "" || stats.ConfiguredMode != "auto" {
		t.Fatalf("failed restore stats = %+v", stats)
	}
	if got := c.Health(); got != "error" {
		t.Fatalf("health = %q, want error after failed restore", got)
	}

	// A rollback to auto can fail too; it must remain pending instead of
	// reporting healthy while the GPU is still manual.
	fake.failOn[4] = errors.New("auto rejected")
	if err := c.SetModeRetry("auto", nil); err == nil {
		t.Fatal("rollback SetModeRetry succeeded despite write failure")
	}
	if got := c.Health(); got != "error" {
		t.Fatalf("health = %q, want error after failed rollback", got)
	}

	fake.failOn = map[int]error{}
	*now = now.Add(fclkStartupDelay)
	c.Reconcile()
	stats = c.GetStats()
	if stats.Retrying || stats.LastError != "" || stats.ConfiguredMode != "auto" {
		t.Fatalf("recovered stats = %+v", stats)
	}
	if stats.PerformanceLevel != "auto" {
		t.Fatalf("performance level = %q, want auto", stats.PerformanceLevel)
	}
	if got := c.Health(); got != "auto" {
		t.Fatalf("health = %q, want auto", got)
	}
}

func TestFCLKRestoreVerificationDetectsIgnoredWrite(t *testing.T) {
	fake := newFCLKFake(t, "auto", "0: 400Mhz *\n7: 2000Mhz\n")
	fake.failOn[2] = errors.New("index rejected")
	fake.ignoreOn[3] = true // accepted restore-to-auto write is a firmware no-op
	c, _ := fclkTestController(t, fake, "auto", nil)

	if err := c.SetMode("fixed", intPointer(7)); err == nil {
		t.Fatal("SetMode succeeded")
	}
	stats := c.GetStats()
	if !stats.Retrying || !strings.Contains(stats.LastError, "restore was not applied") {
		t.Fatalf("stats = %+v, want restore verification error", stats)
	}
	if stats.PerformanceLevel != "manual" {
		t.Fatalf("performance level = %q, want observed manual", stats.PerformanceLevel)
	}
}

func TestFCLKAutoVerificationFailureRestoresAndRetries(t *testing.T) {
	fake := newFCLKFake(t, "manual", "0: 400Mhz\n5: 1600Mhz *\n")
	fake.ignoreOn[1] = true // auto write is ignored by firmware
	c, _ := fclkTestController(t, fake, "fixed", intPointer(5))

	if err := c.SetModeRetry("auto", nil); err == nil {
		t.Fatal("SetModeRetry auto succeeded without verification")
	}
	stats := c.GetStats()
	if stats.ConfiguredMode != "fixed" || !stats.Retrying || stats.PerformanceLevel != "manual" {
		t.Fatalf("stats after failed auto = %+v", stats)
	}
	assertActiveFCLK(t, stats, 5, 1600)
	if got := c.Health(); got != "error" {
		t.Fatalf("health = %q, want error", got)
	}

	c.Reconcile()
	stats = c.GetStats()
	if stats.ConfiguredMode != "auto" || stats.Retrying || stats.LastError != "" {
		t.Fatalf("recovered stats = %+v", stats)
	}
	if stats.PerformanceLevel != "auto" {
		t.Fatalf("performance level = %q, want auto", stats.PerformanceLevel)
	}
}

func TestFCLKForwardFailureKeepsUnsatisfiedPendingTarget(t *testing.T) {
	fake := newFCLKFake(t, "manual", "0: 400Mhz\n3: 1600Mhz *\n7: 2000Mhz\n")
	c, now := fclkTestController(t, fake, "auto", nil)

	// A failed rollback to auto leaves the configured target pending while the
	// verified restore keeps the external manual/3 state.
	fake.failOn[1] = errors.New("auto rejected")
	if err := c.SetModeRetry("auto", nil); err == nil {
		t.Fatal("SetModeRetry auto succeeded")
	}
	if !c.Retrying() {
		t.Fatal("failed rollback to auto was not left pending")
	}

	fake.failOn = map[int]error{}
	fake.writes = nil
	fake.failOn[1] = errors.New("highest rejected")
	if err := c.SetMode("highest", nil); err == nil {
		t.Fatal("SetMode highest succeeded")
	}
	if !c.Retrying() {
		t.Fatal("second failed request discarded the unsatisfied pending auto target")
	}
	stats := c.GetStats()
	if stats.ConfiguredMode != "auto" || stats.PerformanceLevel != "manual" {
		t.Fatalf("stats = %+v", stats)
	}
	assertActiveFCLK(t, stats, 3, 1600)

	fake.failOn = map[int]error{}
	*now = now.Add(fclkStartupDelay)
	c.Reconcile()
	stats = c.GetStats()
	if stats.Retrying || stats.LastError != "" || stats.PerformanceLevel != "auto" {
		t.Fatalf("pending auto was not recovered: %+v", stats)
	}
}

func TestResolveFCLKTargetRejectsEmptyHighest(t *testing.T) {
	if _, err := resolveFCLKTarget(fclkSnapshot{}, "highest", nil); err == nil {
		t.Fatal("resolveFCLKTarget accepted an empty FCLK table")
	}
}

func TestFCLKPendingConfiguredTargetRespectsStartupDelay(t *testing.T) {
	fake := newFCLKFake(t, "auto", "0: 400Mhz *\n7: 2000Mhz\n")
	c, now := fclkTestController(t, fake, "fixed", intPointer(7))

	fake.failOn[1] = errors.New("manual rejected")
	fake.failOn[2] = errors.New("restore rejected")
	if err := c.SetModeRetry("fixed", intPointer(7)); err == nil {
		t.Fatal("SetModeRetry succeeded")
	}
	fake.failOn = map[int]error{}
	fake.writes = nil

	*now = now.Add(fclkStartupDelay - time.Second)
	c.Reconcile()
	assertNoFCLKWrites(t, fake)
	if !c.Retrying() {
		t.Fatal("pending retry was cleared during startup delay")
	}

	*now = now.Add(time.Second)
	c.Reconcile()
	assertFCLKWriteOrder(t, fake, fclkPerfFile+"=manual", fclkDPMFile+"=7")
	if c.Retrying() || c.GetStats().LastError != "" {
		t.Fatalf("pending target not applied after delay: %+v", c.GetStats())
	}
}

func TestFCLKConcurrentOperations(t *testing.T) {
	fake := newFCLKFake(t, "auto", "0: 400Mhz *\n1: 800Mhz\n2: 1200Mhz\n7: 2000Mhz\n")
	c, _ := fclkTestController(t, fake, "auto", nil)
	errs := make(chan error, 64)
	var wg sync.WaitGroup

	for worker := 0; worker < 4; worker++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 15; i++ {
				if err := c.SetMode("highest", nil); err != nil {
					errs <- err
				}
				if err := c.SetMode("fixed", intPointer((id+i)%3)); err != nil {
					errs <- err
				}
				c.Reconcile()
				_ = c.GetStats()
				_, _ = c.Selection()
				_ = c.Health()
				if err := c.SetMode("auto", nil); err != nil {
					errs <- err
				}
			}
		}(worker)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent operation failed: %v", err)
	}
}

func TestMonitorFCLKWrappersRefreshStatusImmediately(t *testing.T) {
	fake := newFCLKFake(t, "auto", "0: 400Mhz *\n7: 2000Mhz\n")
	c, _ := fclkTestController(t, fake, "auto", nil)
	m := &Monitor{fclk: c, stats: Stats{FCLK: c.GetStats()}}

	if err := m.SetFCLKMode("highest", nil); err != nil {
		t.Fatalf("SetFCLKMode: %v", err)
	}
	stats := m.GetStats()
	if stats.FCLK.ConfiguredMode != "highest" || stats.FCLK.PerformanceLevel != "manual" {
		t.Fatalf("cached stats = %+v", stats.FCLK)
	}
	mode, index := m.FCLKSelection()
	if mode != "highest" || index != nil {
		t.Fatalf("selection = %q/%v", mode, index)
	}
	if got := m.FCLKHealth(); got != "highest" {
		t.Fatalf("health = %q, want highest", got)
	}

	if err := m.SetFCLKMode("fixed", intPointer(9)); err == nil {
		t.Fatal("SetFCLKMode accepted missing state 9")
	}
	stats = m.GetStats()
	if stats.FCLK.LastError == "" {
		t.Fatal("failure was not copied into cached stats immediately")
	}
	if got := m.FCLKHealth(); got != "error" {
		t.Fatalf("health = %q, want error", got)
	}
	if m.FCLKRetrying() {
		t.Fatal("resolution error must not leave a pending hardware retry")
	}
}

func TestFCLKStoreRollbackSkipsVerifiedExternalState(t *testing.T) {
	fake := newFCLKFake(t, "manual", "0: 400Mhz\n3: 1600Mhz *\n7: 2000Mhz\n")
	c, _ := fclkTestController(t, fake, "auto", nil)
	m := &Monitor{fclk: c, stats: Stats{FCLK: c.GetStats()}}
	cfg := config.DefaultConfig()
	cfg.GPU.Enabled = true
	cfg.GPU.FCLKMode = "auto"
	store := config.NewStore(filepath.Join(t.TempDir(), "config.json"), cfg)

	matches := func(mode string, index *int, target config.GPUConfig) bool {
		if mode != target.GetFCLKMode() {
			return false
		}
		if mode != "fixed" {
			return true
		}
		return index != nil && target.FCLKIndex != nil && *index == *target.FCLKIndex
	}
	apply := func(target config.GPUConfig, rollback bool) error {
		mode, index := m.FCLKSelection()
		if rollback {
			if !m.FCLKRetrying() && matches(mode, index, target) {
				return nil
			}
			return m.SetFCLKModeRetry(target.GetFCLKMode(), target.FCLKIndex)
		}
		if !matches(mode, index, target) {
			return m.SetFCLKMode(target.GetFCLKMode(), target.FCLKIndex)
		}
		return nil
	}
	store.SetApply(func(_, updated config.Config) error {
		return apply(updated.GPU, false)
	})
	store.SetRollback(func(_, target config.Config) error {
		return apply(target.GPU, true)
	})

	fake.failOn[1] = errors.New("index rejected")
	if _, _, err := store.Update(json.RawMessage(`{"gpu":{"fclk_mode":"highest"}}`)); err == nil {
		t.Fatal("Update succeeded despite rejected index write")
	}

	perf, err := os.ReadFile(filepath.Join(fake.device, fclkPerfFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(perf)) != "manual" {
		t.Fatalf("performance level = %q, want external manual preserved", strings.TrimSpace(string(perf)))
	}
	snap, err := readFCLKSnapshot(fake.device)
	if err != nil {
		t.Fatal(err)
	}
	if snap.activeIndex == nil || *snap.activeIndex != 3 {
		t.Fatalf("active state = %v, want restored external state 3", snap.activeIndex)
	}
	mode, index := m.FCLKSelection()
	if mode != "auto" || index != nil || m.FCLKRetrying() {
		t.Fatalf("controller selection = %q/%v retrying=%v, want verified auto", mode, index, m.FCLKRetrying())
	}
	if got := store.View().GPU.GetFCLKMode(); got != "auto" {
		t.Fatalf("stored mode = %q, want auto", got)
	}
}

func TestFCLKStatsJSONIncludesStateDetails(t *testing.T) {
	fake := newFCLKFake(t, "auto", "0: 400Mhz *\n7: 2000Mhz\n")
	c, _ := fclkTestController(t, fake, "auto", nil)
	c.Reconcile()
	stats := c.GetStats()
	if !stats.Supported || len(stats.States) != 2 || stats.PerformanceLevel != "auto" {
		t.Fatalf("stats = %+v", stats)
	}
	assertActiveFCLK(t, stats, 0, 400)
}
