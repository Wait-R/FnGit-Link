//go:build linux

package main

import (
	"context"
	"errors"
	"flag"
	"fngitlink/internal/gateway"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"time"
)

var release string

func main() {
	sock := flag.String("socket", "", "fnOS gateway Unix socket")
	root := flag.String("data", "", "isolated repository directory")
	unified := flag.Bool("gateway", false, "run the standalone HTTP gateway")
	flag.Parse()
	if *sock == "" || *root == "" {
		log.Fatal("missing --socket or --data")
	}
	var storage *gateway.Location
	var err error
	if *unified {
		err = os.MkdirAll(*root, 0700)
	} else {
		storage, err = gateway.OpenLocation(*root, os.Getenv("TRIM_DATA_ACCESSIBLE_PATHS"))
	}
	if err != nil {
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
	var ready atomic.Pointer[gateway.Gateway]
	syncCtx, cancelSync := context.WithCancel(context.Background())
	defer cancelSync()
	usageStopped := make(chan struct{})
	go func() {
		var g *gateway.Gateway
		if *unified {
			g = gateway.NewUnified(*root, os.Getenv("FNGATEWAY_OWNER"))
		} else {
			g = gateway.New(storage.Activate())
			g.SetLocation(storage)
		}
		if release != "" {
			if *unified {
				g.SetServerRelease(release)
			}
			exe, err := os.Executable()
			if err != nil {
				log.Fatal(err)
			}
			clientRelease := release
			if *unified && gateway.BuiltinClientRelease != "" {
				clientRelease = gateway.BuiltinClientRelease
			}
			if err := g.LoadHelpers(filepath.Join(filepath.Dir(exe), "helpers"), clientRelease); err != nil {
				log.Printf("desktop downloads unavailable: %v", err)
			}
		}
		ready.Store(g)
		if !*unified {
			g.SyncLoop(syncCtx)
		} else {
			go g.DesktopUpdateLoop(syncCtx)
			g.UsageLoop(syncCtx)
			close(usageStopped)
		}
	}()
	srv := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if g := ready.Load(); g != nil {
			g.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Retry-After", "10")
		http.Error(w, "应用正在启动，请稍后重试", 503)
	}), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 70 * time.Second}
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGTERM, syscall.SIGINT)
	go func() { <-ch; srv.Close() }()
	if err = srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	if *unified && ready.Load() != nil {
		cancelSync()
		<-usageStopped
	}
}
