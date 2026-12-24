package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------- 共享剪贴板 ----------

var (
	clipMu      sync.Mutex
	clipText    string
	clipUpdated int64
	clipVersion int64
)

func handleClipboard(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		clipMu.Lock()
		resp := map[string]any{"text": clipText, "updatedAt": clipUpdated, "version": clipVersion}
		clipMu.Unlock()
		writeJSON(w, resp)
	case http.MethodPost:
		var req struct {
			Text string `json:"text"`
		}
		if err := decodeBody(r, &req); err != nil {
			writeErr(w, http.StatusBadRequest, "请求格式错误")
			return
		}
		if len(req.Text) > 512*1024 {
			writeErr(w, http.StatusBadRequest, "剪贴板内容超过 512KB 限制")
			return
		}
		clipMu.Lock()
		clipText = req.Text
		clipUpdated = time.Now().UnixMilli()
		clipVersion++
		resp := map[string]any{"text": clipText, "updatedAt": clipUpdated, "version": clipVersion}
		clipMu.Unlock()
		writeJSON(w, resp)
	case http.MethodDelete:
		clipMu.Lock()
		clipText = ""
		clipUpdated = time.Now().UnixMilli()
		clipVersion++
		clipMu.Unlock()
		writeJSON(w, map[string]bool{"ok": true})
	default:
		writeErr(w, http.StatusMethodNotAllowed, "不支持的请求方法")
	}
}

// ---------- 同机移动/重命名到子目录 ----------

func handleMove(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Sid  string `json:"sid"`
		From string `json:"from"`
		To   string `json:"to"`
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
	from := sess.resolve(req.From)
	to := sess.resolve(req.To)
	if from == "/" || to == "/" {
		writeErr(w, http.StatusBadRequest, "不能移动根目录")
		return
	}
	if from == to {
		writeJSON(w, map[string]any{"ok": true, "path": to})
		return
	}
	if _, err := sess.files().Lstat(from); err != nil {
		writeErr(w, http.StatusNotFound, "源路径不存在："+err.Error())
		return
	}
	if _, err := sess.files().Lstat(to); err == nil {
		writeErr(w, http.StatusBadRequest, "目标路径已存在："+path.Base(to))
		return
	}
	if err := sess.files().MkdirAll(path.Dir(to)); err != nil {
		writeErr(w, http.StatusInternalServerError, "创建目标目录失败："+err.Error())
		return
	}
	if err := sess.files().Rename(from, to); err != nil {
		writeErr(w, http.StatusInternalServerError, "移动失败："+err.Error())
		return
	}
	writeJSON(w, map[string]any{"ok": true, "path": to})
}

// ---------- 大文件与重复文件分析 ----------

