package main

import (
	"crypto/sha256"
	"encoding/hex"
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

const (
	defaultConcurrency = 4
	maxConcurrency     = 8
	maxRetries         = 2
)

// ---------- 传输任务 ----------

type ActiveFile struct {
	ID   int64  `json:"id"`
	Path string `json:"path"`
	Done int64  `json:"done"`
	Size int64  `json:"size"`
}

// FailedFile 记录失败文件的精确源/目标映射，用于“仅重传失败项”。
type FailedFile struct {
	Src     string `json:"src"`
	Dst     string `json:"dst"`
	Size    int64  `json:"size"`
	Mode    uint32 `json:"mode"`
	ModTime int64  `json:"modTime"`
}

// TransferPoint 是传输过程中的一个进度采样点，用于航道可视化回放。
type TransferPoint struct {
	T         int64  `json:"t"`
	Done      int64  `json:"done"`
	Total     int64  `json:"total"`
	Speed     int64  `json:"speed"`
	Files     int    `json:"files"`
	DoneFiles int    `json:"doneFiles"`
	Status    string `json:"status"`
}

type TransferState struct {
	ID            string            `json:"id"`
	Status        string            `json:"status"` // queued / scanning / running / paused / done / canceled / error
	SrcLabel      string            `json:"srcLabel"`
	DstLabel      string            `json:"dstLabel"`
	DstDir        string            `json:"dstDir"`
	CreatedAt     int64             `json:"createdAt"`
	PathsCount    int               `json:"pathsCount"`
	TotalBytes    int64             `json:"totalBytes"`
	DoneBytes     int64             `json:"doneBytes"`
	TotalFiles    int               `json:"totalFiles"`
	DoneFiles     int               `json:"doneFiles"`
	Active        []ActiveFile      `json:"active"` // 当前并行传输中的文件
	Concurrency   int               `json:"concurrency"`
	Speed         int64             `json:"speed"` // 字节/秒
	Skipped       int               `json:"skipped"`
	Excluded      int               `json:"excluded"`  // 命中排除规则跳过的条目数
	Unchanged     int               `json:"unchanged"` // 增量同步时因未变化而跳过的文件数
	Renamed       int               `json:"renamed"`
	Verified      int               `json:"verified"`      // 校验通过的文件数
	Moved         int               `json:"moved"`         // 移动模式删除的源文件数
	MirrorDeleted int               `json:"mirrorDeleted"` // 镜像同步清理的目标端多余条目数
	Message       string            `json:"message"`
	Errors        []string          `json:"errors"`
	FailedFiles   []FailedFile      `json:"failedFiles"`
	Timeline      []TransferPoint   `json:"timeline,omitempty"`
	Diagnosis     []FailureCategory `json:"diagnosis,omitempty"`
}

// appendTimelinePoint 记录当前进度采样；调用方需持有 job.mu 或独占状态。
func appendTimelinePoint(s *TransferState, createdAt time.Time) {
	const maxTimeline = 240
	if len(s.Timeline) >= maxTimeline {
		return
	}
	s.Timeline = append(s.Timeline, TransferPoint{
		T:         time.Since(createdAt).Milliseconds(),
		Done:      s.DoneBytes,
		Total:     s.TotalBytes,
		Speed:     s.Speed,
		Files:     s.TotalFiles,
		DoneFiles: s.DoneFiles,
		Status:    s.Status,
	})
}

type Job struct {
	ID         string
	mu         sync.Mutex
	state      TransferState
	active     map[int64]*ActiveFile
	cancel     chan struct{}
	cancelOnce sync.Once
	finishedAt time.Time

	// 队列与元数据
	srcSess    *Session
	dstSess    *Session
	srcLabel   string
	dstLabel   string
	dstDir     string
	createdAt  time.Time
	pathsCount int
	request    TransferRequest
	opts       TransferOptions

	// 暂停控制（与 mu 配合）
	paused    bool
	pauseCond *sync.Cond

	// 失败文件记录（用于仅重传失败项）
	failed []planOp

	// 撤销记录（任务对目标端产生的变更）
	undoItems []UndoItem

	// 限速器
	limiter *rateLimiter
}

func (j *Job) cancelJob() {
	j.cancelOnce.Do(func() {
		close(j.cancel)
		j.mu.Lock()
		if j.pauseCond != nil {
			j.pauseCond.Broadcast()
		}
		j.mu.Unlock()
	})
}

func (j *Job) isCanceled() bool {
	select {
	case <-j.cancel:
		return true
	default:
		return false
	}
}

// pause 请求暂停正在运行的任务；仅 running 状态可暂停。
func (j *Job) pause() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.paused {
		return true
	}
	if j.state.Status != "running" {
		return false
	}
	j.paused = true
	j.state.Status = "paused"
	if j.pauseCond != nil {
		j.pauseCond.Broadcast()
	}
	return true
}

// resume 恢复已暂停的任务。
func (j *Job) resume() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	if !j.paused {
		return false
	}
	j.paused = false
	if j.state.Status == "paused" {
		j.state.Status = "running"
	}
	if j.pauseCond != nil {
		j.pauseCond.Broadcast()
	}
	return true
}

// waitIfPaused 在暂停时阻塞调用方，直到恢复或取消。
func (j *Job) waitIfPaused() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	for j.paused {
		select {
		case <-j.cancel:
			return errCanceled
		default:
		}
		j.pauseCond.Wait()
	}
	select {
	case <-j.cancel:
		return errCanceled
	default:
		return nil
	}
}

func (j *Job) update(fn func(*TransferState)) {
	j.mu.Lock()
	fn(&j.state)
	j.mu.Unlock()
}

func (j *Job) snapshot() TransferState {
	j.mu.Lock()
	defer j.mu.Unlock()
	s := j.state
	s.ID = j.ID
	s.SrcLabel = j.srcLabel
	s.DstLabel = j.dstLabel
	s.DstDir = j.dstDir
	s.CreatedAt = j.createdAt.Unix()
	s.PathsCount = j.pathsCount
	s.Errors = make([]string, len(j.state.Errors))
	copy(s.Errors, j.state.Errors)
	s.Active = make([]ActiveFile, 0, len(j.active))
	for _, af := range j.active {
		s.Active = append(s.Active, *af)
	}
	sort.Slice(s.Active, func(a, b int) bool { return s.Active[a].ID < s.Active[b].ID })
	s.FailedFiles = make([]FailedFile, 0, len(j.failed))
	for _, op := range j.failed {
		s.FailedFiles = append(s.FailedFiles, FailedFile{
			Src:     op.src,
			Dst:     op.dst,
			Size:    op.size,
			Mode:    uint32(op.mode),
			ModTime: op.modTime.Unix(),
		})
	}
	s.Timeline = append([]TransferPoint(nil), j.state.Timeline...)
	s.Diagnosis = diagnoseTransfer(s.Errors, s.FailedFiles)
	return s
}

