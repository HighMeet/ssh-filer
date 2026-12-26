package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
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
		// 仅关闭本地 SSH channel 不保证远端进程退出；先发送 SIGTERM 让被控端回收 ffmpeg/helper。
		if a.sshSess != nil {
			_ = a.sshSess.Signal(ssh.SIGTERM)
		}
		if a.stdin != nil {
			_ = a.stdin.Close()
		}
		if a.sshSess != nil {
			_ = a.sshSess.Close()
		}
	})
}

// ---------- HTTP 接口 ----------

const rdEnvCacheTTL = 5 * time.Second
const rdEnvCacheLimit = 256

type rdTarget struct {
	sess                 *Session
	client               *ssh.Client
	id, host, user, home string
	port                 int
}

func rdTargetOf(s *Session) rdTarget {
	return rdTarget{s, s.sshClient, s.ID, s.Host, s.User, s.Home, s.Port}
}

type rdEnvCacheEntry struct {
	target  rdTarget
	env     rdEnvInfo
	expires time.Time
	timer   *time.Timer
}

type rdEnvCache map[string]*rdEnvCacheEntry

var rdPrepared = make(rdEnvCache)
var rdPreparedMu sync.Mutex

func (c rdEnvCache) store(target rdTarget, env rdEnvInfo) {
	rdPreparedMu.Lock()
	defer rdPreparedMu.Unlock()
	id := target.id
	if old := c[id]; old != nil {
		old.timer.Stop()
	} else if len(c) >= rdEnvCacheLimit {
		return // 缓存满时退回正常探测
	}
	e := &rdEnvCacheEntry{target: target, env: env, expires: time.Now().Add(rdEnvCacheTTL)}
	c[id] = e
	e.timer = time.AfterFunc(rdEnvCacheTTL, func() {
		rdPreparedMu.Lock()
		defer rdPreparedMu.Unlock()
		if c[id] == e {
			delete(c, id)
		}
	})
}

// WS 在检查 Agent 和升级前消费一次，任何后续失败都不会留下可重用结果。
func (c rdEnvCache) take(target rdTarget) (rdEnvInfo, bool) {
	rdPreparedMu.Lock()
	defer rdPreparedMu.Unlock()
	e := c[target.id]
	if e == nil {
		return rdEnvInfo{}, false
	}
	delete(c, target.id)
	e.timer.Stop()
	if e.target != target || !time.Now().Before(e.expires) {
		return rdEnvInfo{}, false
	}
	return e.env, true
}

func rdInitEnv(s *Session, prepare bool, detect func(*Session) (rdEnvInfo, error), ensure func(*Session, *rdEnvInfo) error) (rdEnvInfo, int, error) {
	if !s.isSSH() || s.sshClient == nil || s.sftpClient == nil {
		return rdEnvInfo{}, http.StatusBadRequest, errors.New("远程桌面仅支持 SSH 文件仓库")
	}
	target := rdTargetOf(s)
	env, hit := rdPrepared.take(target)
	if prepare || !hit {
		var err error
		env, err = detect(s)
		if err != nil {
			return rdEnvInfo{}, http.StatusBadRequest, err
		}
	}
	if err := ensure(s, &env); err != nil {
		return rdEnvInfo{}, http.StatusInternalServerError, fmt.Errorf("部署远端桌面组件失败：%w", err)
	}
	if prepare {
		rdPrepared.store(target, env)
	}
	return env, http.StatusOK, nil
}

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
	env, status, err := rdInitEnv(sess, true, rdDetectEnv, rdEnsureAgent)
	if err != nil {
		writeErr(w, status, err.Error())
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
	mu          sync.Mutex
	ws          *websocket.Conn
	lastSlowLog time.Time
}

func (w *rdWSWriter) write(mt int, data []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	start := time.Now()
	if err := w.ws.SetWriteDeadline(start.Add(10 * time.Second)); err != nil {
		return err
	}
	err := w.ws.WriteMessage(mt, data)
	if elapsed := time.Since(start); elapsed >= 100*time.Millisecond && start.Sub(w.lastSlowLog) >= 5*time.Second {
		w.lastSlowLog = start
		log.Printf("rd relay slow write: type=%d bytes=%d elapsed=%s failed=%t", mt, len(data), elapsed, err != nil)
	}
	return err
}

