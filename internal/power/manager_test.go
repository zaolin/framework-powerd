package power

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTestPowerManager(t *testing.T) *PowerManager {
	t.Helper()
	pm := NewPowerManager()
	pm.SetSysfsRoot(t.TempDir())
	return pm
}

// TestValidateTools_AllPresent verifies ValidateTools returns nil when all
// required tools are available.
func TestValidateTools_AllPresent(t *testing.T) {
	orig := CommandRunner()
	t.Cleanup(func() { SetCommandRunner(orig) })

	SetCommandRunner(&fakeRunner{
		available: map[string]bool{"powerprofilesctl": true, "scxctl": true, "iw": true},
	})

	pm := newTestPowerManager(t)
	if err := pm.ValidateTools(); err != nil {
		t.Errorf("ValidateTools() error = %v, want nil", err)
	}
}

// TestValidateTools_MissingRequired verifies ValidateTools returns an error
// when a required tool is missing.
func TestValidateTools_MissingRequired(t *testing.T) {
	orig := CommandRunner()
	t.Cleanup(func() { SetCommandRunner(orig) })

	SetCommandRunner(&fakeRunner{
		available: map[string]bool{"powerprofilesctl": false},
	})

	pm := newTestPowerManager(t)
	err := pm.ValidateTools()
	if err == nil {
		t.Fatal("ValidateTools() expected error for missing powerprofilesctl, got nil")
	}
}

// TestSetStateAndGetStatus verifies SetState populates fields and GetStatus
// returns them correctly, including secondsUntilIdle from the idle monitor.
func TestSetStateAndGetStatus(t *testing.T) {
	pm := newTestPowerManager(t)
	pm.SetState(true, false, true, 1234, true)

	status := pm.GetStatus()
	if !status.IsIdle {
		t.Error("IsIdle = false, want true")
	}
	if status.IsRemotePlay {
		t.Error("IsRemotePlay = true, want false")
	}
	if !status.IsGameRunning {
		t.Error("IsGameRunning = false, want true")
	}
	if status.GamePID != 1234 {
		t.Errorf("GamePID = %d, want 1234", status.GamePID)
	}
	if !status.IsGamePaused {
		t.Error("IsGamePaused = false, want true")
	}
}

// TestGetStatus_SecondsUntilIdle verifies GetStatus returns secondsUntilIdle
// from the injected idle monitor.
func TestGetStatus_SecondsUntilIdle(t *testing.T) {
	pm := newTestPowerManager(t)
	pm.SetIdleMonitor(&mockIdleMonitor{remaining: 42 * time.Second})

	status := pm.GetStatus()
	if status.SecondsUntilIdle != 42 {
		t.Errorf("SecondsUntilIdle = %v, want 42", status.SecondsUntilIdle)
	}
}

// TestGetStatus_NoIdleMonitor verifies GetStatus returns 0 secondsUntilIdle
// when no idle monitor is set.
func TestGetStatus_NoIdleMonitor(t *testing.T) {
	pm := newTestPowerManager(t)
	status := pm.GetStatus()
	if status.SecondsUntilIdle != 0 {
		t.Errorf("SecondsUntilIdle = %v, want 0 (no idle monitor)", status.SecondsUntilIdle)
	}
}

// TestGetCurrentMode verifies GetCurrentMode returns the committed mode.
func TestGetCurrentMode(t *testing.T) {
	orig := CommandRunner()
	t.Cleanup(func() { SetCommandRunner(orig) })
	SetCommandRunner(&fakeRunner{available: map[string]bool{"powerprofilesctl": true}})

	pm := newTestPowerManager(t)
	if got := pm.GetCurrentMode(); got != "" {
		t.Errorf("initial mode = %q, want empty", got)
	}
	if err := pm.SetPerformance("test"); err != nil {
		t.Fatalf("SetPerformance error: %v", err)
	}
	// The selected platform profile is reported as the external mode, independently
	// of the internal tunable gate.
	if got := pm.GetCurrentMode(); got != "performance" {
		t.Errorf("mode after SetPerformance = %q, want performance", got)
	}
}

