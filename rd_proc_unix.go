//go:build !windows

package main

import (
	"os/exec"
	"syscall"
)

// rdSetPdeathsig 让子进程在被控端 Agent 异常死亡时由内核自动结束，避免孤立 ffmpeg/helper 持续占满 CPU。
func rdSetPdeathsig(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
}
