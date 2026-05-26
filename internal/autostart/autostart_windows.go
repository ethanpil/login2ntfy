package autostart

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"
)

const (
	runKey    = `Software\Microsoft\Windows\CurrentVersion\Run`
	valueName = "login2ntfy"
)

// currentExePath returns the canonical path to the running executable, used
// as the value written to the Run key.
func currentExePath() (string, error) {
	p, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		p = resolved
	}
	return p, nil
}

func quoted(p string) string {
	if strings.HasPrefix(p, `"`) && strings.HasSuffix(p, `"`) {
		return p
	}
	return `"` + p + `"`
}

// Enable writes the current executable's path to the HKCU Run key. Always
// overwrites — this self-heals when the user moves the .exe.
func Enable() error {
	p, err := currentExePath()
	if err != nil {
		return err
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetStringValue(valueName, quoted(p))
}

// Disable removes the Run-key entry. Missing entry is not an error.
func Disable() error {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		return err
	}
	defer k.Close()
	if err := k.DeleteValue(valueName); err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		return err
	}
	return nil
}

// IsEnabled reports whether the Run-key value exists. If it does and points
// to a different path than the current exe, the second return is true.
func IsEnabled() (enabled bool, staleTarget bool, err error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return false, false, nil
		}
		return false, false, err
	}
	defer k.Close()
	v, _, err := k.GetStringValue(valueName)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return false, false, nil
		}
		return false, false, err
	}
	enabled = true

	current, errExe := currentExePath()
	if errExe != nil {
		return enabled, false, nil
	}
	if !strings.EqualFold(strings.Trim(v, `"`), current) {
		staleTarget = true
	}
	return enabled, staleTarget, nil
}

// SyncToCurrentExe rewrites the Run-key value to the current exe path when
// the recorded path is stale. No-op when autostart is disabled or already
// points at the current path.
func SyncToCurrentExe() error {
	enabled, stale, err := IsEnabled()
	if err != nil {
		return err
	}
	if !enabled || !stale {
		return nil
	}
	return Enable()
}
