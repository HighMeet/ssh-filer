package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"

)

const (
	maxTextRead = 512 * 1024
	maxTextSave = 4 * 1024 * 1024
)

// ---------- 文本预览 / 编辑 / tail ----------

func handleTextRead(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	sess, err := getSession(q.Get("sid"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	p := sess.resolve(q.Get("path"))
	fi, err := sess.files().Stat(p)
	if err != nil {
		writeErr(w, http.StatusNotFound, "文件不存在："+err.Error())
		return
	}
	if fi.IsDir() {
		writeErr(w, http.StatusBadRequest, "目录不能作为文本打开")
		return
	}
	f, err := sess.files().Open(p)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "打开文件失败："+err.Error())
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxTextRead+1))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取失败："+err.Error())
		return
	}
	truncated := len(data) > maxTextRead
	if truncated {
		data = data[:maxTextRead]
	}
	binary := bytes.IndexByte(data, 0) >= 0
	content := ""
	if !binary {
		content = string(data)
	}
	writeJSON(w, map[string]any{
		"path":      p,
		"size":      fi.Size(),
		"truncated": truncated,
		"binary":    binary,
		"content":   content,
		"perm":      fmt.Sprintf("%o", fi.Mode().Perm()),
		"modTime":   fi.ModTime().Unix(),
	})
}

func handleTextSave(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Sid     string `json:"sid"`
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	sess, err := getSession(req.Sid)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(req.Content) > maxTextSave {
		writeErr(w, http.StatusBadRequest, "内容超过 4MB 限制，无法在线保存")
		return
	}
	if err := requireWrite(sess); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	p := sess.resolve(req.Path)
	var f repoFile
	if sess.isSSH() {
		f, err = protectedOpen(sess.files(), p)
	} else {
		f, err = sess.files().OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "打开目标文件失败："+err.Error())
		return
	}
	n, werr := f.Write([]byte(req.Content))
	cerr := f.Close()
	if werr != nil {
		writeErr(w, http.StatusInternalServerError, "写入失败："+werr.Error())
		return
	}
	if cerr != nil {
		writeErr(w, http.StatusInternalServerError, "关闭文件失败："+cerr.Error())
		return
	}
	writeJSON(w, map[string]any{"ok": true, "path": p, "bytes": n})
}

func handleTail(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	sess, err := getSession(q.Get("sid"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	p := sess.resolve(q.Get("path"))
	lines := 200
	if v, err := strconv.Atoi(q.Get("lines")); err == nil && v > 0 {
		lines = v
	}
	if lines > 2000 {
		lines = 2000
	}
	fi, err := sess.files().Stat(p)
	if err != nil {
		writeErr(w, http.StatusNotFound, "文件不存在："+err.Error())
		return
	}
	if fi.IsDir() {
		writeErr(w, http.StatusBadRequest, "目录不能 tail")
		return
	}
	f, err := sess.files().Open(p)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "打开文件失败："+err.Error())
		return
	}
	defer f.Close()
	const window = 256 * 1024
	size := fi.Size()
	start := size - window
	if start < 0 {
		start = 0
	}
	if start > 0 {
		if _, err := f.Seek(start, io.SeekStart); err != nil {
			writeErr(w, http.StatusInternalServerError, "定位失败："+err.Error())
			return
		}
	}
	data, err := io.ReadAll(io.LimitReader(f, window))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取失败："+err.Error())
		return
	}
	trimmed := strings.TrimRight(string(data), "\n")
	all := strings.Split(trimmed, "\n")
	if len(all) > lines {
		all = all[len(all)-lines:]
	}
	content := strings.Join(all, "\n")
	if content != "" {
		content += "\n"
	}
	writeJSON(w, map[string]any{"path": p, "size": size, "content": content, "lines": len(all)})
}

// ---------- 新建文件 / 权限 ----------

func handleTouch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Sid  string `json:"sid"`
		Dir  string `json:"dir"`
		Name string `json:"name"`
	}
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	sess, err := getSession(req.Sid)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := requireWrite(sess); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || strings.ContainsAny(name, "/\x00") || name == "." || name == ".." {
		writeErr(w, http.StatusBadRequest, "文件名不合法")
		return
	}
	dir := sess.resolve(req.Dir)
	p := path.Join(dir, name)
	if _, err := sess.files().Lstat(p); err == nil {
		writeErr(w, http.StatusBadRequest, "同名文件或目录已存在："+name)
		return
	}
	f, err := sess.files().OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "创建文件失败："+err.Error())
		return
	}
	_ = f.Close()
	writeJSON(w, map[string]any{"ok": true, "path": p})
}

