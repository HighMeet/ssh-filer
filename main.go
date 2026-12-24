package main

import (
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

//go:embed static
var staticFS embed.FS

// ---------- 会话管理 ----------

type Session struct {
	ID   string
	Host string
	Port int
	User string
	Home string

	Kind       string
	Name       string
	URL        string
	Caps       RepoCap
	sshClient  *ssh.Client
	sftpClient *sftp.Client
	fs         repoFS
	closeOnce  sync.Once
}

func (s *Session) Close() {
	s.closeOnce.Do(func() {
		if s.sftpClient != nil {
			_ = s.sftpClient.Close()
		}
		if s.sshClient != nil {
			_ = s.sshClient.Close()
		}
	})
}

// resolve 把用户输入的路径解析为远端绝对路径，支持 "~"、"~/xxx" 和相对家目录的路径。
func (s *Session) resolve(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || p == "~" {
		return s.Home
	}
	if strings.HasPrefix(p, "~/") {
		return path.Join(s.Home, p[2:])
	}
	if !strings.HasPrefix(p, "/") {
		return path.Join(s.Home, p)
	}
	return path.Clean(p)
}

var (
	sessMu   sync.Mutex
	sessions = map[string]*Session{}
)

func getSession(id string) (*Session, error) {
	sessMu.Lock()
	defer sessMu.Unlock()
	s, ok := sessions[id]
	if !ok {
		return nil, errors.New("会话不存在或已断开，请重新连接")
	}
	return s, nil
}

func randomID() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(b)
}

// ---------- HTTP 工具 ----------

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func decodeBody(r *http.Request, v any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	return dec.Decode(v)
}

// ---------- 连接 ----------

type connectReq struct {
	Host             string `json:"host"`
	Port             int    `json:"port"`
	User             string `json:"user"`
	Auth             string `json:"auth"`
	Password         string `json:"password"`
	PrivateKey       string `json:"privateKey"`
	Passphrase       string `json:"passphrase"`
	ViaSid           string `json:"viaSid"`           // 可选：通过已连接的 SSH 会话（跳板）建立连接
	TrustFingerprint string `json:"trustFingerprint"` // 用户确认信任的主机指纹（SHA256:...）
}