func (j *Job) addError(msg string) {
	j.mu.Lock()
	if len(j.state.Errors) < 100 {
		j.state.Errors = append(j.state.Errors, msg)
	}
	j.mu.Unlock()
}

func (j *Job) startFile(id int64, src string, size int64) {
	j.mu.Lock()
	j.active[id] = &ActiveFile{ID: id, Path: src, Size: size}
	j.mu.Unlock()
}

// addProgress 累加已完成字节数并同步更新对应并行文件的进度。
func (j *Job) addProgress(id int64, n int64) {
	j.mu.Lock()
	j.state.DoneBytes += n
	if af, ok := j.active[id]; ok {
		af.Done += n
	}
	j.mu.Unlock()
}

// resetFileProgress 回退某个文件已计入的进度（重试且未启用断点续传时从头重传）。
func (j *Job) resetFileProgress(id int64, dec int64) {
	if dec <= 0 {
		return
	}
	j.mu.Lock()
	if dec > j.state.DoneBytes {
		dec = j.state.DoneBytes
	}
	j.state.DoneBytes -= dec
	if af, ok := j.active[id]; ok {
		af.Done -= dec
		if af.Done < 0 {
			af.Done = 0
		}
	}
	j.mu.Unlock()
}

// finishFile 结束一个文件：移除活动记录、补齐失败/取消时未计入的字节、推进文件计数。
func (j *Job) finishFile(id int64, op planOp, written int64, err error) {
	j.mu.Lock()
	delete(j.active, id)
	if written < op.size {
		j.state.DoneBytes += op.size - written
	}
	j.state.DoneFiles++
	if err != nil && !errors.Is(err, errCanceled) {
		if len(j.state.Errors) < 100 {
			j.state.Errors = append(j.state.Errors, fmt.Sprintf("传输失败 %s -> %s：%v", op.src, op.dst, err))
		}
		if len(j.failed) < 500 {
			j.failed = append(j.failed, op)
		}
	}
	j.mu.Unlock()
}

func (j *Job) addVerified() {
	j.mu.Lock()
	j.state.Verified++
	j.mu.Unlock()
}

var (
	jobMu sync.Mutex
	jobs  = map[string]*Job{}
)

func registerJob(concurrency int, req TransferRequest, srcLabel, dstLabel, dstDir string, pathsCount int) *Job {
	job := &Job{
		ID:         randomID(),
		cancel:     make(chan struct{}),
		active:     map[int64]*ActiveFile{},
		srcLabel:   srcLabel,
		dstLabel:   dstLabel,
		dstDir:     dstDir,
		createdAt:  time.Now(),
		pathsCount: pathsCount,
		request:    req,
		state: TransferState{
			Status:      "queued",
			Concurrency: concurrency,
			Errors:      []string{},
		},
	}
	job.pauseCond = sync.NewCond(&job.mu)
	jobMu.Lock()
	now := time.Now()
	for id, old := range jobs {
		old.mu.Lock()
		finished := !old.finishedAt.IsZero() && now.Sub(old.finishedAt) > time.Hour
		old.mu.Unlock()
		if finished {
			delete(jobs, id)
		}
	}
	jobs[job.ID] = job
	jobMu.Unlock()
	return job
}

func getJob(id string) (*Job, error) {
	jobMu.Lock()
	defer jobMu.Unlock()
	j, ok := jobs[id]
	if !ok {
		return nil, errors.New("传输任务不存在")
	}
	return j, nil
}

type PresetFile struct {
	Src     string `json:"src"`
	Dst     string `json:"dst"`
	Size    int64  `json:"size"`
	Mode    uint32 `json:"mode"`
	ModTime int64  `json:"modTime"`
}

// TransferItem 是传输篮的一项：精确指定源路径与目标路径（目标必须位于 dstDir 内）。
type TransferItem struct {
	Src string `json:"src"`
	Dst string `json:"dst"`
}

type TransferRequest struct {
	SrcSid         string         `json:"srcSid"`
	DstSid         string         `json:"dstSid"`
	Paths          []string       `json:"paths"`
	DstDir         string         `json:"dstDir"`
	Conflict       string         `json:"conflict"`
	Concurrency    int            `json:"concurrency"`
	Resume         bool           `json:"resume"`         // 断点续传：复用未完成的 .filebridge-part 临时文件
	Incremental    bool           `json:"incremental"`    // 增量同步：跳过大小与修改时间相同的文件
	Verify         bool           `json:"verify"`         // 传输完成后比对两端 SHA-256
	Compress       bool           `json:"compress"`       // 流式 tar+gzip 打包传输（不适用并发/断点续传）
	Excludes       []string       `json:"excludes"`       // 排除规则：文件名或相对路径的通配符（如 .git、*.log）
	LimitKBps      int            `json:"limitKBps"`      // 限速（KB/s），0 为不限
	PresetFiles    []PresetFile   `json:"presetFiles"`    // 仅重传失败项时使用：精确指定源/目标路径
	Move           bool           `json:"move"`           // 移动模式：成功传输后删除源文件
	Mirror         bool           `json:"mirror"`         // 镜像同步：完成后删除目标端多余文件/目录
	MirrorContents bool           `json:"mirrorContents"` // 目录内容镜像：paths 为源目录，目标目录内容与源目录完全一致
	Items          []TransferItem `json:"items"`          // 传输篮：每项精确指定源与目标路径
	SkipDst        []string       `json:"skipDst"`        // 变更演练中取消的新增/覆盖目标路径
	KeepDst        []string       `json:"keepDst"`        // 变更演练中取消的镜像删除路径（保留目标端）
}

type TransferOptions struct {
	Conflict       string
	Concurrency    int
	Resume         bool
	Incremental    bool
	Verify         bool
	Compress       bool
	Excludes       []string
	LimitKBps      int
	PresetOps      []planOp
	Move           bool
	Mirror         bool
	MirrorContents bool
	Items          []TransferItem
	SkipDst        map[string]bool
	KeepDst        map[string]bool
}

