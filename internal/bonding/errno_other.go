//go:build !windows

package bonding

import "syscall"

const (
	errnoConnRefused     = syscall.ECONNREFUSED
	errnoNetUnreachable  = syscall.ENETUNREACH
	errnoHostUnreachable = syscall.EHOSTUNREACH
	errnoAddrNotAvail    = syscall.EADDRNOTAVAIL
	errnoNoDevice        = syscall.ENODEV
)
