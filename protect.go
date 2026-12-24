package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"fmt"
	"github.com/pkg/sftp"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"
	"time"
)

const vaultName = ".filebridge-protect"

func vault(c *sftp.Client) (string, error) {
	h, e := c.Getwd()
	if e != nil {
		return "", e
	}
	v := path.Join(h, vaultName)
	i, e := c.Lstat(v)
	if os.IsNotExist(e) {
		if e = c.Mkdir(v); e == nil {
			e = c.Chmod(v, 0700)
		}
		return v, e
	}
	if e == nil && (!i.IsDir() || i.Mode().Perm()&0077 != 0) {
		return v, fmt.Errorf("保护目录不安全")
	}
	return v, e
}
func exclusive(c *sftp.Client, p string, r io.Reader) error {
	f, e := c.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if e != nil {
		return e
	}
	_, e = io.Copy(f, r)
	if x := f.Close(); e == nil {
		e = x
	}
	if e != nil {
		c.Remove(p)
	}
	return e
}
func preserve(c *sftp.Client, p string, trash bool) error {
	p = path.Clean(p)
	if !path.IsAbs(p) || p == "/" || strings.Contains(p+"/", "/"+vaultName+"/") {
		return fmt.Errorf("禁止操作保护路径")
	}
	i, e := c.Lstat(p)
	if !trash && os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	v, e := vault(c)
	if e != nil {
		return e
	}
	if strings.HasPrefix(v, p+"/") {
		return fmt.Errorf("不能移动保护目录的上级")
	}
	kind := "版本"
	if trash {
		kind = "回收"
	}
	b := path.Join(v, kind+time.Now().Format("20060102-150405-")+randomID())
	if trash {
		e = c.Rename(p, b)
	} else {
		if !i.Mode().IsRegular() {
			return fmt.Errorf("拒绝覆盖非普通文件 %s", p)
		}
		r, x := c.Open(p)
		if x != nil {
			return x
		}
		defer r.Close()
		e = exclusive(c, b, r)
		if e == nil {
			e = c.Chmod(b, i.Mode().Perm())
		}
	}
	if e != nil {
		return e
	}
	e = exclusive(c, b+".meta", strings.NewReader(p))
	if e != nil && trash {
		if x := c.Rename(b, p); x != nil {
			return fmt.Errorf("回滚失败，数据位于 %s", b)
		}
	}
	return e
}
func protectedOpen(c *sftp.Client, p string) (*sftp.File, error) {
	if e := preserve(c, p, false); e != nil {
		return nil, e
	}
	return c.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
}

type protectRequest struct {
	TransferRequest
	Sid, Action, ID, Path, Dir string
	Names                      []string
}

