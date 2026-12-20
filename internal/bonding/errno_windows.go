//go:build windows

package bonding

import "syscall"

// Winsock reports network errors as WSAE* codes, which do not compare equal to
// the placeholder syscall.E* values Go defines on Windows.
const (
	errnoConnRefused     = syscall.Errno(10061) // WSAECONNREFUSED
	errnoNetUnreachable  = syscall.Errno(10051) // WSAENETUNREACH
	errnoHostUnreachable = syscall.Errno(10065) // WSAEHOSTUNREACH
	errnoAddrNotAvail    = syscall.Errno(10049) // WSAEADDRNOTAVAIL
	errnoNoDevice        = syscall.Errno(10050) // WSAENETDOWN
)
