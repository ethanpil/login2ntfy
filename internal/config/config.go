package config

import "strings"

// Settings is the in-memory representation of all user-configurable options.
// Password and Token are held in plaintext in this struct, but written to
// the registry in DPAPI-encrypted form via REG_BINARY values.
type Settings struct {
	Server          string
	Topic           string
	AuthMode        string
	Username        string
	Password        string
	Token           string
	NotifyLogon     bool
	NotifyUnlock    bool
	NotifyRDP       bool
	Autostart       bool
	Priority        int
	CooldownMinutes int

	// Custom notification titles per event (empty = "login2ntfy: <Event>").
	LogonText  string
	UnlockText string
	RDPText    string

	// Which fields to include in the notification body. Defaults to all on.
	IncludeEvent  bool
	IncludeUser   bool
	IncludeHost   bool
	IncludeTime   bool
	IncludeRemote bool
}

const (
	AuthNone  = "none"
	AuthBasic = "basic"
	AuthToken = "token"
)

// Defaults returns a Settings value with the documented first-run defaults.
func Defaults() Settings {
	return Settings{
		Server:          "",
		Topic:           "",
		AuthMode:        AuthNone,
		Username:        "",
		Password:        "",
		Token:           "",
		NotifyLogon:     true,
		NotifyUnlock:    true,
		NotifyRDP:       true,
		Autostart:       false,
		Priority:        3,
		CooldownMinutes: 5,
		LogonText:       "",
		UnlockText:      "",
		RDPText:         "",
		IncludeEvent:    true,
		IncludeUser:     true,
		IncludeHost:     true,
		IncludeTime:     true,
		IncludeRemote:   true,
	}
}

// Clone returns a deep copy. Settings contains only value types and strings,
// so a struct copy suffices.
func (s Settings) Clone() Settings {
	return s
}

// HasServer reports whether a server is configured.
func (s Settings) HasServer() bool {
	return strings.TrimSpace(s.Server) != ""
}
