package main

import (
	"context"
	"flag"
	"os"
	"runtime"
	"sync"
	"time"

	"github.com/lxn/walk"

	"github.com/login2ntfy/login2ntfy/internal/autostart"
	"github.com/login2ntfy/login2ntfy/internal/config"
	"github.com/login2ntfy/login2ntfy/internal/instance"
	"github.com/login2ntfy/login2ntfy/internal/notifier"
	"github.com/login2ntfy/login2ntfy/internal/ntfyclient"
	"github.com/login2ntfy/login2ntfy/internal/session"
	"github.com/login2ntfy/login2ntfy/internal/tray"
	"github.com/login2ntfy/login2ntfy/internal/ui"
)

var version = "dev"

const mutexName = `Local\login2ntfy.singleinstance`

// settingsStore is the shared, mutex-protected current Settings value.
// The settings dialog writes; the notifier reads on every event.
type settingsStore struct {
	mu sync.RWMutex
	s  config.Settings
}

func (st *settingsStore) Get() config.Settings {
	st.mu.RLock()
	defer st.mu.RUnlock()
	return st.s.Clone()
}

func (st *settingsStore) Set(s config.Settings) {
	st.mu.Lock()
	st.s = s
	st.mu.Unlock()
}

func main() {
	runtime.LockOSThread()

	openSettingsFlag := flag.Bool("settings", false, "open the settings dialog on launch")
	testFlag := flag.Bool("test", false, "send one test notification and exit")
	flag.Parse()

	if !instance.Acquire(mutexName) {
		instance.ShowAlreadyRunningAlert("login2ntfy")
		os.Exit(0)
	}

	defer recoverSilently()

	loaded, _ := config.Load()
	store := &settingsStore{s: loaded}

	if loaded.Autostart {
		_ = autostart.SyncToCurrentExe()
	}

	if *testFlag {
		runOneShotTest(store.Get())
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	watcher, err := session.Start()
	if err != nil {
		walk.MsgBox(nil, "login2ntfy", "Failed to start session watcher: "+err.Error(), walk.MsgBoxIconError|walk.MsgBoxOK)
		return
	}

	makeSender := func(s config.Settings) (notifier.Sender, error) {
		return ntfyclient.New(ntfyclient.Options{
			Server:    s.Server,
			Topic:     s.Topic,
			AuthMode:  s.AuthMode,
			Username:  s.Username,
			Password:  s.Password,
			Token:     s.Token,
			UserAgent: "login2ntfy/" + version,
		})
	}

	notif := notifier.New(watcher.Events(), store, makeSender, notifier.DefaultSystemInfo())

	notifierDone := make(chan struct{})
	go func() {
		defer recoverSilently()
		defer close(notifierDone)
		notif.Run(ctx)
	}()

	// "First login after boot" detection — see plan Phase 4.
	if age, err := session.LogonAge(); err == nil && age > 0 && age < 60*time.Second {
		watcher.Inject(session.Event{Kind: session.KindLogon, When: time.Now()})
	}

	icon := loadAppIcon()
	handle := &tray.Handle{}

	initialOpen := *openSettingsFlag || !store.Get().HasServer()

	openSettingsOnUI := func(owner walk.Form, ico *walk.Icon) {
		defer recoverSilently()
		cur := store.Get()
		_ = ui.OpenSettings(owner, cur, func(s config.Settings) {
			store.Set(s)
		}, ico)
	}
	openAboutOnUI := func(owner walk.Form) {
		defer recoverSilently()
		_ = ui.OpenAbout(owner)
	}

	cb := tray.Callbacks{
		SettingsSnapshot: store.Get,
		UpdateSettings:   store.Set,
		OnExit:           func() { cancel() },
		Notifier:         notif,
		OpenSettings:     openSettingsOnUI,
		OpenAbout:        openAboutOnUI,
		InitialOpen:      initialOpen,
	}

	_ = tray.Run(ctx, cb, icon, handle)

	cancel()
	watcher.Stop()
	select {
	case <-notifierDone:
	case <-time.After(2 * time.Second):
	}
}

func loadAppIcon() *walk.Icon {
	if ic, err := walk.Resources.Icon("APP"); err == nil {
		return ic
	}
	if ic, err := walk.NewIconFromResourceId(2); err == nil {
		return ic
	}
	return nil
}

func runOneShotTest(s config.Settings) {
	if !s.HasServer() {
		os.Exit(2)
	}
	client, err := ntfyclient.New(ntfyclient.Options{
		Server:    s.Server,
		Topic:     s.Topic,
		AuthMode:  s.AuthMode,
		Username:  s.Username,
		Password:  s.Password,
		Token:     s.Token,
		UserAgent: "login2ntfy/" + version + "-test",
	})
	if err != nil {
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := client.Send(ctx, ntfyclient.Message{
		Title: "login2ntfy: Test",
		Body:  "Test from --test flag",
	}); err != nil {
		os.Exit(1)
	}
}

func recoverSilently() {
	_ = recover()
}
