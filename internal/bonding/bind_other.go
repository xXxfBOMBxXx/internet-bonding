//go:build !linux && !windows

package bonding

import "syscall"

// bindControl is a no-op on platforms without interface pinning support;
// connections are bound to the path's source address only.
func bindControl(Path) func(network, address string, c syscall.RawConn) error {
	return nil
}
