package bonding

import (
	"errors"
	"net"
	"strings"
	"sync"
	"time"
)

// failureCooldown is how long a path that failed with a path-level error
// (timeout, unreachable network, vanished source address) is tried last.
const failureCooldown = 15 * time.Second

// Path identifies a network interface and the source address used to
// originate connections through it.
type Path struct {
	Interface string
	Index     int
	SourceIP  net.IP
}

func (p Path) key() string { return p.Interface + "|" + p.SourceIP.String() }

// virtualNameParts are substrings (matched case-insensitively against the
// interface name) of virtual, bridge, tunnel and container interfaces. They are
// skipped by default because they are not independent internet uplinks and
// round-robining over them breaks connections.
var virtualNameParts = []string{
	"docker", "veth", "br-", "virbr", "vmnet", "vboxnet", "vethernet",
	"vmware", "virtualbox", "hyper-v", "loopback", "pseudo", "isatap",
	"teredo", "podman", "cni", "flannel", "lxc", "lxd", "tailscale",
	"wireguard", "tun", "tap", "wg", "zt", "utun", "awdl", "llw", "bridge",
}

func isVirtualInterface(name string) bool {
	lower := strings.ToLower(name)
	for _, part := range virtualNameParts {
		if strings.HasPrefix(lower, part) || (len(part) > 3 && strings.Contains(lower, part)) {
			return true
		}
	}
	return false
}

// DiscoverPaths returns one path per active, non-loopback interface that has a
// usable global-unicast IPv4 address. When only is non-empty, just the named
// interfaces are returned (case-insensitive) and the virtual-interface filter
// is not applied; otherwise virtual interfaces are skipped.
//
// The connection is pinned to the interface where the platform supports it
// (see dialer binding); the source address alone does not guarantee which
// interface the OS routes through.
func DiscoverPaths(only []string) ([]Path, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	return pathsFromInterfaces(interfaces, only, func(iface net.Interface) ([]net.Addr, error) {
		return iface.Addrs()
	}), nil
}

func pathsFromInterfaces(interfaces []net.Interface, only []string, addrs func(net.Interface) ([]net.Addr, error)) []Path {
	wanted := make(map[string]bool, len(only))
	for _, name := range only {
		if name = strings.ToLower(strings.TrimSpace(name)); name != "" {
			wanted[name] = true
		}
	}

	var paths []Path
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		if len(wanted) > 0 {
			if !wanted[strings.ToLower(iface.Name)] {
				continue
			}
		} else if isVirtualInterface(iface.Name) {
			continue
		}
		addresses, err := addrs(iface)
		if err != nil {
			continue
		}
		for _, address := range addresses {
			ipNet, ok := address.(*net.IPNet)
			if !ok {
				continue
			}
			ip := ipNet.IP.To4()
			if ip == nil || !ip.IsGlobalUnicast() || ip.IsLinkLocalUnicast() {
				continue
			}
			paths = append(paths, Path{Interface: iface.Name, Index: iface.Index, SourceIP: append(net.IP(nil), ip...)})
			break // one path per interface
		}
	}
	return paths
}

// Selector distributes new TCP connections round-robin across discovered paths
// and temporarily demotes paths that fail.
type Selector struct {
	mu      sync.Mutex
	paths   []Path
	nextIdx int
	failed  map[string]time.Time
	now     func() time.Time
}

func NewSelector(paths []Path) *Selector {
	s := &Selector{failed: map[string]time.Time{}, now: time.Now}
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
	live := make(map[string]bool, len(s.paths))
	for _, p := range s.paths {
		live[p.key()] = true
	}
	for key := range s.failed {
		if !live[key] {
			delete(s.failed, key)
		}
	}
}

// Len reports the number of known paths.
func (s *Selector) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.paths)
}

// Next returns the next path in round-robin order, ignoring path health.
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

// Candidates returns every path in the order a new connection should try
// them: round-robin rotation, with recently failed paths moved to the end.
// Each call advances the rotation by one path.
func (s *Selector) Candidates() []Path {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(s.paths)
	if n == 0 {
		return nil
	}
	now := s.now()
	ordered := make([]Path, 0, n)
	var cooling []Path
	for i := 0; i < n; i++ {
		p := s.paths[(s.nextIdx+i)%n]
		if failedAt, ok := s.failed[p.key()]; ok && now.Sub(failedAt) < failureCooldown {
			cooling = append(cooling, p)
			continue
		}
		ordered = append(ordered, p)
	}
	s.nextIdx = (s.nextIdx + 1) % n
	return append(ordered, cooling...)
}

// ReportFailure marks a path as unhealthy for failureCooldown.
func (s *Selector) ReportFailure(p Path) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failed[p.key()] = s.now()
}

// ReportSuccess clears any failure recorded for the path.
func (s *Selector) ReportSuccess(p Path) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.failed, p.key())
}
