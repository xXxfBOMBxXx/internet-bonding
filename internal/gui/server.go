package gui

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/xXxfBOMBxXx/internet-bonding/internal/bonding"
)

//go:embed ui.html
var assets embed.FS

type Config struct {
	ProxyAddress  string
	ListenAddress string
	Refresh       time.Duration
	// Interfaces optionally restricts the proxy to the named network interfaces.
	Interfaces []string
}

type State struct {
	ProxyRunning  bool       `json:"proxyRunning"`
	ProxyAddress  string     `json:"proxyAddress"`
	Paths         []PathInfo `json:"paths"`
	RefreshError  string     `json:"refreshError,omitempty"`
	LastRefreshed time.Time  `json:"lastRefreshed,omitempty"`
}

type PathInfo struct {
	Interface string `json:"interface"`
	SourceIP  string `json:"sourceIp"`
}

type controller struct {
	mu            sync.RWMutex
	selector      *bonding.Selector
	interfaces    []string
	proxyAddress  string
	server        *bonding.Server
	listener      net.Listener
	serveDone     chan error
	paths         []PathInfo
	refreshError  string
	lastRefreshed time.Time
}

func newController(proxyAddress string) *controller {
	return &controller{
		selector:     bonding.NewSelector(nil),
		proxyAddress: proxyAddress,
		paths:        []PathInfo{},
	}
}

func (c *controller) refresh() error {
	c.mu.RLock()
	interfaces := c.interfaces
	c.mu.RUnlock()
	paths, err := bonding.DiscoverPaths(interfaces)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		c.refreshError = err.Error()
		return err
	}
	c.selector.Replace(paths)
	c.paths = make([]PathInfo, 0, len(paths))
	for _, path := range paths {
		c.paths = append(c.paths, PathInfo{
			Interface: path.Interface,
			SourceIP:  path.SourceIP.String(),
		})
	}
	c.refreshError = ""
	c.lastRefreshed = time.Now().UTC()
	return nil
}

func (c *controller) startProxy() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.listener != nil {
		return nil
	}
	listener, err := net.Listen("tcp", c.proxyAddress)
	if err != nil {
		return fmt.Errorf("listen for SOCKS5 proxy: %w", err)
	}
	done := make(chan error, 1)
	c.listener = listener
	c.serveDone = done
	c.proxyAddress = listener.Addr().String()
	server := bonding.NewServer(c.selector)
	c.server = server
	go func() {
		err := server.Serve(listener)
		done <- err
		c.mu.Lock()
		if c.listener == listener {
			c.listener = nil
			c.server = nil
			c.serveDone = nil
		}
		c.mu.Unlock()
	}()
	return nil
}

// stopProxy stops accepting clients and closes every active connection.
func (c *controller) stopProxy() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	server, listener, done := c.server, c.listener, c.serveDone
	if listener == nil {
		return nil
	}
	if err := server.Close(); err != nil {
		return fmt.Errorf("close SOCKS5 proxy: %w", err)
	}
	if err := <-done; err != nil {
		return fmt.Errorf("stop SOCKS5 proxy: %w", err)
	}
	if c.listener == listener {
		c.listener = nil
		c.server = nil
		c.serveDone = nil
	}
	return nil
}

func (c *controller) snapshot() State {
	c.mu.RLock()
	defer c.mu.RUnlock()
	address := c.proxyAddress
	if c.listener != nil {
		address = c.listener.Addr().String()
	}
	return State{
		ProxyRunning:  c.listener != nil,
		ProxyAddress:  address,
		Paths:         append([]PathInfo{}, c.paths...),
		RefreshError:  c.refreshError,
		LastRefreshed: c.lastRefreshed,
	}
}

type dashboard struct {
	controller *controller
	token      string
}

