package session

import (
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Win32 message and event constants.
const (
	wmClose             = 0x0010
	wmDestroy           = 0x0002
	wmWTSSessionChange  = 0x02B1
	hwndMessage         = ^uintptr(2) // -3
	notifyForThisSess   = 0
	notifyForAllSess    = 1

	wtsConsoleConnect    = 0x1
	wtsConsoleDisconnect = 0x2
	wtsRemoteConnect     = 0x3
	wtsRemoteDisconnect  = 0x4
	wtsSessionLogon      = 0x5
	wtsSessionLogoff     = 0x6
	wtsSessionLock       = 0x7
	wtsSessionUnlock     = 0x8

	wtsCurrentServer     = 0
	wtsCurrentSession    = ^uint32(0) // -1
	wtsSessionInfo       = 24
	wtsClientAddress     = 14
)

var (
	user32                              = windows.NewLazySystemDLL("user32.dll")
	wtsapi32                            = windows.NewLazySystemDLL("wtsapi32.dll")
	kernel32                            = windows.NewLazySystemDLL("kernel32.dll")
	procRegisterClassExW                = user32.NewProc("RegisterClassExW")
	procUnregisterClassW                = user32.NewProc("UnregisterClassW")
	procCreateWindowExW                 = user32.NewProc("CreateWindowExW")
	procDestroyWindow                   = user32.NewProc("DestroyWindow")
	procDefWindowProcW                  = user32.NewProc("DefWindowProcW")
	procGetMessageW                     = user32.NewProc("GetMessageW")
	procTranslateMessage                = user32.NewProc("TranslateMessage")
	procDispatchMessageW                = user32.NewProc("DispatchMessageW")
	procPostMessageW                    = user32.NewProc("PostMessageW")
	procPostQuitMessage                 = user32.NewProc("PostQuitMessage")
	procGetModuleHandleW                = kernel32.NewProc("GetModuleHandleW")
	procWTSRegisterSessionNotification  = wtsapi32.NewProc("WTSRegisterSessionNotification")
	procWTSUnregisterSessionNotification = wtsapi32.NewProc("WTSUnregisterSessionNotification")
	procWTSQuerySessionInformationW     = wtsapi32.NewProc("WTSQuerySessionInformationW")
	procWTSFreeMemory                   = wtsapi32.NewProc("WTSFreeMemory")
)

type wndClassExW struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type msg struct {
	HWnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      struct{ X, Y int32 }
}

type windowsWatcher struct {
	ch    chan Event
	hwnd  uintptr
	stop  sync.Once
	ready chan struct{}
	done  chan struct{}
}

// Start creates a hidden message-only window, registers for session
// notifications, and runs a Win32 message loop on a locked OS thread.
// The returned Watcher's Events channel emits typed events as they fire.
func Start() (Watcher, error) {
	w := &windowsWatcher{
		ch:    make(chan Event, 16),
		ready: make(chan struct{}),
		done:  make(chan struct{}),
	}

	startErr := make(chan error, 1)

	go func() {
		runtime.LockOSThread()
		// We never unlock — this goroutine owns its thread for life.

		if err := w.runLoop(startErr); err != nil {
			// runLoop closes startErr on success; on early failure it sends
			// the error and returns.
			_ = err
		}
		close(w.done)
	}()

	if err := <-startErr; err != nil {
		return nil, err
	}
	return w, nil
}

// runLoop performs all Win32 setup, runs the message loop, and tears down on
// exit. Called on a locked OS thread.
func (w *windowsWatcher) runLoop(startErr chan<- error) error {
	hInst, _, _ := procGetModuleHandleW.Call(0)
	className, err := syscall.UTF16PtrFromString("login2ntfy_session_wnd")
	if err != nil {
		startErr <- err
		return err
	}
	winName, _ := syscall.UTF16PtrFromString("login2ntfy")

	wc := wndClassExW{
		WndProc:   syscall.NewCallback(w.wndProc),
		Instance:  hInst,
		ClassName: className,
	}
	wc.Size = uint32(unsafe.Sizeof(wc))

	atom, _, errno := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	if atom == 0 {
		err := fmt.Errorf("RegisterClassExW: %v", errno)
		startErr <- err
		return err
	}
	defer procUnregisterClassW.Call(uintptr(unsafe.Pointer(className)), hInst)

	hwnd, _, errno := procCreateWindowExW.Call(
		0,
		atom,
		uintptr(unsafe.Pointer(winName)),
		0, 0, 0, 0, 0,
		hwndMessage,
		0,
		hInst,
		0,
	)
	if hwnd == 0 {
		err := fmt.Errorf("CreateWindowExW: %v", errno)
		startErr <- err
		return err
	}
	w.hwnd = hwnd

	r1, _, errno := procWTSRegisterSessionNotification.Call(hwnd, notifyForThisSess)
	if r1 == 0 {
		err := fmt.Errorf("WTSRegisterSessionNotification: %v", errno)
		procDestroyWindow.Call(hwnd)
		startErr <- err
		return err
	}

	// Signal success.
	close(startErr)

	var m msg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}

	procWTSUnregisterSessionNotification.Call(hwnd)
	procDestroyWindow.Call(hwnd)
	return nil
}

func (w *windowsWatcher) wndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmWTSSessionChange:
		kind := ""
		switch wParam {
		case wtsSessionLogon:
			kind = KindLogon
		case wtsSessionUnlock:
			kind = KindUnlock
		case wtsRemoteConnect:
			kind = KindRDPConnect
		case wtsRemoteDisconnect:
			kind = KindRDPDisconnect
		}
		if kind != "" {
			w.emit(Event{Kind: kind, SessionID: uint32(lParam), When: time.Now()})
		}
		return 0
	case wmClose:
		// Trigger destroy → quit loop.
		r, _, _ := procPostQuitMessage.Call(0)
		_ = r
		return 0
	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return r
}

func (w *windowsWatcher) emit(e Event) {
	select {
	case w.ch <- e:
	default:
		// Channel full — drop. We must never block the UI thread.
	}
}

func (w *windowsWatcher) Events() <-chan Event { return w.ch }

func (w *windowsWatcher) Inject(e Event) {
	if e.When.IsZero() {
		e.When = time.Now()
	}
	w.emit(e)
}

func (w *windowsWatcher) Stop() {
	w.stop.Do(func() {
		if w.hwnd != 0 {
			procPostMessageW.Call(w.hwnd, wmClose, 0, 0)
		}
		// Don't close w.ch — the notifier may still drain. Process exit
		// will reap everything.
		select {
		case <-w.done:
		case <-time.After(2 * time.Second):
		}
	})
}
