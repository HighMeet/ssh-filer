package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"sort"
	"strings"
	"sync"
	"time"
)

// ---------- 侠客百宝袋：路由注册 ----------

func registerHero(mux *http.ServeMux) {
	mux.HandleFunc("/api/hero/radar", handleHeroRadar)
	mux.HandleFunc("/api/hero/pocket", handleHeroPocket)
	mux.HandleFunc("/api/hero/pocket/take", handleHeroPocketTake)
	mux.HandleFunc("/api/hero/pocket/item", handleHeroPocketItem)
	mux.HandleFunc("/api/hero/failure", handleHeroFailure)
	mux.HandleFunc("/api/hero/failure/fix", handleHeroFailureFix)
	mux.HandleFunc("/api/hero/replay", handleHeroReplay)
}

// ---------- 双端空间雷达 / 重复文件探测 ----------

type radarTargetReq struct {
	Sid   string `json:"sid"`
	Side  string `json:"side"`
	Label string `json:"label"`
	Dir   string `json:"dir"`
}

type radarFile struct {
	Side  string `json:"side"`
	Sid   string `json:"sid"`
	Label string `json:"label"`
	Name  string `json:"name"`
	Path  string `json:"path"`
	Size  int64  `json:"size"`
	root  string
}

type radarDirStat struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
	Files int    `json:"files"`
}

type radarDupGroup struct {
	Size  int64       `json:"size"`
	Hash  string      `json:"hash"`
	Files []radarFile `json:"files"`
	Waste int64       `json:"waste"`
}

type radarTargetResult struct {
	Side      string         `json:"side"`
	Sid       string         `json:"sid"`
	Label     string         `json:"label"`
	Dir       string         `json:"dir"`
	Files     int            `json:"files"`
	Bytes     int64          `json:"bytes"`
	Truncated bool           `json:"truncated"`
	Dirs      []radarDirStat `json:"dirs"`
	Large     []radarFile    `json:"largeFiles"`
}