func handleFSScan(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Sid string `json:"sid"`
		Dir string `json:"dir"`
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
	root := sess.resolve(req.Dir)
	if fi, err := sess.files().Stat(root); err != nil || !fi.IsDir() {
		writeErr(w, http.StatusBadRequest, "目录不存在："+root)
		return
	}
	type scanFile struct {
		Name string `json:"name"`
		Path string `json:"path"`
		Size int64  `json:"size"`
	}
	const maxEntries = 3000
	files := []scanFile{}
	scannedBytes := int64(0)
	truncated := false
	type frame struct {
		abs   string
		depth int
	}
	stack := []frame{{abs: root, depth: 0}}
	for len(stack) > 0 {
		f := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		entries, err := sess.files().ReadDir(f.abs)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if len(files) >= maxEntries {
				truncated = true
				break
			}
			abs := path.Join(f.abs, e.Name())
			if e.IsDir() {
				if f.depth < 10 {
					stack = append(stack, frame{abs: abs, depth: f.depth + 1})
				}
				continue
			}
			if !e.Mode().IsRegular() {
				continue
			}
			scannedBytes += e.Size()
			files = append(files, scanFile{Name: e.Name(), Path: abs, Size: e.Size()})
		}
	}
	// 大文件 Top 10
	large := make([]scanFile, len(files))
	copy(large, files)
	sort.Slice(large, func(a, b int) bool { return large[a].Size > large[b].Size })
	if len(large) > 10 {
		large = large[:10]
	}
	// 重复文件：先按大小分组，再对同大小文件计算 SHA-256（限制数量与总量）
	bySize := map[int64][]scanFile{}
	for _, f := range files {
		if f.Size >= 1024 {
			bySize[f.Size] = append(bySize[f.Size], f)
		}
	}
	sizes := make([]int64, 0, len(bySize))
	for sz, arr := range bySize {
		if len(arr) > 1 {
			sizes = append(sizes, sz)
		}
	}
	sort.Slice(sizes, func(a, b int) bool { return sizes[a] > sizes[b] })
	byHash := map[string][]scanFile{}
	hashedFiles := 0
	var hashedBytes int64
	const maxHashFiles = 200
	const maxHashBytes = 256 * 1024 * 1024
	for _, sz := range sizes {
		for _, f := range bySize[sz] {
			if hashedFiles >= maxHashFiles || hashedBytes+sz > maxHashBytes {
				truncated = true
				break
			}
			fh, err := sess.files().Open(f.Path)
			if err != nil {
				continue
			}
			h := sha256.New()
			_, cerr := io.Copy(h, fh)
			fh.Close()
			if cerr != nil {
				continue
			}
			hashedFiles++
			hashedBytes += sz
			sum := hex.EncodeToString(h.Sum(nil))
			byHash[sum] = append(byHash[sum], f)
		}
		if truncated {
			break
		}
	}
	type dupGroup struct {
		Size  int64      `json:"size"`
		Hash  string     `json:"hash"`
		Files []scanFile `json:"files"`
		Waste int64      `json:"waste"`
	}
	groups := []dupGroup{}
	for sum, arr := range byHash {
		if len(arr) > 1 {
			groups = append(groups, dupGroup{Size: arr[0].Size, Hash: sum[:16], Files: arr, Waste: arr[0].Size * int64(len(arr)-1)})
		}
	}
	sort.Slice(groups, func(a, b int) bool { return groups[a].Waste > groups[b].Waste })
	writeJSON(w, map[string]any{
		"dir":             root,
		"scannedFiles":    len(files),
		"scannedBytes":    scannedBytes,
		"truncated":       truncated,
		"largeFiles":      large,
		"duplicateGroups": groups,
	})
}

// ---------- 操作审计 ----------

type auditEntry struct {
	ID      string `json:"id"`
	Time    int64  `json:"time"`
	Action  string `json:"action"`
	Machine string `json:"machine"`
	Path    string `json:"path"`
	Detail  string `json:"detail"`
	Status  int    `json:"status"`
	IP      string `json:"ip"`
}

var (
	auditMu   sync.Mutex
	auditList []auditEntry
	auditSeq  int64
)

func auditFilePath() string {
	return filepath.Join(appConfigDir(), "audit.json")
}

func initAudit() {
	b, err := os.ReadFile(auditFilePath())
	if err != nil {
		return
	}
	var items []auditEntry
	if json.Unmarshal(b, &items) == nil {
		auditList = items
	}
}