func (w *rdWSWriter) text(b []byte) error   { return w.write(websocket.TextMessage, b) }
func (w *rdWSWriter) binary(b []byte) error { return w.write(websocket.BinaryMessage, b) }

func (w *rdWSWriter) json(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return w.text(b)
}

// 单生产者入队，单写协程消费。
type rdVideoQueue struct {
	frames  chan []byte
	pending sync.WaitGroup
	waitKey bool
}

// 每个槽只有一个生产者，消费者只会腾出空间；替换旧值无需等待网络写入。
type rdLatestJSON chan []byte

func (slot rdLatestJSON) replace(payload []byte) {
	select {
	case <-slot:
	default:
	}
	slot <- payload
}

func (slot rdLatestJSON) pong(t any) error {
	payload, err := json.Marshal(map[string]any{"type": "pong", "t": t})
	if err == nil {
		slot.replace(payload)
	}
	return err
}

// 仅由调用 push 的 Agent 读取协程执行，确保 Wait 与下一次 Add 串行。
func (q *rdVideoQueue) forwardJSON(payload []byte, stats rdLatestJSON, write func([]byte) error) (bool, error) {
	var msg struct {
		Type string `json:"type"`
	}
	valid := json.Unmarshal(payload, &msg) == nil
	if valid && msg.Type == "stats" {
		stats.replace(payload)
		return false, nil
	}
	q.pending.Wait()
	return valid && msg.Type == "error", write(payload)
}

func (q *rdVideoQueue) push(frame []byte) {
	if len(frame) < rdVideoHeaderLen {
		return
	}
	key := frame[0]&rdVideoFlagKey != 0
	if key {
		// JPEG 每帧独立；H.264 的新关键帧也可替代整个待发参考链。
		q.waitKey = false
		for len(q.frames) > 0 {
			select {
			case <-q.frames:
				q.pending.Done()
			default:
			}
		}
	} else if q.waitKey {
		return
	}
	q.pending.Add(1)
	select {
	case q.frames <- frame:
	default:
		q.pending.Done()
		// 队列中的前缀仍可解码，跳过依赖缺失帧的后续增量帧。
		q.waitKey = true
	}
}

func handleRDWS(w http.ResponseWriter, r *http.Request) {
	sid := r.URL.Query().Get("sid")
	sess, err := getSession(sid)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	env, status, err := rdInitEnv(sess, false, rdDetectEnv, rdEnsureAgent)
	if err != nil {
		writeErr(w, status, err.Error())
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

	done := make(chan string, 3)
	depth := 4
	if env.Windows {
		depth = 1
	}
	video := rdVideoQueue{frames: make(chan []byte, depth)}
	stats, pongs := make(rdLatestJSON, 1), make(rdLatestJSON, 1)
	go func() {
		for {
			var err error
			select {
			case frame, ok := <-video.frames:
				if !ok {
					return
				}
				err = writer.binary(frame)
				video.pending.Done()
			case payload := <-pongs:
				err = writer.text(payload)
			case payload := <-stats:
				err = writer.text(payload)
			}
			if err != nil {
				done <- ""
				// 写失败后仍需释放有序消息的等待，直到 Agent 读取协程退出。
				for range video.frames {
					video.pending.Done()
				}
				return
			}
		}
	}()

	// Agent -> 浏览器；加大读取缓冲，减少逐帧跨 SSH 管道的小块读开销。
	reader := agent.stdout
	if _, ok := reader.(*bufio.Reader); !ok {
		reader = bufio.NewReaderSize(reader, 512*1024)
	}
	go func() {
		defer close(video.frames)
		explicitErr := false
		for {
			typ, payload, rerr := rdReadFrame(reader)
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
				video.push(payload)
			case rdMsgJSON:
				isError, werr := video.forwardJSON(payload, stats, writer.text)
				explicitErr = explicitErr || isError
				if werr != nil {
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
				if err := pongs.pong(msg.T); err != nil {
					done <- ""
					return
				}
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
