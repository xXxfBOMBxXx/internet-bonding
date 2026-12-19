package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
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
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println(version)
		return
	}
	if *refreshInterval <= 0 {
		log.Fatal("refresh interval must be greater than zero")
	}
	if *guiMode {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		if err := gui.Run(ctx, gui.Config{
			ProxyAddress:  *listenAddress,
			ListenAddress: *guiAddress,
			Refresh:       *refreshInterval,
		}); err != nil {
			log.Fatal(err)
		}
		return
	}
	host, _, err := net.SplitHostPort(*listenAddress)
	if err != nil {
		log.Fatalf("invalid listen address: %v", err)
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		log.Fatal("listen address must be a loopback IP address")
	}

	listener, err := net.Listen("tcp", *listenAddress)
	if err != nil {
		log.Fatalf("listen: %v", err)
	}
	defer listener.Close()

	selector := bonding.NewSelector(nil)
	refresh := func() {
		paths, err := bonding.DiscoverPaths()
		if err != nil {
			log.Printf("refresh network paths: %v", err)
			return
		}
		selector.Replace(paths)
		log.Printf("available egress paths: %d", len(paths))
		for _, path := range paths {
			log.Printf("  %s (%s)", path.Interface, path.SourceIP)
		}
	}
	refresh()
	go func() {
		ticker := time.NewTicker(*refreshInterval)
		defer ticker.Stop()
		for range ticker.C {
			refresh()
		}
	}()

	log.Printf("SOCKS5 proxy listening on %s", listener.Addr())
	server := bonding.NewServer(selector)
	if err := server.Serve(listener); err != nil {
		log.Fatalf("serve: %v", err)
	}
}
