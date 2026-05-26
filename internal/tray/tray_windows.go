package tray

import (
	"context"
	"fmt"
	"sync"

	"github.com/lxn/walk"
	"github.com/lxn/win"

	"github.com/login2ntfy/login2ntfy/internal/config"
	"github.com/login2ntfy/login2ntfy/internal/notifier"
)

// Callbacks plug the tray menu into the rest of the app.
type Callbacks struct {
	SettingsSnapshot func() config.Settings
	UpdateSettings   func(config.Settings)
	OnExit           func()
	Notifier         *notifier.Notifier
	// OpenSettings is called on the UI thread when the user picks the
	// Settings menu item, double-clicks the icon, or when InitialOpen is true.
	OpenSettings func(owner walk.Form, icon *walk.Icon)
	// OpenAbout is called on the UI thread when the user picks the About menu.
	OpenAbout func(owner walk.Form)
	// InitialOpen, if true, schedules a settings dialog opening once the
	// tray's window is ready.
	InitialOpen bool
}

// Handle exposes a way to schedule work onto the UI thread from other
// goroutines.
type Handle struct {
	mu sync.Mutex
	mw *walk.MainWindow
}

// Synchronize runs fn on the UI thread. Safe to call from any goroutine.
// No-op if the tray has been torn down.
func (h *Handle) Synchronize(fn func()) {
	h.mu.Lock()
	mw := h.mw
	h.mu.Unlock()
	if mw == nil {
		return
	}
	mw.Synchronize(fn)
}

// Run builds a hidden MainWindow that owns a NotifyIcon, then enters the
// Walk message loop. Returns when the loop exits.
func Run(ctx context.Context, cb Callbacks, icon *walk.Icon, handle *Handle) error {
	mw, err := walk.NewMainWindow()
	if err != nil {
		return fmt.Errorf("NewMainWindow: %w", err)
	}
	defer mw.Dispose()

	// Without a Layout, walk panics with a nil deref the moment it tries to
	// lay this window out — which happens when the settings Dialog's WM_CLOSE
	// handler calls SetWindowPos on its owner with SWP_SHOWWINDOW, sending
	// WM_WINDOWPOSCHANGED to mw. The panic propagates through native (Win32)
	// frames and kills the process.
	if err := mw.SetLayout(walk.NewVBoxLayout()); err != nil {
		return fmt.Errorf("SetLayout: %w", err)
	}

	// Mark as a tool window so the taskbar never shows it, and ensure it
	// stays hidden. Dialogs use it as their owner, so it must exist — but
	// it must never be visible to the user.
	hwnd := mw.Handle()
	exStyle := win.GetWindowLong(hwnd, win.GWL_EXSTYLE)
	win.SetWindowLong(hwnd, win.GWL_EXSTYLE, exStyle|win.WS_EX_TOOLWINDOW)
	mw.SetVisible(false)

	// User clicking the X on the (normally invisible) MainWindow must not
	// exit the app. Hide instead.
	mw.Closing().Attach(func(canceled *bool, reason walk.CloseReason) {
		*canceled = true
		mw.SetVisible(false)
	})

	if handle != nil {
		handle.mu.Lock()
		handle.mw = mw
		handle.mu.Unlock()
		defer func() {
			handle.mu.Lock()
			handle.mw = nil
			handle.mu.Unlock()
		}()
	}

	ni, err := walk.NewNotifyIcon(mw)
	if err != nil {
		return fmt.Errorf("NewNotifyIcon: %w", err)
	}
	defer ni.Dispose()

	if icon != nil {
		if err := ni.SetIcon(icon); err != nil {
			return fmt.Errorf("SetIcon: %w", err)
		}
	}
	if err := ni.SetToolTip("login2ntfy"); err != nil {
		return fmt.Errorf("SetToolTip: %w", err)
	}

	openSettings := func() {
		if cb.OpenSettings != nil {
			cb.OpenSettings(mw, icon)
		}
		// Make sure the owner MainWindow stays hidden after the modal returns.
		mw.SetVisible(false)
	}
	openAbout := func() {
		if cb.OpenAbout != nil {
			cb.OpenAbout(mw)
		}
		mw.SetVisible(false)
	}

	sendTest := walk.NewAction()
	sendTest.SetText("&Send test notification")
	sendTest.Triggered().Attach(func() {
		go func() {
			s := cb.SettingsSnapshot()
			err := cb.Notifier.SendTest(context.Background(), s)
			mw.Synchronize(func() {
				if err != nil {
					walk.MsgBox(mw, "Test notification failed", err.Error(), walk.MsgBoxIconError|walk.MsgBoxOK)
				} else {
					walk.MsgBox(mw, "Test notification", "Sent successfully.", walk.MsgBoxIconInformation|walk.MsgBoxOK)
				}
				mw.SetVisible(false)
			})
		}()
	})

	settings := walk.NewAction()
	settings.SetText("S&ettings…")
	settings.Triggered().Attach(openSettings)

	about := walk.NewAction()
	about.SetText("&About")
	about.Triggered().Attach(openAbout)

	sep := walk.NewSeparatorAction()

	exit := walk.NewAction()
	exit.SetText("E&xit")
	exit.Triggered().Attach(func() {
		if cb.OnExit != nil {
			cb.OnExit()
		}
		walk.App().Exit(0)
	})

	for _, a := range []*walk.Action{sendTest, settings, about, sep, exit} {
		if err := ni.ContextMenu().Actions().Add(a); err != nil {
			return err
		}
	}

	ni.MouseUp().Attach(func(x, y int, button walk.MouseButton) {
		if button == walk.LeftButton {
			openSettings()
		}
	})

	if err := ni.SetVisible(true); err != nil {
		return fmt.Errorf("NotifyIcon.SetVisible: %w", err)
	}

	go func() {
		<-ctx.Done()
		mw.Synchronize(func() { walk.App().Exit(0) })
	}()

	if cb.InitialOpen {
		mw.Synchronize(openSettings)
	}

	mw.Run()
	return nil
}
