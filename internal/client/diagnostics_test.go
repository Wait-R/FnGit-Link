package client

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"fngitlink/internal/gateway"
)

func TestUnifiedDiagnosticBuild(t *testing.T) {
	s := portalNAS(t, t.TempDir())
	c, _ := portalClient(t, s, "1000", t.TempDir())
	result := c.diagnose(t.Context(), "")
	if !strings.HasPrefix(result, "Fn统一网关 "+gatewayRelease+"  ·") || !strings.Contains(result, "飞牛版本    未报告") || !strings.Contains(result, "全站共享上限") || !strings.Contains(result, "本机 HTTP 下载上限") {
		t.Fatal("独立客户端版本、飞牛版本或限速范围不正确")
	}
}

func TestSiteReport(t *testing.T) {
	h := http.Header{}
	h.Set("X-FnGit-Version", "0.4.4-1")
	h.Set("X-FnGit-Bulk-KiB", "160")
	if v := siteReport(h); !strings.Contains(v, "0.4.4-1") || !strings.Contains(v, "160 KiB/s") {
		t.Fatal("未报告版本和全站限速")
	}
	h.Set("X-FnGit-Version", "private.invalid")
	h.Set("X-FnGit-Bulk-KiB", "0")
	if v := siteReport(h); strings.Contains(v, "private") || !strings.Contains(v, "不限速") {
		t.Fatal("未正确区分未报告和无限速")
	}
	h.Add("X-FnGit-Bulk-KiB", "16")
	if siteReport(h) != siteReport(nil) {
		t.Fatal("不应采用重复字段")
	}
	// 用不同于客户端的测试版本，防止把助手本身的版本错报成飞牛版本。
	srv := nas(t)
	dir := t.TempDir()
	for _, file := range []string{"FnGit-Link.exe", "fngit-link-linux-amd64"} {
		must(t, os.WriteFile(filepath.Join(dir, file), []byte("test"), 0600))
	}
	must(t, srv.Config.Handler.(*gateway.Gateway).LoadHelpers(dir, "0.4.4-7"))
	c, _ := pair(t, srv, "1000")
	setSiteRate(t, srv.URL, 160)
	v := c.diagnose(t.Context(), "")
	if !strings.Contains(v, "飞牛版本    0.4.4-7") || !strings.Contains(v, "全站大文件上限    160 KiB/s") || !strings.Contains(v, "本机大文件上限    不限速") {
		t.Fatal("未区分两端的版本号或限速")
	}
	setSiteRate(t, srv.URL, 0)
	c.pace.Set(80)
	v = c.diagnose(t.Context(), "")
	if !strings.Contains(v, "全站大文件上限    不限速") || !strings.Contains(v, "本机大文件上限    80 KiB/s") {
		t.Fatal("未重新读取当前连接的限速值")
	}
}

func TestDiagnostics(t *testing.T) {
	c, base := local(t)
	folder := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = folder
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("Git %s %v", out, err)
		}
	}
	run("init")
	path := "/git/12345/PrivateProject.git"
	remote := "https://device.invalid/app/fngitlink" + path
	run("remote", "add", "origin", remote)
	check := func(expected string) {
		out := c.diagnose(t.Context(), folder)
		if !strings.Contains(out, expected) || !strings.Contains(out, "未连接") {
			t.Fatal(out)
		}
		for _, secret := range []string{base, c.addr, remote, folder, "PrivateProject", "device.invalid", "12345", "private-value"} {
			if strings.Contains(out, secret) {
				t.Fatal("报告含私有信息")
			}
		}
	}
	check("未映射")
	run("config", "url."+base+path+".insteadOf", remote)
	check("已映射至当前助手")
	run("remote", "set-url", "origin", "http://127.0.0.1:1"+path)
	check("端口与当前助手不一致")
	run("remote", "set-url", "origin", "https://user:private-value@device.invalid"+path)
	check("未映射")
	if versionOnly("git version 1.2.3 private-value") != "1.2.3" {
		t.Fatal("工具版本未脱敏")
	}
}
