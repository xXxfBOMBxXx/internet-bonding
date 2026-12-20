//go:build linux

package bonding

import (
	"errors"
	"log"
	"sync"
	"syscall"
)

var warnBindOnce sync.Once

// bindControl pins the socket to the path's network interface with
// SO_BINDTODEVICE, so the kernel routes through that interface instead of the
// default route. Unprivileged use needs Linux 5.7+; on older kernels without
// CAP_NET_RAW it falls back to source-address binding and logs a warning once.
func bindControl(path Path) func(network, address string, c syscall.RawConn) error {
	return func(network, address string, c syscall.RawConn) error {
		var bindErr error
		if err := c.Control(func(fd uintptr) {
			bindErr = syscall.SetsockoptString(int(fd), syscall.SOL_SOCKET, syscall.SO_BINDTODEVICE, path.Interface)
		}); err != nil {
			return err
		}
		if bindErr != nil {
			if errors.Is(bindErr, syscall.EPERM) {
				warnBindOnce.Do(func() {
					log.Printf("warning: cannot pin connections to interfaces (SO_BINDTODEVICE: %v); "+
						"falling back to source-address binding. Run as root or grant CAP_NET_RAW.", bindErr)
				})
				return nil
			}
			return bindErr
		}
		return nil
	}
}