// TestCurrentTunableState verifies CurrentTunableState exposes the internal
// performance/powersave gate while GetCurrentMode reports the selected platform
// profile. Peripheral estimation depends on this distinction.
func TestCurrentTunableState(t *testing.T) {
	orig := CommandRunner()
	t.Cleanup(func() { SetCommandRunner(orig) })
	SetCommandRunner(&fakeRunner{available: map[string]bool{"powerprofilesctl": true}})

	pm := newTestPowerManager(t)
	if got := pm.CurrentTunableState(); got != "" {
		t.Errorf("initial tunable state = %q, want empty", got)
	}
	if err := pm.SetPerformance("test"); err != nil {
		t.Fatalf("SetPerformance error: %v", err)
	}
	if got := pm.CurrentTunableState(); got != "performance" {
		t.Errorf("tunable state after SetPerformance = %q, want performance", got)
	}
	if got := pm.GetCurrentMode(); got != "performance" {
		t.Errorf("reported mode = %q, want performance", got)
	}
	if err := pm.SetPowersave("test"); err != nil {
		t.Fatalf("SetPowersave error: %v", err)
	}
	if got := pm.CurrentTunableState(); got != "powersave" {
		t.Errorf("tunable state after SetPowersave = %q, want powersave", got)
	}
	if got := pm.GetCurrentMode(); got != "performance" {
		t.Errorf("reported mode = %q, want performance", got)
	}
}

// TestSetPerformance_HappyPath verifies SetPerformance commits the mode after
// the primary command succeeds and applies the selected platform profile via
// powerprofilesctl.
func TestSetPerformance_HappyPath(t *testing.T) {
	orig := CommandRunner()
	t.Cleanup(func() { SetCommandRunner(orig) })
	runner := &fakeRunner{available: map[string]bool{"powerprofilesctl": true, "scxctl": true}}
	SetCommandRunner(runner)

	pm := newTestPowerManager(t)
	if err := pm.SetPerformance("test"); err != nil {
		t.Fatalf("SetPerformance error: %v", err)
	}
	if pm.GetCurrentMode() != "performance" {
		t.Errorf("mode = %q, want performance", pm.GetCurrentMode())
	}
	if !contains(runner.calls, "powerprofilesctl set performance") {
		t.Errorf("expected powerprofilesctl set performance, calls: %v", runner.calls)
	}
}

// TestSetPowersave_HappyPath verifies SetPowersave commits the mode after
// the primary command succeeds and applies the selected platform profile via
// powerprofilesctl.
func TestSetPowersave_HappyPath(t *testing.T) {
	orig := CommandRunner()
	t.Cleanup(func() { SetCommandRunner(orig) })
	runner := &fakeRunner{available: map[string]bool{"powerprofilesctl": true, "iw": true}}
	SetCommandRunner(runner)

	pm := newTestPowerManager(t)
	if err := pm.SetPowersave("test"); err != nil {
		t.Fatalf("SetPowersave error: %v", err)
	}
	if pm.GetCurrentMode() != "performance" {
		t.Errorf("mode = %q, want performance", pm.GetCurrentMode())
	}
	if !contains(runner.calls, "powerprofilesctl set performance") {
		t.Errorf("expected powerprofilesctl set performance, calls: %v", runner.calls)
	}
}

// TestSetPowersave_NoSchedulerSwitch verifies idle transitions no longer flip
// the scx scheduler — gaming mode stays pinned from the last active transition.
func TestSetPowersave_NoSchedulerSwitch(t *testing.T) {
	orig := CommandRunner()
	t.Cleanup(func() { SetCommandRunner(orig) })
	runner := &fakeRunner{available: map[string]bool{"powerprofilesctl": true, "scxctl": true}}
	SetCommandRunner(runner)

	pm := newTestPowerManager(t)
	if err := pm.SetPowersave("test"); err != nil {
		t.Fatalf("SetPowersave error: %v", err)
	}
	for _, call := range runner.calls {
		if strings.HasPrefix(call, "scxctl") {
			t.Errorf("SetPowersave must not touch scxctl, saw: %s", call)
		}
	}
}