func handleHeroRadar(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	var req struct {
		Targets []radarTargetReq `json:"targets"`
	}
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	if len(req.Targets) == 0 {
		writeErr(w, http.StatusBadRequest, "请至少连接一侧机器后再扫描")
		return
	}
	const maxEntriesPerTarget = 4000
	const maxHashFiles = 200
	const maxHashBytes = 256 * 1024 * 1024

	type sessionRef struct {
		sess  *Session
		label string
	}
	sessionOf := map[string]sessionRef{}
	allFiles := []radarFile{}
	results := make([]radarTargetResult, 0, len(req.Targets))

	for _, t := range req.Targets {
		if len(results) >= 4 {
			break
		}
		sess, err := getSession(t.Sid)
		if err != nil {
			results = append(results, radarTargetResult{Side: t.Side, Sid: t.Sid, Label: t.Label, Dir: t.Dir, Truncated: true})
			continue
		}
		root := sess.resolve(t.Dir)
		if fi, err := sess.files().Stat(root); err != nil || !fi.IsDir() {
			writeErr(w, http.StatusBadRequest, "目录不存在："+root)
			return
		}
		label := strings.TrimSpace(t.Label)
		if label == "" {
			label = fmt.Sprintf("%s@%s", sess.User, sess.Host)
		}
		key := t.Sid + "\x00" + t.Side
		sessionOf[key] = sessionRef{sess: sess, label: label}
		res := radarTargetResult{Side: t.Side, Sid: t.Sid, Label: label, Dir: root}
		dirAgg := map[string]*radarDirStat{}
		rootFilesSize := int64(0)
		rootFilesCount := 0
		rootLabel := "（根目录文件）"
		scanned := 0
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
				if scanned >= maxEntriesPerTarget {
					truncated = true
					break
				}
				abs := path.Join(f.abs, e.Name())
				if e.IsDir() {
					if f.depth < 9 {
						stack = append(stack, frame{abs: abs, depth: f.depth + 1})
					}
					continue
				}
				if !e.Mode().IsRegular() {
					continue
				}
				scanned++
				sz := e.Size()
				res.Files++
				res.Bytes += sz
				rel := strings.TrimPrefix(strings.TrimPrefix(abs, root), "/")
				top := rootLabel
				if rel != "" {
					parts := strings.SplitN(rel, "/", 2)
					if len(parts) > 1 {
						top = parts[0]
					} else {
						rootFilesSize += sz
						rootFilesCount++
					}
				} else {
					rootFilesSize += sz
					rootFilesCount++
				}
				if top != rootLabel {
					ds, ok := dirAgg[top]
					if !ok {
						ds = &radarDirStat{Name: top, Path: path.Join(root, top)}
						dirAgg[top] = ds
					}
					ds.Bytes += sz
					ds.Files++
				}
				allFiles = append(allFiles, radarFile{Side: t.Side, Sid: t.Sid, Label: label, Name: e.Name(), Path: abs, Size: sz, root: root})
			}
			if truncated {
				break
			}
		}
		dirs := make([]radarDirStat, 0, len(dirAgg)+1)
		for _, ds := range dirAgg {
			dirs = append(dirs, *ds)
		}
		if rootFilesCount > 0 {
			dirs = append(dirs, radarDirStat{Name: rootLabel, Path: root, Bytes: rootFilesSize, Files: rootFilesCount})
		}
		sort.Slice(dirs, func(a, b int) bool { return dirs[a].Bytes > dirs[b].Bytes })
		if len(dirs) > 12 {
			dirs = dirs[:12]
		}
		res.Dirs = dirs
		res.Truncated = truncated
		results = append(results, res)
	}

	// 大文件 Top 20（全局）
	large := append([]radarFile(nil), allFiles...)
	sort.Slice(large, func(a, b int) bool { return large[a].Size > large[b].Size })
	if len(large) > 20 {
		large = large[:20]
	}
	// 全局重复文件探测（含跨端重复）
	bySize := map[int64][]radarFile{}
	for _, f := range allFiles {
		if f.Size >= 1024 {
			bySize[f.Size] = append(bySize[f.Size], f)
		}
	}
	sizes := make([]int64, 0)
	for sz, arr := range bySize {
		if len(arr) > 1 {
			sizes = append(sizes, sz)
		}
	}
	sort.Slice(sizes, func(a, b int) bool { return sizes[a] > sizes[b] })
	byHash := map[string][]radarFile{}
	hashedFiles := 0
	var hashedBytes int64
	hashTruncated := false
	for _, sz := range sizes {
		if hashedFiles >= maxHashFiles || hashedBytes+sz > maxHashBytes {
			hashTruncated = true
			break
		}
		for _, f := range bySize[sz] {
			if hashedFiles >= maxHashFiles || hashedBytes+sz > maxHashBytes {
				hashTruncated = true
				break
			}
			ref, ok := sessionOf[f.Sid+"\x00"+f.Side]
			if !ok {
				continue
			}
			fh, err := ref.sess.files().Open(f.Path)
			if err != nil {
				continue
			}
			h := sha256.New()
			_, cerr := io.Copy(h, fh)
			_ = fh.Close()
			if cerr != nil {
				continue
			}
			hashedFiles++
			hashedBytes += sz
			sum := hex.EncodeToString(h.Sum(nil))
			cp := f
			byHash[sum] = append(byHash[sum], cp)
		}
		if hashTruncated {
			break
		}
	}
	groups := make([]radarDupGroup, 0)
	for sum, arr := range byHash {
		if len(arr) > 1 {
			waste := arr[0].Size * int64(len(arr)-1)
			groups = append(groups, radarDupGroup{Size: arr[0].Size, Hash: sum[:16], Files: arr, Waste: waste})
		}
	}
	sort.Slice(groups, func(a, b int) bool { return groups[a].Waste > groups[b].Waste })
	if len(groups) > 60 {
		groups = groups[:60]
	}
	// 清理内部字段，返回大文件与目标摘要
	for i := range results {
		if i < len(large) {
			// large 全局独立返回，无需挂到每个目标上
		}
	}
	writeJSON(w, map[string]any{
		"targets":         results,
		"largeFiles":      large,
		"duplicateGroups": groups,
		"scannedFiles":    len(allFiles),
		"hashTruncated":   hashTruncated,
		"scannedAt":       time.Now().UnixMilli(),
	})
}