func saveAuditLocked() {
	p := auditFilePath()
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	b, err := json.MarshalIndent(auditList, "", "  ")
	if err != nil {
		return
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err == nil {
		_ = os.Rename(tmp, p)
	}
}

func appendAudit(e auditEntry) {
	auditMu.Lock()
	defer auditMu.Unlock()
	auditSeq++
	e.ID = fmt.Sprintf("%d-%d", e.Time, auditSeq)
	auditList = append([]auditEntry{e}, auditList...)
	if len(auditList) > 500 {
		auditList = auditList[:500]
	}
	saveAuditLocked()
}

func auditSnapshot() []auditEntry {
	auditMu.Lock()
	defer auditMu.Unlock()
	out := make([]auditEntry, len(auditList))
	copy(out, auditList)
	return out
}

func sessionMachineLabel(sid string) string {
	if sid == "" {
		return ""
	}
	sess, err := getSession(sid)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%s@%s:%d", sess.User, sess.Host, sess.Port)
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func auditMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pathName := r.URL.Path
		action := ""
		switch {
		case pathName == "/api/upload" && r.Method == http.MethodPost:
			action = "upload"
		case pathName == "/api/download" && r.Method == http.MethodGet:
			action = "download"
		case pathName == "/api/delete" && r.Method == http.MethodPost:
			action = "delete"
		case pathName == "/api/rename" && r.Method == http.MethodPost:
			action = "rename"
		case pathName == "/api/mkdir" && r.Method == http.MethodPost:
			action = "mkdir"
		case pathName == "/api/touch" && r.Method == http.MethodPost:
			action = "touch"
		case pathName == "/api/chmod" && r.Method == http.MethodPost:
			action = "chmod"
		case pathName == "/api/compress" && r.Method == http.MethodPost:
			action = "compress"
		case pathName == "/api/extract" && r.Method == http.MethodPost:
			action = "extract"
		case pathName == "/api/mv" && r.Method == http.MethodPost:
			action = "move"
		case pathName == "/api/exec" && r.Method == http.MethodPost:
			action = "command"
		case pathName == "/api/text/save" && r.Method == http.MethodPost:
			action = "edit_save"
		case pathName == "/api/transfer" && r.Method == http.MethodPost:
			action = "transfer"
		}
		if action == "" {
			next.ServeHTTP(w, r)
			return
		}
		var body []byte
		if r.Method == http.MethodPost && pathName != "/api/upload" {
			body, _ = io.ReadAll(io.LimitReader(r.Body, 4*1024*1024))
			r.Body = io.NopCloser(bytes.NewReader(body))
		}
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		if rec.status >= 400 {
			return
		}
		var b map[string]any
		if len(body) > 0 {
			_ = json.Unmarshal(body, &b)
		}
		qs := r.URL.Query()
		str := func(key string, fromQuery bool) string {
			if fromQuery {
				return strings.TrimSpace(qs.Get(key))
			}
			if b != nil {
				if v, ok := b[key].(string); ok {
					return strings.TrimSpace(v)
				}
			}
			return ""
		}
		sid := str("sid", pathName == "/api/upload" || pathName == "/api/download")
		entry := auditEntry{
			Time:   time.Now().Unix(),
			Action: action,
			IP:     clientIP(r.RemoteAddr),
			Status: rec.status,
		}
		switch action {
		case "upload":
			entry.Machine = sessionMachineLabel(sid)
			entry.Path = path.Join(str("dir", true), str("name", true))
			entry.Detail = "上传文件"
			if r.ContentLength > 0 {
				entry.Detail += "（" + humanBytes(r.ContentLength) + "）"
			}
		case "download":
			entry.Machine = sessionMachineLabel(sid)
			entry.Path = str("path", true)
			if f := qs.Get("format"); f != "" {
				entry.Detail = "打包下载（" + f + "）"
			} else {
				entry.Detail = "下载文件"
			}
		case "delete":
			entry.Machine = sessionMachineLabel(sid)
			paths := anyToStrings(b["paths"])
			if len(paths) > 0 {
				entry.Path = paths[0]
				entry.Detail = strings.Join(paths, ", ")
			}
		case "rename":
			entry.Machine = sessionMachineLabel(sid)
			entry.Path = str("path", false)
			entry.Detail = path.Base(entry.Path) + " → " + str("newName", false)
		case "mkdir":
			entry.Machine = sessionMachineLabel(sid)
			dir := str("dir", false)
			name := str("path", false)
			if name == "" {
				name = str("name", false)
			}
			entry.Path = path.Join(dir, name)
			entry.Detail = "新建目录 " + name
		case "touch":
			entry.Machine = sessionMachineLabel(sid)
			entry.Path = path.Join(str("dir", false), str("name", false))
			entry.Detail = "新建文件 " + str("name", false)
		case "chmod":
			entry.Machine = sessionMachineLabel(sid)
			entry.Path = str("path", false)
			entry.Detail = "权限 → " + str("mode", false)
		case "compress":
			entry.Machine = sessionMachineLabel(sid)
			entry.Path = str("dst", false)
			entry.Detail = "压缩 " + strconv.Itoa(len(anyToStrings(b["paths"]))) + " 项为 " + path.Base(entry.Path)
		case "extract":
			entry.Machine = sessionMachineLabel(sid)
			entry.Path = str("path", false)
			entry.Detail = "解压到 " + str("dstDir", false)
		case "move":
			entry.Machine = sessionMachineLabel(sid)
			entry.Path = str("to", false)
			entry.Detail = str("from", false) + " → " + str("to", false)
		case "command":
			entry.Machine = sessionMachineLabel(sid)
			cmd := str("cmd", false)
			if len(cmd) > 240 {
				cmd = cmd[:240] + "…"
			}
			entry.Detail = cmd
		case "edit_save":
			entry.Machine = sessionMachineLabel(sid)
			entry.Path = str("path", false)
			entry.Detail = "保存编辑文本"
		case "transfer":
			entry.Machine = sessionMachineLabel(str("srcSid", false)) + " → " + sessionMachineLabel(str("dstSid", false))
			entry.Path = str("dstDir", false)
			d := "传输 " + strconv.Itoa(len(anyToStrings(b["paths"]))) + " 项"
			if v, _ := b["mirror"].(bool); v {
				d += " · 镜像"
			}
			if v, _ := b["move"].(bool); v {
				d += " · 移动"
			}
			if v, _ := b["compress"].(bool); v {
				d += " · 压缩传输"
			}
			entry.Detail = d
		}
		appendAudit(entry)
	})
}

