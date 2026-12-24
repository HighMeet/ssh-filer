package main

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const maxHistory = 100

type HistoryRecord struct {
	ID            string            `json:"id"`
	CreatedAt     int64             `json:"createdAt"`
	FinishedAt    int64             `json:"finishedAt"`
	SrcLabel      string            `json:"srcLabel"`
	DstLabel      string            `json:"dstLabel"`
	DstDir        string            `json:"dstDir"`
	Status        string            `json:"status"`
	Message       string            `json:"message"`
	TotalBytes    int64             `json:"totalBytes"`
	DoneBytes     int64             `json:"doneBytes"`
	TotalFiles    int               `json:"totalFiles"`
	DoneFiles     int               `json:"doneFiles"`
	Skipped       int               `json:"skipped"`
	Excluded      int               `json:"excluded"`
	Unchanged     int               `json:"unchanged"`
	Renamed       int               `json:"renamed"`
	Verified      int               `json:"verified"`
	Moved         int               `json:"moved"`
	MirrorDeleted int               `json:"mirrorDeleted"`
	Errors        []string          `json:"errors"`
	FailedFiles   []FailedFile      `json:"failedFiles"`
	UndoAvailable bool              `json:"undoAvailable"`
	Request       TransferRequest   `json:"request"`
	Timeline      []TransferPoint   `json:"timeline,omitempty"`
	Diagnosis     []FailureCategory `json:"diagnosis,omitempty"`
}

var (
	histMu    sync.Mutex
	histItems []HistoryRecord
)

func appConfigDir() string {
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		if home, herr := os.UserHomeDir(); herr == nil {
			dir = filepath.Join(home, ".config")
		} else {
			dir = "."
		}
	}
	return filepath.Join(dir, "filebridge")
}

func nowUnix() int64 { return time.Now().Unix() }

func humanBytes(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"KB", "MB", "GB", "TB"}
	v := float64(n)
	for _, u := range units {
		v /= 1024
		if v < 1024 || u == "TB" {
			if v >= 100 {
				return fmt.Sprintf("%.0f %s", v, u)
			}
			return fmt.Sprintf("%.1f %s", v, u)
		}
	}
	return fmt.Sprintf("%d B", n)
}

func historyFilePath() string {
	return filepath.Join(appConfigDir(), "history.json")
}

func initHistory() {
	b, err := os.ReadFile(historyFilePath())
	if err != nil {
		return
	}
	var items []HistoryRecord
	if err := json.Unmarshal(b, &items); err == nil {
		histItems = items
	}
}

func saveHistoryLocked() {
	p := historyFilePath()
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	b, err := json.MarshalIndent(histItems, "", "  ")
	if err != nil {
		return
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, p)
}

func appendHistory(rec HistoryRecord) {
	histMu.Lock()
	defer histMu.Unlock()
	histItems = append([]HistoryRecord{rec}, histItems...)
	if len(histItems) > maxHistory {
		histItems = histItems[:maxHistory]
	}
	saveHistoryLocked()
}

func historySnapshot() []HistoryRecord {
	histMu.Lock()
	defer histMu.Unlock()
	out := make([]HistoryRecord, len(histItems))
	copy(out, histItems)
	return out
}

func historyFromJob(job *Job) HistoryRecord {
	st := job.snapshot()
	req := job.request
	req.SrcSid = ""
	req.DstSid = ""
	rec := HistoryRecord{
		ID:            job.ID,
		CreatedAt:     job.createdAt.Unix(),
		FinishedAt:    time.Now().Unix(),
		SrcLabel:      job.srcLabel,
		DstLabel:      job.dstLabel,
		DstDir:        job.dstDir,
		Status:        st.Status,
		Message:       st.Message,
		TotalBytes:    st.TotalBytes,
		DoneBytes:     st.DoneBytes,
		TotalFiles:    st.TotalFiles,
		DoneFiles:     st.DoneFiles,
		Skipped:       st.Skipped,
		Excluded:      st.Excluded,
		Unchanged:     st.Unchanged,
		Renamed:       st.Renamed,
		Verified:      st.Verified,
		Moved:         st.Moved,
		MirrorDeleted: st.MirrorDeleted,
		Errors:        st.Errors,
		FailedFiles:   st.FailedFiles,
		UndoAvailable: job.undoCount() > 0,
		Request:       req,
		Timeline:      trimTimeline(st.Timeline, 160),
		Diagnosis:     st.Diagnosis,
	}
	if rec.Errors == nil {
		rec.Errors = []string{}
	}
	if rec.FailedFiles == nil {
		rec.FailedFiles = []FailedFile{}
	}
	if rec.Request.Paths == nil {
		rec.Request.Paths = []string{}
	}
	if rec.Request.Excludes == nil {
		rec.Request.Excludes = []string{}
	}
	return rec
}