// ---------- 快传口袋 ----------

type pocketItem struct {
	ID        string `json:"id"`
	Code      string `json:"code"`
	Kind      string `json:"kind"` // text / image / file
	Name      string `json:"name,omitempty"`
	Mime      string `json:"mime,omitempty"`
	Text      string `json:"text,omitempty"`
	Data      []byte `json:"-"`
	Size      int64  `json:"size"`
	Sender    string `json:"sender,omitempty"`
	OneTime   bool   `json:"oneTime"`
	CreatedAt int64  `json:"createdAt"`
	ExpiresAt int64  `json:"expiresAt"`
}

type pocketMeta struct {
	ID        string `json:"id"`
	Code      string `json:"code"`
	Kind      string `json:"kind"`
	Name      string `json:"name,omitempty"`
	Mime      string `json:"mime,omitempty"`
	Preview   string `json:"preview,omitempty"`
	Size      int64  `json:"size"`
	Sender    string `json:"sender,omitempty"`
	OneTime   bool   `json:"oneTime"`
	CreatedAt int64  `json:"createdAt"`
	ExpiresAt int64  `json:"expiresAt"`
}

type pocketFull struct {
	pocketMeta
	Text string `json:"text,omitempty"`
	Data string `json:"data,omitempty"` // base64
}

var (
	pocketMu    sync.Mutex
	pocketItems = map[string]*pocketItem{}
	pocketOrder []string
)

func pocketCleanupLocked() {
	now := time.Now().Unix()
	keep := pocketOrder[:0]
	for _, id := range pocketOrder {
		it, ok := pocketItems[id]
		if !ok {
			continue
		}
		if it.ExpiresAt > 0 && it.ExpiresAt < now {
			delete(pocketItems, id)
			continue
		}
		keep = append(keep, id)
	}
	pocketOrder = keep
}

func pocketRand(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return randomID()[:n]
	}
	const chars = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	out := make([]byte, n)
	for i := range out {
		out[i] = chars[int(buf[i])%len(chars)]
	}
	return string(out)
}

func pocketNewCodeLocked() string {
	for i := 0; i < 20; i++ {
		code := pocketRand(6)
		exists := false
		for _, it := range pocketItems {
			if it.Code == code {
				exists = true
				break
			}
		}
		if !exists {
			return code
		}
	}
	return pocketRand(8)
}

func pocketMetaOf(it *pocketItem) pocketMeta {
	m := pocketMeta{
		ID: it.ID, Code: it.Code, Kind: it.Kind, Name: it.Name, Mime: it.Mime,
		Size: it.Size, Sender: it.Sender, OneTime: it.OneTime,
		CreatedAt: it.CreatedAt, ExpiresAt: it.ExpiresAt,
	}
	if it.Kind == "text" {
		txt := it.Text
		if len(txt) > 240 {
			txt = txt[:240]
		}
		m.Preview = txt
		if it.Size == 0 {
			m.Size = int64(len(it.Text))
		}
	}
	return m
}

func pocketFullOf(it *pocketItem) pocketFull {
	f := pocketFull{pocketMeta: pocketMetaOf(it), Text: it.Text}
	if len(it.Data) > 0 {
		f.Data = base64.StdEncoding.EncodeToString(it.Data)
	}
	return f
}

