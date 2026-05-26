package session

import "time"

// Event kinds emitted on the channel returned by Start.
const (
	KindLogon         = "logon"
	KindUnlock        = "unlock"
	KindRDPConnect    = "rdp_connect"
	KindRDPDisconnect = "rdp_disconnect"
	KindTest          = "test"
)

// Event is a single session-related event.
type Event struct {
	Kind      string
	SessionID uint32
	When      time.Time
}

// Watcher is the platform-specific implementation that owns a hidden window
// and pushes events to a channel.
type Watcher interface {
	// Events returns the event channel. Buffered; producers drop if full.
	Events() <-chan Event
	// Inject pushes a synthetic event (used by tray "send test" and the
	// recent-logon-on-startup detector).
	Inject(e Event)
	// Stop signals the watcher to shut down. Safe to call once.
	Stop()
}
