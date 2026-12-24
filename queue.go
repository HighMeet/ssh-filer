package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync"
)

// 串行执行的任务队列：同一时刻只运行一个传输任务，其余按提交顺序等待。
var (
	queueMu      sync.Mutex
	queueCond    = sync.NewCond(&queueMu)
	queuePending []*Job
	queueActive  *Job
)

// enqueueJob 把任务加入队列并唤醒工作协程；返回是否进入排队以及排队位次（1 起始）。
func enqueueJob(job *Job, srcSess, dstSess *Session) (bool, int) {
	job.srcSess = srcSess
	job.dstSess = dstSess
	queueMu.Lock()
	queuePending = append(queuePending, job)
	queued := queueActive != nil
	pos := 0
	if queued {
		pos = len(queuePending)
	}
	queueMu.Unlock()
	queuePersist()
	queueCond.Signal()
	return queued, pos
}

// removePendingJob 尝试从等待队列中移除任务；已在运行或结束则返回 false。
func removePendingJob(job *Job) bool {
	queueMu.Lock()
	defer queueMu.Unlock()
	for i, pj := range queuePending {
		if pj == job {
			queuePending = append(queuePending[:i], queuePending[i+1:]...)
			return true
		}
	}
	return false
}

func queueWorker() {
	for {
		queueMu.Lock()
		for len(queuePending) == 0 {
			queueCond.Wait()
		}
		job := queuePending[0]
		queuePending = queuePending[1:]
		queueActive = job
		queueMu.Unlock()
		queuePersist()

		runTransfer(job, job.srcSess, job.dstSess, job.request.Paths, job.dstDir, job.opts)
		saveUndoRecord(job)

		queueMu.Lock()
		if queueActive == job {
			queueActive = nil
		}
		queueMu.Unlock()
		appendHistory(historyFromJob(job))
		queuePersist()
		queueCond.Broadcast()
	}
}

type persistedTask struct {
	ID         string          `json:"id"`
	CreatedAt  int64           `json:"createdAt"`
	SrcLabel   string          `json:"srcLabel"`
	DstLabel   string          `json:"dstLabel"`
	DstDir     string          `json:"dstDir"`
	PathsCount int             `json:"pathsCount"`
	Request    TransferRequest `json:"request"`
}

type persistedQueue struct {
	Active *persistedTask  `json:"active"`
	Queued []persistedTask `json:"queued"`
}

func queueStatePath() string {
	return filepath.Join(appConfigDir(), "queue.json")
}

func persistTaskOf(j *Job) persistedTask {
	req := j.request
	req.SrcSid = ""
	req.DstSid = ""
	return persistedTask{
		ID:         j.ID,
		CreatedAt:  j.createdAt.Unix(),
		SrcLabel:   j.srcLabel,
		DstLabel:   j.dstLabel,
		DstDir:     j.dstDir,
		PathsCount: j.pathsCount,
		Request:    req,
	}
}

// queuePersist 把队列状态写入本地文件，用于服务重启后把被中断任务记入历史。
func queuePersist() {
	queueMu.Lock()
	snap := persistedQueue{}
	if queueActive != nil {
		t := persistTaskOf(queueActive)
		snap.Active = &t
	}
	for _, j := range queuePending {
		snap.Queued = append(snap.Queued, persistTaskOf(j))
	}
	queueMu.Unlock()
	p := queueStatePath()
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	b, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err == nil {
		_ = os.Rename(tmp, p)
	}
}

// initQueuePersistence 启动时读取上次遗留的队列；任务已因服务重启中断，转入历史记录。
func initQueuePersistence() {
	b, err := os.ReadFile(queueStatePath())
	if err != nil {
		return
	}
	var snap persistedQueue
	if err := json.Unmarshal(b, &snap); err != nil {
		return
	}
	records := []HistoryRecord{}
	add := func(t persistedTask) {
		records = append(records, HistoryRecord{
			ID:          t.ID,
			CreatedAt:   t.CreatedAt,
			FinishedAt:  nowUnix(),
			SrcLabel:    t.SrcLabel,
			DstLabel:    t.DstLabel,
			DstDir:      t.DstDir,
			Status:      "error",
			Message:     "服务重启导致任务中断，可重新提交（断点续传可复用已传部分）",
			Request:     t.Request,
			Errors:      []string{"服务重启导致任务中断"},
			FailedFiles: []FailedFile{},
		})
	}
	if snap.Active != nil {
		add(*snap.Active)
	}
	for _, t := range snap.Queued {
		add(t)
	}
	if len(records) > 0 {
		// 按创建时间从旧到新依次 prepend，保持历史倒序一致
		for i := len(records) - 1; i >= 0; i-- {
			rec := records[i]
			if rec.Request.Paths == nil {
				rec.Request.Paths = []string{}
			}
			if rec.Request.Excludes == nil {
				rec.Request.Excludes = []string{}
			}
			appendHistory(rec)
		}
	}
	// 清空遗留队列文件
	_ = os.WriteFile(queueStatePath(), []byte(`{"active":null,"queued":[]}`), 0o600)
}

func handleQueue(w http.ResponseWriter, r *http.Request) {
	queueMu.Lock()
	active := queueActive
	pending := append([]*Job(nil), queuePending...)
	queueMu.Unlock()

	var activeState any
	if active != nil {
		activeState = active.snapshot()
	}
	queued := make([]TransferState, 0, len(pending))
	for _, j := range pending {
		queued = append(queued, j.snapshot())
	}
	writeJSON(w, map[string]any{"active": activeState, "queued": queued})
}

func decodeJobID(w http.ResponseWriter, r *http.Request) (*Job, bool) {
	var req struct {
		JobID string `json:"jobId"`
	}
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return nil, false
	}
	job, err := getJob(req.JobID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return nil, false
	}
	return job, true
}

func handlePause(w http.ResponseWriter, r *http.Request) {
	job, ok := decodeJobID(w, r)
	if !ok {
		return
	}
	queueMu.Lock()
	active := queueActive
	queueMu.Unlock()
	if job != active {
		writeErr(w, http.StatusBadRequest, "只有正在运行的任务可以暂停")
		return
	}
	if !job.pause() {
		writeErr(w, http.StatusBadRequest, "当前状态不可暂停")
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func handleResume(w http.ResponseWriter, r *http.Request) {
	job, ok := decodeJobID(w, r)
	if !ok {
		return
	}
	if !job.resume() {
		writeErr(w, http.StatusBadRequest, "任务未处于暂停状态")
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}