func handleHeroPocket(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		pocketMu.Lock()
		pocketCleanupLocked()
		out := make([]pocketMeta, 0, len(pocketOrder))
		for _, id := range pocketOrder {
			if it, ok := pocketItems[id]; ok {
				out = append(out, pocketMetaOf(it))
			}
		}
		pocketMu.Unlock()
		// 最新在前
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
		writeJSON(w, map[string]any{"items": out, "serverTime": time.Now().UnixMilli()})
	case http.MethodPost:
		var req struct {
			Kind    string `json:"kind"`
			Name    string `json:"name"`
			Mime    string `json:"mime"`
			Text    string `json:"text"`
			Data    string `json:"data"`
			Sender  string `json:"sender"`
			OneTime *bool  `json:"oneTime"`
			TTL     int    `json:"ttlSeconds"`
		}
		if err := decodeBody(r, &req); err != nil {
			writeErr(w, http.StatusBadRequest, "请求格式错误")
			return
		}
		kind := strings.TrimSpace(req.Kind)
		if kind == "" {
			if strings.TrimSpace(req.Data) != "" {
				kind = "file"
			} else {
				kind = "text"
			}
		}
		if kind != "text" && kind != "image" && kind != "file" {
			writeErr(w, http.StatusBadRequest, "不支持的快传类型")
			return
		}
		ttl := req.TTL
		if ttl <= 0 {
			ttl = 30 * 60
		}
		if ttl < 60 {
			ttl = 60
		}
		if ttl > 24*3600 {
			ttl = 24 * 3600
		}
		now := time.Now()
		it := &pocketItem{
			ID: randomID(), Kind: kind, Name: strings.TrimSpace(req.Name),
			Mime: strings.TrimSpace(req.Mime), Sender: strings.TrimSpace(req.Sender),
			OneTime:   req.OneTime != nil && *req.OneTime,
			CreatedAt: now.Unix(), ExpiresAt: now.Add(time.Duration(ttl) * time.Second).Unix(),
		}
		if kind == "text" {
			if len(req.Text) > 512*1024 {
				writeErr(w, http.StatusBadRequest, "文本超过 512KB 限制")
				return
			}
			if req.Text == "" {
				writeErr(w, http.StatusBadRequest, "内容不能为空")
				return
			}
			it.Text = req.Text
			it.Size = int64(len(req.Text))
			if it.Name == "" {
				it.Name = "文本片段"
			}
		} else {
			raw := strings.TrimSpace(req.Data)
			if idx := strings.Index(raw, ","); strings.HasPrefix(raw, "data:") && idx > 0 {
				if it.Mime == "" {
					meta := raw[5:idx]
					if semi := strings.Index(meta, ";"); semi > 0 {
						it.Mime = meta[:semi]
					}
				}
				raw = raw[idx+1:]
			}
			if raw == "" {
				writeErr(w, http.StatusBadRequest, "文件内容为空")
				return
			}
			data, err := base64.StdEncoding.DecodeString(raw)
			if err != nil {
				// 兼容 URL 编码的 base64
				data, err = base64.URLEncoding.DecodeString(raw)
			}
			if err != nil {
				writeErr(w, http.StatusBadRequest, "文件内容编码无效")
				return
			}
			if len(data) > 12*1024*1024 {
				writeErr(w, http.StatusBadRequest, "快传文件不能超过 12MB")
				return
			}
			it.Data = data
			it.Size = int64(len(data))
			if it.Name == "" {
				if kind == "image" {
					it.Name = "截图"
				} else {
					it.Name = "未命名文件"
				}
			}
			if it.Mime == "" {
				it.Mime = http.DetectContentType(data)
			}
		}
		pocketMu.Lock()
		pocketCleanupLocked()
		it.Code = pocketNewCodeLocked()
		pocketItems[it.ID] = it
		pocketOrder = append(pocketOrder, it.ID)
		if len(pocketOrder) > 80 {
			drop := pocketOrder[0]
			pocketOrder = pocketOrder[1:]
			delete(pocketItems, drop)
		}
		full := pocketFullOf(it)
		pocketMu.Unlock()
		writeJSON(w, full)
	case http.MethodDelete:
		id := r.URL.Query().Get("id")
		pocketMu.Lock()
		if id == "" {
			pocketItems = map[string]*pocketItem{}
			pocketOrder = nil
		} else {
			delete(pocketItems, id)
			keep := pocketOrder[:0]
			for _, x := range pocketOrder {
				if x != id {
					keep = append(keep, x)
				}
			}
			pocketOrder = keep
		}
		pocketMu.Unlock()
		writeJSON(w, map[string]bool{"ok": true})
	default:
		writeErr(w, http.StatusMethodNotAllowed, "不支持的请求方法")
	}
}

