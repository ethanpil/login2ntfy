package notifier

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/login2ntfy/login2ntfy/internal/config"
	"github.com/login2ntfy/login2ntfy/internal/ntfyclient"
	"github.com/login2ntfy/login2ntfy/internal/session"
)

// Sender is the subset of ntfyclient.Client used by the notifier. Defined as
// an interface for testability.
type Sender interface {
	Send(ctx context.Context, m ntfyclient.Message) error
}

// SenderFactory builds a Sender from a Settings snapshot. Decoupled so the
// notifier can rebuild the underlying HTTP client when settings change.
type SenderFactory func(config.Settings) (Sender, error)

// SystemInfo is dependency-injected info about the running OS so tests can
// avoid real Windows calls.
type SystemInfo struct {
	Username       func() string
	ClientAddress  func(sessionID uint32) string
	Hostname       func() string
}

// DefaultSystemInfo returns the production implementation.
func DefaultSystemInfo() SystemInfo {
	return SystemInfo{
		Username:      session.UserName,
		ClientAddress: session.ClientAddress,
		Hostname: func() string {
			h, _ := os.Hostname()
			return h
		},
	}
}

// SettingsProvider returns the current settings. Implementations should be
// thread-safe.
type SettingsProvider interface {
	Get() config.Settings
}

// Notifier consumes session events and dispatches ntfy messages, applying
// a per-event-kind cooldown so a logon notification cannot suppress an RDP
// connect notification that arrives moments later.
type Notifier struct {
	events    <-chan session.Event
	provider  SettingsProvider
	makeSender SenderFactory
	system    SystemInfo

	mu           sync.Mutex
	lastSentByKind map[string]time.Time
}

// New constructs a Notifier.
func New(events <-chan session.Event, p SettingsProvider, f SenderFactory, s SystemInfo) *Notifier {
	return &Notifier{events: events, provider: p, makeSender: f, system: s, lastSentByKind: make(map[string]time.Time)}
}

// Run consumes events until ctx is cancelled or the channel closes.
// Each event is evaluated for cooldown and notify-flag suppression, then
// sent. Failures are dropped silently.
func (n *Notifier) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case e, ok := <-n.events:
			if !ok {
				return
			}
			n.handle(ctx, e)
		}
	}
}

func (n *Notifier) handle(ctx context.Context, e session.Event) {
	s := n.provider.Get()

	if !s.HasServer() {
		return
	}
	if e.Kind == session.KindTest {
		// Tests bypass everything — handled separately by SendTest.
		return
	}
	if !n.kindEnabled(s, e.Kind) {
		return
	}

	key := cooldownKey(e.Kind)
	n.mu.Lock()
	if s.CooldownMinutes > 0 {
		if last, ok := n.lastSentByKind[key]; ok && !last.IsZero() {
			if time.Since(last) < time.Duration(s.CooldownMinutes)*time.Minute {
				n.mu.Unlock()
				return
			}
		}
	}
	n.mu.Unlock()

	msg := n.composeMessage(s, e)
	sender, err := n.makeSender(s)
	if err != nil {
		return
	}
	sendCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := sender.Send(sendCtx, msg); err != nil {
		return
	}

	n.mu.Lock()
	n.lastSentByKind[key] = time.Now()
	n.mu.Unlock()
}

// cooldownKey groups events that should share a cooldown bucket. RDP connect
// and disconnect share a bucket so a noisy peer can't spam either direction.
func cooldownKey(kind string) string {
	switch kind {
	case session.KindRDPConnect, session.KindRDPDisconnect:
		return "rdp"
	}
	return kind
}

// SendTest dispatches a one-shot test notification. It does NOT consult or
// update the cooldown timer.
func (n *Notifier) SendTest(ctx context.Context, s config.Settings) error {
	sender, err := n.makeSender(s)
	if err != nil {
		return err
	}
	msg := ntfyclient.Message{
		Title:    "login2ntfy: Test",
		Body:     n.composeBody(s, session.Event{Kind: "test", When: time.Now()}, "Test"),
		Priority: s.Priority,
		Tags:     []string{"white_check_mark"},
	}
	sendCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return sender.Send(sendCtx, msg)
}

// ResetCooldownForTests is exposed only for tests.
func (n *Notifier) ResetCooldownForTests() {
	n.mu.Lock()
	n.lastSentByKind = make(map[string]time.Time)
	n.mu.Unlock()
}

func (n *Notifier) kindEnabled(s config.Settings, kind string) bool {
	switch kind {
	case session.KindLogon:
		return s.NotifyLogon
	case session.KindUnlock:
		return s.NotifyUnlock
	case session.KindRDPConnect, session.KindRDPDisconnect:
		return s.NotifyRDP
	}
	return false
}

func (n *Notifier) composeMessage(s config.Settings, e session.Event) ntfyclient.Message {
	label := kindLabel(e.Kind)
	title := strings.TrimSpace(customTitle(s, e.Kind))
	if title == "" {
		title = "login2ntfy: " + label
	}
	return ntfyclient.Message{
		Title:    title,
		Body:     n.composeBody(s, e, label),
		Priority: s.Priority,
		Tags:     tagsFor(e.Kind),
	}
}

func customTitle(s config.Settings, kind string) string {
	switch kind {
	case session.KindLogon:
		return s.LogonText
	case session.KindUnlock:
		return s.UnlockText
	case session.KindRDPConnect, session.KindRDPDisconnect:
		return s.RDPText
	}
	return ""
}

func (n *Notifier) composeBody(s config.Settings, e session.Event, label string) string {
	var b strings.Builder
	if s.IncludeEvent {
		fmt.Fprintf(&b, "Event: %s\n", label)
	}
	if s.IncludeUser {
		user := n.system.Username()
		if user == "" {
			user = "(unknown)"
		}
		fmt.Fprintf(&b, "User:  %s\n", user)
	}
	if s.IncludeHost {
		host := n.system.Hostname()
		if host == "" {
			host = "(unknown)"
		}
		fmt.Fprintf(&b, "Host:  %s\n", host)
	}
	if s.IncludeTime {
		when := e.When
		if when.IsZero() {
			when = time.Now()
		}
		fmt.Fprintf(&b, "Time:  %s\n", when.Format(time.RFC3339))
	}
	if s.IncludeRemote && (e.Kind == session.KindRDPConnect || e.Kind == session.KindRDPDisconnect) {
		if addr := n.system.ClientAddress(e.SessionID); addr != "" {
			fmt.Fprintf(&b, "Remote: %s\n", addr)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func kindLabel(kind string) string {
	switch kind {
	case session.KindLogon:
		return "Logon"
	case session.KindUnlock:
		return "Unlock"
	case session.KindRDPConnect:
		return "RDP Connect"
	case session.KindRDPDisconnect:
		return "RDP Disconnect"
	}
	return kind
}

func tagsFor(kind string) []string {
	switch kind {
	case session.KindLogon:
		return []string{"key"}
	case session.KindUnlock:
		return []string{"unlock"}
	case session.KindRDPConnect, session.KindRDPDisconnect:
		return []string{"desktop_computer"}
	}
	return nil
}
