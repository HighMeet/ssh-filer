package main

import (
	"fmt"
	"io/fs"
	"os"
	"testing"
	"testing/fstest"
	"time"
)

type stubScanFS struct {
	repoFS
	files fstest.MapFS
}

func (s stubScanFS) Lstat(name string) (os.FileInfo, error) {
	return fs.Stat(s.files, name)
}

func (s stubScanFS) ReadDir(name string) ([]os.FileInfo, error) {
	entries, err := fs.ReadDir(s.files, name)
	if err != nil {
		return nil, err
	}
	infos := make([]os.FileInfo, len(entries))
	for i, e := range entries {
		infos[i], err = e.Info()
		if err != nil {
			return nil, err
		}
	}
	return infos, nil
}

type stubScanTarget struct {
	repoFS
	delay        time.Duration
	stats, lists int
}

func (s *stubScanTarget) Lstat(name string) (os.FileInfo, error) {
	s.stats++
	time.Sleep(s.delay)
	return s.repoFS.Lstat(name)
}

func (s *stubScanTarget) ReadDir(name string) ([]os.FileInfo, error) {
	s.lists++
	time.Sleep(s.delay)
	return s.repoFS.ReadDir(name)
}

func scanFile() *fstest.MapFile {
	return &fstest.MapFile{Data: []byte("abc"), Mode: 0644, ModTime: time.Unix(1700000000, 0)}
}

func TestPlannerScanMissing(t *testing.T) {
	src := fstest.MapFS{"src/a": scanFile(), "src/sub/b": scanFile(), "src/sub/c.tmp": scanFile()}
	dst := &stubScanTarget{repoFS: stubScanFS{files: fstest.MapFS{}}}
	p := planner{src: stubScanFS{files: src}, dst: dst, mirror: true, expected: map[string]bool{}, excludes: []string{"*.tmp"}}
	p.addSourceAt("src", "dst")
	if len(p.errs) != 0 || len(p.ops) != 4 || p.excluded != 1 || len(p.expected) != 4 || !p.expected["dst/sub/b"] || dst.stats != 1 || dst.lists != 0 {
		t.Fatalf("plan=%+v target=%+v", p, dst)
	}
}

type stubListing struct {
	repoFS
	entries []os.FileInfo
	err     error
}

func (s stubListing) ReadDir(string) ([]os.FileInfo, error) { return s.entries, s.err }

func TestPlannerScanListing(t *testing.T) {
	src := fstest.MapFS{"src/a": scanFile(), "src/b": scanFile()}
	base := stubScanFS{files: fstest.MapFS{"dst/a": scanFile(), "dst/b": scanFile()}}
	a, b := repoFileInfo{name: "a", size: 3, mod: scanFile().ModTime}, repoFileInfo{name: "b", size: 3, mod: scanFile().ModTime}
	for _, tc := range []struct {
		name    string
		entries []os.FileInfo
		err     error
		stats   int
	}{
		{"hit", []os.FileInfo{a, b}, nil, 1},
		{"miss", []os.FileInfo{a}, nil, 2},
		{"partial-error", []os.FileInfo{a, b}, os.ErrPermission, 3},
		{"symlink", []os.FileInfo{a, repoFileInfo{name: "b", mode: os.ModeSymlink, mod: b.mod}}, nil, 2},
		{"unknown-time", []os.FileInfo{a, repoFileInfo{name: "b", mod: time.Unix(0, 0)}}, nil, 2},
		{"unknown-length", []os.FileInfo{a, repoFileInfo{name: "b", mod: b.mod}}, nil, 2},
		{"unknown-size", []os.FileInfo{a, repoFileInfo{name: "b", size: -1, mod: b.mod}}, nil, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dst := &stubScanTarget{repoFS: stubListing{base, tc.entries, tc.err}}
			p := planner{src: stubScanFS{files: src}, dst: dst, incremental: true}
			p.addSourceAt("src", "dst")
			if len(p.errs) != 0 || p.unchanged != 2 || len(p.ops) != 1 || dst.stats != tc.stats || dst.lists != 1 {
				t.Fatalf("plan=%+v target=%+v", p, dst)
			}
		})
	}
}

func TestPlannerScanUniqueName(t *testing.T) {
	src := fstest.MapFS{"src/a": scanFile(), "src/b": scanFile()}
	files := fstest.MapFS{"dst/a": scanFile(), "dst/b": scanFile(), "dst/a (1)": scanFile()}
	files["dst/a"].Data = []byte("old content")
	dst := &stubScanTarget{repoFS: stubScanFS{files: files}}
	p := planner{src: stubScanFS{files: src}, dst: dst, incremental: true, conflict: "rename"}
	p.addSourceAt("src", "dst")
	if len(p.errs) != 0 || p.renamed != 1 || p.unchanged != 1 || len(p.ops) != 2 || p.ops[1].dst != "dst/a (2)" || dst.stats != 3 || dst.lists != 1 {
		t.Fatalf("plan=%+v target=%+v", p, dst)
	}
}

func BenchmarkPlannerScan(b *testing.B) {
	for _, scenario := range []string{"missing", "unchanged"} {
		b.Run(scenario, func(b *testing.B) {
			src, dst := fstest.MapFS{}, fstest.MapFS{}
			for i := 0; i < 64; i++ {
				name := fmt.Sprintf("dir%d/file%d", i/16, i)
				src["src/"+name] = scanFile()
				if scenario == "unchanged" {
					dst["dst/"+name] = scanFile()
				}
			}
			target := &stubScanTarget{repoFS: stubScanFS{files: dst}, delay: time.Millisecond}
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				p := planner{src: stubScanFS{files: src}, dst: target, incremental: true}
				p.addSourceAt("src", "dst")
				if len(p.errs) != 0 || len(p.ops)+p.unchanged != 69 || (scenario == "unchanged" && p.unchanged != 64) {
					b.Fatalf("ops=%d unchanged=%d errors=%v", len(p.ops), p.unchanged, p.errs)
				}
			}
			b.StopTimer()
			b.ReportMetric(float64(target.stats)/float64(b.N), "Lstat/op")
			b.ReportMetric(float64(target.lists)/float64(b.N), "ReadDir/op")
		})
	}
}
