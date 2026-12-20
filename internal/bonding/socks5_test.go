package bonding

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"runtime"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

// plainDial dials without interface pinning so tests do not depend on real
// network interfaces.
func plainDial(ctx context.Context, network, address string, path Path) (net.Conn, error) {
	return (&net.Dialer{LocalAddr: &net.TCPAddr{IP: path.SourceIP}}).DialContext(ctx, network, address)
}

func startEcho(t *testing.T) net.Listener {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}()
		}
	}()
	return listener
}

func startProxy(t *testing.T, server *Server) string {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	return listener.Addr().String()
}

// socksConnect performs a SOCKS5 CONNECT to target and returns the client
// connection and the reply code.
func socksConnect(t *testing.T, proxy string, target net.Addr) (net.Conn, byte) {
	t.Helper()
	client, err := net.DialTimeout("tcp4", proxy, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	_ = client.SetDeadline(time.Now().Add(5 * time.Second))

	if _, err := client.Write([]byte{5, 1, 0}); err != nil {
		t.Fatal(err)
	}
	var methodResponse [2]byte
	if _, err := io.ReadFull(client, methodResponse[:]); err != nil {
		t.Fatal(err)
	}
	if methodResponse != [2]byte{5, 0} {
		t.Fatalf("method response = %v", methodResponse)
	}

	host, portText, err := net.SplitHostPort(target.String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	request := append([]byte{5, commandConnect, 0, 1}, net.ParseIP(host).To4()...)
	request = binary.BigEndian.AppendUint16(request, uint16(port))
	if _, err := client.Write(request); err != nil {
		t.Fatal(err)
	}
	var reply [10]byte
	if _, err := io.ReadFull(client, reply[:]); err != nil {
		t.Fatal(err)
	}
	return client, reply[1]
}

func testPath(name string, last byte) Path {
	return Path{Interface: name, Index: int(last), SourceIP: net.IPv4(127, 0, 0, last)}
}

func TestSOCKS5ConnectAndRelay(t *testing.T) {
	echo := startEcho(t)
	server := NewServer(NewSelector([]Path{testPath("test", 1)}))
	server.dial = plainDial
	client, code := socksConnect(t, startProxy(t, server), echo.Addr())
	if code != 0 {
		t.Fatalf("CONNECT reply code = %d, want 0", code)
	}

	const payload = "bonding proxy test"
	if _, err := io.WriteString(client, payload); err != nil {
		t.Fatal(err)
	}
	echoed := make([]byte, len(payload))
	if _, err := io.ReadFull(client, echoed); err != nil {
		t.Fatal(err)
	}
	if string(echoed) != payload {
		t.Fatalf("echo = %q, want %q", echoed, payload)
	}
}

func TestConnectFailsOverToHealthyPath(t *testing.T) {
	echo := startEcho(t)
	broken, healthy := testPath("broken", 1), testPath("healthy", 2)
	selector := NewSelector([]Path{broken, healthy})
	server := NewServer(selector)
	var brokenDials atomic.Int32
	server.dial = func(ctx context.Context, network, address string, path Path) (net.Conn, error) {
		if path.Interface == "broken" {
			brokenDials.Add(1)
			return nil, &net.OpError{Op: "dial", Err: context.DeadlineExceeded}
		}
		return plainDial(ctx, network, address, path)
	}
	proxy := startProxy(t, server)

	for i := 0; i < 4; i++ {
		client, code := socksConnect(t, proxy, echo.Addr())
		if code != 0 {
			t.Fatalf("connection %d: reply code = %d, want 0 via failover", i, code)
		}
		client.Close()
	}
	// After the first timeout the broken path is demoted, so it is not retried
	// first for every later connection.
	if got := brokenDials.Load(); got != 1 {
		t.Fatalf("broken path dialed %d times, want 1 (demoted after first failure)", got)
	}
}

func TestReplyCodes(t *testing.T) {
	echo := startEcho(t)
	closedListener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedAddr := closedListener.Addr()
	closedListener.Close() // nothing listens here: connection refused

	t.Run("refused", func(t *testing.T) {
		server := NewServer(NewSelector([]Path{testPath("test", 1)}))
		server.dial = plainDial
		_, code := socksConnect(t, startProxy(t, server), closedAddr)
		if code != replyConnectionRefused {
			t.Fatalf("reply code = %d, want %d", code, replyConnectionRefused)
		}
	})
	t.Run("no paths", func(t *testing.T) {
		server := NewServer(NewSelector(nil))
		_, code := socksConnect(t, startProxy(t, server), echo.Addr())
		if code != replyNetworkUnreachable {
			t.Fatalf("reply code = %d, want %d", code, replyNetworkUnreachable)
		}
	})
	t.Run("timeout", func(t *testing.T) {
		server := NewServer(NewSelector([]Path{testPath("test", 1)}))
		server.dial = func(context.Context, string, string, Path) (net.Conn, error) {
			return nil, context.DeadlineExceeded
		}
		_, code := socksConnect(t, startProxy(t, server), echo.Addr())
		if code != replyTTLExpired {
			t.Fatalf("reply code = %d, want %d", code, replyTTLExpired)
		}
	})
}

func TestIPv6RequestIsRejected(t *testing.T) {
	server := NewServer(NewSelector([]Path{testPath("test", 1)}))
	client, err := net.Dial("tcp4", startProxy(t, server))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	_ = client.SetDeadline(time.Now().Add(2 * time.Second))
	_, _ = client.Write([]byte{5, 1, 0})
	var method [2]byte
	_, _ = io.ReadFull(client, method[:])
	_, _ = client.Write(append([]byte{5, commandConnect, 0, 4}, make([]byte, 18)...))
	var reply [10]byte
	if _, err := io.ReadFull(client, reply[:]); err != nil {
		t.Fatal(err)
	}
	if reply[1] != replyAddressUnsupported {
		t.Fatalf("reply code = %d, want %d", reply[1], replyAddressUnsupported)
	}
}

func TestCloseTearsDownActiveConnections(t *testing.T) {
	echo := startEcho(t)
	server := NewServer(NewSelector([]Path{testPath("test", 1)}))
	server.dial = plainDial
	client, code := socksConnect(t, startProxy(t, server), echo.Addr())
	if code != 0 {
		t.Fatalf("CONNECT reply code = %d", code)
	}

	closed := make(chan error, 1)
	go func() { closed <- server.Close() }()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatalf("Close() error = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Close() did not return while a tunnel was open")
	}

	_ = client.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, err := client.Read(make([]byte, 1))
	var netErr net.Error
	if err == nil || (errors.As(err, &netErr) && netErr.Timeout()) {
		t.Fatalf("active client was not closed by Close(), read error = %v", err)
	}
}

func TestDialViaPathPinsToInterface(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("interface pinning is exercised on Linux only")
	}
	interfaces, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	var loopback *net.Interface
	for i := range interfaces {
		if interfaces[i].Flags&net.FlagLoopback != 0 && interfaces[i].Flags&net.FlagUp != 0 {
			loopback = &interfaces[i]
			break
		}
	}
	if loopback == nil {
		t.Skip("no loopback interface")
	}
	echo := startEcho(t)
	path := Path{Interface: loopback.Name, Index: loopback.Index, SourceIP: net.IPv4(127, 0, 0, 1)}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := dialViaPath(ctx, "tcp4", echo.Addr().String(), path)
	if err != nil {
		t.Fatalf("dialViaPath through %s: %v", loopback.Name, err)
	}
	conn.Close()

	missing := Path{Interface: "nonexistent0", Index: 999, SourceIP: net.IPv4(127, 0, 0, 1)}
	if conn, err := dialViaPath(ctx, "tcp4", echo.Addr().String(), missing); err == nil {
		conn.Close()
		t.Skip("kernel allowed binding to a nonexistent device (fallback path)")
	}
}