func handleConnect(w http.ResponseWriter, r *http.Request) {
	var req connectReq
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	req.Host = strings.TrimSpace(req.Host)
	req.User = strings.TrimSpace(req.User)
	if req.Host == "" || req.User == "" {
		writeErr(w, http.StatusBadRequest, "主机和用户名不能为空")
		return
	}
	if req.Port <= 0 {
		req.Port = 22
	}
	if req.Port > 65535 {
		writeErr(w, http.StatusBadRequest, "端口不合法")
		return
	}

	var authMethods []ssh.AuthMethod
	switch req.Auth {
	case "key":
		if strings.TrimSpace(req.PrivateKey) == "" {
			writeErr(w, http.StatusBadRequest, "请填写私钥内容")
			return
		}
		var (
			signer ssh.Signer
			err    error
		)
		if req.Passphrase != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase([]byte(req.PrivateKey), []byte(req.Passphrase))
		} else {
			signer, err = ssh.ParsePrivateKey([]byte(req.PrivateKey))
		}
		if err != nil {
			var missing *ssh.PassphraseMissingError
			if errors.As(err, &missing) {
				writeErr(w, http.StatusBadRequest, "私钥已加密，请填写私钥口令")
				return
			}
			writeErr(w, http.StatusBadRequest, "私钥解析失败："+err.Error())
			return
		}
		authMethods = append(authMethods, ssh.PublicKeys(signer))
	default:
		password := req.Password
		authMethods = append(authMethods,
			ssh.Password(password),
			ssh.KeyboardInteractive(func(user, instruction string, questions []string, echos []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i := range answers {
					answers[i] = password
				}
				return answers, nil
			}),
		)
	}

	var capturedHostKey ssh.PublicKey
	cfg := &ssh.ClientConfig{
		User: req.User,
		Auth: authMethods,
		HostKeyCallback: func(hostname string, remote net.Addr, key ssh.PublicKey) error {
			capturedHostKey = key
			return nil
		},
		Timeout: 10 * time.Second,
	}
	addr := net.JoinHostPort(req.Host, strconv.Itoa(req.Port))
	var sshClient *ssh.Client
	if jumpID := strings.TrimSpace(req.ViaSid); jumpID != "" {
		jump, jerr := getSession(jumpID)
		if jerr != nil {
			writeErr(w, http.StatusBadRequest, "跳板机不可用："+jerr.Error())
			return
		}
		conn, derr := jump.sshClient.Dial("tcp", addr)
		if derr != nil {
			writeErr(w, http.StatusBadRequest, "经跳板建立连接失败："+derr.Error())
			return
		}
		cc, chans, reqs, herr := ssh.NewClientConn(conn, addr, cfg)
		if herr != nil {
			_ = conn.Close()
			writeErr(w, http.StatusBadRequest, "SSH 连接失败："+herr.Error())
			return
		}
		sshClient = ssh.NewClient(cc, chans, reqs)
	} else {
		var err error
		sshClient, err = ssh.Dial("tcp", addr, cfg)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "SSH 连接失败："+err.Error())
			return
		}
	}
	// 校验主机指纹：首次连接需用户确认并记住；已记录但变化则告警并要求确认替换
	challenge, khErr := verifyHostKey(req.Host, req.Port, capturedHostKey, req.TrustFingerprint)
	if khErr != nil {
		_ = sshClient.Close()
		writeErr(w, http.StatusBadRequest, khErr.Error())
		return
	}
	if challenge != nil {
		_ = sshClient.Close()
		msg := "首次连接该主机，请确认主机指纹"
		if challenge.Changed {
			msg = "主机密钥已变化，可能存在中间人攻击，请确认指纹"
		}
		payload := map[string]any{
			"error":          msg,
			"hostKeyUnknown": challenge.Unknown,
			"hostKeyChanged": challenge.Changed,
			"fingerprint":    challenge.Fingerprint,
			"host":           challenge.Host,
			"port":           challenge.Port,
		}
		if challenge.OldFingerprint != "" {
			payload["oldFingerprint"] = challenge.OldFingerprint
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(payload)
		return
	}
	sftpClient, err := sftp.NewClient(sshClient)
	if err != nil {
		_ = sshClient.Close()
		writeErr(w, http.StatusBadRequest, "SFTP 子系统启动失败（请确认目标机已启用 sftp）："+err.Error())
		return
	}
	home, err := sftpClient.Getwd()
	if err != nil || home == "" {
		home = "/"
	}

	sess := &Session{
		ID:         randomID(),
		Kind:       "ssh",
		Name:       req.User + "@" + req.Host + ":" + strconv.Itoa(req.Port),
		Host:       req.Host,
		Port:       req.Port,
		User:       req.User,
		Home:       path.Clean(home),
		Caps:       RepoCap{Read: true, Write: true, Exec: true, Desktop: true},
		sshClient:  sshClient,
		sftpClient: sftpClient,
	}
	sess.fs = newSSHRepoFS(sftpClient)
	sessMu.Lock()
	sessions[sess.ID] = sess
	sessMu.Unlock()

	writeJSON(w, map[string]any{
		"id":           sess.ID,
		"kind":         sess.Kind,
		"name":         sess.Name,
		"home":         sess.Home,
		"user":         sess.User,
		"host":         sess.Host,
		"port":         sess.Port,
		"capabilities": sess.Caps,
	})
}

func handleDisconnect(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	sessMu.Lock()
	s, ok := sessions[req.ID]
	if ok {
		delete(sessions, req.ID)
	}
	sessMu.Unlock()
	if ok {
		s.Close()
	}
	writeJSON(w, map[string]bool{"ok": true})
}

// ---------- 目录浏览 ----------

type fileEntry struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	IsDir     bool   `json:"isDir"`
	IsSymlink bool   `json:"isSymlink"`
	Size      int64  `json:"size"`
	ModTime   int64  `json:"modTime"`
	Mode      string `json:"mode"`
	Perm      string `json:"perm"` // 权限八进制，如 755
}

