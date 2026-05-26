package session

import (
	"fmt"
	"net"
	"syscall"
	"time"
	"unsafe"
)

// wtsInfoW maps WTSINFOW (UNICODE) from wtsapi32.h. Layout matches the
// Windows SDK for x64. A trailing WinStationName/DomainName/UserName triple
// is present but irrelevant to the recent-logon check.
type wtsInfoW struct {
	State            uint32
	SessionID        uint32
	IncomingBytes    uint32
	OutgoingBytes    uint32
	IncomingFrames   uint32
	OutgoingFrames   uint32
	IncomingCompBytes uint32
	OutgoingCompBytes uint32
	WinStationName   [32]uint16
	Domain           [17]uint16
	UserName         [21]uint16
	ConnectTime      int64
	DisconnectTime   int64
	LastInputTime    int64
	LogonTime        int64
	CurrentTime      int64
}

// wtsClientAddressInfo matches WTS_CLIENT_ADDRESS.
type wtsClientAddressInfo struct {
	AddressFamily uint32
	Address       [20]byte
}

// LogonAge returns how long ago the current session's user logged on.
// A short value (under 60s) indicates the app launched as part of login,
// so we should synthesize a logon event since WM_WTSSESSION_CHANGE will
// not fire for that login.
func LogonAge() (time.Duration, error) {
	var ptr uintptr
	var bytesReturned uint32
	r1, _, errno := procWTSQuerySessionInformationW.Call(
		wtsCurrentServer,
		uintptr(wtsCurrentSession),
		uintptr(wtsSessionInfo),
		uintptr(unsafe.Pointer(&ptr)),
		uintptr(unsafe.Pointer(&bytesReturned)),
	)
	if r1 == 0 || ptr == 0 {
		return 0, fmt.Errorf("WTSQuerySessionInformation(WTSSessionInfo): %v", errno)
	}
	defer procWTSFreeMemory.Call(ptr)

	info := (*wtsInfoW)(unsafe.Pointer(ptr))
	// Times are FILETIME (100-ns intervals since 1601-01-01).
	if info.CurrentTime == 0 || info.LogonTime == 0 {
		return 0, fmt.Errorf("WTSINFO times unavailable")
	}
	deltaTicks := info.CurrentTime - info.LogonTime
	if deltaTicks < 0 {
		deltaTicks = 0
	}
	return time.Duration(deltaTicks*100) * time.Nanosecond, nil
}

// ClientAddress returns the remote IP for the given session, or empty string
// if not available (e.g. console session).
func ClientAddress(sessionID uint32) string {
	var ptr uintptr
	var bytesReturned uint32
	r1, _, _ := procWTSQuerySessionInformationW.Call(
		wtsCurrentServer,
		uintptr(sessionID),
		uintptr(wtsClientAddress),
		uintptr(unsafe.Pointer(&ptr)),
		uintptr(unsafe.Pointer(&bytesReturned)),
	)
	if r1 == 0 || ptr == 0 {
		return ""
	}
	defer procWTSFreeMemory.Call(ptr)
	a := (*wtsClientAddressInfo)(unsafe.Pointer(ptr))
	switch a.AddressFamily {
	case 2: // AF_INET
		// Bytes 2..5 hold the IPv4 address (the leading uint16 is the port).
		ip := net.IPv4(a.Address[2], a.Address[3], a.Address[4], a.Address[5])
		if ip.Equal(net.IPv4zero) {
			return ""
		}
		return ip.String()
	case 23: // AF_INET6
		ip := net.IP(a.Address[:16])
		if ip.Equal(net.IPv6unspecified) {
			return ""
		}
		return ip.String()
	}
	return ""
}

// UserName returns the domain-qualified user name (DOMAIN\user).
func UserName() string {
	const nameSamCompatible = 2
	var size uint32 = 256
	buf := make([]uint16, size)

	mod := syscall.NewLazyDLL("secur32.dll")
	proc := mod.NewProc("GetUserNameExW")
	r1, _, _ := proc.Call(
		uintptr(nameSamCompatible),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&size)),
	)
	if r1 == 0 {
		// Fallback to GetUserNameW.
		var sz uint32 = 256
		b := make([]uint16, sz)
		advapi := syscall.NewLazyDLL("advapi32.dll")
		p := advapi.NewProc("GetUserNameW")
		r, _, _ := p.Call(uintptr(unsafe.Pointer(&b[0])), uintptr(unsafe.Pointer(&sz)))
		if r == 0 {
			return ""
		}
		return syscall.UTF16ToString(b[:sz])
	}
	return syscall.UTF16ToString(buf[:size])
}