// pathSet 把路径列表转为集合，仅保留规范化的绝对路径。
func pathSet(list []string) map[string]bool {
	if len(list) == 0 {
		return nil
	}
	m := make(map[string]bool, len(list))
	for _, raw := range list {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		p = path.Clean(p)
		if strings.HasPrefix(p, "/") && p != "/" {
			m[p] = true
		}
	}
	if len(m) == 0 {
		return nil
	}
	return m
}

func handleTransferStart(w http.ResponseWriter, r *http.Request) {
	var req TransferRequest
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	srcSess, err := getSession(req.SrcSid)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "源机器："+err.Error())
		return
	}
	dstSess, err := getSession(req.DstSid)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "目标机器："+err.Error())
		return
	}
	if err := requireWrite(dstSess); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(req.Paths) == 0 && len(req.PresetFiles) == 0 && len(req.Items) == 0 {
		writeErr(w, http.StatusBadRequest, "未选择要传输的文件")
		return
	}
	switch req.Conflict {
	case "overwrite", "skip", "rename":
	default:
		req.Conflict = "overwrite"
	}
	if req.Concurrency == 0 {
		req.Concurrency = defaultConcurrency
	}
	if req.Concurrency < 1 {
		req.Concurrency = 1
	}
	if req.Concurrency > maxConcurrency {
		req.Concurrency = maxConcurrency
	}
	if req.Compress {
		// 压缩打包为单流顺序写入，不启用多文件并发
		req.Concurrency = 1
	}
	if req.Mirror || req.MirrorContents {
		// 镜像同步以目标与源完全一致为准，强制覆盖已存在文件
		req.Conflict = "overwrite"
	}
	if req.MirrorContents {
		if len(req.Paths) != 1 && len(req.Items) == 0 {
			writeErr(w, http.StatusBadRequest, "目录内容镜像需要且只能指定一个源目录")
			return
		}
		req.Compress = false
	}
	if len(req.Items) > 0 {
		if req.Mirror || req.MirrorContents {
			writeErr(w, http.StatusBadRequest, "传输篮不支持镜像同步")
			return
		}
		if len(req.Items) > 200 {
			writeErr(w, http.StatusBadRequest, "传输篮单次最多 200 项")
			return
		}
		req.Compress = false
	}
	if req.LimitKBps < 0 {
		req.LimitKBps = 0
	}
	if req.LimitKBps > 1024*1024 {
		req.LimitKBps = 1024 * 1024
	}
	var excludes []string
	for _, pat := range req.Excludes {
		pat = strings.TrimSpace(pat)
		if pat != "" && len(excludes) < 50 {
			excludes = append(excludes, pat)
		}
	}
	req.Excludes = excludes

	cleanDst := dstSess.resolve(req.DstDir)
	fi, err := dstSess.files().Stat(cleanDst)
	if err != nil || !fi.IsDir() {
		writeErr(w, http.StatusBadRequest, "目标目录不存在："+cleanDst)
		return
	}

	// 仅重传失败项：直接使用历史中的精确源/目标路径，不重新规划冲突/增量
	var presetOps []planOp
	if len(req.PresetFiles) > 0 {
		for _, pf := range req.PresetFiles {
			src := strings.TrimSpace(pf.Src)
			dst := path.Clean(pf.Dst)
			if src == "" || !strings.HasPrefix(src, "/") {
				writeErr(w, http.StatusBadRequest, "预设源路径不合法")
				return
			}
			inside := false
			if cleanDst == "/" {
				inside = strings.HasPrefix(dst, "/")
			} else {
				inside = strings.HasPrefix(dst, cleanDst+"/")
			}
			if !inside || pf.Size < 0 {
				writeErr(w, http.StatusBadRequest, "预设目标路径不在目标目录内")
				return
			}
			presetOps = append(presetOps, planOp{
				kind:    opFile,
				src:     src,
				dst:     dst,
				size:    pf.Size,
				mode:    os.FileMode(pf.Mode),
				modTime: time.Unix(pf.ModTime, 0),
			})
		}
		// 失败项重传强制单文件常规流式复制
		req.Compress = false
		req.Incremental = false
		req.Concurrency = clampConcurrency(req.Concurrency)
	}

	// 传输篮：校验每一项目标路径都在目标目录内且不重复
	var basketItems []TransferItem
	if len(req.Items) > 0 {
		seenDst := map[string]bool{}
		for _, it := range req.Items {
			src := strings.TrimSpace(it.Src)
			dst := path.Clean(strings.TrimSpace(it.Dst))
			if !strings.HasPrefix(src, "/") || !strings.HasPrefix(dst, "/") || dst == "/" {
				writeErr(w, http.StatusBadRequest, "传输篮路径不合法")
				return
			}
			inside := strings.HasPrefix(dst, cleanDst+"/")
			if cleanDst == "/" {
				inside = strings.HasPrefix(dst, "/")
			}
			if !inside {
				writeErr(w, http.StatusBadRequest, "传输篮目标路径不在目标目录内："+dst)
				return
			}
			if seenDst[dst] {
				writeErr(w, http.StatusBadRequest, "传输篮存在重复目标："+dst)
				return
			}
			seenDst[dst] = true
			basketItems = append(basketItems, TransferItem{Src: src, Dst: dst})
		}
	}

	opts := TransferOptions{
		Conflict:       req.Conflict,
		Concurrency:    req.Concurrency,
		Resume:         req.Resume,
		Incremental:    req.Incremental,
		Verify:         req.Verify,
		Compress:       req.Compress,
		Excludes:       req.Excludes,
		LimitKBps:      req.LimitKBps,
		PresetOps:      presetOps,
		Move:           req.Move,
		Mirror:         req.Mirror,
		MirrorContents: req.MirrorContents,
		Items:          basketItems,
		SkipDst:        pathSet(req.SkipDst),
		KeepDst:        pathSet(req.KeepDst),
	}
	pathsCount := len(req.Paths)
	if len(presetOps) > 0 {
		pathsCount = len(presetOps)
	}
	if len(basketItems) > 0 {
		pathsCount = len(basketItems)
	}
	srcLabel := fmt.Sprintf("%s@%s:%d", srcSess.User, srcSess.Host, srcSess.Port)
	if !srcSess.isSSH() {
		srcLabel = srcSess.Name
	}
	dstLabel := fmt.Sprintf("%s@%s:%d", dstSess.User, dstSess.Host, dstSess.Port)
	if !dstSess.isSSH() {
		dstLabel = dstSess.Name
	}
	job := registerJob(req.Concurrency, req, srcLabel, dstLabel, cleanDst, pathsCount)
	job.opts = opts
	queued, pos := enqueueJob(job, srcSess, dstSess)
	writeJSON(w, map[string]any{
		"jobId":    job.ID,
		"queued":   queued,
		"position": pos,
	})
}