func handleHeroPocketTake(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	var req struct {
		Code string `json:"code"`
		ID   string `json:"id"`
	}
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	req.Code = strings.ToUpper(strings.TrimSpace(req.Code))
	pocketMu.Lock()
	defer pocketMu.Unlock()
	pocketCleanupLocked()
	var found *pocketItem
	for _, id := range pocketOrder {
		it := pocketItems[id]
		if it == nil {
			continue
		}
		if req.Code != "" && it.Code == req.Code {
			found = it
			break
		}
		if req.ID != "" && it.ID == req.ID {
			found = it
			break
		}
	}
	if found == nil {
		writeErr(w, http.StatusNotFound, "提取码无效或内容已过期")
		return
	}
	full := pocketFullOf(found)
	if found.OneTime {
		delete(pocketItems, found.ID)
		keep := pocketOrder[:0]
		for _, x := range pocketOrder {
			if x != found.ID {
				keep = append(keep, x)
			}
		}
		pocketOrder = keep
	}
	writeJSON(w, full)
}

func handleHeroPocketItem(w http.ResponseWriter, r *http.Request) {
	pocketMu.Lock()
	pocketCleanupLocked()
	it := pocketItems[r.URL.Query().Get("id")]
	var full pocketFull
	if it != nil {
		full = pocketFullOf(it)
	}
	pocketMu.Unlock()
	if it == nil {
		writeErr(w, http.StatusNotFound, "内容不存在或已过期")
		return
	}
	writeJSON(w, full)
}

// ---------- 失败归因与一键修复 ----------

type FailureAction struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Desc  string `json:"desc,omitempty"`
}

type FailureCategory struct {
	ID       string          `json:"id"`
	Title    string          `json:"title"`
	Desc     string          `json:"desc"`
	Severity string          `json:"severity"` // high / medium / low
	Count    int             `json:"count"`
	Samples  []string        `json:"samples"`
	Actions  []FailureAction `json:"actions"`
}

func classifyFailure(msg string) string {
	m := strings.ToLower(msg)
	has := func(keys ...string) bool {
		for _, k := range keys {
			if strings.Contains(m, strings.ToLower(k)) {
				return true
			}
		}
		return false
	}
	switch {
	case has("permission denied", "access denied", "operation not permitted", "read-only file system", "权限不足", "没有权限", "拒绝访问"):
		return "permission"
	case has("no space left", "disk full", "quota exceeded", "设备上没有空间", "空间不足", "磁盘已满"):
		return "diskfull"
	case has("file name too long", "name too long", "路径过长", "too long"):
		return "pathlong"
	case has("file exists", "already exists", "已存在", "目标路径已存在"):
		return "path_exists"
	case has("device or resource busy", "text file busy", "resource temporarily unavailable", "占用"):
		return "occupied"
	case has("unable to authenticate", "authentication failed", "认证失败", "auth"):
		return "auth"
	case has("connection reset", "broken pipe", "i/o timeout", "timeout", "unexpected eof", "use of closed network connection", "connection refused", "no route to host", "network is unreachable", "ssh:", "连接断开", "网络", "超时"):
		return "network"
	default:
		return "unknown"
	}
}

