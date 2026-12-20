package bonding

import (
	"net"
	"testing"
	"time"
)

func TestSelectorRoundRobinAndReplace(t *testing.T) {
	first := Path{Interface: "one", SourceIP: net.IPv4(192, 0, 2, 1)}
	second := Path{Interface: "two", SourceIP: net.IPv4(192, 0, 2, 2)}
	selector := NewSelector([]Path{first, second})

	for _, want := range []Path{first, second, first} {
		got, err := selector.Next()
		if err != nil {
			t.Fatalf("Next() error = %v", err)
		}
		if got.Interface != want.Interface {
			t.Fatalf("Next() interface = %q, want %q", got.Interface, want.Interface)
		}
	}

	selector.Replace([]Path{second})
	got, err := selector.Next()
	if err != nil {
		t.Fatalf("Next() after Replace error = %v", err)
	}
	if got.Interface != second.Interface {
		t.Fatalf("Next() after Replace interface = %q, want %q", got.Interface, second.Interface)
	}
}

func TestSelectorWithoutPaths(t *testing.T) {
	_, err := NewSelector(nil).Next()
	if err == nil {
		t.Fatal("Next() with no paths succeeded")
	}
}

func TestSelectorCandidatesRotateAndDemoteFailures(t *testing.T) {
	a, b, c := testPath("a", 1), testPath("b", 2), testPath("c", 3)
	selector := NewSelector([]Path{a, b, c})
	now := time.Unix(1000, 0)
	selector.now = func() time.Time { return now }

	names := func(paths []Path) string {
		var out string
		for _, p := range paths {
			out += p.Interface
		}
		return out
	}
	if got := names(selector.Candidates()); got != "abc" {
		t.Fatalf("first candidates = %s, want abc", got)
	}
	if got := names(selector.Candidates()); got != "bca" {
		t.Fatalf("second candidates = %s, want bca (rotated)", got)
	}

	selector.ReportFailure(c)
	for i := 0; i < 3; i++ {
		got := selector.Candidates()
		if got[len(got)-1].Interface != "c" {
			t.Fatalf("failed path not tried last: %s", names(got))
		}
	}

	now = now.Add(failureCooldown + time.Second)
	seenFirst := false
	for i := 0; i < 3; i++ {
		if selector.Candidates()[0].Interface == "c" {
			seenFirst = true
		}
	}
	if !seenFirst {
		t.Fatal("path was not restored after the cooldown expired")
	}

	selector.ReportFailure(a)
	selector.ReportSuccess(a)
	selector.Replace([]Path{b})
	if len(selector.failed) != 0 {
		t.Fatalf("failure records not pruned: %v", selector.failed)
	}
	if selector.Len() != 1 {
		t.Fatalf("Len() = %d, want 1", selector.Len())
	}
}

func TestPathsFromInterfaces(t *testing.T) {
	up := net.FlagUp
	interfaces := []net.Interface{
		{Index: 1, Name: "lo", Flags: up | net.FlagLoopback},
		{Index: 2, Name: "eth0", Flags: up},
		{Index: 3, Name: "wlan0", Flags: up},
		{Index: 4, Name: "docker0", Flags: up},
		{Index: 5, Name: "vEthernet (Default Switch)", Flags: up},
		{Index: 6, Name: "tun0", Flags: up},
		{Index: 7, Name: "eth1", Flags: 0},  // down
		{Index: 8, Name: "eth2", Flags: up}, // link-local only
		{Index: 9, Name: "Wi-Fi", Flags: up},
	}
	addrs := map[string][]net.Addr{
		"lo":                         {&net.IPNet{IP: net.IPv4(127, 0, 0, 1), Mask: net.CIDRMask(8, 32)}},
		"eth0":                       {&net.IPNet{IP: net.ParseIP("fe80::1"), Mask: net.CIDRMask(64, 128)}, &net.IPNet{IP: net.IPv4(192, 168, 1, 10), Mask: net.CIDRMask(24, 32)}, &net.IPNet{IP: net.IPv4(192, 168, 1, 11), Mask: net.CIDRMask(24, 32)}},
		"wlan0":                      {&net.IPNet{IP: net.IPv4(10, 0, 0, 5), Mask: net.CIDRMask(24, 32)}},
		"docker0":                    {&net.IPNet{IP: net.IPv4(172, 17, 0, 1), Mask: net.CIDRMask(16, 32)}},
		"vEthernet (Default Switch)": {&net.IPNet{IP: net.IPv4(172, 20, 0, 1), Mask: net.CIDRMask(20, 32)}},
		"tun0":                       {&net.IPNet{IP: net.IPv4(10, 8, 0, 2), Mask: net.CIDRMask(24, 32)}},
		"eth1":                       {&net.IPNet{IP: net.IPv4(192, 168, 2, 10), Mask: net.CIDRMask(24, 32)}},
		"eth2":                       {&net.IPNet{IP: net.IPv4(169, 254, 3, 3), Mask: net.CIDRMask(16, 32)}},
		"Wi-Fi":                      {&net.IPNet{IP: net.IPv4(192, 168, 43, 7), Mask: net.CIDRMask(24, 32)}},
	}
	lookup := func(iface net.Interface) ([]net.Addr, error) { return addrs[iface.Name], nil }

	var got []string
	for _, p := range pathsFromInterfaces(interfaces, nil, lookup) {
		got = append(got, p.Interface+"="+p.SourceIP.String())
	}
	want := []string{"eth0=192.168.1.10", "wlan0=10.0.0.5", "Wi-Fi=192.168.43.7"}
	if len(got) != len(want) {
		t.Fatalf("default paths = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("default paths = %v, want %v", got, want)
		}
	}

	only := pathsFromInterfaces(interfaces, []string{" TUN0 ", "wlan0"}, lookup)
	if len(only) != 2 || only[0].Interface != "wlan0" || only[1].Interface != "tun0" {
		t.Fatalf("explicit interface selection = %v", only)
	}
}
