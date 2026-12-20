package bonding

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"strconv"
	"sync"
	"syscall"
	"time"
)

const (
	socksVersion   = 5
	authNoAuth     = 0
	commandConnect = 1
)

const (
	// handshakeTimeout bounds the SOCKS5 negotiation with the client.
	handshakeTimeout = 10 * time.Second
	// attemptTimeout bounds one outbound dial through a single path.
	attemptTimeout = 6 * time.Second
	// connectTimeout bounds all dial attempts for one client request.
	connectTimeout = 15 * time.Second
)

// SOCKS5 reply codes (RFC 1928, section 6).
const (
	replyFailure            = 1
	replyNetworkUnreachable = 3
	replyHostUnreachable    = 4
	replyConnectionRefused  = 5
	replyTTLExpired         = 6
	replyCommandUnsupported = 7
	replyAddressUnsupported = 8
)

// DialFunc opens an outbound TCP connection to address through the given path.
type DialFunc func(ctx context.Context, network, address string, path Path) (net.Conn, error)

type Server struct {
	selector *Selector
	dial     DialFunc
	ctx      context.Context // canceled by Close to abort in-flight dials
	cancel   context.CancelFunc

	mu       sync.Mutex
	listener net.Listener
	conns    map[net.Conn]struct{}
	closed   bool
	handlers sync.WaitGroup
}

func NewServer(selector *Selector) *Server {
	ctx, cancel := context.WithCancel(context.Background())
	return &Server{
		selector: selector,
		dial:     dialViaPath,
		ctx:      ctx,
		cancel:   cancel,
		conns:    make(map[net.Conn]struct{}),
	}
}

// dialViaPath dials through the path's interface: it binds the source address
// and, where supported, pins the socket to the interface.
func dialViaPath(ctx context.Context, network, address string, path Path) (net.Conn, error) {
	dialer := net.Dialer{
		Timeout:   attemptTimeout,
		LocalAddr: &net.TCPAddr{IP: path.SourceIP},
		Control:   bindControl(path),
	}
	return dialer.DialContext(ctx, network, address)
}

// Serve accepts SOCKS5 clients until the listener is closed or Close is called.
func (s *Server) Serve(listener net.Listener) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = listener.Close()
		return nil
	}
	s.listener = listener
	s.mu.Unlock()

	var backoff time.Duration
	for {
		conn, err := listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() {
				// Transient (for example running out of file descriptors): retry.
				if backoff == 0 {
					backoff = 5 * time.Millisecond
				} else if backoff < time.Second {
					backoff *= 2
				}
				log.Printf("SOCKS5 accept: %v; retrying in %v", err, backoff)
				time.Sleep(backoff)
				continue
			}
			return fmt.Errorf("accept SOCKS5 connection: %w", err)
		}
		backoff = 0
		if !s.track(conn) {
			_ = conn.Close()
			return nil
		}
		s.handlers.Add(1)
		go func() {
			defer s.handlers.Done()
			defer s.untrack(conn)
			if err := s.handle(conn); err != nil {
				log.Printf("SOCKS5 connection: %v", err)
			}
		}()
	}
}

// Close stops accepting clients, closes every active connection and waits for
// their handlers to finish.
func (s *Server) Close() error {
	s.cancel()
	s.mu.Lock()
	s.closed = true
	listener := s.listener
	for conn := range s.conns {
		_ = conn.Close()
	}
	s.mu.Unlock()

	var err error
	if listener != nil {
		if cerr := listener.Close(); cerr != nil && !errors.Is(cerr, net.ErrClosed) {
			err = cerr
		}
	}
	s.handlers.Wait()
	return err
}

func (s *Server) track(conn net.Conn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	s.conns[conn] = struct{}{}
	return true
}

func (s *Server) untrack(conn net.Conn) {
	s.mu.Lock()
	delete(s.conns, conn)
	s.mu.Unlock()
}

func (s *Server) handle(client net.Conn) error {
	defer client.Close()
	if err := client.SetDeadline(time.Now().Add(handshakeTimeout)); err != nil {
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
		reply := byte(replyFailure)
		if errors.Is(err, errUnsupportedCommand) {
			reply = replyCommandUnsupported
		} else if errors.Is(err, errUnsupportedAddress) {
			reply = replyAddressUnsupported
		}
		_ = writeReply(client, reply)
		discardPending(client)
		return err
	}

	upstream, err := s.connect(destination)
	if err != nil {
		_ = writeReply(client, replyForError(err))
		return fmt.Errorf("connect to %s: %w", destination, err)
	}
	defer upstream.Close()
	if !s.track(upstream) {
		_ = writeReply(client, replyFailure)
		return errors.New("server is shutting down")
	}
	defer s.untrack(upstream)
	if err := client.SetDeadline(time.Time{}); err != nil {
		_ = writeReply(client, replyFailure)
		return err
	}
	if err := writeReply(client, 0); err != nil {
		return err
	}

	relay(client, upstream)
	return nil
}

// discardPending drains request bytes we did not parse before closing. Closing
// a socket with unread data makes some stacks (Windows) send a reset that can
// destroy the error reply before the client reads it.
func discardPending(conn net.Conn) {
	_ = conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	_, _ = io.Copy(io.Discard, io.LimitReader(conn, 512))
}

// connect dials destination through each candidate path in turn, starting with
// the next one in rotation, and reports path health back to the selector.
func (s *Server) connect(destination string) (net.Conn, error) {
	candidates := s.selector.Candidates()
	if len(candidates) == 0 {
		return nil, errNoPaths
	}
	ctx, cancel := context.WithTimeout(s.ctx, connectTimeout)
	defer cancel()

	var lastErr error
	for _, path := range candidates {
		conn, err := s.dial(ctx, "tcp4", destination, path)
		if err == nil {
			s.selector.ReportSuccess(path)
			return conn, nil
		}
		lastErr = err
		if isPathError(err) {
			s.selector.ReportFailure(path)
		}
		if isDestinationError(err) || ctx.Err() != nil {
			break // another path will not change the outcome
		}
	}
	return nil, lastErr
}

var errNoPaths = errors.New("no active IPv4 egress paths")

// isPathError reports whether err says the path itself is unusable, as opposed
// to the destination refusing or not existing.
func isPathError(err error) bool {
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	return errors.Is(err, errnoNetUnreachable) || errors.Is(err, errnoAddrNotAvail) ||
		errors.Is(err, errnoNoDevice) || errors.Is(err, syscall.EPERM)
}

// isDestinationError reports errors that every path would hit alike.
func isDestinationError(err error) bool {
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
		return true
	}
	return errors.Is(err, errnoConnRefused)
}

// replyForError maps a dial error to the closest SOCKS5 reply code.
func replyForError(err error) byte {
	var dnsErr *net.DNSError
	switch {
	case errors.Is(err, errNoPaths), errors.Is(err, errnoNetUnreachable):
		return replyNetworkUnreachable
	case errors.As(err, &dnsErr) && dnsErr.IsNotFound, errors.Is(err, errnoHostUnreachable):
		return replyHostUnreachable
	case errors.Is(err, errnoConnRefused):
		return replyConnectionRefused
	case errors.Is(err, context.DeadlineExceeded):
		return replyTTLExpired
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return replyTTLExpired
	}
	return replyFailure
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
