//go:build linux

package main

import (
	"errors"
	"flag"
	"fngitlink/internal/gateway"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	sock := flag.String("socket", "", "fnOS gateway Unix socket")
	root := flag.String("data", "", "isolated repository directory")
	flag.Parse()
	if *sock == "" || *root == "" {
		log.Fatal("missing --socket or --data")
	}
	if err := os.MkdirAll(*root, 0700); err != nil {
		log.Fatal(err)
	}
	if f, err := os.Lstat(*sock); err == nil {
		if f.Mode()&os.ModeSocket == 0 {
			log.Fatal("gateway path occupied")
		}
		if c, e := net.DialTimeout("unix", *sock, time.Second); e == nil {
			c.Close()
			log.Fatal("already running")
		}
		if err = os.Remove(*sock); err != nil {
			log.Fatal(err)
		}
	}
	ln, err := net.Listen("unix", *sock)
	if err != nil {
		log.Fatal(err)
	}
	defer ln.Close()
	if err = os.Chmod(*sock, 0666); err != nil {
		log.Fatal(err)
	}
	srv := http.Server{Handler: gateway.New(*root), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 70 * time.Second}
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGTERM, syscall.SIGINT)
	go func() { <-ch; srv.Close() }()
	if err = srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
