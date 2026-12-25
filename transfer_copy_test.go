package main

import (
	"fmt"
	"os"
	"path"
	"testing"
	"time"
)

type stubParentFS struct {
	repoFS
	delay     time.Duration
	calls     int
	failFirst bool
}

func (f *stubParentFS) MkdirAll(p string) error {
	f.calls++
	if f.failFirst && f.calls == 1 {
		return os.ErrPermission
	}
	time.Sleep(f.delay)
	return f.repoFS.MkdirAll(p)
}

func TestBasketParents(t *testing.T) {
	for _, tc := range []struct {
		name        string
		fail        bool
		calls, errs int
	}{{"success", false, 2, 0}, {"retry", true, 3, 1}} {
		t.Run(tc.name, func(t *testing.T) {
			d, s := setupFlowStub(t)
			src, dst := path.Join(d, "src"), path.Join(d, "dst")
			writeTestFile(t, path.Join(src, "a"), "abc")
			writeTestFile(t, path.Join(d, "b"), "xyz")
			fs := &stubParentFS{repoFS: s.files(), failFirst: tc.fail}
			opts := TransferOptions{Concurrency: 2, Items: []TransferItem{{Src: src, Dst: path.Join(dst, "batch")}, {Src: path.Join(d, "b"), Dst: path.Join(dst, "custom/b")}}}
			j := &Job{createdAt: time.Now(), active: map[int64]*ActiveFile{}, cancel: make(chan struct{})}
			runTransfer(j, s, &Session{fs: fs}, nil, dst, opts)
			st := j.snapshot()
			if fs.calls != tc.calls || len(st.Errors) != tc.errs || st.DoneFiles != 2 || st.DoneBytes != 6 {
				t.Fatalf("MkdirAll=%d state=%+v", fs.calls, st)
			}
			for name, want := range map[string]string{"batch/a": "abc", "custom/b": "xyz"} {
				got, err := os.ReadFile(path.Join(dst, name))
				if err != nil || string(got) != want {
					t.Fatalf("%s: %q, %v", name, got, err)
				}
			}
		})
	}
}

// 每轮使用空目标目录。SFTP 通过 net.Pipe 连接，仅延迟组对每次 MkdirAll 人为增加等待。
func BenchmarkTransferSFTP(b *testing.B) {
	for _, tc := range []struct {
		name        string
		files, size int
		delay       time.Duration
	}{{"Large", 1, 8 << 20, 0}, {"Basket", 32, 1024, 0}, {"BasketMkdir2ms", 32, 1024, 2 * time.Millisecond}} {
		b.Run(tc.name, func(b *testing.B) {
			d, s := setupFlowStub(b)
			fs := &stubParentFS{repoFS: s.files(), delay: tc.delay}
			target := &Session{fs: fs}
			src := path.Join(d, "src")
			data := make([]byte, tc.size)
			for i := 0; i < tc.files; i++ {
				dir := src
				if tc.files > 1 {
					dir = path.Join(src, fmt.Sprint(i))
				}
				if err := os.MkdirAll(dir, 0700); err != nil {
					b.Fatal(err)
				}
				if err := os.WriteFile(path.Join(dir, "file"), data, 0600); err != nil {
					b.Fatal(err)
				}
			}
			b.SetBytes(int64(tc.files * tc.size))
			b.ReportAllocs()
			for b.Loop() {
				b.StopTimer()
				dst, err := os.MkdirTemp(d, "dst")
				if err != nil {
					b.Fatal(err)
				}
				opts := TransferOptions{Concurrency: 4, Conflict: "overwrite"}
				paths := []string{path.Join(src, "file")}
				if tc.files > 1 {
					opts.Items = []TransferItem{{Src: src, Dst: path.Join(dst, "batch")}}
				}
				j := &Job{createdAt: time.Now(), active: map[int64]*ActiveFile{}, cancel: make(chan struct{})}
				b.StartTimer()
				runTransfer(j, s, target, paths, dst, opts)
				b.StopTimer()
				st := j.snapshot()
				if st.Status != "done" || len(st.Errors) > 0 || st.DoneFiles != tc.files || st.DoneBytes != int64(tc.files*tc.size) {
					b.Fatalf("transfer: %+v", st)
				}
				if err := os.RemoveAll(dst); err != nil {
					b.Fatal(err)
				}
				b.StartTimer()
			}
			b.ReportMetric(float64(fs.calls)/float64(b.N), "MkdirAll/op")
		})
	}
}
