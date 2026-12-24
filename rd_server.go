package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/crypto/ssh"
)

// rdAutoApproveFlag 仅用于自动化测试/受控环境：启动被控端 Agent 时自动同意控制请求。
var rdAutoApproveFlag bool

type rdEnvInfo struct {
	Display       string
	XAUTHORITY    string
	SessionType   string
	AgentPath     string
	AgentSFTPPath string
	HasFFmpeg     bool
	HasXdotool    bool
	HasZenity     bool
	HasXmessage   bool
	Arch          string
	Windows       bool
	Home          string
	WinShell      string
}

// ---------- 远端环境探测与 Agent 部署 ----------

func rdRunSSH(sess *Session, cmd string, timeout time.Duration) (string, string, int, error) {
	sshSess, err := sess.sshClient.NewSession()
	if err != nil {
		return "", "", -1, fmt.Errorf("创建 SSH 会话失败：%w", err)
	}
	defer sshSess.Close()
	var stdout, stderr bytes.Buffer
	sshSess.Stdout = &stdout
	sshSess.Stderr = &stderr
	done := make(chan error, 1)
	go func() { done <- sshSess.Run(cmd) }()
	select {
	case runErr := <-done:
		code := 0
		if runErr != nil {
			var exitErr *ssh.ExitError
			if errors.As(runErr, &exitErr) {
				code = exitErr.ExitStatus()
			} else {
				code = -1
				stderr.WriteString("\n" + runErr.Error())
			}
		}
		return stdout.String(), stderr.String(), code, nil
	case <-time.After(timeout):
		_ = sshSess.Signal(ssh.SIGKILL)
		_ = sshSess.Close()
		return "", "", -1, errors.New("远端命令执行超时")
	}
}

const rdDetectScript = `d="${DISPLAY:-}"
x="${XAUTHORITY:-}"
if [ -z "$x" ] && [ -f "$HOME/.Xauthority" ]; then x="$HOME/.Xauthority"; fi
if [ -z "$d" ] && [ -n "$x" ] && [ -f "$x" ] && command -v xauth >/dev/null 2>&1; then
  fb=""
  for n in $(xauth -f "$x" list 2>/dev/null | sed -n 's/.*\/unix:\([0-9][0-9]*\).*/\1/p' | sort -nu); do
    if [ -e "/tmp/.X11-unix/X$n" ]; then
      [ -z "$fb" ] && fb=":$n"
      if DISPLAY=":$n" XAUTHORITY="$x" xdpyinfo >/dev/null 2>&1 || DISPLAY=":$n" XAUTHORITY="$x" xrandr --current >/dev/null 2>&1; then
        d=":$n"; break
      fi
    fi
  done
  [ -z "$d" ] && d="$fb"
fi
if [ -z "$d" ]; then
  for s in /tmp/.X11-unix/X*; do
    if [ -e "$s" ]; then d=":${s##*X}"; break; fi
  done
fi
printf 'DISPLAY=%s\n' "$d"
printf 'XAUTHORITY=%s\n' "$x"
printf 'SESSION_TYPE=%s\n' "${XDG_SESSION_TYPE:-}"
printf 'FFMPEG=%s\n' "$(command -v ffmpeg || true)"
printf 'XDOTOOL=%s\n' "$(command -v xdotool || true)"
printf 'ZENITY=%s\n' "$(command -v zenity || true)"
printf 'XMESSAGE=%s\n' "$(command -v xmessage || true)"
printf 'ARCH=%s\n' "$(uname -m)"
`

func rdDetectWindowsEnv(sess *Session) (rdEnvInfo, bool, error) {
	out, _, code, err := rdRunSSH(sess, "cmd /c ver", 6*time.Second)
	if err != nil || code != 0 || !strings.Contains(strings.ToLower(out), "microsoft windows") {
		return rdEnvInfo{}, false, nil
	}
	home := ""
	if o, _, c, e := rdRunSSH(sess, "cmd /c echo %USERPROFILE%", 6*time.Second); e == nil && c == 0 {
		home = strings.TrimSpace(strings.TrimRight(o, "\r\n"))
	}
	if home == "" || strings.Contains(home, "%USERPROFILE%") {
		home = sess.Home
	}
	home = strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(home), "\\", "/"), "/")
	if home == "" {
		home = "C:/Users"
	}
	shell := "cmd"
	if reg, _, rc, re := rdRunSSH(sess, `reg query "HKLM\SOFTWARE\OpenSSH" /v DefaultShell`, 5*time.Second); re == nil && rc == 0 {
		low := strings.ToLower(reg)
		if strings.Contains(low, "powershell") || strings.Contains(low, "pwsh") {
			shell = "powershell"
		}
	}
	return rdEnvInfo{
		Display:  "Windows 桌面",
		Arch:     "windows/amd64",
		Windows:  true,
		Home:     home,
		WinShell: shell,
	}, true, nil
}

