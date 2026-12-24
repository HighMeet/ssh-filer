package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/pkg/sftp"
)

// UndoItem 记录一次传输对目标端产生的单个变更，用于任务级撤销。
type UndoItem struct {
	Dst      string `json:"dst"`
	Src      string `json:"src,omitempty"`
	Action   string `json:"action"` // new / overwrite / mirrorDelete
	BackupID string `json:"backupId,omitempty"`
	Size     int64  `json:"size,omitempty"`
	ModTime  int64  `json:"modTime,omitempty"`
}

// UndoRecord 是一次传输任务的撤销记录，保存在本机配置目录 undo/<jobId>.json。
type UndoRecord struct {
	JobID      string     `json:"jobId"`
	SrcLabel   string     `json:"srcLabel"`
	DstLabel   string     `json:"dstLabel"`
	DstDir     string     `json:"dstDir"`
	FinishedAt int64      `json:"finishedAt"`
	Mode       string     `json:"mode,omitempty"` // move / compress 等说明
	Items      []UndoItem `json:"items"`
}

func (j *Job) addUndo(it UndoItem) {
	if it.Dst == "" {
		return
	}
	j.mu.Lock()
	if len(j.undoItems) < 20000 {
		j.undoItems = append(j.undoItems, it)
	}
	j.mu.Unlock()
}

func (j *Job) undoSnapshot() []UndoItem {
	j.mu.Lock()
	defer j.mu.Unlock()
	out := make([]UndoItem, len(j.undoItems))
	copy(out, j.undoItems)
	return out
}

func (j *Job) undoCount() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return len(j.undoItems)
}

func undoDir() string {
	return filepath.Join(appConfigDir(), "undo")
}

var safeJobID = regexp.MustCompile(`^[A-Za-z0-9_-]{4,80}$`)

func undoFilePath(jobID string) (string, error) {
	if !safeJobID.MatchString(jobID) {
		return "", fmt.Errorf("任务编号不合法")
	}
	return filepath.Join(undoDir(), jobID+".json"), nil
}

// saveUndoRecord 在任务结束后保存撤销记录，并清理过旧的记录（最多保留 300 个）。
func saveUndoRecord(job *Job) {
	items := job.undoSnapshot()
	if len(items) == 0 {
		return
	}
	p, err := undoFilePath(job.ID)
	if err != nil {
		return
	}
	rec := UndoRecord{
		JobID:      job.ID,
		SrcLabel:   job.srcLabel,
		DstLabel:   job.dstLabel,
		DstDir:     job.dstDir,
		FinishedAt: time.Now().Unix(),
		Items:      items,
	}
	if job.request.Move {
		rec.Mode = "move"
	} else if job.request.Compress {
		rec.Mode = "compress"
	}
	if err := os.MkdirAll(undoDir(), 0o700); err != nil {
		return
	}
	b, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err == nil {
		_ = os.Rename(tmp, p)
	}
	pruneUndoFiles()
}

func pruneUndoFiles() {
	dir := undoDir()
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) <= 300 {
		return
	}
	type fileInfo struct {
		path string
		mod  time.Time
	}
	list := make([]fileInfo, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		if fi, err := e.Info(); err == nil {
			list = append(list, fileInfo{filepath.Join(dir, e.Name()), fi.ModTime()})
		}
	}
	if len(list) <= 300 {
		return
	}
	// 按修改时间升序删除最旧的记录
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && list[j].mod.Before(list[j-1].mod); j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
	for _, f := range list[:len(list)-300] {
		_ = os.Remove(f.path)
	}
}

func loadUndoRecord(jobID string) (*UndoRecord, error) {
	p, err := undoFilePath(jobID)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, fmt.Errorf("该任务没有可撤销记录（可能是较早的任务或未产生变更）")
	}
	var rec UndoRecord
	if err := json.Unmarshal(b, &rec); err != nil {
		return nil, fmt.Errorf("撤销记录已损坏")
	}
	return &rec, nil
}

func writeUndoRecord(rec *UndoRecord) {
	p, err := undoFilePath(rec.JobID)
	if err != nil {
		return
	}
	if len(rec.Items) == 0 {
		_ = os.Remove(p)
		return
	}
	b, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err == nil {
		_ = os.Rename(tmp, p)
	}
}

// sameFileState 判断当前文件是否仍与传输结束时的大小/修改时间一致（允许 2 秒误差）。
func sameFileState(fi os.FileInfo, size, modTime int64) bool {
	if fi == nil || fi.IsDir() {
		return false
	}
	if fi.Size() != size {
		return false
	}
	d := fi.ModTime().Unix() - modTime
	return d >= -2 && d <= 2
}

