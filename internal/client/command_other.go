//go:build !windows

package client

import "os/exec"

func prepareTool(*exec.Cmd) {}