func rdDetectEnv(sess *Session) (rdEnvInfo, error) {
	if env, ok, werr := rdDetectWindowsEnv(sess); ok {
		return env, werr
	}
	var env rdEnvInfo
	out, stderr, code, err := rdRunSSH(sess, rdDetectScript, 8*time.Second)
	if err != nil {
		return env, fmt.Errorf("检测远端桌面环境失败：%w", err)
	}
	if code != 0 && strings.TrimSpace(out) == "" {
		return env, fmt.Errorf("检测远端桌面环境失败：%s", strings.TrimSpace(stderr))
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch k {
		case "DISPLAY":
			env.Display = strings.TrimSpace(v)
		case "XAUTHORITY":
			env.XAUTHORITY = strings.TrimSpace(v)
		case "SESSION_TYPE":
			env.SessionType = strings.TrimSpace(v)
		case "FFMPEG":
			env.HasFFmpeg = strings.TrimSpace(v) != ""
		case "XDOTOOL":
			env.HasXdotool = strings.TrimSpace(v) != ""
		case "ZENITY":
			env.HasZenity = strings.TrimSpace(v) != ""
		case "XMESSAGE":
			env.HasXmessage = strings.TrimSpace(v) != ""
		case "ARCH":
			env.Arch = strings.TrimSpace(v)
		}
	}
	if env.Display == "" {
		return env, errors.New("未检测到远端 X11 显示（当前版本暂不支持纯 Wayland 桌面）")
	}
	if !env.HasFFmpeg {
		return env, errors.New("被控端未安装 ffmpeg，无法采集桌面画面；请先在被控端安装 ffmpeg")
	}
	return env, nil
}

var rdLocalAgentCache struct {
	sync.Mutex
	data []byte
	hash string
}

// rdLocalAgentBytes 读取当前可执行文件（同时充当被控端 Agent）并计算短哈希用于远端缓存文件名。
func rdLocalAgentBytes() ([]byte, string, error) {
	rdLocalAgentCache.Lock()
	defer rdLocalAgentCache.Unlock()
	if rdLocalAgentCache.data != nil {
		return rdLocalAgentCache.data, rdLocalAgentCache.hash, nil
	}
	data, err := os.ReadFile("/proc/self/exe")
	if err != nil {
		exe, exeErr := os.Executable()
		if exeErr != nil {
			return nil, "", exeErr
		}
		data, err = os.ReadFile(exe)
		if err != nil {
			return nil, "", err
		}
	}
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])[:12]
	rdLocalAgentCache.data = data
	rdLocalAgentCache.hash = hash
	return data, hash, nil
}

func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func rdEnsureWindowsAgent(sess *Session, env *rdEnvInfo) error {
	data, hash, err := rdWindowsAgentBytes()
	if err != nil {
		return err
	}
	base := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(env.Home), "\\", "/"), "/")
	if base == "" {
		base = strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(sess.Home), "\\", "/"), "/")
	}
	if base == "" {
		return errors.New("未获取到 Windows 被控端用户目录")
	}
	execPath := base + "/.cache/filebridge/agent-win-" + hash + ".exe"
	env.AgentPath = execPath
	candidates := []string{execPath}
	if !strings.HasPrefix(base, "/") {
		candidates = append(candidates, "/"+execPath)
	}
	var lastErr error
	for _, p := range candidates {
		if st, serr := sess.sftpClient.Stat(p); serr == nil && st.Size() == int64(len(data)) {
			env.AgentSFTPPath = p
			return nil
		}
		dir := path.Dir(p)
		if merr := sess.sftpClient.MkdirAll(dir); merr != nil {
			lastErr = fmt.Errorf("创建远端目录失败：%w", merr)
			continue
		}
		f, ferr := sess.sftpClient.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
		if ferr != nil {
			lastErr = fmt.Errorf("创建远端文件失败：%w", ferr)
			continue
		}
		if _, werr := f.Write(data); werr != nil {
			_ = f.Close()
			_ = sess.sftpClient.Remove(p)
			lastErr = fmt.Errorf("上传 Windows 被控端失败：%w", werr)
			continue
		}
		if cerr := f.Close(); cerr != nil {
			_ = sess.sftpClient.Remove(p)
			lastErr = fmt.Errorf("关闭远端文件失败：%w", cerr)
			continue
		}
		env.AgentSFTPPath = p
		return nil
	}
	if lastErr == nil {
		lastErr = errors.New("上传 Windows 被控端失败")
	}
	return lastErr
}