// TestSetPerformance_PinsSchedulerGaming verifies SetPerformance pins scx_lavd
// to gaming mode (once, on the active transition).
func TestSetPerformance_PinsSchedulerGaming(t *testing.T) {
	orig := CommandRunner()
	t.Cleanup(func() { SetCommandRunner(orig) })
	runner := &fakeRunner{available: map[string]bool{"powerprofilesctl": true, "scxctl": true}}
	SetCommandRunner(runner)

	pm := newTestPowerManager(t)
	if err := pm.SetPerformance("test"); err != nil {
		t.Fatalf("SetPerformance error: %v", err)
	}
	if !contains(runner.calls, "scxctl switch --sched scx_lavd --mode gaming") {
		t.Errorf("expected scxctl gaming pin, calls: %v", runner.calls)
	}
}

// TestSetDefaultActive_PinsScheduler verifies SetDefaultActive (startup path)
// pins the scheduler to gaming mode.
func TestSetDefaultActive_PinsScheduler(t *testing.T) {
	orig := CommandRunner()
	t.Cleanup(func() { SetCommandRunner(orig) })
	runner := &fakeRunner{available: map[string]bool{"powerprofilesctl": true, "scxctl": true}}
	SetCommandRunner(runner)

	pm := newTestPowerManager(t)
	if err := pm.SetDefaultActive(); err != nil {
		t.Fatalf("SetDefaultActive error: %v", err)
	}
	if !contains(runner.calls, "scxctl switch --sched scx_lavd --mode gaming") {
		t.Errorf("expected scxctl gaming pin on startup, calls: %v", runner.calls)
	}
}

// TestSetPerformance_AlreadyInMode verifies SetPerformance is a no-op when
// already in performance mode.
func TestSetPerformance_AlreadyInMode(t *testing.T) {
	orig := CommandRunner()
	t.Cleanup(func() { SetCommandRunner(orig) })

	callCount := 0
	SetCommandRunner(&countingRunner{available: map[string]bool{"powerprofilesctl": true}, calls: &callCount})

	pm := newTestPowerManager(t)
	_ = pm.SetPerformance("first")
	callCount = 0 // reset after setup
	_ = pm.SetPerformance("second")
	if callCount > 0 {
		t.Errorf("SetPerformance called runCommand %d times when already in mode, want 0", callCount)
	}
}

// TestTriggerActivity verifies TriggerActivity calls ResetActivity on the
// idle monitor.
func TestTriggerActivity(t *testing.T) {
	pm := newTestPowerManager(t)
	mock := &mockIdleMonitor{}
	pm.SetIdleMonitor(mock)

	pm.TriggerActivity()

	if mock.resetCount != 1 {
		t.Errorf("ResetActivity called %d times, want 1", mock.resetCount)
	}
}

// TestTriggerActivity_NoIdleMonitor verifies TriggerActivity does not panic
// when no idle monitor is set.
func TestTriggerActivity_NoIdleMonitor(t *testing.T) {
	pm := newTestPowerManager(t)
	pm.TriggerActivity() // should not panic
}

// --- Helpers -----

// fakeRunner is an injectable execRunner for tests. It never shells out.
type fakeRunner struct {
	available map[string]bool
	runErr    error
	calls     []string // recorded "name args..." invocations
}

func (f *fakeRunner) Run(name string, args ...string) error {
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	if f.runErr != nil {
		return f.runErr
	}
	return nil
}
func (f *fakeRunner) LookPath(name string) bool { return f.available[name] }

type mockIdleMonitor struct {
	remaining  time.Duration
	resetCount int
}

func (m *mockIdleMonitor) GetTimeUntilIdle() time.Duration { return m.remaining }
func (m *mockIdleMonitor) ResetActivity()                  { m.resetCount++ }

type countingRunner struct {
	available map[string]bool
	calls     *int
}

func (c *countingRunner) Run(name string, args ...string) error {
	*c.calls++
	return nil
}
func (c *countingRunner) LookPath(name string) bool { return c.available[name] }

// contains reports whether any recorded call equals want.
func contains(calls []string, want string) bool {
	for _, c := range calls {
		if c == want {
			return true
		}
	}
	return false
}

