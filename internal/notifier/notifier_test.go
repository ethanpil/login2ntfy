package notifier

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/login2ntfy/login2ntfy/internal/config"
	"github.com/login2ntfy/login2ntfy/internal/ntfyclient"
	"github.com/login2ntfy/login2ntfy/internal/session"
)

type fakeSender struct {
	calls atomic.Int32
	err   error
	last  ntfyclient.Message
	mu    sync.Mutex
}

func (f *fakeSender) Send(_ context.Context, m ntfyclient.Message) error {
	f.calls.Add(1)
	f.mu.Lock()
	f.last = m
	f.mu.Unlock()
	return f.err
}

type fakeProvider struct {
	mu sync.Mutex
	s  config.Settings
}

func (p *fakeProvider) Get() config.Settings {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.s
}

func (p *fakeProvider) Set(s config.Settings) {
	p.mu.Lock()
	p.s = s
	p.mu.Unlock()
}

func newSettings() config.Settings {
	s := config.Defaults()
	s.Server = "https://example.com"
	s.Topic = "t"
	return s
}

func newTestNotifier(t *testing.T, p *fakeProvider) (*Notifier, *fakeSender, chan session.Event) {
	t.Helper()
	sender := &fakeSender{}
	ch := make(chan session.Event, 8)
	sys := SystemInfo{
		Username:      func() string { return "DOMAIN\\alice" },
		ClientAddress: func(uint32) string { return "192.0.2.1" },
		Hostname:      func() string { return "WS-TEST" },
	}
	n := New(ch, p, func(config.Settings) (Sender, error) { return sender, nil }, sys)
	return n, sender, ch
}

func TestDisabledKindSkipped(t *testing.T) {
	p := &fakeProvider{}
	s := newSettings()
	s.NotifyUnlock = false
	p.Set(s)

	n, sender, ch := newTestNotifier(t, p)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go n.Run(ctx)

	ch <- session.Event{Kind: session.KindUnlock, When: time.Now()}
	time.Sleep(50 * time.Millisecond)
	if got := sender.calls.Load(); got != 0 {
		t.Fatalf("expected 0 sends, got %d", got)
	}
}

func TestFirstEventSends(t *testing.T) {
	p := &fakeProvider{}
	p.Set(newSettings())
	n, sender, ch := newTestNotifier(t, p)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go n.Run(ctx)

	ch <- session.Event{Kind: session.KindLogon, When: time.Now()}
	time.Sleep(50 * time.Millisecond)
	if got := sender.calls.Load(); got != 1 {
		t.Fatalf("expected 1 send, got %d", got)
	}
	sender.mu.Lock()
	if sender.last.Title != "login2ntfy: Logon" {
		t.Errorf("title = %q", sender.last.Title)
	}
	if sender.last.Priority != 3 {
		t.Errorf("priority = %d, want 3", sender.last.Priority)
	}
	sender.mu.Unlock()
}

func TestCooldownIsPerKind(t *testing.T) {
	p := &fakeProvider{}
	s := newSettings()
	s.CooldownMinutes = 5
	p.Set(s)

	n, sender, ch := newTestNotifier(t, p)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go n.Run(ctx)

	// Different kinds use independent cooldown timers; a logon must not
	// suppress an unlock or RDP-connect that follows shortly after.
	ch <- session.Event{Kind: session.KindLogon, When: time.Now()}
	time.Sleep(40 * time.Millisecond)
	ch <- session.Event{Kind: session.KindUnlock, When: time.Now()}
	time.Sleep(40 * time.Millisecond)
	ch <- session.Event{Kind: session.KindRDPConnect, SessionID: 1, When: time.Now()}
	time.Sleep(40 * time.Millisecond)
	if got := sender.calls.Load(); got != 3 {
		t.Fatalf("expected 3 sends (per-kind cooldown), got %d", got)
	}

	// A repeat of the same kind within the cooldown window is still suppressed.
	ch <- session.Event{Kind: session.KindLogon, When: time.Now()}
	time.Sleep(40 * time.Millisecond)
	if got := sender.calls.Load(); got != 3 {
		t.Fatalf("expected same-kind repeat to be suppressed, got %d", got)
	}
}