func rdEnsureAgent(sess *Session, env *rdEnvInfo) error {
	if env.Windows {
		return rdEnsureWindowsAgent(sess, env)
	}
	data, hash, err := rdLocalAgentBytes()
	if err != nil {
		return fmt.Errorf("读取本地 Agent 程序失败：%w", err)
	}
	agentPath := path.Join(sess.Home, ".cache", "filebridge", "agent-"+hash)
	env.AgentPath = agentPath
	testCmd := "test -x " + shQuote(agentPath) + " && stat -c %s " + shQuote(agentPath)
	out, _, code, err := rdRunSSH(sess, testCmd, 8*time.Second)
	if err == nil && code == 0 && strings.TrimSpace(out) == fmt.Sprintf("%d", len(data)) {
		return nil
	}
	dir := path.Dir(agentPath)
	if err := sess.sftpClient.MkdirAll(dir); err != nil {
		return fmt.Errorf("创建远端缓存目录失败：%w", err)
	}
	tmp := agentPath + ".tmp-" + randomID()[:8]
	f, err := sess.sftpClient.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return fmt.Errorf("创建远端 Agent 文件失败：%w", err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = sess.sftpClient.Remove(tmp)
		return fmt.Errorf("上传远端 Agent 失败：%w", err)
	}
	if err := f.Close(); err != nil {
		_ = sess.sftpClient.Remove(tmp)
		return fmt.Errorf("关闭远端 Agent 文件失败：%w", err)
	}
	if err := sess.sftpClient.Chmod(tmp, 0755); err != nil {
		_ = sess.sftpClient.Remove(tmp)
		return fmt.Errorf("设置远端 Agent 权限失败：%w", err)
	}
	_ = sess.sftpClient.Remove(agentPath)
	if err := sess.sftpClient.Rename(tmp, agentPath); err != nil {
		_ = sess.sftpClient.Remove(tmp)
		return fmt.Errorf("安装远端 Agent 失败：%w", err)
	}
	return nil
}

func rdAgentCommand(env rdEnvInfo) string {
	if env.Windows {
		exe := strings.ReplaceAll(env.AgentPath, "/", "\\")
		args := " -agent"
		if rdAutoApproveFlag {
			args += " -auto-approve"
		}
		if env.WinShell == "powershell" {
			return "& \"" + exe + "\"" + args
		}
		// cmd 下使用标准双引号包裹：cmd /c ""C:\\path\\agent.exe" -agent"
		return "\"\"" + exe + "\"" + args + "\""
	}
	var b strings.Builder
	b.WriteString("export PATH=/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin:$PATH\n")
	b.WriteString("export DISPLAY=" + shQuote(env.Display) + "\n")
	if env.XAUTHORITY != "" {
		b.WriteString("export XAUTHORITY=" + shQuote(env.XAUTHORITY) + "\n")
	}
	if ice := rdAgentICEEnv(); ice != "" {
		b.WriteString("export FILEBRIDGE_RD_ICE=" + shQuote(ice) + "\n")
	}
	b.WriteString("exec " + shQuote(env.AgentPath) + " -agent -display " + shQuote(env.Display))
	if rdAutoApproveFlag {
		b.WriteString(" -auto-approve")
	}
	b.WriteString("\n")
	return b.String()
}

// ---------- Agent 连接 ----------

type rdAgentConn struct {
	sshSess  *ssh.Session
	stdin    io.WriteCloser
	stdout   io.Reader
	stderr   *rdLimitedBuffer
	closeOne sync.Once
}

func rdStartAgent(sess *Session, env rdEnvInfo) (*rdAgentConn, error) {
	sshSess, err := sess.sshClient.NewSession()
	if err != nil {
		return nil, fmt.Errorf("创建 SSH 会话失败：%w", err)
	}
	stdin, err := sshSess.StdinPipe()
	if err != nil {
		_ = sshSess.Close()
		return nil, err
	}
	stdout, err := sshSess.StdoutPipe()
	if err != nil {
		_ = sshSess.Close()
		return nil, err
	}
	stderr := &rdLimitedBuffer{Limit: 4096}
	sshSess.Stderr = stderr
	if err := sshSess.Start(rdAgentCommand(env)); err != nil {
		_ = sshSess.Close()
		return nil, fmt.Errorf("启动远端桌面组件失败：%w", err)
	}
	return &rdAgentConn{sshSess: sshSess, stdin: stdin, stdout: stdout, stderr: stderr}, nil
}