func handleList(w http.ResponseWriter, r *http.Request) {
	sess, err := getSession(r.URL.Query().Get("sid"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	p := sess.resolve(r.URL.Query().Get("path"))
	infos, err := sess.files().ReadDir(p)
	if err != nil {
		if os.IsNotExist(err) {
			writeErr(w, http.StatusBadRequest, "目录不存在："+p)
			return
		}
		writeErr(w, http.StatusBadRequest, "读取目录失败："+err.Error())
		return
	}
	entries := make([]fileEntry, 0, len(infos))
	for _, fi := range infos {
		entries = append(entries, fileEntry{
			Name:      fi.Name(),
			Path:      path.Join(p, fi.Name()),
			IsDir:     fi.IsDir(),
			IsSymlink: fi.Mode()&os.ModeSymlink != 0,
			Size:      fi.Size(),
			ModTime:   fi.ModTime().Unix(),
			Mode:      fi.Mode().String(),
			Perm:      fmt.Sprintf("%o", fi.Mode().Perm()),
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	parent := ""
	if p != "/" {
		parent = path.Dir(p)
		if parent == "." {
			parent = "/"
		}
	}
	writeJSON(w, map[string]any{
		"path":         p,
		"parent":       parent,
		"entries":      entries,
		"kind":         sess.Kind,
		"name":         sess.Name,
		"url":          sess.URL,
		"home":         sess.Home,
		"capabilities": sess.Caps,
	})
}

func handleMkdir(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Sid string `json:"sid"`
		Dir string `json:"dir"`
		// Path 兼容旧字段：当 Dir 为空时作为父目录
		Path string `json:"path"`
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
	if err := requireWrite(sess); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Dir == "" {
		req.Dir = req.Path
	}
	name := strings.TrimSpace(req.Path)
	if name == "" || strings.ContainsAny(name, "/\x00") || name == "." || name == ".." {
		writeErr(w, http.StatusBadRequest, "目录名不合法")
		return
	}
	dirPath := path.Join(sess.resolve(req.Dir), name)
	if err := sess.files().MkdirAll(dirPath); err != nil {
		writeErr(w, http.StatusBadRequest, "创建目录失败："+err.Error())
		return
	}
	writeJSON(w, map[string]any{"ok": true, "path": dirPath})
}

func handleRename(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Sid     string `json:"sid"`
		Path    string `json:"path"`
		NewName string `json:"newName"`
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
	if err := requireWrite(sess); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	p := sess.resolve(req.Path)
	name := strings.TrimSpace(req.NewName)
	if name == "" || strings.ContainsAny(name, "/\x00") || name == "." || name == ".." {
		writeErr(w, http.StatusBadRequest, "名称不合法")
		return
	}
	if p == "/" {
		writeErr(w, http.StatusBadRequest, "不能重命名根目录")
		return
	}
	newPath := path.Join(path.Dir(p), name)
	if newPath == p {
		writeJSON(w, map[string]any{"ok": true, "path": newPath})
		return
	}
	if fi, err := sess.files().Lstat(newPath); err == nil && fi != nil {
		writeErr(w, http.StatusBadRequest, "目标名称已存在："+name)
		return
	}
	if err := sess.files().Rename(p, newPath); err != nil {
		writeErr(w, http.StatusBadRequest, "重命名失败："+err.Error())
		return
	}
	writeJSON(w, map[string]any{"ok": true, "path": newPath})
}

func removeAllSFTP(c repoFS, p string) error {
	fi, err := c.Lstat(p)
	if err != nil {
		if isNotExist(err) {
			return nil
		}
		return err
	}
	if fi.IsDir() {
		entries, err := c.ReadDir(p)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := removeAllSFTP(c, path.Join(p, e.Name())); err != nil {
				return err
			}
		}
		return c.RemoveDirectory(p)
	}
	return c.Remove(p)
}

func handleDelete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Sid   string   `json:"sid"`
		Paths []string `json:"paths"`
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
	if err := requireWrite(sess); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(req.Paths) == 0 {
		writeErr(w, http.StatusBadRequest, "未选择要删除的项目")
		return
	}
	deleted := 0
	errs := []string{}
	for _, raw := range req.Paths {
		p := sess.resolve(raw)
		if p == "/" || p == sess.Home {
			errs = append(errs, "不允许删除根目录或用户主目录："+p)
			continue
		}
		var delErr error
		if sess.isSSH() {
			delErr = preserve(sess.files(), p, true)
		} else {
			delErr = removeAllRepo(sess.files(), p)
		}
		if delErr != nil {
			errs = append(errs, fmt.Sprintf("删除失败 %s：%v", p, delErr))
			continue
		}
		deleted++
	}
	writeJSON(w, map[string]any{"deleted": deleted, "errors": errs})
}

func handleUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	q := r.URL.Query()
	sess, err := getSession(q.Get("sid"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := requireWrite(sess); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	name := q.Get("name")
	if name == "" || strings.ContainsAny(name, "/\x00") || name == "." || name == ".." {
		writeErr(w, http.StatusBadRequest, "文件名不合法")
		return
	}
	dir := sess.resolve(q.Get("dir"))
	fi, err := sess.files().Stat(dir)
	if err != nil || !fi.IsDir() {
		writeErr(w, http.StatusBadRequest, "目标目录不存在："+dir)
		return
	}
	dst := path.Join(dir, name)
	var f repoFile
	if sess.isSSH() {
		f, err = protectedOpen(sess.files(), dst)
	} else {
		f, err = sess.files().OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "创建远端文件失败："+err.Error())
		return
	}
	var body io.Reader = r.Body
	if lim := parseLimitBps(q.Get("limitKbps")); lim > 0 {
		body = &throttledReader{r: r.Body, rl: newRateLimiter(lim)}
	}
	n, copyErr := io.Copy(f, body)
	closeErr := f.Close()
	if copyErr != nil {
		writeErr(w, http.StatusInternalServerError, "上传失败："+copyErr.Error())
		return
	}
	if closeErr != nil {
		writeErr(w, http.StatusInternalServerError, "写入远端文件失败："+closeErr.Error())
		return
	}
	writeJSON(w, map[string]any{"path": dst, "bytes": n})
}

// ---------- 静态资源 ----------

func handleStatic() http.Handler {
	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		log.Fatalf("加载内嵌静态资源失败: %v", err)
	}
	return http.FileServer(http.FS(sub))
}

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "监听地址（默认仅本机访问；开放局域网可用 0.0.0.0:8080，建议同时设置访问密码）")
	authPassword := flag.String("auth-password", os.Getenv("FILEBRIDGE_PASSWORD"), "页面访问密码（HTTP Basic Auth；留空则不启用，也可用环境变量 FILEBRIDGE_PASSWORD）")
	agentMode := flag.Bool("agent", false, "以远程桌面被控端模式运行（由主程序通过 SSH 自动调用）")
	agentDisplay := flag.String("display", "", "被控端 X11 显示（如 :0，留空自动探测）")
	agentAutoApprove := flag.Bool("auto-approve", false, "被控端自动同意远程控制请求（仅自动化测试/受控环境使用）")
	rdAutoApprove := flag.Bool("rd-auto-approve", false, "服务端启动被控端时自动同意控制请求（仅自动化测试/受控环境使用）")
	rdStun := flag.String("rd-stun", "stun:stun.cloudflare.com:3478", "STUN 服务器 URL，多个用逗号分隔；留空禁用")
	rdTurn := flag.String("rd-turn", "", "外部 TURN 中继服务器 URL，多个用逗号分隔（如 turn:turn.example.com:3478?transport=udp）")
	rdTurnUser := flag.String("rd-turn-user", os.Getenv("FILEBRIDGE_RD_TURN_USER"), "TURN 用户名（也可用环境变量 FILEBRIDGE_RD_TURN_USER）")
	rdTurnPass := flag.String("rd-turn-pass", os.Getenv("FILEBRIDGE_RD_TURN_PASS"), "TURN 密码（也可用环境变量 FILEBRIDGE_RD_TURN_PASS）")
	rdTurnListen := flag.String("rd-turn-listen", envOr("FILEBRIDGE_RD_TURN_LISTEN", ":3478"), "内置 TURN 中继监听地址（如 :3478；留空禁用；也可用环境变量 FILEBRIDGE_RD_TURN_LISTEN）")
	rdTurnPublicIP := flag.String("rd-turn-public-ip", os.Getenv("FILEBRIDGE_RD_TURN_PUBLIC_IP"), "内置 TURN 公布给对端的 IP（留空自动探测；公网部署请填写公网 IP 并放行 UDP 端口）")
	flag.Parse()

	if *agentMode {
		if err := runRDAgent(rdAgentOptions{
			Display:     *agentDisplay,
			AutoApprove: *agentAutoApprove,
		}); err != nil {
			fmt.Fprintln(os.Stderr, "远程桌面被控端错误："+err.Error())
			os.Exit(1)
		}
		return
	}
	rdAutoApproveFlag = *rdAutoApprove
	rdSetupNetwork(*rdStun, *rdTurn, *rdTurnUser, *rdTurnPass, *rdTurnListen, *rdTurnPublicIP)

	mux := http.NewServeMux()
	registerProtect(mux)
	registerUndo(mux)
	registerHero(mux)
	mux.HandleFunc("/api/repo/open", handleRepoOpen)
	mux.HandleFunc("/api/connect", handleConnect)
	mux.HandleFunc("/api/disconnect", handleDisconnect)
	mux.HandleFunc("/api/list", handleList)
	mux.HandleFunc("/api/mkdir", handleMkdir)
	mux.HandleFunc("/api/rename", handleRename)
	mux.HandleFunc("/api/delete", handleDelete)
	mux.HandleFunc("/api/upload", handleUpload)
	mux.HandleFunc("/api/download", handleDownload)
	mux.HandleFunc("/api/exec", handleExec)
	mux.HandleFunc("/api/text", handleTextRead)
	mux.HandleFunc("/api/text/save", handleTextSave)
	mux.HandleFunc("/api/tail", handleTail)
	mux.HandleFunc("/api/touch", handleTouch)
	mux.HandleFunc("/api/chmod", handleChmod)
	mux.HandleFunc("/api/compress", handleCompress)
	mux.HandleFunc("/api/extract", handleExtract)
	mux.HandleFunc("/api/du", handleDu)
	mux.HandleFunc("/api/complete", handleComplete)
	mux.HandleFunc("/api/transfer", handleTransferStart)
	mux.HandleFunc("/api/transfer/status", handleTransferStatus)
	mux.HandleFunc("/api/transfer/cancel", handleTransferCancel)
	mux.HandleFunc("/api/transfer/pause", handlePause)
	mux.HandleFunc("/api/transfer/resume", handleResume)
	mux.HandleFunc("/api/queue", handleQueue)
	mux.HandleFunc("/api/history", handleHistory)
	mux.HandleFunc("/api/history/export", handleHistoryExport)
	mux.HandleFunc("/api/ai/config", handleAIConfig)
	mux.HandleFunc("/api/ai/test", handleAITest)
	mux.HandleFunc("/api/ai/chat", handleAIChat)
	mux.HandleFunc("/api/ai/plan-transfer", handleAIPlanTransfer)
	mux.HandleFunc("/api/ai/search", handleAISearch)
	mux.HandleFunc("/api/ai/workflow-plan", handleAIWorkflowPlan)
	mux.HandleFunc("/api/canvas/ai-plan", handleCanvasAIPlan)
	mux.HandleFunc("/api/diff", handleDiff)
	mux.HandleFunc("/api/clipboard", handleClipboard)
	mux.HandleFunc("/api/mv", handleMove)
	mux.HandleFunc("/api/fs/scan", handleFSScan)
	mux.HandleFunc("/api/audit", handleAudit)
	mux.HandleFunc("/api/audit/export", handleAuditExport)
	mux.HandleFunc("/api/rd/prepare", handleRDPrepare)
	mux.HandleFunc("/api/rd/ws", handleRDWS)
	mux.Handle("/", handleStatic())

	initHistory()
	initAudit()
	initQueuePersistence()
	go queueWorker()

	var handler http.Handler = mux
	handler = auditMiddleware(handler)
	if *authPassword != "" {
		handler = basicAuth(handler, *authPassword)
	}
	srv := &http.Server{
		Addr:              *addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}
	fmt.Printf("SSH 文件侠客已启动: http://%s\n", *addr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
