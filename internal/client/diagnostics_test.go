package client

import (
	"os/exec"
	"strings"
	"testing"
)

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
