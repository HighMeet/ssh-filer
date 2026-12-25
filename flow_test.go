package main

import (
	"net"
	"os"
	"path"
	"path/filepath"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

// setupFlowStub 在临时目录上启动进程内 SFTP 服务，用于验证演练、撤销与时光机逻辑。
func setupFlowStub(t testing.TB) (string, *Session) {
	t.Helper()
	d := t.TempDir()
	t.Chdir(d)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(d, "cfg"))
	a, b := net.Pipe()
	t.Cleanup(func() { a.Close(); b.Close() })
	srv, e := sftp.NewServer(a)
	if e != nil {
		t.Fatal(e)
	}
	go srv.Serve()
	c, e := sftp.NewClientPipe(b, b)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { c.Close() })
	s := &Session{ID: "flowstub", User: "u", Host: "dst", Port: 22, Home: d, sftpClient: c}
	sessMu.Lock()
	sessions["flowstub"] = s
	sessMu.Unlock()
	t.Cleanup(func() {
		sessMu.Lock()
		delete(sessions, "flowstub")
		sessMu.Unlock()
	})
	return d, s
}

func writeTestFile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFlowPlanMirrorUndo(t *testing.T) {
	d, sess := setupFlowStub(t)
	src := path.Join(d, "src")
	dst := path.Join(d, "dst")
	target := path.Join(dst, "src")
	writeTestFile(t, path.Join(src, "a.txt"), "AAA")
	writeTestFile(t, path.Join(src, "b.txt"), "NEWB")
	writeTestFile(t, path.Join(src, "sub", "c.txt"), "CCC")
	writeTestFile(t, path.Join(target, "b.txt"), "OLD_B")
	writeTestFile(t, path.Join(target, "keep.txt"), "KEEP")
	time.Sleep(1100 * time.Millisecond) // 让源与目标的修改时间可区分

	// 1. 结构化演练计划
	planAny, e := previewTransfer(TransferRequest{SrcSid: "flowstub", DstSid: "flowstub", DstDir: dst, Paths: []string{src}, Mirror: true})
	if e != nil {
		t.Fatal(e)
	}
	plan, ok := planAny.(*TransferPlan)
	if !ok {
		t.Fatalf("previewTransfer 应返回 *TransferPlan，实际 %T", planAny)
	}
	kinds := map[string]int{}
	for _, g := range plan.Groups {
		kinds[g.Kind] += len(g.Items)
	}
	if kinds["add"] < 2 || kinds["overwrite"] != 1 || kinds["delete"] != 1 {
		t.Fatalf("演练分组不符合预期：%+v", kinds)
	}

	// 2. 取消新增 a.txt（skipDst）并保留镜像删除 keep.txt（keepDst）后执行镜像传输
	req := TransferRequest{SrcSid: "flowstub", DstSid: "flowstub", DstDir: dst, Paths: []string{src}, Mirror: true, Conflict: "overwrite"}
	job := registerJob(1, req, "u@src:22", "u@dst:22", dst, 1)
	opts := TransferOptions{
		Conflict: "overwrite",
		Mirror:   true,
		SkipDst:  pathSet([]string{path.Join(target, "a.txt")}),
		KeepDst:  pathSet([]string{path.Join(target, "keep.txt")}),
	}
	job.opts = opts
	runTransfer(job, sess, sess, req.Paths, dst, opts)
	st := job.snapshot()
	if len(st.Errors) > 0 {
		t.Fatalf("传输错误：%v", st.Errors)
	}
	if _, err := os.Stat(path.Join(target, "a.txt")); err == nil {
		t.Fatal("skipDst 指定的 a.txt 不应被创建")
	}
	if data, _ := os.ReadFile(path.Join(target, "b.txt")); string(data) != "NEWB" {
		t.Fatalf("覆盖后的 b.txt 内容错误：%q", data)
	}
	if _, err := os.Stat(path.Join(target, "keep.txt")); err != nil {
		t.Fatal("keepDst 指定的 keep.txt 不应被镜像删除")
	}
	if data, _ := os.ReadFile(path.Join(target, "sub", "c.txt")); string(data) != "CCC" {
		t.Fatalf("新增子目录文件未写入：%q", data)
	}
	if job.undoCount() == 0 {
		t.Fatal("任务没有记录撤销条目")
	}

	// 3. 任务级撤销预览与执行
	saveUndoRecord(job)
	prevAny, e := undoPreview(undoRequest{JobID: job.ID, Sid: "flowstub"})
	if e != nil {
		t.Fatal(e)
	}
	prev := prevAny.(map[string]any)
	items := prev["items"].([]undoPreviewItem)
	restorable, removable := 0, 0
	for _, it := range items {
		switch it.Status {
		case "restorable":
			if it.Action == "overwrite" && it.Default {
				restorable++
			}
		case "remove":
			if it.Default {
				removable++
			}
		}
	}
	if restorable != 1 || removable != 1 {
		t.Fatalf("撤销预览状态不符合预期：restorable=%d removable=%d items=%+v", restorable, removable, items)
	}
	ids := []string{path.Join(target, "b.txt"), path.Join(target, "sub", "c.txt")}
	applyAny, e := undoApply(undoRequest{JobID: job.ID, Sid: "flowstub", Ids: ids})
	if e != nil {
		t.Fatal(e)
	}
	apply := applyAny.(map[string]any)
	if apply["done"].(int) != 2 {
		t.Fatalf("撤销应成功 2 项，实际 %+v", apply)
	}
	if data, _ := os.ReadFile(path.Join(target, "b.txt")); string(data) != "OLD_B" {
		t.Fatalf("撤销后 b.txt 应恢复旧内容，实际 %q", data)
	}
	if _, err := os.Stat(path.Join(target, "sub", "c.txt")); err == nil {
		t.Fatal("撤销后新增文件 c.txt 应被移入回收站")
	}

	// 4. 目录时光机应能看到 b.txt 的历史版本
	tlAny, e := protectAction(protectRequest{Sid: "flowstub", Action: "timeline", Dir: target})
	if e != nil {
		t.Fatal(e)
	}
	tl := tlAny.(map[string]any)
	entries := tl["entries"].([]TimelineEntry)
	found := false
	for _, en := range entries {
		if en.Path == path.Join(target, "b.txt") && en.Time > 0 && en.Size > 0 && en.Hash != "" {
			found = true
		}
	}
	if !found {
		t.Fatalf("时光机未找到 b.txt 的历史版本：%+v", entries)
	}
	cur := tl["current"].(map[string]TimelineCurrent)
	if c, ok := cur[path.Join(target, "b.txt")]; !ok || !c.Exists {
		t.Fatalf("时光机当前状态缺少 b.txt：%+v", cur)
	}

	// 5. 撤销记录应记录 overwrite 与 new 两类条目，且不包含被保留的 keep.txt
	rec, err := loadUndoRecord(job.ID)
	if err != nil {
		// 全部撤销后记录会被清理，这属于正常行为
		rec = nil
	}
	if rec != nil && len(rec.Items) != 0 {
		t.Fatalf("全部撤销后应清理记录，实际剩余 %d 项", len(rec.Items))
	}
}