func diagnoseTransfer(errorsList []string, failed []FailedFile) []FailureCategory {
	type bucket struct {
		count   int
		samples []string
	}
	buckets := map[string]*bucket{}
	add := func(id, sample string) {
		b := buckets[id]
		if b == nil {
			b = &bucket{}
			buckets[id] = b
		}
		b.count++
		if len(b.samples) < 4 && sample != "" {
			b.samples = append(b.samples, sample)
		}
	}
	for _, msg := range errorsList {
		add(classifyFailure(msg), msg)
	}
	if len(errorsList) == 0 && len(failed) > 0 {
		for _, f := range failed {
			add("unknown", f.Src+" -> "+f.Dst)
		}
	}
	baseActions := func(extra ...FailureAction) []FailureAction {
		out := []FailureAction{
			{ID: "retry_failed", Label: "仅重传失败项", Desc: "保持已完成文件不动，只重试失败项"},
			{ID: "mkdir_parent", Label: "补齐目标目录", Desc: "自动创建失败文件所需的目标端上级目录"},
		}
		if len(failed) > 0 {
			out = append(out, FailureAction{ID: "trash_paths", Label: "清理冲突目标", Desc: "把目标端冲突项移入回收站后再重试"})
		}
		out = append(out, extra...)
		return out
	}
	defs := []struct {
		ID, Title, Desc, Severity string
		Actions                   []FailureAction
	}{
		{"permission", "权限不足", "源端不可读或目标端不可写，需要检查目录权限/属主，或改用有权限的账号。", "high",
			baseActions(FailureAction{ID: "open_connect", Label: "检查连接账号", Desc: "确认当前 SSH 账号对目标目录有写权限"})},
		{"diskfull", "目标磁盘空间不足", "目标端分区剩余空间不足，建议清理目标目录或回收站，或换一个目标路径。", "high",
			baseActions(FailureAction{ID: "delete_conflict", Label: "清理目标冲突/残留", Desc: "移入回收站释放空间，再重试失败项"})},
		{"pathlong", "路径或文件名过长", "目标端文件系统对单层文件名/完整路径长度有限制，可重命名缩短后重试。", "medium",
			baseActions(FailureAction{ID: "rerun", Label: "重新提交任务", Desc: "调整目标目录后重新执行"})},
		{"path_exists", "目标路径冲突", "目标端已存在同名文件/目录且当前冲突策略未覆盖，可清理冲突项或改冲突策略。", "medium",
			baseActions(FailureAction{ID: "trash_paths", Label: "移入回收站冲突项", Desc: "清理失败文件对应的目标端冲突项"})},
		{"occupied", "文件被占用", "目标端文件正被其他程序占用或资源暂时不可用，稍后重试即可。", "low",
			baseActions(FailureAction{ID: "rerun", Label: "稍后重试", Desc: "等待占用释放后重新提交"})},
		{"auth", "SSH 认证失败", "连接账号认证失效，需要重新输入密码/密钥或更新凭据后重连。", "high",
			[]FailureAction{{ID: "open_connect", Label: "重新连接", Desc: "在面板中重新输入凭据连接机器"}, {ID: "retry_failed", Label: "重连后重传失败项", Desc: "连接恢复后只重传失败项"}}},
		{"network", "网络或连接中断", "SSH 连接超时或中断，检查网络后重新连接；已启用断点续传时可继续。", "high",
			[]FailureAction{{ID: "open_connect", Label: "重新连接", Desc: "在面板中重新连接对应机器"}, {ID: "retry_failed", Label: "重连后重传失败项", Desc: "保持已完成文件不动，只重传失败项"}}},
		{"unknown", "其他未知错误", "未归类的错误，请展开错误详情查看原始报错，或使用 AI 诊断进一步分析。", "low",
			baseActions()},
	}
	out := []FailureCategory{}
	for _, d := range defs {
		b := buckets[d.ID]
		if b == nil {
			continue
		}
		acts := d.Actions
		if b.count == 0 {
			continue
		}
		out = append(out, FailureCategory{
			ID: d.ID, Title: d.Title, Desc: d.Desc, Severity: d.Severity,
			Count: b.count, Samples: b.samples, Actions: acts,
		})
	}
	sort.SliceStable(out, func(a, b int) bool {
		rank := func(s string) int {
			if s == "high" {
				return 0
			}
			if s == "medium" {
				return 1
			}
			return 2
		}
		return rank(out[a].Severity) < rank(out[b].Severity)
	})
	return out
}