func handleChmod(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Sid  string `json:"sid"`
		Path string `json:"path"`
		Mode string `json:"mode"`
	}
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	sess, err := getSession(req.Sid)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := requireWrite(sess); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ms := strings.TrimSpace(req.Mode)
	ms = strings.TrimPrefix(ms, "0o")
	ms = strings.TrimPrefix(ms, "0O")
	v, err := strconv.ParseUint(ms, 8, 32)
	if err != nil || v > 0o7777 {
		writeErr(w, http.StatusBadRequest, "权限格式不合法，请输入八进制如 644、755")
		return
	}
	p := sess.resolve(req.Path)
	if err := sess.files().Chmod(p, os.FileMode(v)); err != nil {
		writeErr(w, http.StatusBadRequest, "修改权限失败："+err.Error())
		return
	}
	writeJSON(w, map[string]any{"ok": true, "path": p, "perm": fmt.Sprintf("%o", v)})
}

// ---------- 压缩 / 解压 ----------

func handleCompress(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Sid    string   `json:"sid"`
		Paths  []string `json:"paths"`
		Dst    string   `json:"dst"`
		Format string   `json:"format"`
	}
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	sess, err := getSession(req.Sid)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if !sess.isSSH() {
		writeErr(w, http.StatusBadRequest, "该文件仓库类型暂不支持在线压缩，请先下载后处理")
		return
	}
	if err := requireWrite(sess); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(req.Paths) == 0 {
		writeErr(w, http.StatusBadRequest, "未选择要压缩的项目")
		return
	}
	dst := sess.resolve(req.Dst)
	if dst == "/" || path.Dir(dst) == dst {
		writeErr(w, http.StatusBadRequest, "压缩包路径不合法")
		return
	}
	format := strings.ToLower(req.Format)
	if format == "" {
		switch {
		case strings.HasSuffix(strings.ToLower(dst), ".tar.gz"), strings.HasSuffix(strings.ToLower(dst), ".tgz"):
			format = "tar.gz"
		default:
			format = "zip"
		}
	}
	if format != "zip" && format != "tar.gz" {
		writeErr(w, http.StatusBadRequest, "不支持的压缩格式")
		return
	}
	af, err := protectedOpen(sess.files(), dst)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "创建压缩包失败："+err.Error())
		return
	}
	count := 0
	var packErr error
	if format == "tar.gz" {
		gw := gzip.NewWriter(af)
		tw := tar.NewWriter(gw)
		for _, raw := range req.Paths {
			p := sess.resolve(raw)
			if err := addTarPath(tw, sess.files(), p, path.Base(p), &count); err != nil {
				packErr = err
				break
			}
		}
		if packErr == nil {
			packErr = tw.Close()
		} else {
			_ = tw.Close()
		}
		if packErr == nil {
			packErr = gw.Close()
		} else {
			_ = gw.Close()
		}
	} else {
		zw := zip.NewWriter(af)
		for _, raw := range req.Paths {
			p := sess.resolve(raw)
			if err := addZipPath(zw, sess.files(), p, path.Base(p), &count); err != nil {
				packErr = err
				break
			}
		}
		if packErr == nil {
			packErr = zw.Close()
		} else {
			_ = zw.Close()
		}
	}
	closeErr := af.Close()
	if packErr != nil || closeErr != nil {
		_ = sess.files().Remove(dst)
		msg := "压缩失败"
		if packErr != nil {
			msg += "：" + packErr.Error()
		} else {
			msg += "：" + closeErr.Error()
		}
		writeErr(w, http.StatusInternalServerError, msg)
		return
	}
	fi, _ := sess.files().Stat(dst)
	var size int64
	if fi != nil {
		size = fi.Size()
	}
	writeJSON(w, map[string]any{"ok": true, "path": dst, "files": count, "bytes": size})
}

func addZipPath(zw *zip.Writer, c repoFS, p, rel string, count *int) error {
	fi, err := c.Stat(p)
	if err != nil {
		return err
	}
	if fi.IsDir() {
		hdr := &zip.FileHeader{Name: rel + "/", Method: zip.Store}
		hdr.SetMode(fi.Mode() | os.ModeDir)
		hdr.Modified = fi.ModTime()
		if _, err := zw.CreateHeader(hdr); err != nil {
			return err
		}
		entries, err := c.ReadDir(p)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := addZipPath(zw, c, path.Join(p, e.Name()), path.Join(rel, e.Name()), count); err != nil {
				return err
			}
		}
		return nil
	}
	if !fi.Mode().IsRegular() {
		return nil
	}
	f, err := c.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	hdr := &zip.FileHeader{Name: rel, Method: zip.Deflate}
	hdr.SetMode(fi.Mode())
	hdr.Modified = fi.ModTime()
	wr, err := zw.CreateHeader(hdr)
	if err != nil {
		return err
	}
	if _, err := io.Copy(wr, f); err != nil {
		return err
	}
	*count = *count + 1
	return nil
}