func vaultEntryExists(c *sftp.Client, id string) bool {
	if id == "" || strings.ContainsAny(id, "/\\") {
		return false
	}
	v, err := vaultLocation(c)
	if err != nil {
		return false
	}
	fi, err := c.Lstat(path.Join(v, id))
	return err == nil && fi.Mode().IsRegular()
}

// restoreVaultEntry 把备份/回收条目恢复到原路径：先备份路径上现有内容，再原子改回。
func restoreVaultEntry(c *sftp.Client, id, dst string) error {
	v, err := vaultLocation(c)
	if err != nil {
		return err
	}
	b := path.Join(v, id)
	if _, err := c.Lstat(b); err != nil {
		return fmt.Errorf("备份文件已不存在：%s", id)
	}
	if _, err := c.Lstat(dst); err == nil {
		if _, err := preserveID(c, dst, false); err != nil {
			return fmt.Errorf("备份当前文件失败：%v", err)
		}
		if err := c.PosixRename(b, dst); err != nil {
			if err2 := c.Rename(b, dst); err2 != nil {
				return fmt.Errorf("恢复失败：%v", err2)
			}
		}
	} else if os.IsNotExist(err) || isNotExist(err) {
		if err := c.Rename(b, dst); err != nil {
			return fmt.Errorf("恢复失败：%v", err)
		}
	} else {
		return err
	}
	_ = c.Remove(b + ".meta")
	return nil
}

type undoPreviewItem struct {
	UndoItem
	Status     string `json:"status"` // restorable / remove / modified / gone / conflict / nobackup
	Label      string `json:"label"`
	Default    bool   `json:"default"`
	Selectable bool   `json:"selectable"`
}

type undoRequest struct {
	Action string   `json:"action"`
	JobID  string   `json:"jobId"`
	Sid    string   `json:"sid"`
	Ids    []string `json:"ids"`
}

func handleUndo(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	var q undoRequest
	if err := decodeBody(r, &q); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	switch q.Action {
	case "preview":
		out, err := undoPreview(q)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, out)
	case "apply":
		out, err := undoApply(q)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, out)
	default:
		writeErr(w, http.StatusBadRequest, "未知操作")
	}
}

func undoPreview(q undoRequest) (any, error) {
	rec, err := loadUndoRecord(q.JobID)
	if err != nil {
		return nil, err
	}
	s, err := getSession(q.Sid)
	if err != nil {
		return nil, err
	}
	label := fmt.Sprintf("%s@%s:%d", s.User, s.Host, s.Port)
	if rec.DstLabel != "" && rec.DstLabel != label {
		return nil, fmt.Errorf("当前连接（%s）不是该任务的目标机（%s），请连接目标机后重试", label, rec.DstLabel)
	}
	c := s.sftpClient
	items := make([]undoPreviewItem, 0, len(rec.Items))
	counts := map[string]int{}
	for _, it := range rec.Items {
		pi := undoPreviewItem{UndoItem: it}
		cur, curErr := c.Lstat(it.Dst)
		curExists := curErr == nil
		switch it.Action {
		case "overwrite":
			if !vaultEntryExists(c, it.BackupID) {
				pi.Status = "nobackup"
				pi.Label = "无可用备份，不可恢复"
			} else if !curExists {
				pi.Status = "restorable"
				pi.Label = "当前文件不存在，可直接恢复旧版本"
				pi.Default = true
				pi.Selectable = true
			} else if cur.IsDir() {
				pi.Status = "conflict"
				pi.Label = "当前位置是目录，无法自动恢复"
			} else if sameFileState(cur, it.Size, it.ModTime) {
				pi.Status = "restorable"
				pi.Label = "恢复为传输前的旧版本（当前内容已是传输后的版本）"
				pi.Default = true
				pi.Selectable = true
			} else {
				pi.Status = "modified"
				pi.Label = "传输后又被修改，默认跳过（勾选后会覆盖当前内容，覆盖前仍会备份）"
				pi.Selectable = true
			}
		case "new":
			if !curExists {
				pi.Status = "gone"
				pi.Label = "文件已不存在，无需撤销"
			} else if cur.IsDir() {
				pi.Status = "conflict"
				pi.Label = "已被替换为目录，需手动处理"
			} else if sameFileState(cur, it.Size, it.ModTime) {
				pi.Status = "remove"
				pi.Label = "移入目标端回收站（可从回收站恢复）"
				pi.Default = true
				pi.Selectable = true
			} else {
				pi.Status = "modified"
				pi.Label = "传输后又被修改，默认跳过（勾选后会移入回收站，仍可找回）"
				pi.Selectable = true
			}
		case "mirrorDelete":
			if !vaultEntryExists(c, it.BackupID) {
				pi.Status = "nobackup"
				pi.Label = "回收站中已找不到该项，不可恢复"
			} else if curExists {
				pi.Status = "conflict"
				pi.Label = "原路径已存在，无法直接恢复（可到回收站手动选择恢复）"
			} else {
				pi.Status = "restorable"
				pi.Label = "从目标端回收站恢复到原路径"
				pi.Default = true
				pi.Selectable = true
			}
		default:
			pi.Status = "nobackup"
			pi.Label = "未知变更类型"
		}
		counts[pi.Status]++
		items = append(items, pi)
	}
	return map[string]any{
		"jobId":      rec.JobID,
		"srcLabel":   rec.SrcLabel,
		"dstLabel":   rec.DstLabel,
		"dstDir":     rec.DstDir,
		"finishedAt": rec.FinishedAt,
		"mode":       rec.Mode,
		"items":      items,
		"counts":     counts,
	}, nil
}