func anyToStrings(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, x := range arr {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func clientIP(remoteAddr string) string {
	if host, _, err := net.SplitHostPort(remoteAddr); err == nil {
		return host
	}
	return remoteAddr
}

func filterAudit(r *http.Request) []auditEntry {
	q := r.URL.Query()
	wantAction := strings.ToLower(strings.TrimSpace(q.Get("action")))
	wantMachine := strings.ToLower(strings.TrimSpace(q.Get("machine")))
	keyword := strings.ToLower(strings.TrimSpace(q.Get("keyword")))
	from, _ := strconv.ParseInt(q.Get("from"), 10, 64)
	to, _ := strconv.ParseInt(q.Get("to"), 10, 64)
	items := auditSnapshot()
	out := []auditEntry{}
	for _, it := range items {
		if wantAction != "" && wantAction != "all" && strings.ToLower(it.Action) != wantAction {
			continue
		}
		if wantMachine != "" && !strings.Contains(strings.ToLower(it.Machine), wantMachine) {
			continue
		}
		if from > 0 && it.Time < from {
			continue
		}
		if to > 0 && it.Time > to {
			continue
		}
		if keyword != "" {
			hay := strings.ToLower(it.Action + " " + it.Machine + " " + it.Path + " " + it.Detail)
			if !strings.Contains(hay, keyword) {
				continue
			}
		}
		out = append(out, it)
		if len(out) >= 500 {
			break
		}
	}
	return out
}

func handleAudit(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodDelete {
		auditMu.Lock()
		auditList = nil
		saveAuditLocked()
		auditMu.Unlock()
		writeJSON(w, map[string]bool{"ok": true})
		return
	}
	items := filterAudit(r)
	if len(items) > 300 {
		items = items[:300]
	}
	writeJSON(w, map[string]any{"items": items})
}

func handleAuditExport(w http.ResponseWriter, r *http.Request) {
	items := filterAudit(r)
	format := strings.ToLower(r.URL.Query().Get("format"))
	ts := time.Now().Format("20060102-150405")
	if format == "json" {
		b, _ := json.MarshalIndent(items, "", "  ")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="filebridge-audit-%s.json"`, ts))
		_, _ = w.Write(b)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="filebridge-audit-%s.csv"`, ts))
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"id", "time", "action", "machine", "path", "detail", "status", "ip"})
	for _, it := range items {
		_ = cw.Write([]string{
			it.ID, time.Unix(it.Time, 0).Format("2006-01-02 15:04:05"), it.Action, it.Machine,
			it.Path, it.Detail, strconv.Itoa(it.Status), it.IP,
		})
	}
	cw.Flush()
}
