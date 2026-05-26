package config

import (
	"errors"

	"golang.org/x/sys/windows/registry"
)

const regPath = `Software\login2ntfy`

// Load reads settings from HKCU\Software\login2ntfy, returning defaults for any
// missing values. A non-existent key is not an error — first-run users get the
// default Settings.
func Load() (Settings, error) {
	return loadFrom(regPath)
}

// Save writes settings to HKCU\Software\login2ntfy, creating the key if
// needed. Credentials are encrypted with DPAPI before being written as
// REG_BINARY values.
func Save(s Settings) error {
	return saveTo(regPath, s)
}

func loadFrom(path string) (Settings, error) {
	s := Defaults()

	k, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return s, nil
		}
		return s, err
	}
	defer k.Close()

	s.Server = getString(k, "Server", s.Server)
	s.Topic = getString(k, "Topic", s.Topic)
	s.AuthMode = getString(k, "AuthMode", s.AuthMode)
	switch s.AuthMode {
	case AuthNone, AuthBasic, AuthToken:
	default:
		s.AuthMode = AuthNone
	}
	s.Username = getString(k, "Username", s.Username)

	if enc, ok := getBinary(k, "PasswordEnc"); ok {
		if plain, err := Unprotect(enc); err == nil {
			s.Password = string(plain)
		}
	}
	if enc, ok := getBinary(k, "TokenEnc"); ok {
		if plain, err := Unprotect(enc); err == nil {
			s.Token = string(plain)
		}
	}

	s.NotifyLogon = getBool(k, "NotifyLogon", s.NotifyLogon)
	s.NotifyUnlock = getBool(k, "NotifyUnlock", s.NotifyUnlock)
	s.NotifyRDP = getBool(k, "NotifyRDP", s.NotifyRDP)
	s.Autostart = getBool(k, "Autostart", s.Autostart)
	s.Priority = getInt(k, "Priority", s.Priority)
	if s.Priority < 1 || s.Priority > 5 {
		s.Priority = 3
	}
	s.CooldownMinutes = getInt(k, "CooldownMinutes", s.CooldownMinutes)
	if s.CooldownMinutes < 0 {
		s.CooldownMinutes = 0
	}

	s.LogonText = getString(k, "LogonText", s.LogonText)
	s.UnlockText = getString(k, "UnlockText", s.UnlockText)
	s.RDPText = getString(k, "RDPText", s.RDPText)
	s.IncludeEvent = getBool(k, "IncludeEvent", s.IncludeEvent)
	s.IncludeUser = getBool(k, "IncludeUser", s.IncludeUser)
	s.IncludeHost = getBool(k, "IncludeHost", s.IncludeHost)
	s.IncludeTime = getBool(k, "IncludeTime", s.IncludeTime)
	s.IncludeRemote = getBool(k, "IncludeRemote", s.IncludeRemote)

	return s, nil
}

func saveTo(path string, s Settings) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()

	if err := k.SetStringValue("Server", s.Server); err != nil {
		return err
	}
	if err := k.SetStringValue("Topic", s.Topic); err != nil {
		return err
	}
	if err := k.SetStringValue("AuthMode", s.AuthMode); err != nil {
		return err
	}
	if err := k.SetStringValue("Username", s.Username); err != nil {
		return err
	}

	if s.Password != "" {
		enc, err := Protect([]byte(s.Password))
		if err != nil {
			return err
		}
		if err := k.SetBinaryValue("PasswordEnc", enc); err != nil {
			return err
		}
	} else {
		_ = k.DeleteValue("PasswordEnc")
	}

	if s.Token != "" {
		enc, err := Protect([]byte(s.Token))
		if err != nil {
			return err
		}
		if err := k.SetBinaryValue("TokenEnc", enc); err != nil {
			return err
		}
	} else {
		_ = k.DeleteValue("TokenEnc")
	}

	if err := setBool(k, "NotifyLogon", s.NotifyLogon); err != nil {
		return err
	}
	if err := setBool(k, "NotifyUnlock", s.NotifyUnlock); err != nil {
		return err
	}
	if err := setBool(k, "NotifyRDP", s.NotifyRDP); err != nil {
		return err
	}
	if err := setBool(k, "Autostart", s.Autostart); err != nil {
		return err
	}
	if err := k.SetDWordValue("Priority", uint32(s.Priority)); err != nil {
		return err
	}
	if err := k.SetDWordValue("CooldownMinutes", uint32(s.CooldownMinutes)); err != nil {
		return err
	}

	if err := k.SetStringValue("LogonText", s.LogonText); err != nil {
		return err
	}
	if err := k.SetStringValue("UnlockText", s.UnlockText); err != nil {
		return err
	}
	if err := k.SetStringValue("RDPText", s.RDPText); err != nil {
		return err
	}
	if err := setBool(k, "IncludeEvent", s.IncludeEvent); err != nil {
		return err
	}
	if err := setBool(k, "IncludeUser", s.IncludeUser); err != nil {
		return err
	}
	if err := setBool(k, "IncludeHost", s.IncludeHost); err != nil {
		return err
	}
	if err := setBool(k, "IncludeTime", s.IncludeTime); err != nil {
		return err
	}
	if err := setBool(k, "IncludeRemote", s.IncludeRemote); err != nil {
		return err
	}
	return nil
}

func getString(k registry.Key, name, def string) string {
	v, _, err := k.GetStringValue(name)
	if err != nil {
		return def
	}
	return v
}

func getBinary(k registry.Key, name string) ([]byte, bool) {
	v, _, err := k.GetBinaryValue(name)
	if err != nil {
		return nil, false
	}
	return v, true
}

func getBool(k registry.Key, name string, def bool) bool {
	v, _, err := k.GetIntegerValue(name)
	if err != nil {
		return def
	}
	return v != 0
}

func getInt(k registry.Key, name string, def int) int {
	v, _, err := k.GetIntegerValue(name)
	if err != nil {
		return def
	}
	return int(v)
}

func setBool(k registry.Key, name string, b bool) error {
	var v uint32
	if b {
		v = 1
	}
	return k.SetDWordValue(name, v)
}