func addTarPath(tw *tar.Writer, c repoFS, p, rel string, count *int) error {
	fi, err := c.Stat(p)
	if err != nil {
		return err
	}
	if fi.IsDir() {
		if err := tw.WriteHeader(&tar.Header{Name: rel + "/", Typeflag: tar.TypeDir, Mode: int64(fi.Mode().Perm()), ModTime: fi.ModTime()}); err != nil {
			return err
		}
		entries, err := c.ReadDir(p)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := addTarPath(tw, c, path.Join(p, e.Name()), path.Join(rel, e.Name()), count); err != nil {
				return err
			}
		}
		return nil
	}
	if !fi.Mode().IsRegular() {
		return nil
	}
	f, err := c.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := tw.WriteHeader(&tar.Header{Name: rel, Typeflag: tar.TypeReg, Mode: int64(fi.Mode().Perm()), Size: fi.Size(), ModTime: fi.ModTime()}); err != nil {
		return err
	}
	if _, err := io.Copy(tw, f); err != nil {
		return err
	}
	*count = *count + 1
	return nil
}

func safeJoin(dstDir, name string) (string, bool) {
	name = strings.ReplaceAll(name, "\\", "/")
	clean := path.Clean("/" + name)
	if clean == "/" {
		return "", false
	}
	target := path.Join(dstDir, strings.TrimPrefix(clean, "/"))
	if dstDir == "/" {
		return target, true
	}
	if !strings.HasPrefix(target, dstDir+"/") {
		return "", false
	}
	return target, true
}

func handleExtract(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Sid    string `json:"sid"`
		Path   string `json:"path"`
		DstDir string `json:"dstDir"`
	}
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	sess, err := getSession(req.Sid)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if !sess.isSSH() {
		writeErr(w, http.StatusBadRequest, "该文件仓库类型暂不支持在线解压，请先下载后处理")
		return
	}
	if err := requireWrite(sess); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	p := sess.resolve(req.Path)
	fi, err := sess.files().Stat(p)
	if err != nil {
		writeErr(w, http.StatusNotFound, "压缩包不存在："+err.Error())
		return
	}
	if fi.IsDir() {
		writeErr(w, http.StatusBadRequest, "目录不能解压")
		return
	}
	lower := strings.ToLower(path.Base(p))
	dst := strings.TrimSpace(req.DstDir)
	if dst == "" {
		base := path.Base(p)
		switch {
		case strings.HasSuffix(lower, ".tar.gz"):
			base = strings.TrimSuffix(base, base[len(base)-7:])
		case strings.HasSuffix(lower, ".zip"):
			base = strings.TrimSuffix(base, base[len(base)-4:])
		case strings.HasSuffix(lower, ".tgz"):
			base = strings.TrimSuffix(base, base[len(base)-4:])
		case strings.HasSuffix(lower, ".tar"):
			base = strings.TrimSuffix(base, base[len(base)-4:])
		}
		if base == "" || base == "." {
			base = "extract"
		}
		dst = path.Join(path.Dir(p), base)
	} else {
		dst = sess.resolve(dst)
	}
	if err := sess.files().MkdirAll(dst); err != nil {
		writeErr(w, http.StatusInternalServerError, "创建目标目录失败："+err.Error())
		return
	}
	var count int
	switch {
	case strings.HasSuffix(lower, ".zip"):
		count, err = extractZipRemote(sess.files(), p, dst)
	case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"):
		count, err = extractTarRemote(sess.files(), p, dst, true)
	case strings.HasSuffix(lower, ".tar"):
		count, err = extractTarRemote(sess.files(), p, dst, false)
	default:
		writeErr(w, http.StatusBadRequest, "仅支持解压 zip / tar / tar.gz / tgz")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "解压失败："+err.Error())
		return
	}
	writeJSON(w, map[string]any{"ok": true, "path": dst, "files": count})
}

