package bonding

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"strconv"
	"sync"
	"time"
)

const (
	socksVersion   = 5
	authNoAuth     = 0
	commandConnect = 1
)

type DialFunc func(network, address string, localAddress *net.TCPAddr) (net.Conn, error)

type Server struct {
	selector *Selector
	dial     DialFunc
}

func NewServer(selector *Selector) *Server {
	return &Server{
		selector: selector,
		dial: func(network, address string, localAddress *net.TCPAddr) (net.Conn, error) {
			return (&net.Dialer{LocalAddr: localAddress}).Dial(network, address)
		},
	}
}

func (s *Server) Serve(listener net.Listener) error {
	for {
		conn, err := listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			return fmt.Errorf("accept SOCKS5 connection: %w", err)
		}
		go func() {
			if err := s.handle(conn); err != nil {
				log.Printf("SOCKS5 connection: %v", err)
			}
		}()
	}
}

func (s *Server) handle(client net.Conn) error {
	defer client.Close()
	if err := client.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		return err
	}

	var greeting [2]byte
	if _, err := io.ReadFull(client, greeting[:]); err != nil {
		return err
	}
	if greeting[0] != socksVersion {
		return errors.New("unsupported SOCKS version")
	}
	methods := make([]byte, int(greeting[1]))
	if _, err := io.ReadFull(client, methods); err != nil {
		return err
	}
	if !contains(methods, authNoAuth) {
		_, _ = client.Write([]byte{socksVersion, 0xff})
		return errors.New("client does not offer no-authentication mode")
	}
	if _, err := client.Write([]byte{socksVersion, authNoAuth}); err != nil {
		return err
	}

	destination, err := readConnectRequest(client)
	if err != nil {
		var reply byte = 1
		if errors.Is(err, errUnsupportedCommand) {
			reply = 7
		} else if errors.Is(err, errUnsupportedAddress) {
			reply = 8
		}
		_ = writeReply(client, reply)
		return err
	}

	var upstream net.Conn
	var lastErr error
	pathCount := s.pathCount()
	if pathCount == 0 {
		lastErr = errors.New("no active IPv4 egress paths")
	}
	for range pathCount {
		path, err := s.selector.Next()
		if err != nil {
			lastErr = err
			break
		}
		upstream, lastErr = s.dial("tcp4", destination, &net.TCPAddr{IP: path.SourceIP})
		if lastErr == nil {
			break
		}
	}
	if lastErr != nil {
		_ = writeReply(client, 1)
		return fmt.Errorf("connect to %s: %w", destination, lastErr)
	}
	defer upstream.Close()
	if err := client.SetDeadline(time.Time{}); err != nil {
		_ = writeReply(client, 1)
		return err
	}
	if err := writeReply(client, 0); err != nil {
		return err
	}

	relay(client, upstream)
	return nil
}

func (s *Server) pathCount() int {
	s.selector.mu.Lock()
	defer s.selector.mu.Unlock()
	return len(s.selector.paths)
}

var (
	errUnsupportedCommand = errors.New("unsupported SOCKS command")
	errUnsupportedAddress = errors.New("unsupported SOCKS address type")
)

func readConnectRequest(reader io.Reader) (string, error) {
	var header [4]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return "", err
	}
	if header[0] != socksVersion {
		return "", errors.New("unsupported SOCKS version in request")
	}
	if header[1] != commandConnect {
		return "", errUnsupportedCommand
	}
	if header[2] != 0 {
		return "", errors.New("invalid reserved byte in SOCKS request")
	}

	var host string
	switch header[3] {
	case 1:
		address := make([]byte, net.IPv4len)
		if _, err := io.ReadFull(reader, address); err != nil {
			return "", err
		}
		host = net.IP(address).String()
	case 3:
		var length [1]byte
		if _, err := io.ReadFull(reader, length[:]); err != nil {
			return "", err
		}
		if length[0] == 0 {
			return "", errors.New("empty domain in SOCKS request")
		}
		domain := make([]byte, int(length[0]))
		if _, err := io.ReadFull(reader, domain); err != nil {
			return "", err
		}
		host = string(domain)
	case 4:
		return "", errUnsupportedAddress
	default:
		return "", errUnsupportedAddress
	}

	var portBytes [2]byte
	if _, err := io.ReadFull(reader, portBytes[:]); err != nil {
		return "", err
	}
	port := binary.BigEndian.Uint16(portBytes[:])
	if port == 0 {
		return "", errors.New("destination port must be non-zero")
	}
	return net.JoinHostPort(host, strconv.Itoa(int(port))), nil
}

func writeReply(writer io.Writer, reply byte) error {
	_, err := writer.Write([]byte{socksVersion, reply, 0, 1, 0, 0, 0, 0, 0, 0})
	return err
}

func contains(values []byte, value byte) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}

func relay(client, upstream net.Conn) {
	var once sync.Once
	closeWrite := func(conn net.Conn) {
		if tcp, ok := conn.(*net.TCPConn); ok {
			_ = tcp.CloseWrite()
		} else {
			once.Do(func() { _ = conn.Close() })
		}
	}
	var directions sync.WaitGroup
	directions.Add(2)
	go func() {
		defer directions.Done()
		_, _ = io.Copy(upstream, client)
		closeWrite(upstream)
	}()
	go func() {
		defer directions.Done()
		_, _ = io.Copy(client, upstream)
		closeWrite(client)
	}()
	directions.Wait()
}
