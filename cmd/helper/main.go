package main

import (
	"flag"
	"fmt"
	"fngitlink/internal/client"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"syscall"
	"time"
)

func main() {
	port := flag.Int("port", 19540, "local management port")
	noOpen := flag.Bool("no-open", false, "do not open a browser")
	flag.Parse()
	if *port < 1 || *port > 65535 {
		fmt.Println("Invalid port")
		os.Exit(2)
	}
	addr := fmt.Sprintf("127.0.0.1:%d", *port)
	ln, err := net.Listen("tcp4", addr)
	if err != nil {
		fmt.Printf("Port %d unavailable. Use -port 19541 to start another instance.\n", *port)
		os.Exit(1)
	}
	c := client.New(addr)
	defer c.Close()
	srv := http.Server{Handler: c, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() { <-sig; srv.Close() }()
	page := "http://" + addr + "/"
	fmt.Printf("FnGit Link 0.1   %s\nKeep this window open. Press Ctrl+C to stop.\n", page)
	if !*noOpen {
		var cmd *exec.Cmd
		if runtime.GOOS == "windows" {
			cmd = exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", page)
		} else {
			cmd = exec.Command("xdg-open", page)
		}
		if err = cmd.Start(); err != nil {
			fmt.Println("Open the local URL above in a browser.")
		}
	}
	if err = srv.Serve(ln); err != nil && err != http.ErrServerClosed {
		fmt.Println(err)
	}
}
