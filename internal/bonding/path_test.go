package bonding

import (
	"net"
	"testing"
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