func undoApply(q undoRequest) (any, error) {
	rec, err := loadUndoRecord(q.JobID)
	if err != nil {
		return nil, err
	}
	s, err := getSession(q.Sid)
	if err != nil {
		return nil, err
	}
	label := fmt.Sprintf("%s@%s:%d", s.User, s.Host, s.Port)
	if rec.DstLabel != "" && rec.DstLabel != label {
		return nil, fmt.Errorf("当前连接（%s）不是该任务的目标机（%s）", label, rec.DstLabel)
	}
	picked := map[string]bool{}
	for _, id := range q.Ids {
		picked[path.Clean(strings.TrimSpace(id))] = true
	}
	c := s.sftpClient
	results := []map[string]any{}
	remaining := make([]UndoItem, 0, len(rec.Items))
	done := 0
	for _, it := range rec.Items {
		if !picked[path.Clean(it.Dst)] {
			remaining = append(remaining, it)
			continue
		}
		var e error
		switch it.Action {
		case "overwrite", "mirrorDelete":
			e = restoreVaultEntry(c, it.BackupID, it.Dst)
		case "new":
			_, e = preserveID(c, it.Dst, true)
		default:
			e = fmt.Errorf("未知变更类型")
		}
		if e != nil {
			results = append(results, map[string]any{"dst": it.Dst, "ok": false, "message": e.Error()})
			remaining = append(remaining, it)
		} else {
			done++
			msg := "已恢复到传输前版本"
			if it.Action == "new" {
				msg = "已移入回收站"
			} else if it.Action == "mirrorDelete" {
				msg = "已从回收站恢复"
			}
			results = append(results, map[string]any{"dst": it.Dst, "ok": true, "message": msg})
		}
	}
	rec.Items = remaining
	writeUndoRecord(rec)
	return map[string]any{"done": done, "results": results, "remaining": len(remaining)}, nil
}

// handleRecentTransfer 返回指定目录最近一次传输写入的文件清单，用于列表标记“本次传输更新/传输后又被修改”。
func handleRecentTransfer(w http.ResponseWriter, r *http.Request) {
	sid := r.URL.Query().Get("sid")
	dirRaw := r.URL.Query().Get("dir")
	s, err := getSession(sid)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	dir := path.Clean(s.resolve(dirRaw))
	label := fmt.Sprintf("%s@%s:%d", s.User, s.Host, s.Port)
	entries, _ := os.ReadDir(undoDir())
	var best *UndoRecord
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(undoDir(), e.Name()))
		if err != nil {
			continue
		}
		var rec UndoRecord
		if json.Unmarshal(b, &rec) != nil {
			continue
		}
		if rec.DstDir != dir || (rec.DstLabel != "" && rec.DstLabel != label) {
			continue
		}
		if best == nil || rec.FinishedAt > best.FinishedAt {
			cp := rec
			best = &cp
		}
	}
	if best == nil {
		writeJSON(w, map[string]any{"record": nil})
		return
	}
	items := make([]map[string]any, 0, len(best.Items))
	for _, it := range best.Items {
		if it.Action == "mirrorDelete" {
			continue
		}
		items = append(items, map[string]any{
			"dst":     it.Dst,
			"size":    it.Size,
			"modTime": it.ModTime,
			"action":  it.Action,
		})
	}
	writeJSON(w, map[string]any{"record": map[string]any{
		"jobId":      best.JobID,
		"finishedAt": best.FinishedAt,
		"mode":       best.Mode,
		"items":      items,
	}})
}

func registerUndo(mux *http.ServeMux) {
	mux.HandleFunc("/api/undo", handleUndo)
	mux.HandleFunc("/api/transfer/recent", handleRecentTransfer)
}
