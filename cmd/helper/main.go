package main

import (
	"bufio"
	"crypto/rand"
	_ "embed"
	"flag"
	"fmt"
	"fngitlink/internal/client"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"time"
)

//go:embed linux.py
var linuxUI string

func main() {
	port := flag.Int("port", 19540, "local management port")
	noOpen := flag.Bool("no-open", false, "do not open a browser")
	desktop := flag.Bool("desktop", false, "use the desktop IPC channel")
	silent := flag.Bool("silent", false, "start the Linux desktop minimized")
	unified := flag.Bool("gateway", false, "use the standalone HTTP gateway")
	flag.Parse()
	if *unified && !*desktop {
		fmt.Println("请从 Fn统一网关桌面端启动")
		os.Exit(2)
	}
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
	var c *client.Client
	dir := "FnGitLink"
	if *unified {
		dir = "FnGateway"
		c = client.NewUnified(addr)
	} else {
		c = client.New(addr)
	}
	defer c.Close()
	config, err := os.UserConfigDir()
	if err != nil {
		fmt.Println("Cannot open user configuration directory")
		return
	}
	if private := os.Getenv("FNGIT_CONFIG_HOME"); private != "" {
		config = private
	}
	c.SetStorage(filepath.Join(config, dir, "forwards", strconv.Itoa(*port)))
	if *unified {
		c.SetUpdateStorage(filepath.Join(config, "updates"))
	}
	key := ""
	if *desktop || (runtime.GOOS == "linux" && !*noOpen) {
		key = rand.Text()
		c.EnableDesktop()
	}
	srv := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if key != "" && (!*unified || r.Host == addr) && (r.URL.Path == "/" || (r.URL.Path == "/api" && r.Header.Get("X-FnGit-Desktop") != key)) {
			http.Error(w, "请在桌面应用中操作", 403)
			return
		}
		c.ServeHTTP(w, r)
	}), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() { <-sig; srv.Close() }()
	page := "http://" + addr + "/"
	if *desktop {
		fmt.Println("READY " + key)
		go func() { _, _ = bufio.NewReader(os.Stdin).ReadByte(); srv.Close() }()
	} else if runtime.GOOS == "linux" && !*noOpen {
		exe, _ := os.Executable()
		cmd := exec.Command("python3", "-c", linuxUI, addr, exe, strconv.FormatBool(*silent))
		cmd.Stderr = os.Stderr
		stdin, err := cmd.StdinPipe()
		if err != nil || cmd.Start() != nil {
			fmt.Fprintln(os.Stderr, "请安装 Python 3 和 Tk，或用 -no-open 启动网页控制台。")
			return
		}
		fmt.Fprintln(stdin, key)
		stdin.Close()
		go func() {
			if cmd.Wait() != nil {
				fmt.Fprintln(os.Stderr, "请检查 Python Tk 和桌面环境。")
			}
			srv.Close()
		}()
	} else if !*noOpen {
		var cmd *exec.Cmd
		if runtime.GOOS == "windows" {
			cmd = exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", page)
		} else {
			cmd = exec.Command("xdg-open", page)
		}
		if err = cmd.Start(); err != nil {
			fmt.Println("Open the local URL above in a browser.")
		}
	} else {
		fmt.Printf("Fn统一网关 0.4.4-3   %s\nKeep this window open. Press Ctrl+C to stop.\n", page)
	}
	if err = srv.Serve(ln); err != nil && err != http.ErrServerClosed {
		fmt.Println(err)
	}
}