func extractZipRemote(c repoFS, archive, dst string) (int, error) {
	tmp, err := os.CreateTemp("", "filebridge-extract-*.zip")
	if err != nil {
		return 0, err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	rf, err := c.Open(archive)
	if err != nil {
		tmp.Close()
		return 0, err
	}
	_, cpErr := io.Copy(tmp, rf)
	rf.Close()
	cerr := tmp.Close()
	if cpErr != nil {
		return 0, cpErr
	}
	if cerr != nil {
		return 0, cerr
	}
	zr, err := zip.OpenReader(tmpPath)
	if err != nil {
		return 0, err
	}
	defer zr.Close()
	count := 0
	for _, f := range zr.File {
		target, ok := safeJoin(dst, f.Name)
		if !ok {
			continue
		}
		if f.FileInfo().IsDir() {
			if err := c.MkdirAll(target); err != nil {
				return count, err
			}
			continue
		}
		if err := c.MkdirAll(path.Dir(target)); err != nil {
			return count, err
		}
		rc, err := f.Open()
		if err != nil {
			return count, err
		}
		wf, err := protectedOpen(c, target)
		if err != nil {
			rc.Close()
			return count, err
		}
		_, werr := io.Copy(wf, rc)
		rc.Close()
		if werr != nil {
			wf.Close()
			return count, werr
		}
		if err := wf.Close(); err != nil {
			return count, err
		}
		_ = c.Chmod(target, f.Mode().Perm())
		count++
	}
	return count, nil
}

func extractTarRemote(c repoFS, archive, dst string, gz bool) (int, error) {
	rf, err := c.Open(archive)
	if err != nil {
		return 0, err
	}
	defer rf.Close()
	var reader io.Reader = rf
	if gz {
		gr, err := gzip.NewReader(rf)
		if err != nil {
			return 0, err
		}
		defer gr.Close()
		reader = gr
	}
	tr := tar.NewReader(reader)
	count := 0
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return count, err
		}
		target, ok := safeJoin(dst, hdr.Name)
		if !ok {
			continue
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := c.MkdirAll(target); err != nil {
				return count, err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := c.MkdirAll(path.Dir(target)); err != nil {
				return count, err
			}
			wf, err := protectedOpen(c, target)
			if err != nil {
				return count, err
			}
			_, cerr := io.Copy(wf, tr)
			closeErr := wf.Close()
			if cerr != nil {
				return count, cerr
			}
			if closeErr != nil {
				return count, closeErr
			}
			_ = c.Chmod(target, os.FileMode(hdr.Mode).Perm())
			count++
		}
	}
	return count, nil
}

// ---------- 目录大小统计 ----------

func handleDu(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Sid   string   `json:"sid"`
		Paths []string `json:"paths"`
	}
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	sess, err := getSession(req.Sid)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(req.Paths) == 0 {
		writeErr(w, http.StatusBadRequest, "未选择要统计的项目")
		return
	}
	const maxEntries = 200000
	files, dirs := 0, 0
	var total int64
	truncated := false
	stack := make([]string, 0, len(req.Paths))
	for _, raw := range req.Paths {
		stack = append(stack, sess.resolve(raw))
	}
	for len(stack) > 0 {
		if files+dirs >= maxEntries {
			truncated = true
			break
		}
		p := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		fi, err := sess.files().Lstat(p)
		if err != nil {
			continue
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			files++
			dirs += 0
			continue
		}
		if fi.IsDir() {
			dirs++
			entries, err := sess.files().ReadDir(p)
			if err != nil {
				continue
			}
			for _, e := range entries {
				cp := path.Join(p, e.Name())
				if e.IsDir() {
					stack = append(stack, cp)
				} else {
					files++
					total += e.Size()
				}
			}
			continue
		}
		files++
		total += fi.Size()
	}
	writeJSON(w, map[string]any{"files": files, "dirs": dirs, "bytes": total, "truncated": truncated})
}

// ---------- 路径补全 ----------

func handleComplete(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	sess, err := getSession(q.Get("sid"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	raw := strings.TrimSpace(q.Get("path"))
	var dir, prefix string
	if raw == "" {
		dir = sess.Home
	} else if strings.HasSuffix(raw, "/") {
		dir = sess.resolve(raw)
	} else {
		dir = sess.resolve(path.Dir(raw))
		prefix = path.Base(raw)
	}
	entries, err := sess.files().ReadDir(dir)
	if err != nil {
		writeJSON(w, map[string]any{"suggestions": []string{}})
		return
	}
	lowPrefix := strings.ToLower(prefix)
	out := []string{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if lowPrefix != "" && !strings.HasPrefix(strings.ToLower(e.Name()), lowPrefix) {
			continue
		}
		out = append(out, path.Join(dir, e.Name()))
		if len(out) >= 50 {
			break
		}
	}
	writeJSON(w, map[string]any{"suggestions": out})
}