func Run(ctx context.Context, config Config) error {
	if config.Refresh <= 0 {
		return errors.New("refresh interval must be greater than zero")
	}
	if err := validateLoopbackAddress(config.ProxyAddress); err != nil {
		return fmt.Errorf("invalid proxy address: %w", err)
	}
	if err := validateLoopbackAddress(config.ListenAddress); err != nil {
		return fmt.Errorf("invalid GUI address: %w", err)
	}

	tokenBytes := make([]byte, 32)
	if _, err := rand.Read(tokenBytes); err != nil {
		return fmt.Errorf("generate GUI access token: %w", err)
	}
	token := hex.EncodeToString(tokenBytes)
	controller := newController(config.ProxyAddress)
	controller.interfaces = config.Interfaces
	if err := controller.refresh(); err != nil {
		log.Printf("refresh network paths: %v", err)
	}
	if err := controller.startProxy(); err != nil {
		return err
	}

	listener, err := net.Listen("tcp", config.ListenAddress)
	if err != nil {
		return errors.Join(fmt.Errorf("listen for GUI: %w", err), controller.stopProxy())
	}
	dashboard := &dashboard{controller: controller, token: token}
	server := &http.Server{
		Handler:           dashboard,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	serverDone := make(chan error, 1)
	go func() {
		serverDone <- server.Serve(listener)
	}()

	guiURL := url.URL{Scheme: "http", Host: listener.Addr().String(), Path: "/", RawQuery: "token=" + token}
	log.Printf("GUI available at %s", guiURL.String())
	log.Printf("SOCKS5 proxy listening on %s", controller.snapshot().ProxyAddress)

	ticker := time.NewTicker(config.Refresh)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return shutdown(server, controller)
		case err := <-serverDone:
			if errors.Is(err, http.ErrServerClosed) {
				return shutdown(server, controller)
			}
			return errors.Join(fmt.Errorf("GUI server: %w", err), controller.stopProxy())
		case <-ticker.C:
			if err := controller.refresh(); err != nil {
				log.Printf("refresh network paths: %v", err)
			}
		}
	}
}

func shutdown(server *http.Server, controller *controller) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	serverErr := server.Shutdown(ctx)
	proxyErr := controller.stopProxy()
	return errors.Join(serverErr, proxyErr)
}

func validateLoopbackAddress(address string) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return errors.New("address must use a loopback IP")
	}
	return nil
}

func (d *dashboard) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Reject non-loopback Host headers on every route to block DNS rebinding.
	if err := checkHost(r.Host); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	setSecurityHeaders(w)
	switch r.URL.Path {
	case "/":
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		http.ServeFileFS(w, r, assets, "ui.html")
	case "/api/state":
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		writeJSON(w, http.StatusOK, d.controller.snapshot())
	case "/api/proxy/start", "/api/proxy/stop":
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if err := d.authorize(r); err != nil {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
		var err error
		if r.URL.Path == "/api/proxy/start" {
			err = d.controller.startProxy()
		} else {
			err = d.controller.stopProxy()
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, d.controller.snapshot())
	default:
		http.NotFound(w, r)
	}
}

// checkHost accepts only loopback IPs and "localhost" as the request host.
func checkHost(hostport string) error {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		return errors.New("invalid request host")
	}
	if strings.EqualFold(host, "localhost") {
		return nil
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return errors.New("request host must be loopback")
	}
	return nil
}

func setSecurityHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Content-Security-Policy",
		"default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'; img-src data:; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
}

func (d *dashboard) authorize(r *http.Request) error {
	if err := checkHost(r.Host); err != nil {
		return err
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		parsed, err := url.Parse(origin)
		if err != nil || parsed.Scheme != "http" || !strings.EqualFold(parsed.Host, r.Host) {
			return errors.New("request origin does not match")
		}
	}
	provided := r.Header.Get("X-Internet-Bonding-Token")
	if len(provided) != len(d.token) || subtle.ConstantTimeCompare([]byte(provided), []byte(d.token)) != 1 {
		return errors.New("invalid GUI access token")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Printf("write GUI response: %v", err)
	}
}

var _ http.Handler = (*dashboard)(nil)
