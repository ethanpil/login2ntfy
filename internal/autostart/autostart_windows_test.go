package autostart

import (
	"strings"
	"testing"

	"golang.org/x/sys/windows/registry"
)

// These tests touch HKCU\...\Run with the real "login2ntfy" value. We snapshot
// any pre-existing value and restore it on exit so a developer's actual
// autostart entry isn't disturbed.
func snapshotAndRestore(t *testing.T) func() {
	t.Helper()
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		// Run key always exists, but be defensive.
		return func() {}
	}
	defer k.Close()
	v, _, err := k.GetStringValue(valueName)
	if err != nil {
		// No prior value.
		return func() {
			_ = Disable()
		}
	}
	return func() {
		k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
		if err != nil {
			return
		}
		defer k.Close()
		_ = k.SetStringValue(valueName, v)
	}
}

func TestEnableDisableRoundTrip(t *testing.T) {
	defer snapshotAndRestore(t)()

	if err := Enable(); err != nil {
		t.Fatalf("Enable: %v", err)
	}
	enabled, stale, err := IsEnabled()
	if err != nil {
		t.Fatalf("IsEnabled: %v", err)
	}
	if !enabled {
		t.Fatal("expected enabled = true")
	}
	if stale {
		t.Fatal("expected stale = false right after Enable")
	}

	if err := Disable(); err != nil {
		t.Fatalf("Disable: %v", err)
	}
	enabled, _, err = IsEnabled()
	if err != nil {
		t.Fatalf("IsEnabled after Disable: %v", err)
	}
	if enabled {
		t.Fatal("expected enabled = false after Disable")
	}
}

func TestDisableWhenMissing(t *testing.T) {
	defer snapshotAndRestore(t)()
	_ = Disable() // ensure starting clean
	if err := Disable(); err != nil {
		t.Fatalf("Disable on missing should be nil, got %v", err)
	}
}

func TestSelfHealStalePath(t *testing.T) {
	defer snapshotAndRestore(t)()

	// Plant a stale value pointing to a different path.
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		t.Fatalf("CreateKey: %v", err)
	}
	if err := k.SetStringValue(valueName, `"C:\Some\Old\Path\login2ntfy.exe"`); err != nil {
		t.Fatalf("SetStringValue: %v", err)
	}
	k.Close()

	enabled, stale, err := IsEnabled()
	if err != nil {
		t.Fatalf("IsEnabled: %v", err)
	}
	if !enabled || !stale {
		t.Fatalf("expected enabled=true stale=true, got enabled=%v stale=%v", enabled, stale)
	}
	if err := SyncToCurrentExe(); err != nil {
		t.Fatalf("SyncToCurrentExe: %v", err)
	}

	// Verify the new value matches the current exe.
	k2, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		t.Fatalf("OpenKey: %v", err)
	}
	defer k2.Close()
	v, _, err := k2.GetStringValue(valueName)
	if err != nil {
		t.Fatalf("GetStringValue: %v", err)
	}
	cur, err := currentExePath()
	if err != nil {
		t.Fatalf("currentExePath: %v", err)
	}
	if !strings.EqualFold(strings.Trim(v, `"`), cur) {
		t.Fatalf("registry value %q does not match exe %q", v, cur)
	}
}