// TestGetNetworkDeviceStatusFromDir verifies T2: the function reads interface
// power-control status from a temp-dir mock of /sys/class/net.
func TestGetNetworkDeviceStatusFromDir(t *testing.T) {
	netDir := t.TempDir()

	// Create a real interface with device/power/control = "on"
	wlanPath := filepath.Join(netDir, "wlan0", "device", "power")
	os.MkdirAll(wlanPath, 0755)
	os.WriteFile(filepath.Join(wlanPath, "control"), []byte("on"), 0644)

	// Create a virtual interface (no "device" symlink) — should be skipped
	os.MkdirAll(filepath.Join(netDir, "virbr0"), 0755)

	// Create loopback — should be skipped
	os.MkdirAll(filepath.Join(netDir, "lo"), 0755)

	statuses := getNetworkDeviceStatusFromDir(netDir)
	if len(statuses) != 1 {
		t.Fatalf("expected 1 status (wlan0 only), got %d: %+v", len(statuses), statuses)
	}
	if statuses[0].Interface != "wlan0" {
		t.Errorf("interface = %q, want wlan0", statuses[0].Interface)
	}
	if statuses[0].PowerControl != "on" {
		t.Errorf("power_control = %q, want on", statuses[0].PowerControl)
	}
}

// TestGetNetworkDeviceStatusFromDir_Empty verifies an empty directory returns
// no statuses.
func TestGetNetworkDeviceStatusFromDir_Empty(t *testing.T) {
	netDir := t.TempDir()
	statuses := getNetworkDeviceStatusFromDir(netDir)
	if len(statuses) != 0 {
		t.Errorf("expected 0 statuses for empty dir, got %d", len(statuses))
	}
}

// TestGetStatus_ModeReporting verifies that GetStatus reports the selected platform
// profile ("performance") and exposes the internal tunable gate separately.
func TestGetStatus_ModeReporting(t *testing.T) {
	orig := CommandRunner()
	t.Cleanup(func() { SetCommandRunner(orig) })
	SetCommandRunner(&fakeRunner{available: map[string]bool{"powerprofilesctl": true}})

	pm := newTestPowerManager(t)
	status := pm.GetStatus()
	if status.Mode != "performance" || status.TunableMode != "" {
		t.Errorf("initial mode = %q/%q, want performance/empty", status.Mode, status.TunableMode)
	}

	if err := pm.SetPerformance("test"); err != nil {
		t.Fatalf("SetPerformance: %v", err)
	}
	status = pm.GetStatus()
	if status.Mode != "performance" {
		t.Errorf("mode = %q, want performance", status.Mode)
	}
	if status.TunableMode != "performance" {
		t.Errorf("tunable_mode = %q, want performance", status.TunableMode)
	}

	if err := pm.SetPowersave("test"); err != nil {
		t.Fatalf("SetPowersave: %v", err)
	}
	status = pm.GetStatus()
	if status.Mode != "performance" {
		t.Errorf("mode = %q, want performance", status.Mode)
	}
	if status.TunableMode != "powersave" {
		t.Errorf("tunable_mode = %q, want powersave", status.TunableMode)
	}
}

func TestRealExecRunnerTimeout(t *testing.T) {
	orig := commandTimeout
	commandTimeout = 50 * time.Millisecond
	t.Cleanup(func() { commandTimeout = orig })

	err := (realExecRunner{}).Run("sleep", "5")
	if err == nil {
		t.Fatal("Run() error = nil, want timeout")
	}
	if !strings.Contains(err.Error(), "timed out") {
		t.Errorf("Run() error = %q, want a timeout", err)
	}
}

func TestDisableNetworkPowerSaveUsesCommandRunner(t *testing.T) {
	orig := CommandRunner()
	t.Cleanup(func() { SetCommandRunner(orig) })
	runner := &fakeRunner{available: map[string]bool{"iw": true}}
	SetCommandRunner(runner)

	root := t.TempDir()
	lo := filepath.Join(root, "lo")
	if err := os.MkdirAll(lo, 0o755); err != nil {
		t.Fatal(err)
	}
	iface := filepath.Join(root, "wlan0")
	controlDir := filepath.Join(iface, "device", "power")
	if err := os.MkdirAll(controlDir, 0o755); err != nil {
		t.Fatal(err)
	}
	control := filepath.Join(controlDir, "control")
	if err := os.WriteFile(control, []byte("auto"), 0o644); err != nil {
		t.Fatal(err)
	}

	pm := newTestPowerManager(t)
	pm.disableNetworkPowerSave(root)

	if !contains(runner.calls, "iw dev wlan0 set power_save off") {
		t.Errorf("iw was not routed through the command runner: %v", runner.calls)
	}
	data, err := os.ReadFile(control)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "on" {
		t.Errorf("power/control = %q, want on", data)
	}
}

func writeSysfsFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readSysfsFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func setupPowerSysfs(t *testing.T, pm *PowerManager) {
	t.Helper()
	writeSysfsFile(t, pm.sysfsPath("bus/usb/devices/1-1/power/control"), "on")
	writeSysfsFile(t, pm.sysfsPath("module/snd_hda_intel/parameters/power_save"), "0")
	writeSysfsFile(t, pm.sysfsPath("module/snd_hda_intel/parameters/power_save_controller"), "N")
	writeSysfsFile(t, pm.sysfsPath("module/pcie_aspm/parameters/policy"), "default")
	writeSysfsFile(t, pm.sysfsPath("devices/system/cpu/cpu0/cpufreq/energy_performance_preference"), "powersave")
	writeSysfsFile(t, pm.sysfsPath("devices/system/cpu/cpu0/cpufreq/scaling_governor"), "performance")
}

func TestPlatformProfileDefaultsToPerformance(t *testing.T) {
	pm := newTestPowerManager(t)
	if got := pm.GetPlatformProfile(); got != "performance" {
		t.Errorf("platform profile = %q, want performance", got)
	}
	if got := pm.GetStatus().Mode; got != "performance" {
		t.Errorf("status mode = %q, want performance", got)
	}
}

func TestPlatformProfileOverride(t *testing.T) {
	orig := CommandRunner()
	t.Cleanup(func() { SetCommandRunner(orig) })
	runner := &fakeRunner{available: map[string]bool{"powerprofilesctl": true}}
	SetCommandRunner(runner)

	pm := newTestPowerManager(t)
	pm.SetPlatformProfile("balanced")
	if err := pm.SetPerformance("test"); err != nil {
		t.Fatal(err)
	}
	if got := pm.GetCurrentMode(); got != "balanced" {
		t.Errorf("mode = %q, want balanced", got)
	}
	if !contains(runner.calls, "powerprofilesctl set balanced") {
		t.Errorf("expected balanced platform profile, calls: %v", runner.calls)
	}
}

