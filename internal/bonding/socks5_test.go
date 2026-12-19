package bonding

import (
	"encoding/binary"
	"io"
	"net"
	"strconv"
	"testing"
	"time"
)

func TestSOCKS5ConnectAndRelay(t *testing.T) {
	echoListener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echoListener.Close()
	go func() {
		conn, err := echoListener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = io.Copy(conn, conn)
	}()

	proxyListener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer proxyListener.Close()

	selector := NewSelector([]Path{{Interface: "test", SourceIP: net.ParseIP("127.0.0.1")}})
	server := NewServer(selector)
	go func() { _ = server.Serve(proxyListener) }()

	client, err := net.DialTimeout("tcp4", proxyListener.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	_ = client.SetDeadline(time.Now().Add(2 * time.Second))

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

	host, portText, err := net.SplitHostPort(echoListener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	ip := net.ParseIP(host).To4()
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	request := []byte{5, commandConnect, 0, 1}
	request = append(request, ip...)
	var portBytes [2]byte
	binary.BigEndian.PutUint16(portBytes[:], uint16(port))
	request = append(request, portBytes[:]...)
	if _, err := client.Write(request); err != nil {
		t.Fatal(err)
	}
	var connectResponse [10]byte
	if _, err := io.ReadFull(client, connectResponse[:]); err != nil {
		t.Fatal(err)
	}
	if connectResponse[1] != 0 {
		t.Fatalf("CONNECT reply code = %d, want 0", connectResponse[1])
	}

	const payload = "bonding proxy test"
	if _, err := io.WriteString(client, payload); err != nil {
		t.Fatal(err)
	}
	echo := make([]byte, len(payload))
	if _, err := io.ReadFull(client, echo); err != nil {
		t.Fatal(err)
	}
	if string(echo) != payload {
		t.Fatalf("echo = %q, want %q", echo, payload)
	}
}
