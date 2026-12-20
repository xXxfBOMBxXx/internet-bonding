//go:build windows

package bonding

import (
	"syscall"
)

// ipUnicastIf is the IP_UNICAST_IF socket option (ws2ipdef.h).
const ipUnicastIf = 31

// bindControl pins the socket to the path's interface with IP_UNICAST_IF, so
// Windows sends traffic out of that interface rather than the lowest-metric
// route. For IPv4 the interface index must be passed in network byte order.
func bindControl(path Path) func(network, address string, c syscall.RawConn) error {
	return func(network, address string, c syscall.RawConn) error {
		index := uint32(path.Index)
		networkOrder := index<<24 | (index&0xff00)<<8 | (index>>8)&0xff00 | index>>24
		var bindErr error
		if err := c.Control(func(fd uintptr) {
			bindErr = syscall.SetsockoptInt(syscall.Handle(fd), syscall.IPPROTO_IP, ipUnicastIf, int(int32(networkOrder)))
		}); err != nil {
			return err
		}
		return bindErr
	}
}