func TestSetPowersaveReplacesPowertop(t *testing.T) {
	orig := CommandRunner()
	t.Cleanup(func() { SetCommandRunner(orig) })
	runner := &fakeRunner{available: map[string]bool{"powerprofilesctl": true, "iw": true}}
	SetCommandRunner(runner)

	pm := newTestPowerManager(t)
	setupPowerSysfs(t, pm)
	writeSysfsFile(t, pm.sysfsPath("bus/usb/devices/2-1/power/control"), "on")
	// A USB-attached NIC must be put back to "on" after the global USB auto
	// pass. The device symlink mirrors sysfs class/net layout.
	nic := pm.sysfsPath("class/net/eth0")
	if err := os.MkdirAll(nic, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(pm.sysfsPath("bus/usb/devices/1-1"), filepath.Join(nic, "device")); err != nil {
		t.Fatal(err)
	}
	if err := pm.SetPowersave("test"); err != nil {
		t.Fatal(err)
	}

	if got := readSysfsFile(t, pm.sysfsPath("bus/usb/devices/1-1/power/control")); got != "on" {
		t.Errorf("USB NIC power/control = %q, want on", got)
	}
	if got := readSysfsFile(t, pm.sysfsPath("bus/usb/devices/2-1/power/control")); got != "auto" {
		t.Errorf("ordinary USB power/control = %q, want auto", got)
	}
	if got := readSysfsFile(t, pm.sysfsPath("module/snd_hda_intel/parameters/power_save")); got != "1" {
		t.Errorf("audio power_save = %q, want 1", got)
	}
	if got := readSysfsFile(t, pm.sysfsPath("module/snd_hda_intel/parameters/power_save_controller")); got != "Y" {
		t.Errorf("audio power_save_controller = %q, want Y", got)
	}
	if got := readSysfsFile(t, pm.sysfsPath("module/pcie_aspm/parameters/policy")); got != "powersupersave" {
		t.Errorf("ASPM = %q, want powersupersave", got)
	}
	if got := readSysfsFile(t, pm.sysfsPath("devices/system/cpu/cpu0/cpufreq/energy_performance_preference")); got != "balance_performance" {
		t.Errorf("EPP = %q, want balance_performance", got)
	}
	if got := readSysfsFile(t, pm.sysfsPath("devices/system/cpu/cpu0/cpufreq/scaling_governor")); got != "powersave" {
		t.Errorf("governor = %q, want powersave", got)
	}
	for _, call := range runner.calls {
		if strings.HasPrefix(call, "powertop") {
			t.Errorf("powertop must not be called: %v", runner.calls)
		}
	}
}

func TestSetPerformanceRestoresUSBAndAudio(t *testing.T) {
	orig := CommandRunner()
	t.Cleanup(func() { SetCommandRunner(orig) })
	runner := &fakeRunner{available: map[string]bool{"powerprofilesctl": true}}
	SetCommandRunner(runner)

	pm := newTestPowerManager(t)
	setupPowerSysfs(t, pm)
	writeSysfsFile(t, pm.sysfsPath("bus/usb/devices/1-1/power/control"), "auto")
	writeSysfsFile(t, pm.sysfsPath("module/snd_hda_intel/parameters/power_save"), "1")
	writeSysfsFile(t, pm.sysfsPath("module/snd_hda_intel/parameters/power_save_controller"), "Y")
	if err := pm.SetPerformance("test"); err != nil {
		t.Fatal(err)
	}

	if got := readSysfsFile(t, pm.sysfsPath("bus/usb/devices/1-1/power/control")); got != "on" {
		t.Errorf("USB power/control = %q, want on", got)
	}
	if got := readSysfsFile(t, pm.sysfsPath("module/snd_hda_intel/parameters/power_save")); got != "0" {
		t.Errorf("audio power_save = %q, want 0", got)
	}
	if got := readSysfsFile(t, pm.sysfsPath("module/snd_hda_intel/parameters/power_save_controller")); got != "N" {
		t.Errorf("audio power_save_controller = %q, want N", got)
	}
	if got := readSysfsFile(t, pm.sysfsPath("module/pcie_aspm/parameters/policy")); got != "performance" {
		t.Errorf("ASPM = %q, want performance", got)
	}
}

type orderingRunner struct {
	onPowerProfiles func()
}

func (r *orderingRunner) Run(name string, args ...string) error {
	if name == "powerprofilesctl" && r.onPowerProfiles != nil {
		r.onPowerProfiles()
	}
	return nil
}

func (r *orderingRunner) LookPath(name string) bool { return name == "powerprofilesctl" }

func TestPlatformProfileIsAppliedBeforeEPP(t *testing.T) {
	orig := CommandRunner()
	t.Cleanup(func() { SetCommandRunner(orig) })

	pm := newTestPowerManager(t)
	epp := pm.sysfsPath("devices/system/cpu/cpu0/cpufreq/energy_performance_preference")
	writeSysfsFile(t, epp, "powersave")
	SetCommandRunner(&orderingRunner{onPowerProfiles: func() {
		if got := readSysfsFile(t, epp); got != "powersave" {
			t.Errorf("EPP changed before powerprofilesctl: %q", got)
		}
	}})

	if err := pm.SetPerformance("test"); err != nil {
		t.Fatal(err)
	}
	if got := readSysfsFile(t, epp); got != "balance_performance" {
		t.Errorf("EPP = %q, want balance_performance", got)
	}
}

func TestSetPowersaveSurvivesUSBFailure(t *testing.T) {
	orig := CommandRunner()
	t.Cleanup(func() { SetCommandRunner(orig) })
	SetCommandRunner(&fakeRunner{available: map[string]bool{"powerprofilesctl": true}})

	pm := newTestPowerManager(t)
	setupPowerSysfs(t, pm)
	for _, path := range []string{
		pm.sysfsPath("bus/usb/devices/1-1/power/control"),
		pm.sysfsPath("module/snd_hda_intel/parameters/power_save"),
	} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	if err := pm.SetPowersave("test"); err != nil {
		t.Fatalf("a failed sysfs write must not fail the mode switch: %v", err)
	}
	if got := pm.CurrentTunableState(); got != "powersave" {
		t.Errorf("tunable mode = %q, want powersave", got)
	}
}