func registerProtect(mux *http.ServeMux) {
	mux.HandleFunc("/api/protect", func(w http.ResponseWriter, r *http.Request) {
		var q protectRequest
		if r.Method != "POST" || decodeBody(r, &q) != nil {
			writeErr(w, 400, "请求无效")
			return
		}
		out, e := protectAction(q)
		if e != nil {
			writeErr(w, 400, e.Error())
			return
		}
		writeJSON(w, out)
	})
}
func protectAction(q protectRequest) (any, error) {
	if q.Action == "check" {
		return previewTransfer(q.TransferRequest)
	}
	s, e := getSession(q.Sid)
	if e != nil {
		return nil, e
	}
	c := s.sftpClient
	switch q.Action {
	case "trash":
		n := 0
		errs := []string{}
		for _, raw := range q.Paths {
			p := s.resolve(raw)
			if p == s.Home || raw == "" {
				errs = append(errs, "禁止删除主目录")
				continue
			}
			if e := preserve(c, p, true); e != nil {
				errs = append(errs, e.Error())
			} else {
				n++
			}
		}
		return map[string]any{"deleted": n, "errors": errs}, nil
	case "archive", "extract":
		return browseArchive(c, s.resolve(q.Path), s.resolve(q.Dir), q)
	case "list", "restore":
	default:
		return nil, fmt.Errorf("未知操作")
	}
	v, e := vault(c)
	if e != nil {
		return nil, e
	}
	ls, e := c.ReadDir(v)
	if e != nil {
		return nil, e
	}
	items := map[string]string{}
	for _, i := range ls {
		if !i.Mode().IsRegular() || !strings.HasSuffix(i.Name(), ".meta") {
			continue
		}
		id := strings.TrimSuffix(i.Name(), ".meta")
		b := path.Join(v, id)
		f, e := c.Open(b + ".meta")
		if e != nil {
			return nil, e
		}
		data, e := io.ReadAll(io.LimitReader(f, 8193))
		f.Close()
		p := string(data)
		if e != nil || len(data) > 8192 || !path.IsAbs(p) || path.Clean(p) != p || p == "/" || strings.Contains(p+"/", "/"+vaultName+"/") {
			continue
		}
		items[id] = p
		if q.Action == "restore" && id == q.ID && id != "" {
			if _, x := c.Lstat(p); x == nil {
				if strings.HasPrefix(id, "回收") {
					return nil, fmt.Errorf("原路径已存在")
				}
				if e = preserve(c, p, false); e != nil {
					return nil, e
				}
				e = c.PosixRename(b, p)
			} else if os.IsNotExist(x) {
				e = c.Rename(b, p)
			} else {
				return nil, x
			}
			if e == nil {
				e = c.Remove(b + ".meta")
			}
			return true, e
		}
	}
	if q.Action == "restore" {
		return nil, fmt.Errorf("记录不存在")
	}
	return items, nil
}
func previewTransfer(q TransferRequest) (any, error) {
	a, e := getSession(q.SrcSid)
	if e != nil {
		return nil, e
	}
	b, e := getSession(q.DstSid)
	if e != nil {
		return nil, e
	}
	d := b.resolve(q.DstDir)
	c := b.sftpClient
	p := planner{preview: true, src: a.sftpClient, dst: c, dstDir: d, conflict: q.Conflict, incremental: q.Incremental, mirror: q.Mirror || q.MirrorContents, expected: map[string]bool{}, excludes: q.Excludes}
	if p.mirror || p.conflict == "" {
		p.conflict = "overwrite"
	}
	if len(q.PresetFiles) > 0 {
		for _, f := range q.PresetFiles {
			p.ops = append(p.ops, planOp{kind: opFile, src: f.Src, dst: f.Dst, size: f.Size})
		}
	} else if q.MirrorContents && len(q.Paths) == 1 {
		root := a.resolve(q.Paths[0])
		ls, e := p.src.ReadDir(root)
		if e != nil {
			return nil, e
		}
		p.rootPairs = []rootPair{{src: root, dst: d}}
		for _, i := range ls {
			p.addSource(path.Join(root, i.Name()))
		}
	} else {
		for _, x := range q.Paths {
			p.addSource(a.resolve(x))
		}
	}
	if len(p.errs) > 0 {
		return nil, fmt.Errorf("%s", strings.Join(p.errs, "\n"))
	}
	var need int64
	lines := []string{}
	i, e := c.Stat(d)
	if e != nil {
		return nil, e
	}
	if !i.IsDir() || i.Mode().Perm()&0222 == 0 {
		return nil, fmt.Errorf("目标目录不可写")
	}
	for _, o := range p.ops {
		if o.kind != opFile {
			continue
		}
		need += o.size
		if f, x := c.Lstat(o.dst); x == nil {
			need += f.Size()
			lines = append(lines, "覆盖并备份："+o.dst)
		} else if !os.IsNotExist(x) {
			return nil, x
		}
		if q.Move {
			lines = append(lines, "移动后删除源文件："+o.src)
		}
	}
	var walk func(string) error
	walk = func(dir string) error {
		ls, e := c.ReadDir(dir)
		if os.IsNotExist(e) {
			return nil
		}
		if e != nil {
			return e
		}
		for _, f := range ls {
			if f.Name() == vaultName {
				continue
			}
			x := path.Join(dir, f.Name())
			if !p.expected[x] {
				lines = append(lines, "镜像回收（含子项）："+x)
			} else if f.IsDir() {
				if e := walk(x); e != nil {
					return e
				}
			}
		}
		return nil
	}
	if p.mirror {
		for _, r := range p.rootPairs {
			if e := walk(r.dst); e != nil {
				return nil, e
			}
		}
	}
	free := "未知"
	if st, x := c.StatVFS(d); x == nil {
		n := st.Bavail * st.Frsize
		if n < uint64(need) {
			return nil, fmt.Errorf("目标空间不足")
		}
		free = humanBytes(int64(n))
	}
	return fmt.Sprintf("目标 %s 权限 %o（仅模式位）\n预计需要 %s，可用 %s\n冲突策略 %s，跳过 %d，改名 %d，增量未变 %d，排除 %d\n%s", d, i.Mode().Perm(), humanBytes(need), free, p.conflict, p.skipped, p.renamed, p.unchanged, p.excluded, strings.Join(lines, "\n")), nil
}
func safeMember(n string) bool {
	return fs.ValidPath(n) && n != "." && !strings.ContainsAny(n, "\\:\x00") && !strings.Contains("/"+n+"/", "/"+vaultName+"/")
}
func browseArchive(c *sftp.Client, src, d string, q protectRequest) (any, error) {
	f, e := c.Open(src)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	i, e := f.Stat()
	if e != nil {
		return nil, e
	}
	if !i.Mode().IsRegular() || i.Size() > 128<<20 {
		return nil, fmt.Errorf("仅支持 128 MiB 内普通压缩包")
	}
	want := map[string]bool{}
	if q.Action == "extract" {
		for _, n := range q.Names {
			want[n] = true
		}
		if len(want) == 0 {
			return nil, fmt.Errorf("未选择文件")
		}
		d, e = c.RealPath(d)
		if e != nil {
			return nil, e
		}
	}
	names := []string{}
	seen := map[string]bool{}
	var total int64
	visit := func(n string, size int64, r io.Reader) error {
		if !safeMember(n) || seen[n] {
			return nil
		}
		if len(names) >= 5000 || size < 0 || size > (256<<20)-total {
			return fmt.Errorf("解压超限")
		}
		total += size
		seen[n] = true
		names = append(names, n)
		if !want[n] {
			return nil
		}
		dir := d
		parts := strings.Split(n, "/")
		for _, part := range parts[:len(parts)-1] {
			dir = path.Join(dir, part)
			i, e := c.Lstat(dir)
			if os.IsNotExist(e) {
				if e = c.Mkdir(dir); e != nil {
					return e
				}
			} else if e != nil || !i.IsDir() {
				return fmt.Errorf("不安全目录 %s", dir)
			}
		}
		delete(want, n)
		return exclusive(c, path.Join(d, n), io.LimitReader(r, size+1))
	}
	low := strings.ToLower(src)
	switch {
	case strings.HasSuffix(low, ".zip"):
		z, e := zip.NewReader(f, i.Size())
		if e != nil {
			return nil, e
		}
		for _, m := range z.File {
			if !m.Mode().IsRegular() {
				continue
			}
			r, e := m.Open()
			if e != nil {
				return nil, e
			}
			e = visit(m.Name, int64(m.UncompressedSize64), r)
			r.Close()
			if e != nil {
				return nil, e
			}
		}
	case strings.HasSuffix(low, ".tar.gz"), strings.HasSuffix(low, ".tgz"):
		g, e := gzip.NewReader(f)
		if e != nil {
			return nil, e
		}
		defer g.Close()
		t := tar.NewReader(io.LimitReader(g, 300<<20))
		for {
			h, e := t.Next()
			if e == io.EOF {
				break
			}
			if e != nil {
				return nil, e
			}
			if h.Typeflag == tar.TypeReg {
				if e = visit(h.Name, h.Size, t); e != nil {
					return nil, e
				}
			}
		}
	default:
		return nil, fmt.Errorf("请选择 zip 或 tar.gz")
	}
	if len(want) > 0 {
		return nil, fmt.Errorf("所选文件不存在或不安全")
	}
	return names, nil
}