func clampConcurrency(n int) int {
	if n < 1 {
		return 1
	}
	if n > maxConcurrency {
		return maxConcurrency
	}
	return n
}

func handleTransferStatus(w http.ResponseWriter, r *http.Request) {
	job, err := getJob(r.URL.Query().Get("id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, job.snapshot())
}

func handleTransferCancel(w http.ResponseWriter, r *http.Request) {
	var req struct {
		JobID string `json:"jobId"`
	}
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	job, err := getJob(req.JobID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	// 若任务仍在排队，直接从队列移除并立即结束，避免等待前序任务
	if removed := removePendingJob(job); removed {
		job.update(func(s *TransferState) {
			s.Status = "canceled"
			s.Message = "已取消（排队中）"
			s.Speed = 0
		})
		job.mu.Lock()
		job.finishedAt = time.Now()
		job.mu.Unlock()
		queuePersist()
		appendHistory(historyFromJob(job))
		writeJSON(w, map[string]bool{"ok": true})
		return
	}
	job.cancelJob()
	writeJSON(w, map[string]bool{"ok": true})
}

// ---------- 传输计划 ----------

type opKind int

const (
	opMkdir opKind = iota
	opFile
	opSkip
)

type planOp struct {
	kind    opKind
	src     string
	dst     string
	size    int64
	mode    os.FileMode
	modTime time.Time
}

type rootPair struct {
	src string
	dst string
}

type planner struct {
	preview     bool
	src         repoFS
	dst         repoFS
	dstDir      string
	conflict    string
	incremental bool
	mirror      bool
	excludes    []string
	skipDst     map[string]bool
	keepDst     map[string]bool
	ops         []planOp
	expected    map[string]bool
	rootPairs   []rootPair
	skipped     int
	excluded    int
	unchanged   int
	renamed     int
	errs        []string
}

func (p *planner) expect(dst string) {
	if p.expected != nil {
		p.expected[dst] = true
	}
}

// isExcluded 判断目录内的条目是否命中排除规则（按名称或相对路径通配符匹配）。
func (p *planner) isExcluded(name, rel string) bool {
	for _, pat := range p.excludes {
		if ok, err := path.Match(pat, name); err == nil && ok {
			return true
		}
		if rel != "" && rel != name {
			if ok, err := path.Match(pat, rel); err == nil && ok {
				return true
			}
		}
	}
	return false
}

func isNotExist(err error) bool {
	return errors.Is(err, os.ErrNotExist) || os.IsNotExist(err) ||
		(err != nil && strings.Contains(strings.ToLower(err.Error()), "no such file"))
}

// exists 返回目标路径的 Lstat 信息；不存在时返回 nil, nil。
func (p *planner) exists(dst string) (os.FileInfo, error) {
	fi, err := p.dst.Lstat(dst)
	if err != nil {
		if isNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	return fi, nil
}

func (p *planner) addErr(format string, args ...any) {
	if len(p.errs) < 100 {
		p.errs = append(p.errs, fmt.Sprintf(format, args...))
	}
}

// uniqueName 为目标路径生成不冲突的新名字（在扩展名前追加 " (n)"）。
func (p *planner) uniqueName(dst string) (string, bool) {
	dir, base := path.Split(dst)
	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if strings.HasPrefix(base, ".") && strings.Count(base, ".") == 1 {
		ext = ""
		stem = base
	}
	for i := 1; i < 10000; i++ {
		cand := path.Join(dir, fmt.Sprintf("%s (%d)%s", stem, i, ext))
		if fi, err := p.exists(cand); err != nil {
			return "", false
		} else if fi == nil {
			return cand, true
		}
	}
	return "", false
}

func (p *planner) addSource(src string) {
	p.addSourceAt(src, path.Join(p.dstDir, path.Base(src)))
}

// addSourceAt 与 addSource 相同，但目标路径由调用方精确指定（传输篮/自定义目标）。
func (p *planner) addSourceAt(src, dst string) {
	fi, err := p.src.Lstat(src)
	if err != nil {
		p.addErr("无法读取 %s：%v", src, err)
		return
	}

	if fi.Mode()&os.ModeSymlink != 0 {
		target, err := p.src.Stat(src)
		if err != nil {
			p.addErr("跳过无法解析的符号链接 %s：%v", src, err)
			return
		}
		if target.IsDir() {
			p.addErr("跳过目录符号链接 %s", src)
			return
		}
		if !target.Mode().IsRegular() {
			p.addErr("跳过特殊文件 %s", src)
			return
		}
		p.addFile(src, dst, target)
		return
	}
	if fi.IsDir() {
		p.addDir(src, dst, "")
		if p.mirror {
			p.rootPairs = append(p.rootPairs, rootPair{src: src, dst: dst})
		}
		return
	}
	if fi.Mode().IsRegular() {
		p.addFile(src, dst, fi)
		return
	}
	p.addErr("跳过特殊文件 %s", src)
}

func (p *planner) addDir(src, dst, rel string) {
	p.scanDir(src, dst, rel, false)
}

func (p *planner) scanDir(src, dst, rel string, parentMissing bool) {
	var existing os.FileInfo
	if !parentMissing {
		var err error
		existing, err = p.exists(dst)
		if err != nil {
			p.addErr("检查目标目录失败 %s：%v", dst, err)
			return
		}
	}
	original := dst
	if p.mirror && existing != nil && !existing.IsDir() {
		// 镜像模式：目标同名文件与源目录冲突，直接移除后创建目录
		if p.preview {
			p.addErr("镜像类型冲突，需先移至回收站：%s", dst)
			return
		}
		if err := preserve(p.dst, dst, true); err != nil {
			p.addErr("%v", err)
			return
		}
		existing = nil
	}
	if existing != nil {
		if existing.IsDir() {
			// 目录已存在：覆盖/跳过/增量模式下合并；纯重命名模式下整体改名，避免新旧文件混在一起
			if p.conflict == "rename" && !p.incremental && !p.mirror {
				n, ok := p.uniqueName(dst)
				if !ok {
					p.addErr("无法为目录 %s 生成可用名称，已跳过", dst)
					p.skipped++
					return
				}
				dst = n
				p.renamed++
			}
		} else {
			// 目标位置被同名文件占用
			switch p.conflict {
			case "skip":
				p.skipped++
				p.expect(dst)
				p.ops = append(p.ops, planOp{kind: opSkip, src: src, dst: dst})
				return
			default:
				// 覆盖模式下也不删除目标文件，避免数据丢失，改用重命名
				n, ok := p.uniqueName(dst)
				if !ok {
					p.addErr("无法为目录 %s 生成可用名称，已跳过", dst)
					p.skipped++
					return
				}
				dst = n
				p.renamed++
			}
		}
	}
	p.expect(dst)
	p.ops = append(p.ops, planOp{kind: opMkdir, src: src, dst: dst})

	entries, err := p.src.ReadDir(src)
	if err != nil {
		p.addErr("读取目录失败 %s：%v", src, err)
		return
	}
	missing := existing == nil || dst != original
	var files map[string]os.FileInfo
	if !missing {
		// 只在本层有多个待扫描的常规文件时读取目标目录。
		count := 0
		for _, e := range entries {
			if e.Mode().IsRegular() && !p.isExcluded(e.Name(), path.Join(rel, e.Name())) {
				count++
				if count == 2 {
					files = p.listTargetFiles(dst)
					break
				}
			}
		}
	}
	for _, e := range entries {
		childRel := path.Join(rel, e.Name())
		if p.isExcluded(e.Name(), childRel) {
			p.excluded++
			continue
		}
		cs := path.Join(src, e.Name())
		cd := path.Join(dst, e.Name())
		mode := e.Mode()
		if mode&os.ModeSymlink != 0 {
			target, err := p.src.Stat(cs)
			if err != nil {
				p.addErr("跳过无法解析的符号链接 %s：%v", cs, err)
				continue
			}
			if target.IsDir() {
				p.addErr("跳过目录符号链接 %s", cs)
				continue
			}
			if !target.Mode().IsRegular() {
				p.addErr("跳过特殊文件 %s", cs)
				continue
			}
			p.scanFile(cs, cd, target, missing, nil)
			continue
		}
		if mode.IsDir() {
			p.scanDir(cs, cd, childRel, missing)
			continue
		}
		if mode.IsRegular() {
			p.scanFile(cs, cd, e, missing, files[e.Name()])
			continue
		}
		p.addErr("跳过特殊文件 %s", cs)
	}
}

func (p *planner) listTargetFiles(dst string) map[string]os.FileInfo {
	entries, err := p.dst.ReadDir(dst)
	if err != nil {
		return nil
	}
	files := make(map[string]os.FileInfo, len(entries))
	for _, entry := range entries {
		// 部分仓库用 Unix 纪元表示未知时间，不能据此判断增量文件。
		if entry == nil || !entry.Mode().IsRegular() || entry.Size() < 0 || entry.ModTime().Unix() <= 0 {
			continue
		}
		// WebDAV 未返回 Content-Length 时也会得到 0，需单独确认。
		if _, ok := entry.(repoFileInfo); ok && entry.Size() == 0 {
			continue
		}
		files[entry.Name()] = entry
	}
	return files
}

func (p *planner) addFile(src, dst string, fi os.FileInfo) {
	p.scanFile(src, dst, fi, false, nil)
}

func (p *planner) scanFile(src, dst string, fi os.FileInfo, parentMissing bool, existing os.FileInfo) {
	origDst := dst
	if !parentMissing && existing == nil {
		var err error
		existing, err = p.exists(dst)
		if err != nil {
			p.addErr("检查目标文件失败 %s：%v", dst, err)
			return
		}
	}
	if p.mirror && existing != nil && existing.IsDir() {
		// 镜像模式：目标同名目录与源文件冲突，移除后写入文件
		if p.preview {
			p.addErr("镜像类型冲突，需先移至回收站：%s", dst)
			return
		}
		if err := preserve(p.dst, dst, true); err != nil {
			p.addErr("%v", err)
			return
		}
		existing = nil
	}
	if existing != nil {
		// 增量同步：目标已存在且大小、修改时间都一致时视为未变化，直接跳过
		if p.incremental && !existing.IsDir() &&
			existing.Size() == fi.Size() &&
			existing.ModTime().Unix() == fi.ModTime().Unix() {
			p.unchanged++
			p.expect(dst)
			return
		}
		switch p.conflict {
		case "skip":
			p.skipped++
			p.expect(dst)
			p.ops = append(p.ops, planOp{kind: opSkip, src: src, dst: dst, size: fi.Size()})
			return
		case "rename":
			n, ok := p.uniqueName(dst)
			if !ok {
				p.addErr("无法为 %s 生成可用名称，已跳过", dst)
				p.skipped++
				return
			}
			dst = n
			p.renamed++
		default: // overwrite
			if existing.IsDir() {
				// 不用文件覆盖目录，改为重命名
				n, ok := p.uniqueName(dst)
				if !ok {
					p.addErr("无法为 %s 生成可用名称，已跳过", dst)
					p.skipped++
					return
				}
				dst = n
				p.renamed++
			}
		}
	}
	// 变更演练中取消的新增/覆盖：不传输但保留目标端现有内容（镜像也不会删除它）
	if p.skipDst != nil && (p.skipDst[dst] || p.skipDst[origDst]) {
		p.skipped++
		p.expect(dst)
		p.expect(origDst)
		p.ops = append(p.ops, planOp{kind: opSkip, src: src, dst: dst, size: fi.Size()})
		return
	}
	p.expect(dst)
	p.ops = append(p.ops, planOp{
		kind:    opFile,
		src:     src,
		dst:     dst,
		size:    fi.Size(),
		mode:    fi.Mode(),
		modTime: fi.ModTime(),
	})
}

// ---------- 执行传输 ----------

type progressReader struct {
	r       io.Reader
	job     *Job
	id      int64
	cancel  <-chan struct{}
	written int64
}

var errCanceled = errors.New("transfer canceled")

// rateLimiter 令牌/日程式限速器，多个并发工作协程共享同一速率（字节/秒）。
type rateLimiter struct {
	mu   sync.Mutex
	rate float64
	next time.Time
}

func newRateLimiter(bytesPerSec int64) *rateLimiter {
	if bytesPerSec <= 0 {
		return nil
	}
	return &rateLimiter{rate: float64(bytesPerSec)}
}

func (l *rateLimiter) wait(n int64, cancel <-chan struct{}) error {
	if l == nil || n <= 0 {
		return nil
	}
	l.mu.Lock()
	now := time.Now()
	if l.next.Before(now) {
		l.next = now
	}
	l.next = l.next.Add(time.Duration(float64(n) / l.rate * float64(time.Second)))
	d := time.Until(l.next)
	l.mu.Unlock()
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-cancel:
		return errCanceled
	}
}

func (pr *progressReader) Read(p []byte) (int, error) {
	if err := pr.job.waitIfPaused(); err != nil {
		return 0, err
	}
	select {
	case <-pr.cancel:
		return 0, errCanceled
	default:
	}
	n, err := pr.r.Read(p)
	if n > 0 {
		pr.written += int64(n)
		pr.job.addProgress(pr.id, int64(n))
		if lim := pr.job.limiter; lim != nil {
			if lerr := lim.wait(int64(n), pr.cancel); lerr != nil {
				return n, lerr
			}
		}
	}
	return n, err
}

// partPath 返回断点续传临时文件路径（以点开头，默认文件列表中隐藏）。
func partPath(dst string) string {
	return path.Join(path.Dir(dst), "."+path.Base(dst)+".filebridge-part")
}

// renameOverwrite 原子覆盖重命名，优先使用 posix-rename 扩展，不支持时退化为先删后改；返回旧文件备份 ID（无旧文件时为空）。
func renameOverwrite(c repoFS, old, new string) (string, error) {
	backupID, err := preserveID(c, new, false)
	if err != nil {
		return "", err
	}
	if err := c.PosixRename(old, new); err == nil {
		return backupID, nil
	}
	_ = c.Remove(new)
	if err := c.Rename(old, new); err != nil {
		return "", err
	}
	return backupID, nil
}

func hashRemote(c repoFS, p string, buf []byte) (string, error) {
	f, err := c.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.CopyBuffer(h, f, buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func runTransfer(job *Job, srcSess, dstSess *Session, srcPaths []string, dstDir string, opts TransferOptions) {
	finish := func(status, msg string) {
		job.update(func(s *TransferState) {
			s.Status = status
			s.Message = msg
			s.Speed = 0
			appendTimelinePoint(s, job.createdAt)
		})
		job.mu.Lock()
		job.finishedAt = time.Now()
		job.mu.Unlock()
	}

	// 1. 扫描并生成计划
	if job.isCanceled() {
		finish("canceled", "已取消")
		return
	}
	job.update(func(s *TransferState) {
		if s.Status == "queued" {
			s.Status = "scanning"
		}
	})
	job.limiter = newRateLimiter(int64(opts.LimitKBps) * 1024)

	var p *planner
	if opts.PresetOps != nil {
		p = &planner{
			src:      srcSess.files(),
			dst:      dstSess.files(),
			dstDir:   dstDir,
			conflict: "overwrite",
			expected: map[string]bool{},
			skipDst:  opts.SkipDst,
			keepDst:  opts.KeepDst,
		}
		p.ops = opts.PresetOps
	} else {
		p = &planner{
			src:         srcSess.files(),
			dst:         dstSess.files(),
			dstDir:      dstDir,
			conflict:    opts.Conflict,
			incremental: opts.Incremental,
			mirror:      opts.Mirror,
			excludes:    opts.Excludes,
			expected:    map[string]bool{},
			skipDst:     opts.SkipDst,
			keepDst:     opts.KeepDst,
		}
		if len(opts.Items) > 0 {
			for _, it := range opts.Items {
				if job.isCanceled() {
					finish("canceled", "已取消")
					return
				}
				p.addSourceAt(srcSess.resolve(it.Src), path.Clean(it.Dst))
			}
		} else if opts.MirrorContents && len(srcPaths) == 1 {
			root := srcSess.resolve(srcPaths[0])
			fi, err := srcSess.files().Stat(root)
			if err != nil || !fi.IsDir() {
				finish("error", "目录内容镜像的源路径不存在或不是目录："+root)
				return
			}
			p.mirror = true
			p.rootPairs = append(p.rootPairs, rootPair{src: root, dst: dstDir})
			entries, err := srcSess.files().ReadDir(root)
			if err != nil {
				finish("error", "读取镜像源目录失败："+err.Error())
				return
			}
			for _, e := range entries {
				if job.isCanceled() {
					finish("canceled", "已取消")
					return
				}
				p.addSource(path.Join(root, e.Name()))
			}
		} else {
			for _, raw := range srcPaths {
				if job.isCanceled() {
					finish("canceled", "已取消")
					return
				}
				p.addSource(srcSess.resolve(raw))
			}
		}
	}

	var totalBytes int64
	var files []planOp
	var dirs []string
	for _, op := range p.ops {
		switch op.kind {
		case opFile:
			if opts.SkipDst != nil && opts.SkipDst[op.dst] {
				continue
			}
			totalBytes += op.size
			files = append(files, op)
		case opMkdir:
			dirs = append(dirs, op.dst)
		}
	}
	if opts.PresetOps != nil {
		// 预设失败项：确保每个目标文件的上级目录存在
		seenDir := map[string]bool{}
		for _, op := range files {
			d := path.Dir(op.dst)
			if !seenDir[d] {
				seenDir[d] = true
				dirs = append(dirs, d)
			}
		}
	}
	for _, e := range p.errs {
		job.addError(e)
	}
	job.update(func(s *TransferState) {
		s.Status = "running"
		s.TotalBytes = totalBytes
		s.TotalFiles = len(files)
		s.Skipped = p.skipped
		s.Excluded = p.excluded
		s.Unchanged = p.unchanged
		s.Renamed = p.renamed
	})

	// 2. 速度采样
	stopSpeed := make(chan struct{})
	go func() {
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		lastBytes := int64(0)
		lastTime := time.Now()
		for {
			select {
			case <-stopSpeed:
				return
			case now := <-ticker.C:
				job.mu.Lock()
				cur := job.state.DoneBytes
				dt := now.Sub(lastTime).Seconds()
				if dt > 0 {
					delta := cur - lastBytes
					if delta < 0 {
						delta = 0
					}
					// 简单指数平滑，避免速度数字抖动过大
					inst := int64(float64(delta) / dt)
					if job.state.Speed == 0 {
						job.state.Speed = inst
					} else {
						job.state.Speed = (job.state.Speed*2 + inst) / 3
					}
				}
				if job.state.Status == "running" || job.state.Status == "paused" {
					appendTimelinePoint(&job.state, job.createdAt)
				}
				job.mu.Unlock()
				lastBytes = cur
				lastTime = now
			}
		}
	}()
	defer close(stopSpeed)

	// 3. 压缩模式：流式 tar+gzip 打包写入目标端 tar 解压
	if opts.Compress {
		runCompressedTransfer(job, dstSess, p, dstDir, opts, finish)
		return
	}

	// 4. 先顺序创建所有目录（建目录开销很小），再并发拷贝文件
	var seenParent map[string]bool
	if len(opts.Items) > 0 && len(files) > 0 {
		seenParent = make(map[string]bool)
	}
	for _, d := range dirs {
		if job.isCanceled() {
			finish("canceled", "已取消")
			return
		}
		if err := p.dst.MkdirAll(d); err != nil {
			job.addError(fmt.Sprintf("创建目录失败 %s：%v", d, err))
		} else if seenParent != nil {
			seenParent[d] = true
		}
	}
	// 传输篮只补建尚未成功创建的父目录，避免重复远程检查。
	if seenParent != nil {
		for _, op := range files {
			pd := path.Dir(op.dst)
			if seenParent[pd] {
				continue
			}
			seenParent[pd] = true
			if err := p.dst.MkdirAll(pd); err != nil {
				job.addError(fmt.Sprintf("创建目录失败 %s：%v", pd, err))
			}
		}
	}

	if len(files) > 0 {
		workers := opts.Concurrency
		if workers > len(files) {
			workers = len(files)
		}
		if workers < 1 {
			workers = 1
		}
		fileCh := make(chan planOp)
		var wg sync.WaitGroup
		var seq int64
		var seqMu sync.Mutex
		nextID := func() int64 {
			seqMu.Lock()
			seq++
			id := seq
			seqMu.Unlock()
			return id
		}
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				buf := make([]byte, 512*1024)
				for op := range fileCh {
					if job.isCanceled() {
						continue // 消费掉剩余任务，避免发送方阻塞
					}
					id := nextID()
					job.startFile(id, op.src, op.size)
					written, backupID, err := copyOneFile(job, id, p.src, p.dst, op, buf, opts)
					if err == nil {
						job.finishFile(id, op, written, nil)
						item := UndoItem{Dst: op.dst, Src: op.src, Action: "new", BackupID: backupID, Size: op.size, ModTime: op.modTime.Unix()}
						if backupID != "" {
							item.Action = "overwrite"
						}
						if item.ModTime == 0 {
							item.ModTime = time.Now().Unix()
						}
						job.addUndo(item)
						if opts.Move {
							if rmErr := p.src.Remove(op.src); rmErr != nil {
								job.addError(fmt.Sprintf("移动删除源文件失败 %s：%v", op.src, rmErr))
							} else {
								job.addMoved()
							}
						}
					} else if errors.Is(err, errCanceled) {
						job.finishCanceled(id)
					} else {
						job.finishFile(id, op, written, err)
					}
				}
			}()
		}
	dispatch:
		for _, op := range files {
			select {
			case <-job.cancel:
				break dispatch
			case fileCh <- op:
			}
		}
		close(fileCh)
		wg.Wait()
	}

	if job.isCanceled() {
		finish("canceled", "已取消")
		return
	}
	if opts.Move {
		cleanupEmptySrcDirs(job, p)
	}

	st := job.snapshot()
	if opts.Mirror && len(st.Errors) == 0 && len(p.rootPairs) > 0 {
		deleted := mirrorCleanup(job, p.dst, p.expected, p.rootPairs, p.keepDst)
		if deleted > 0 {
			job.update(func(s *TransferState) { s.MirrorDeleted = deleted })
		}
		st = job.snapshot()
	}
	if len(st.Errors) > 0 {
		finish("done", fmt.Sprintf("完成，但出现 %d 个错误", len(st.Errors)))
		return
	}
	finish("done", buildDoneMessage(st))
}

func (j *Job) addMoved() {
	j.mu.Lock()
	j.state.Moved++
	j.mu.Unlock()
}

// cleanupEmptySrcDirs 移动模式下自底向上删除已清空的源目录。
func cleanupEmptySrcDirs(job *Job, p *planner) {
	dirs := []string{}
	for _, op := range p.ops {
		if op.kind == opMkdir {
			dirs = append(dirs, op.src)
		}
	}
	sort.Slice(dirs, func(a, b int) bool {
		return strings.Count(dirs[a], "/") > strings.Count(dirs[b], "/")
	})
	for _, d := range dirs {
		if job.isCanceled() {
			return
		}
		if entries, err := p.src.ReadDir(d); err == nil && len(entries) == 0 {
			_ = p.src.RemoveDirectory(d)
		}
	}
}

// mirrorKeep 判断路径是否被“保留”清单保护：本身、其后代或包含被保留项的父目录都不删除。
func mirrorKeep(keep map[string]bool, p string) bool {
	if len(keep) == 0 {
		return false
	}
	if keep[p] {
		return true
	}
	if strings.HasPrefix(p, "/") {
		for k := range keep {
			if strings.HasPrefix(p, k+"/") || strings.HasPrefix(k, p+"/") {
				return true
			}
		}
	}
	return false
}

// mirrorCleanup 删除目标端不存在于源端预期集合中的文件/目录，返回删除条目数；被 keep 保护的路径会保留（目录会继续清理其中未保护的子项）。
func mirrorCleanup(job *Job, dst repoFS, expected map[string]bool, roots []rootPair, keep map[string]bool) int {
	deleted := 0
	for _, root := range roots {
		var walk func(dir string)
		walk = func(dir string) {
			entries, err := dst.ReadDir(dir)
			if err != nil {
				return
			}
			for _, e := range entries {
				if job.isCanceled() {
					return
				}
				cp := path.Join(dir, e.Name())
				if !expected[cp] {
					if e.Name() == vaultName {
						continue
					}
					if mirrorKeep(keep, cp) {
						if e.IsDir() {
							walk(cp)
						}
						continue
					}
					id, err := preserveID(dst, cp, true)
					if err != nil {
						job.addError(err.Error())
					} else {
						deleted++
						job.addUndo(UndoItem{Dst: cp, Action: "mirrorDelete", BackupID: id})
					}
					continue
				}
				if e.IsDir() {
					walk(cp)
				}
			}
		}
		walk(root.dst)
	}
	return deleted
}

func removeAllCount(job *Job, c repoFS, p string) int {
	fi, err := c.Lstat(p)
	if err != nil {
		return 0
	}
	if fi.IsDir() {
		n := 1
		if entries, err := c.ReadDir(p); err == nil {
			for _, e := range entries {
				n += removeAllCount(job, c, path.Join(p, e.Name()))
			}
		}
		_ = c.RemoveDirectory(p)
		return n
	}
	_ = c.Remove(p)
	return 1
}

func buildDoneMessage(st TransferState) string {
	msg := fmt.Sprintf("完成，共 %d 个文件", st.TotalFiles)
	if st.Skipped > 0 {
		msg += fmt.Sprintf("，跳过 %d 项", st.Skipped)
	}
	if st.Unchanged > 0 {
		msg += fmt.Sprintf("，未变化 %d 个", st.Unchanged)
	}
	if st.Renamed > 0 {
		msg += fmt.Sprintf("，重命名 %d 项", st.Renamed)
	}
	if st.Excluded > 0 {
		msg += fmt.Sprintf("，排除 %d 项", st.Excluded)
	}
	if st.Verified > 0 {
		msg += fmt.Sprintf("，校验通过 %d 个", st.Verified)
	}
	if st.Moved > 0 {
		msg += fmt.Sprintf("，移动删除源文件 %d 个", st.Moved)
	}
	if st.MirrorDeleted > 0 {
		msg += fmt.Sprintf("，镜像清理目标端 %d 项", st.MirrorDeleted)
	}
	return msg
}

// finishCanceled 取消时结束文件：移除活动记录并推进文件计数，但不补齐字节。
func (j *Job) finishCanceled(id int64) {
	j.mu.Lock()
	delete(j.active, id)
	j.state.DoneFiles++
	j.mu.Unlock()
}

// copyOneFile 带重试的单个文件传输：失败自动重试（默认最多重试 2 次），成功后按需做 SHA-256 校验。
// 返回已计入进度的字节数（含续传偏移量）与旧文件备份 ID（覆盖时生成，无则为空）。
func copyOneFile(job *Job, id int64, src, dst repoFS, op planOp, buf []byte, opts TransferOptions) (int64, string, error) {
	var counted int64 // 本任务中该文件已计入 DoneBytes 的字节数
	attempts := maxRetries + 1
	for attempt := 1; attempt <= attempts; attempt++ {
		if job.isCanceled() {
			return counted, "", errCanceled
		}
		backupID, err := copyAttempt(job, id, src, dst, op, buf, opts.Resume, &counted)
		if err == nil {
			if opts.Verify {
				srcHash, herr := hashRemote(src, op.src, buf)
				if herr != nil {
					return counted, backupID, fmt.Errorf("校验源文件失败：%w", herr)
				}
				dstHash, herr := hashRemote(dst, op.dst, buf)
				if herr != nil {
					return counted, backupID, fmt.Errorf("校验目标文件失败：%w", herr)
				}
				if srcHash != dstHash {
					return counted, backupID, fmt.Errorf("SHA-256 校验不一致（源 %s，目标 %s）", srcHash[:12], dstHash[:12])
				}
				job.addVerified()
			}
			return counted, backupID, nil
		}
		if errors.Is(err, errCanceled) || job.isCanceled() {
			return counted, "", errCanceled
		}
		if attempt == attempts {
			return counted, "", err
		}
		// 重试前等待，期间可被取消打断
		select {
		case <-time.After(time.Duration(attempt) * 300 * time.Millisecond):
		case <-job.cancel:
			return counted, "", errCanceled
		}
	}
	return counted, "", nil
}

// copyAttempt 执行一次拷贝尝试：写 .filebridge-part 临时文件，支持从已有临时文件续传，完成后原子改名并保留修改时间。
// 返回覆盖时生成的旧文件备份 ID（无旧文件或未覆盖时为空）。
func copyAttempt(job *Job, id int64, src, dst repoFS, op planOp, buf []byte, resume bool, counted *int64) (string, error) {
	part := partPath(op.dst)

	offset := int64(0)
	if resume {
		if pfi, err := dst.Stat(part); err == nil {
			if pfi.Size() > 0 && pfi.Size() <= op.size {
				offset = pfi.Size()
			} else if pfi.Size() > op.size {
				// 临时文件比源文件还大，说明源文件已变化，丢弃重传
				_ = dst.Remove(part)
			}
		}
	}

	// 让任务进度与实际要写入的偏移量对齐（重试时未启用断点续传会回退已计入的进度）
	if offset < *counted {
		job.resetFileProgress(id, *counted-offset)
		*counted = offset
	} else if offset > *counted {
		job.addProgress(id, offset-*counted)
		*counted = offset
	}

	rf, err := src.Open(op.src)
	if err != nil {
		return "", fmt.Errorf("打开源文件失败：%w", err)
	}
	defer rf.Close()
	if offset > 0 {
		if _, err := rf.Seek(offset, io.SeekStart); err != nil {
			return "", fmt.Errorf("定位源文件失败：%w", err)
		}
	}

	flags := os.O_WRONLY | os.O_CREATE
	if offset == 0 {
		flags |= os.O_TRUNC
	}
	wf, err := dst.OpenFile(part, flags)
	if err != nil {
		return "", fmt.Errorf("创建目标文件失败：%w", err)
	}
	if offset > 0 {
		if _, err := wf.Seek(offset, io.SeekStart); err != nil {
			_ = wf.Close()
			return "", fmt.Errorf("定位目标文件失败：%w", err)
		}
	}

	var copyErr error
	if offset < op.size {
		pr := &progressReader{r: rf, job: job, id: id, cancel: job.cancel}
		_, copyErr = io.CopyBuffer(wf, pr, buf)
		*counted += pr.written
	}
	closeErr := wf.Close()
	if copyErr != nil {
		return "", copyErr
	}
	if closeErr != nil {
		return "", fmt.Errorf("关闭目标文件失败：%w", closeErr)
	}

	backupID, err := renameOverwrite(dst, part, op.dst)
	if err != nil {
		return "", fmt.Errorf("重命名临时文件失败：%w", err)
	}
	if !op.modTime.IsZero() {
		_ = dst.Chtimes(op.dst, op.modTime, op.modTime)
	}
	return backupID, nil
}
