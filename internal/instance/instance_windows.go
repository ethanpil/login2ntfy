package instance

import (
	"syscall"
	"unsafe"
)

var (
	kernel32         = syscall.NewLazyDLL("kernel32.dll")
	procCreateMutexW = kernel32.NewProc("CreateMutexW")
	user32           = syscall.NewLazyDLL("user32.dll")
	procMessageBoxW  = user32.NewProc("MessageBoxW")
)

const (
	errorAlreadyExists syscall.Errno = 183
	mbIconInformation  uintptr       = 0x00000040
	mbOK               uintptr       = 0x00000000
)

// Acquire creates a per-session named mutex. Returns false if another
// instance of the app already holds it; the caller should exit silently in
// that case. The handle is intentionally never released — process exit
// cleans up.
func Acquire(name string) bool {
	n, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return false
	}
	// proc.Call's third return is captured GetLastError immediately after the
	// syscall — safe across goroutine switches.
	h, _, lastErr := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(n)))
	if h == 0 {
		return false
	}
	if errno, ok := lastErr.(syscall.Errno); ok && errno == errorAlreadyExists {
		return false
	}
	return true
}

// ShowAlreadyRunningAlert pops a simple modal message box telling the user
// that the new instance will exit. Uses Win32 MessageBoxW directly so no
// GUI framework needs to be initialised first.
func ShowAlreadyRunningAlert(appName string) {
	body := appName + " is already running and does not support multiple instances. " +
		"The new instance will now be terminated."
	t, _ := syscall.UTF16PtrFromString(appName)
	m, _ := syscall.UTF16PtrFromString(body)
	procMessageBoxW.Call(
		0,
		uintptr(unsafe.Pointer(m)),
		uintptr(unsafe.Pointer(t)),
		mbIconInformation|mbOK,
	)
}
