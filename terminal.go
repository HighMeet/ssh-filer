package main

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"time"

	"golang.org/x/crypto/ssh"
)

// handleExec 在当前会话对应机器上一次性执行 Shell 命令并返回 stdout/stderr/退出码。
func handleExec(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Sid        string `json:"sid"`
		Cmd        string `json:"cmd"`
		TimeoutSec int    `json:"timeoutSec"`
	}
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	if len(req.Cmd) == 0 || len(req.Cmd) > 8192 {
		writeErr(w, http.StatusBadRequest, "命令不能为空且长度不超过 8192")
		return
	}
	sess, err := getSession(req.Sid)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if !sess.isSSH() {
		writeErr(w, http.StatusBadRequest, "该文件仓库类型不支持执行命令")
		return
	}
	if req.TimeoutSec <= 0 {
		req.TimeoutSec = 60
	}
	if req.TimeoutSec > 600 {
		req.TimeoutSec = 600
	}
	sshSess, err := sess.sshClient.NewSession()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "创建 SSH 会话失败："+err.Error())
		return
	}
	var stdout, stderr bytes.Buffer
	sshSess.Stdout = &stdout
	sshSess.Stderr = &stderr
	start := time.Now()
	done := make(chan error, 1)
	go func() {
		done <- sshSess.Run(req.Cmd)
	}()
	select {
	case runErr := <-done:
		exitCode := 0
		if runErr != nil {
			var exitErr *ssh.ExitError
			if errors.As(runErr, &exitErr) {
				exitCode = exitErr.ExitStatus()
			} else {
				exitCode = -1
				stderr.WriteString("\n" + runErr.Error())
			}
		}
		writeJSON(w, map[string]any{
			"stdout":   stdout.String(),
			"stderr":   stderr.String(),
			"exitCode": exitCode,
			"duration": time.Since(start).Milliseconds(),
		})
	case <-time.After(time.Duration(req.TimeoutSec) * time.Second):
		_ = sshSess.Signal(ssh.SIGKILL)
		_ = sshSess.Close()
		writeErr(w, http.StatusRequestTimeout, fmt.Sprintf("命令执行超时（%d 秒）", req.TimeoutSec))
	}
}