func (a *rdAgentConn) Close() {
	a.closeOne.Do(func() {
		if a.stdin != nil {
			_ = a.stdin.Close()
		}
		if a.sshSess != nil {
			_ = a.sshSess.Close()
		}
	})
}

// ---------- HTTP 接口 ----------

func handleRDPrepare(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Sid string `json:"sid"`
	}
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	sess, err := getSession(req.Sid)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if !sess.isSSH() {
		writeErr(w, http.StatusBadRequest, "远程桌面仅支持 SSH 文件仓库")
		return
	}
	env, err := rdDetectEnv(sess)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := rdEnsureAgent(sess, &env); err != nil {
		writeErr(w, http.StatusInternalServerError, "部署远端桌面组件失败："+err.Error())
		return
	}
	writeJSON(w, map[string]any{
		"ok":         true,
		"display":    env.Display,
		"ffmpeg":     env.HasFFmpeg,
		"xdotool":    env.HasXdotool,
		"zenity":     env.HasZenity,
		"xmessage":   env.HasXmessage,
		"arch":       env.Arch,
		"agentPath":  env.AgentPath,
		"iceServers": rdBrowserICEServers(),
	})
}

var rdUpgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 128 * 1024,
	CheckOrigin:     func(r *http.Request) bool { return true },
}

type rdWSWriter struct {
	mu sync.Mutex
	ws *websocket.Conn
}

func (w *rdWSWriter) write(mt int, data []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	_ = w.ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return w.ws.WriteMessage(mt, data)
}

func (w *rdWSWriter) text(b []byte) error   { return w.write(websocket.TextMessage, b) }
func (w *rdWSWriter) binary(b []byte) error { return w.write(websocket.BinaryMessage, b) }

func (w *rdWSWriter) json(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	_ = w.text(b)
}

func handleRDWS(w http.ResponseWriter, r *http.Request) {
	sid := r.URL.Query().Get("sid")
	sess, err := getSession(sid)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	env, err := rdDetectEnv(sess)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := rdEnsureAgent(sess, &env); err != nil {
		writeErr(w, http.StatusInternalServerError, "部署远端桌面组件失败："+err.Error())
		return
	}
	ws, err := rdUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close()
	writer := &rdWSWriter{ws: ws}
	agent, err := rdStartAgent(sess, env)
	if err != nil {
		writer.json(map[string]any{"type": "error", "message": err.Error()})
		return
	}
	defer agent.Close()

	done := make(chan string, 2)

	// Agent -> 浏览器
	go func() {
		explicitErr := false
		for {
			typ, payload, rerr := rdReadFrame(agent.stdout)
			if rerr != nil {
				if explicitErr {
					// 被控端已发送明确错误（例如托盘断开/主动撤销），不再覆盖其提示
					done <- ""
					return
				}
				msg := "远端桌面已结束"
				if tail := strings.TrimSpace(agent.stderr.String()); tail != "" {
					msg += "：" + tail
				}
				done <- msg
				return
			}
			switch typ {
			case rdMsgVideo:
				if werr := writer.binary(payload); werr != nil {
					done <- ""
					return
				}
			case rdMsgJSON:
				var probe struct {
					Type string `json:"type"`
				}
				if json.Unmarshal(payload, &probe) == nil && probe.Type == "error" {
					explicitErr = true
				}
				if werr := writer.text(payload); werr != nil {
					done <- ""
					return
				}
			}
		}
	}()

	// 浏览器 -> Agent
	go func() {
		ws.SetReadLimit(1 << 20)
		for {
			mt, data, rerr := ws.ReadMessage()
			if rerr != nil {
				done <- ""
				return
			}
			if mt != websocket.TextMessage {
				continue
			}
			var msg rdInputCmd
			if err := json.Unmarshal(data, &msg); err != nil {
				continue
			}
			switch msg.Type {
			case "ping":
				writer.json(map[string]any{"type": "pong", "t": msg.T})
			case "input", "control", "quality", "rtc", "clipboard":
				line := append(append([]byte{}, data...), '\n')
				if _, werr := agent.stdin.Write(line); werr != nil {
					done <- "远端桌面连接已断开"
					return
				}
			}
		}
	}()

	msg := <-done
	if msg != "" {
		writer.json(map[string]any{"type": "error", "message": msg})
	}
}
