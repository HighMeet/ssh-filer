package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// relToDir 返回 p 相对 base 目录的相对路径（用于 tar 包内条目名）。
func relToDir(base, p string) string {
	if base == "/" {
		return strings.TrimPrefix(p, "/")
	}
	return strings.TrimPrefix(p, base+"/")
}

// runCompressedTransfer 把计划中的目录和文件现场打包为 tar.gz 流，直接写入目标机 `tar -xzf -` 的标准输入。
// 目标端不需要临时文件；条目名使用相对目标目录的路径，因此重名策略、增量跳过依然生效。
// 注意：压缩模式下逐文件断点续传、并发、SHA-256 校验不适用（gzip/tar 自身校验完整性）。
func runCompressedTransfer(job *Job, dstSess *Session, p *planner, dstDir string, opts TransferOptions, finish func(status, msg string)) {
	pendingUndo := make([]UndoItem, 0, len(p.ops))
	for _, op := range p.ops {
		if op.kind == opFile {
			id, err := preserveID(p.dst, op.dst, false)
			if err != nil {
				finish("error", err.Error())
				return
			}
			action := "new"
			if id != "" {
				action = "overwrite"
			}
			mt := op.modTime.Unix()
			if op.modTime.IsZero() {
				mt = time.Now().Unix()
			}
			pendingUndo = append(pendingUndo, UndoItem{Dst: op.dst, Src: op.src, Action: action, BackupID: id, Size: op.size, ModTime: mt})
		}
	}
	sess, err := dstSess.sshClient.NewSession()
	if err != nil {
		finish("error", "创建目标端 SSH 会话失败："+err.Error())
		return
	}
	defer sess.Close()

	stdin, err := sess.StdinPipe()
	if err != nil {
		finish("error", "创建目标端输入流失败："+err.Error())
		return
	}
	var stderr bytes.Buffer
	sess.Stderr = &stderr
	cmd := "tar -xzf - -C " + shellQuote(dstDir)
	if err := sess.Start(cmd); err != nil {
		finish("error", "目标机无法执行 tar（压缩传输需要目标机安装 tar）："+err.Error())
		return
	}

	gw := gzip.NewWriter(stdin)
	tw := tar.NewWriter(gw)

	var fatal error
	var seq int64
	var seqMu sync.Mutex
	nextID := func() int64 {
		seqMu.Lock()
		seq++
		id := seq
		seqMu.Unlock()
		return id
	}

loop:
	for _, op := range p.ops {
		if job.isCanceled() {
			break
		}
		switch op.kind {
		case opMkdir:
			rel := relToDir(dstDir, op.dst)
			if rel == "" {
				continue
			}
			if err := tw.WriteHeader(&tar.Header{
				Name:     rel + "/",
				Typeflag: tar.TypeDir,
				Mode:     0755,
				ModTime:  time.Now(),
			}); err != nil {
				fatal = err
				break loop
			}
		case opFile:
			id := nextID()
			job.startFile(id, op.src, op.size)
			rf, err := p.src.Open(op.src)
			if err != nil {
				// 打不开源文件：不写入该条目（避免破坏归档），记录错误后继续其他文件
				job.finishFile(id, op, op.size, fmt.Errorf("打开源文件失败：%w", err))
				continue
			}
			hdr := &tar.Header{
				Name:     relToDir(dstDir, op.dst),
				Typeflag: tar.TypeReg,
				Mode:     int64(op.mode.Perm()),
				Size:     op.size,
				ModTime:  op.modTime,
			}
			if err := tw.WriteHeader(hdr); err != nil {
				rf.Close()
				job.finishCanceled(id)
				fatal = err
				break loop
			}
			pr := &progressReader{r: rf, job: job, id: id, cancel: job.cancel}
			written, copyErr := io.Copy(tw, pr)
			rf.Close()
			if copyErr != nil {
				job.finishFile(id, op, written, copyErr)
				fatal = copyErr
				break loop
			}
			job.finishFile(id, op, written, nil)
		}
	}

	closeTarErr := tw.Close()
	closeGzipErr := gw.Close()
	closePipeErr := stdin.Close()
	waitErr := sess.Wait()

	if job.isCanceled() {
		finish("canceled", "已取消")
		return
	}
	switch {
	case fatal != nil:
		msg := "压缩传输中断：" + fatal.Error()
		if s := strings.TrimSpace(stderr.String()); s != "" {
			msg += "（目标端：" + s + "）"
		}
		finish("error", msg)
		return
	case closeTarErr != nil:
		finish("error", "打包失败："+closeTarErr.Error())
		return
	case closeGzipErr != nil:
		finish("error", "压缩失败："+closeGzipErr.Error())
		return
	case closePipeErr != nil:
		finish("error", "写入目标端失败："+closePipeErr.Error())
		return
	case waitErr != nil:
		msg := "目标端解压失败：" + waitErr.Error()
		if s := strings.TrimSpace(stderr.String()); s != "" {
			msg += "（" + s + "）"
		}
		finish("error", msg)
		return
	}
	// 目标端解压成功，记录撤销所需的条目
	for _, it := range pendingUndo {
		job.addUndo(it)
	}

	if opts.Move {
		moved := 0
		for _, op := range p.ops {
			if op.kind != opFile {
				continue
			}
			if err := p.src.Remove(op.src); err != nil {
				job.addError(fmt.Sprintf("移动删除源文件失败 %s：%v", op.src, err))
			} else {
				moved++
			}
		}
		if moved > 0 {
			job.update(func(s *TransferState) { s.Moved += moved })
		}
		cleanupEmptySrcDirs(job, p)
	}
	if opts.Mirror && len(p.rootPairs) > 0 && len(job.snapshot().Errors) == 0 {
		if deleted := mirrorCleanup(job, p.dst, p.expected, p.rootPairs, p.keepDst); deleted > 0 {
			job.update(func(s *TransferState) { s.MirrorDeleted = deleted })
		}
	}

	st := job.snapshot()
	if len(st.Errors) > 0 {
		finish("done", fmt.Sprintf("完成，但出现 %d 个错误", len(st.Errors)))
		return
	}
	msg := buildDoneMessage(st) + "，已压缩打包传输"
	finish("done", msg)
}