func TestRDPConnectAndDisconnectShareCooldown(t *testing.T) {
	p := &fakeProvider{}
	s := newSettings()
	s.CooldownMinutes = 5
	p.Set(s)

	n, sender, ch := newTestNotifier(t, p)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go n.Run(ctx)

	ch <- session.Event{Kind: session.KindRDPConnect, SessionID: 1, When: time.Now()}
	time.Sleep(40 * time.Millisecond)
	ch <- session.Event{Kind: session.KindRDPDisconnect, SessionID: 1, When: time.Now()}
	time.Sleep(40 * time.Millisecond)
	if got := sender.calls.Load(); got != 1 {
		t.Fatalf("expected RDP connect+disconnect to share a cooldown bucket, got %d sends", got)
	}
}

func TestCooldownZeroDisables(t *testing.T) {
	p := &fakeProvider{}
	s := newSettings()
	s.CooldownMinutes = 0
	p.Set(s)

	n, sender, ch := newTestNotifier(t, p)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go n.Run(ctx)

	ch <- session.Event{Kind: session.KindLogon, When: time.Now()}
	ch <- session.Event{Kind: session.KindUnlock, When: time.Now()}
	ch <- session.Event{Kind: session.KindRDPConnect, SessionID: 1, When: time.Now()}
	time.Sleep(60 * time.Millisecond)
	if got := sender.calls.Load(); got != 3 {
		t.Fatalf("expected 3 sends, got %d", got)
	}
}

func TestFailedSendDoesNotStartCooldown(t *testing.T) {
	p := &fakeProvider{}
	s := newSettings()
	s.CooldownMinutes = 5
	p.Set(s)

	n, sender, ch := newTestNotifier(t, p)
	sender.err = errors.New("boom")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go n.Run(ctx)

	ch <- session.Event{Kind: session.KindLogon, When: time.Now()}
	time.Sleep(40 * time.Millisecond)
	// Now make sender succeed; next event should still send (no cooldown).
	sender.err = nil
	ch <- session.Event{Kind: session.KindUnlock, When: time.Now()}
	time.Sleep(40 * time.Millisecond)

	if got := sender.calls.Load(); got != 2 {
		t.Fatalf("expected 2 send attempts (both should fire), got %d", got)
	}
}

func TestSendTestBypassesCooldown(t *testing.T) {
	p := &fakeProvider{}
	s := newSettings()
	s.CooldownMinutes = 5
	p.Set(s)

	n, sender, ch := newTestNotifier(t, p)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go n.Run(ctx)

	ch <- session.Event{Kind: session.KindLogon, When: time.Now()}
	time.Sleep(40 * time.Millisecond)
	if got := sender.calls.Load(); got != 1 {
		t.Fatalf("setup: want 1 send, got %d", got)
	}

	// SendTest must fire despite cooldown.
	if err := n.SendTest(context.Background(), s); err != nil {
		t.Fatalf("SendTest: %v", err)
	}
	if got := sender.calls.Load(); got != 2 {
		t.Fatalf("expected SendTest to send, total = %d", got)
	}

	// SendTest must not have updated any cooldown bucket. A second logon
	// stays suppressed by the *original* logon cooldown, not by SendTest.
	ch <- session.Event{Kind: session.KindLogon, When: time.Now()}
	time.Sleep(40 * time.Millisecond)
	if got := sender.calls.Load(); got != 2 {
		t.Fatalf("expected second logon suppressed by cooldown, total = %d", got)
	}
}

func TestCooldownExpiresAndNextEventSends(t *testing.T) {
	p := &fakeProvider{}
	s := newSettings()
	s.CooldownMinutes = 5
	p.Set(s)

	n, sender, ch := newTestNotifier(t, p)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go n.Run(ctx)

	ch <- session.Event{Kind: session.KindLogon, When: time.Now()}
	time.Sleep(40 * time.Millisecond)
	if got := sender.calls.Load(); got != 1 {
		t.Fatalf("want 1, got %d", got)
	}
	// Rewind the logon bucket so a second logon is no longer in cooldown.
	n.mu.Lock()
	n.lastSentByKind[session.KindLogon] = time.Now().Add(-10 * time.Minute)
	n.mu.Unlock()

	ch <- session.Event{Kind: session.KindLogon, When: time.Now()}
	time.Sleep(40 * time.Millisecond)
	if got := sender.calls.Load(); got != 2 {
		t.Fatalf("after cooldown expiry want 2, got %d", got)
	}
}

