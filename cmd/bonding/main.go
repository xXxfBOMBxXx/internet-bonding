package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/xXxfBOMBxXx/internet-bonding/internal/bonding"
	"github.com/xXxfBOMBxXx/internet-bonding/internal/gui"
)

var version = "dev"

func main() {
	listenAddress := flag.String("listen", "127.0.0.1:1080", "loopback address for the SOCKS5 proxy")
	guiMode := flag.Bool("gui", false, "start the local browser dashboard")
	guiAddress := flag.String("gui-listen", "127.0.0.1:8787", "loopback address for the browser dashboard")
	refreshInterval := flag.Duration("refresh", 5*time.Second, "network interface refresh interval")
	interfaceList := flag.String("interfaces", "", "comma-separated interface names to use (default: all physical interfaces)")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println(version)
		return
	}
	if *refreshInterval <= 0 {
		log.Fatal("refresh interval must be greater than zero")
	}
	var interfaces []string
	for _, name := range strings.Split(*interfaceList, ",") {
		if name = strings.TrimSpace(name); name != "" {
			interfaces = append(interfaces, name)
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if *guiMode {
		if err := gui.Run(ctx, gui.Config{
			ProxyAddress:  *listenAddress,
			ListenAddress: *guiAddress,
			Refresh:       *refreshInterval,
			Interfaces:    interfaces,
		}); err != nil {
			log.Fatal(err)
		}
		return
	}
	if err := runProxy(ctx, *listenAddress, *refreshInterval, interfaces); err != nil {
		log.Fatal(err)
	}
}

// runProxy serves the SOCKS5 proxy until ctx is canceled.
func runProxy(ctx context.Context, listenAddress string, refreshInterval time.Duration, interfaces []string) error {
	host, _, err := net.SplitHostPort(listenAddress)
	if err != nil {
		return fmt.Errorf("invalid listen address: %w", err)
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return errors.New("listen address must be a loopback IP address")
	}

	listener, err := net.Listen("tcp", listenAddress)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}

	selector := bonding.NewSelector(nil)
	var lastSummary string
	refresh := func() {
		paths, err := bonding.DiscoverPaths(interfaces)
		if err != nil {
			log.Printf("refresh network paths: %v", err)
			return
		}
		selector.Replace(paths)
		// Log only when the set of paths changes, not on every refresh.
		var summary strings.Builder
		for _, path := range paths {
			fmt.Fprintf(&summary, "  %s (%s)\n", path.Interface, path.SourceIP)
		}
		if summary.String() != lastSummary {
			lastSummary = summary.String()
			log.Printf("available egress paths: %d\n%s", len(paths), strings.TrimRight(lastSummary, "\n"))
		}
	}
	refresh()
	go func() {
		ticker := time.NewTicker(refreshInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				refresh()
			}
		}
	}()

	log.Printf("SOCKS5 proxy listening on %s", listener.Addr())
	server := bonding.NewServer(selector)
	serveDone := make(chan error, 1)
	go func() { serveDone <- server.Serve(listener) }()

	select {
	case <-ctx.Done():
		return server.Close()
	case err := <-serveDone:
		_ = server.Close()
		if err != nil {
			return fmt.Errorf("serve: %w", err)
		}
		return nil
	}
}