func handleHeroFailure(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	var req struct {
		JobID       string       `json:"jobId"`
		Errors      []string     `json:"errors"`
		FailedFiles []FailedFile `json:"failedFiles"`
	}
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	var st *TransferState
	var srcLabel, dstLabel string
	if req.JobID != "" {
		if job, err := getJob(req.JobID); err == nil {
			ss := job.snapshot()
			st = &ss
			srcLabel, dstLabel = ss.SrcLabel, ss.DstLabel
		} else {
			for _, rec := range historySnapshot() {
				if rec.ID == req.JobID {
					cp := rec
					st = &TransferState{
						ID: rec.ID, Status: rec.Status, Message: rec.Message, Errors: rec.Errors,
						FailedFiles: rec.FailedFiles, TotalBytes: rec.TotalBytes, DoneBytes: rec.DoneBytes,
						TotalFiles: rec.TotalFiles, DoneFiles: rec.DoneFiles,
						Diagnosis: rec.Diagnosis,
					}
					srcLabel, dstLabel = rec.SrcLabel, rec.DstLabel
					_ = cp
					break
				}
			}
		}
	}
	if st == nil {
		st = &TransferState{Errors: req.Errors, FailedFiles: req.FailedFiles}
	}
	if len(st.Diagnosis) == 0 {
		st.Diagnosis = diagnoseTransfer(st.Errors, st.FailedFiles)
	}
	writeJSON(w, map[string]any{
		"jobId":       req.JobID,
		"srcLabel":    srcLabel,
		"dstLabel":    dstLabel,
		"message":     st.Message,
		"status":      st.Status,
		"errors":      st.Errors,
		"failedFiles": st.FailedFiles,
		"categories":  st.Diagnosis,
	})
}

func handleHeroFailureFix(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	var req struct {
		Action string   `json:"action"`
		Sid    string   `json:"sid"`
		Path   string   `json:"path"`
		Dir    string   `json:"dir"`
		Paths  []string `json:"paths"`
	}
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	switch req.Action {
	case "mkdir_parent":
		sess, err := getSession(req.Sid)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := requireWrite(sess); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		var target string
		if strings.TrimSpace(req.Dir) != "" {
			target = sess.resolve(req.Dir)
		} else if strings.TrimSpace(req.Path) != "" {
			target = path.Dir(sess.resolve(req.Path))
		} else {
			writeErr(w, http.StatusBadRequest, "缺少目录或文件路径")
			return
		}
		if !strings.HasPrefix(target, "/") {
			writeErr(w, http.StatusBadRequest, "路径不合法")
			return
		}
		if err := sess.files().MkdirAll(target); err != nil {
			writeErr(w, http.StatusInternalServerError, "创建目录失败："+err.Error())
			return
		}
		writeJSON(w, map[string]any{"ok": true, "path": target})
	case "trash_paths":
		sess, err := getSession(req.Sid)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := requireWrite(sess); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		paths := req.Paths
		if len(paths) == 0 && req.Path != "" {
			paths = []string{req.Path}
		}
		if len(paths) == 0 {
			writeErr(w, http.StatusBadRequest, "未选择要清理的路径")
			return
		}
		deleted := 0
		errs := []string{}
		for _, raw := range paths {
			p := sess.resolve(raw)
			if p == "/" || p == sess.Home {
				errs = append(errs, "禁止清理根目录或主目录："+p)
				continue
			}
			var delErr error
			if sess.isSSH() {
				delErr = preserve(sess.files(), p, true)
			} else {
				delErr = removeAllRepo(sess.files(), p)
			}
			if delErr != nil {
				if errors.Is(delErr, os.ErrNotExist) {
					continue
				}
				errs = append(errs, fmt.Sprintf("清理失败 %s：%v", p, delErr))
				continue
			}
			deleted++
		}
		writeJSON(w, map[string]any{"deleted": deleted, "errors": errs})
	case "clean_parts":
		sess, err := getSession(req.Sid)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := requireWrite(sess); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		dir := sess.resolve(req.Dir)
		entries, err := sess.files().ReadDir(dir)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "读取目录失败："+err.Error())
			return
		}
		removed := 0
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".filebridge-part") {
				continue
			}
			p := path.Join(dir, e.Name())
			var delErr error
			if sess.isSSH() {
				delErr = preserve(sess.files(), p, true)
			} else {
				delErr = removeAllRepo(sess.files(), p)
			}
			if delErr == nil {
				removed++
			}
		}
		writeJSON(w, map[string]any{"removed": removed})
	default:
		writeErr(w, http.StatusBadRequest, "未知的修复动作")
	}
}