func TestNoServerSkips(t *testing.T) {
	p := &fakeProvider{}
	s := config.Defaults()
	p.Set(s)

	n, sender, ch := newTestNotifier(t, p)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go n.Run(ctx)

	ch <- session.Event{Kind: session.KindLogon, When: time.Now()}
	time.Sleep(40 * time.Millisecond)
	if got := sender.calls.Load(); got != 0 {
		t.Fatalf("no-server case must skip, got %d sends", got)
	}
}

func TestRDPBodyIncludesRemoteIP(t *testing.T) {
	p := &fakeProvider{}
	p.Set(newSettings())
	n, sender, ch := newTestNotifier(t, p)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go n.Run(ctx)

	ch <- session.Event{Kind: session.KindRDPConnect, SessionID: 42, When: time.Now()}
	time.Sleep(40 * time.Millisecond)
	sender.mu.Lock()
	defer sender.mu.Unlock()
	if !contains(sender.last.Body, "Remote: 192.0.2.1") {
		t.Fatalf("body missing remote IP: %q", sender.last.Body)
	}
}

func TestCustomTitlePerEvent(t *testing.T) {
	p := &fakeProvider{}
	s := newSettings()
	s.LogonText = "Custom logon!"
	s.UnlockText = "  " // whitespace-only treated as empty
	s.RDPText = "RDP IN"
	s.CooldownMinutes = 0
	p.Set(s)

	n, sender, ch := newTestNotifier(t, p)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go n.Run(ctx)

	cases := []struct {
		kind, want string
	}{
		{session.KindLogon, "Custom logon!"},
		{session.KindUnlock, "login2ntfy: Unlock"},
		{session.KindRDPConnect, "RDP IN"},
	}
	for _, c := range cases {
		ch <- session.Event{Kind: c.kind, When: time.Now()}
		time.Sleep(30 * time.Millisecond)
		sender.mu.Lock()
		got := sender.last.Title
		sender.mu.Unlock()
		if got != c.want {
			t.Errorf("kind=%s title = %q, want %q", c.kind, got, c.want)
		}
	}
}

func TestIncludeFieldsRespected(t *testing.T) {
	p := &fakeProvider{}
	s := newSettings()
	s.IncludeEvent = false
	s.IncludeUser = false
	s.IncludeHost = true
	s.IncludeTime = false
	s.IncludeRemote = true
	p.Set(s)

	n, sender, ch := newTestNotifier(t, p)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go n.Run(ctx)

	ch <- session.Event{Kind: session.KindLogon, When: time.Now()}
	time.Sleep(30 * time.Millisecond)
	sender.mu.Lock()
	body := sender.last.Body
	sender.mu.Unlock()
	if contains(body, "Event:") {
		t.Errorf("Event line should be absent: %q", body)
	}
	if contains(body, "User:") {
		t.Errorf("User line should be absent: %q", body)
	}
	if contains(body, "Time:") {
		t.Errorf("Time line should be absent: %q", body)
	}
	if !contains(body, "Host:") {
		t.Errorf("Host line should be present: %q", body)
	}
}

func TestAllFieldsOffYieldsEmptyBody(t *testing.T) {
	p := &fakeProvider{}
	s := newSettings()
	s.IncludeEvent = false
	s.IncludeUser = false
	s.IncludeHost = false
	s.IncludeTime = false
	s.IncludeRemote = false
	p.Set(s)

	n, sender, ch := newTestNotifier(t, p)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go n.Run(ctx)

	ch <- session.Event{Kind: session.KindLogon, When: time.Now()}
	time.Sleep(30 * time.Millisecond)
	sender.mu.Lock()
	body := sender.last.Body
	sender.mu.Unlock()
	if body != "" {
		t.Errorf("expected empty body, got %q", body)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