func trimTimeline(in []TransferPoint, max int) []TransferPoint {
	if len(in) == 0 {
		return nil
	}
	if len(in) <= max {
		out := make([]TransferPoint, len(in))
		copy(out, in)
		return out
	}
	// 均匀抽样，保留开头与结尾的节奏
	out := make([]TransferPoint, 0, max)
	step := float64(len(in)-1) / float64(max-1)
	for i := 0; i < max; i++ {
		idx := int(float64(i) * step)
		if idx >= len(in) {
			idx = len(in) - 1
		}
		out = append(out, in[idx])
	}
	return out
}

func handleHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodDelete {
		histMu.Lock()
		histItems = nil
		saveHistoryLocked()
		histMu.Unlock()
		writeJSON(w, map[string]bool{"ok": true})
		return
	}
	writeJSON(w, map[string]any{"items": historySnapshot()})
}

func handleHistoryExport(w http.ResponseWriter, r *http.Request) {
	format := strings.ToLower(r.URL.Query().Get("format"))
	if format == "" {
		format = "json"
	}
	items := historySnapshot()
	if format == "json" {
		b, _ := json.MarshalIndent(items, "", "  ")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="filebridge-history-%s.json"`, time.Now().Format("20060102-150405")))
		_, _ = w.Write(b)
		return
	}
	if format == "md" {
		var sb strings.Builder
		sb.WriteString("# SSH 文件侠客历史报告\n\n")
		sb.WriteString(fmt.Sprintf("生成时间：%s · 记录数：%d\n\n", time.Now().Format("2006-01-02 15:04:05"), len(items)))
		sb.WriteString("| 时间 | 状态 | 源 → 目标 | 文件 | 大小 | 结果 |\n|---|---|---|---|---|---|\n")
		for _, it := range items {
			ts := ""
			if it.CreatedAt > 0 {
				ts = time.Unix(it.CreatedAt, 0).Format("2006-01-02 15:04")
			}
			status := map[string]string{"done": "完成", "canceled": "已取消", "running": "进行中", "queued": "排队中", "error": "失败"}[it.Status]
			if status == "" {
				status = it.Status
			}
			msg := strings.ReplaceAll(it.Message, "|", "/")
			msg = strings.ReplaceAll(msg, "\n", " ")
			sb.WriteString(fmt.Sprintf("| %s | %s | %s → %s | %d/%d | %s | %s |\n",
				ts, status, it.SrcLabel, it.DstLabel, it.DoneFiles, it.TotalFiles, humanBytes(it.TotalBytes), msg))
		}
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="filebridge-history-%s.md"`, time.Now().Format("20060102-150405")))
		_, _ = w.Write([]byte(sb.String()))
		return
	}
	if format != "csv" {
		writeErr(w, http.StatusBadRequest, "仅支持 csv、json 或 md 导出")
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="filebridge-history-%s.csv"`, time.Now().Format("20060102-150405")))
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{
		"id", "createdAt", "finishedAt", "status", "source", "target", "dstDir", "message",
		"totalFiles", "doneFiles", "totalBytes", "doneBytes", "skipped", "excluded", "unchanged",
		"renamed", "verified", "moved", "mirrorDeleted", "errorCount", "errors", "sourcePaths", "move", "mirror", "incremental", "compress", "verify",
	})
	for _, it := range items {
		ts := func(v int64) string {
			if v == 0 {
				return ""
			}
			return time.Unix(v, 0).Format("2006-01-02 15:04:05")
		}
		_ = cw.Write([]string{
			it.ID, ts(it.CreatedAt), ts(it.FinishedAt), it.Status, it.SrcLabel, it.DstLabel, it.DstDir, it.Message,
			strconv.Itoa(it.TotalFiles), strconv.Itoa(it.DoneFiles), strconv.FormatInt(it.TotalBytes, 10), strconv.FormatInt(it.DoneBytes, 10),
			strconv.Itoa(it.Skipped), strconv.Itoa(it.Excluded), strconv.Itoa(it.Unchanged), strconv.Itoa(it.Renamed), strconv.Itoa(it.Verified),
			strconv.Itoa(it.Moved), strconv.Itoa(it.MirrorDeleted), strconv.Itoa(len(it.Errors)), strings.Join(it.Errors, " | "),
			strings.Join(it.Request.Paths, " | "),
			strconv.FormatBool(it.Request.Move), strconv.FormatBool(it.Request.Mirror), strconv.FormatBool(it.Request.Incremental),
			strconv.FormatBool(it.Request.Compress), strconv.FormatBool(it.Request.Verify),
		})
	}
	cw.Flush()
}