// ---------- 传输回放 ----------

func synthTimeline(rec HistoryRecord) []TransferPoint {
	if len(rec.Timeline) >= 2 {
		return rec.Timeline
	}
	start := rec.CreatedAt * 1000
	end := rec.FinishedAt * 1000
	if end <= start {
		end = start + 1000
	}
	const n = 24
	pts := make([]TransferPoint, 0, n+1)
	status := rec.Status
	if status == "" {
		status = "done"
	}
	for i := 0; i <= n; i++ {
		frac := float64(i) / float64(n)
		// 缓入缓出，让回放有限速感与收尾感
		ease := frac * frac * (3 - 2*frac)
		t := int64(float64(end-start) * frac)
		p := TransferPoint{
			T: start + t, Done: int64(float64(rec.DoneBytes) * ease), Total: rec.TotalBytes,
			Files: rec.TotalFiles, DoneFiles: int(int(float64(rec.DoneFiles) * ease)), Status: status,
		}
		if i > 0 {
			dt := (end - start) / 1000
			if dt > 0 {
				p.Speed = int64(float64(rec.DoneBytes) / float64(dt))
			}
		}
		if i == n {
			p.Done = rec.DoneBytes
			p.DoneFiles = rec.DoneFiles
			p.Speed = 0
		}
		pts = append(pts, p)
	}
	return pts
}

func handleHeroReplay(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" {
		writeErr(w, http.StatusBadRequest, "缺少任务 ID")
		return
	}
	for _, rec := range historySnapshot() {
		if rec.ID != id {
			continue
		}
		rec.Timeline = synthTimeline(rec)
		if len(rec.Diagnosis) == 0 {
			rec.Diagnosis = diagnoseTransfer(rec.Errors, rec.FailedFiles)
		}
		writeJSON(w, map[string]any{"record": rec, "timeline": rec.Timeline})
		return
	}
	if job, err := getJob(id); err == nil {
		st := job.snapshot()
		rec := HistoryRecord{
			ID: st.ID, CreatedAt: st.CreatedAt, FinishedAt: nowUnix(),
			SrcLabel: st.SrcLabel, DstLabel: st.DstLabel, DstDir: st.DstDir,
			Status: st.Status, Message: st.Message, TotalBytes: st.TotalBytes,
			DoneBytes: st.DoneBytes, TotalFiles: st.TotalFiles, DoneFiles: st.DoneFiles,
			Errors: st.Errors, FailedFiles: st.FailedFiles, Diagnosis: st.Diagnosis,
			Request: job.request,
		}
		tl := st.Timeline
		if len(tl) < 2 {
			tl = synthTimeline(rec)
		}
		writeJSON(w, map[string]any{"record": rec, "timeline": tl})
		return
	}
	writeErr(w, http.StatusNotFound, "找不到对应的传输记录")
}

// 让 encoding/json 的编译检查覆盖 pocketFull 的嵌入结构（无需额外导出）
var _ = json.Marshal
