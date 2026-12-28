package client

import (
	"os/exec"
	"syscall"
)

// WPF 调用诊断时不要弹出命令行窗口。
func prepareTool(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}
