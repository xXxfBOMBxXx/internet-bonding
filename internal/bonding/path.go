package bonding

import (
	"errors"
	"net"
	"sync"
)

// Path identifies a source address that can be used to originate a connection.
type Path struct {
	Interface string
	SourceIP  net.IP
}

// DiscoverPaths returns active, non-loopback interfaces with usable IPv4
// addresses. Binding a source address encourages the OS to use that interface;
// it does not guarantee policy routing on every host.
func DiscoverPaths() ([]Path, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}

	var paths []Path
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, address := range addresses {
			ipNet, ok := address.(*net.IPNet)
			if !ok {
				continue
			}
			ip := ipNet.IP.To4()
			if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || !ip.IsGlobalUnicast() {
				continue
			}
			paths = append(paths, Path{Interface: iface.Name, SourceIP: append(net.IP(nil), ip...)})
		}
	}
	return paths, nil
}

// Selector distributes new TCP connections round-robin across discovered paths.
type Selector struct {
	mu      sync.Mutex
	paths   []Path
	nextIdx int
}

func NewSelector(paths []Path) *Selector {
	s := &Selector{}
	s.Replace(paths)
	return s
}

func (s *Selector) Replace(paths []Path) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.paths = append([]Path(nil), paths...)
	if len(s.paths) == 0 {
		s.nextIdx = 0
	} else {
		s.nextIdx %= len(s.paths)
	}
}

func (s *Selector) Next() (Path, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.paths) == 0 {
		return Path{}, errors.New("no active IPv4 egress paths")
	}
	path := s.paths[s.nextIdx]
	s.nextIdx = (s.nextIdx + 1) % len(s.paths)
	return path, nil
}
