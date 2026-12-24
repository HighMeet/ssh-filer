package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"

	"github.com/pkg/sftp"
)

// parseRange 解析单段 Range 头（支持 bytes=start-end、bytes=start-、bytes=-suffix）。
func parseRange(h string, size int64) (int64, int64, bool) {
	if !strings.HasPrefix(h, "bytes=") {
		return 0, 0, false
	}
	spec := strings.TrimSpace(strings.TrimPrefix(h, "bytes="))
	if idx := strings.Index(spec, ","); idx >= 0 {
		spec = spec[:idx]
	}
	parts := strings.SplitN(spec, "-", 2)
	if len(parts) != 2 {
		return 0, 0, false
	}
	if parts[0] == "" {
		n, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || n <= 0 {
			return 0, 0, false
		}
		if n > size {
			n = size
		}
		return size - n, size - 1, true
	}
	start, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || start < 0 || start >= size {
		return 0, 0, false
	}
	end := size - 1
	if parts[1] != "" {
		end, err = strconv.ParseInt(parts[1], 10, 64)
		if err != nil || end < start {
			return 0, 0, false
		}
		if end >= size {
			end = size - 1
		}
	}
	return start, end, true
}

func handleDownload(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	sess, err := getSession(q.Get("sid"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	p := sess.resolve(q.Get("path"))
	fi, err := sess.sftpClient.Stat(p)
	if err != nil {
		writeErr(w, http.StatusNotFound, "文件不存在："+err.Error())
		return
	}
	limit := parseLimitBps(q.Get("limitKbps"))

	// 目录：流式打包下载（zip / tar.gz）
	if fi.IsDir() {
		format := q.Get("format")
		if format == "" {
			format = "zip"
		}
		base := path.Base(p)
		if base == "." || base == "/" || base == "" {
			base = "archive"
		}
		var filename, ctype string
		switch format {
		case "zip":
			filename, ctype = base+".zip", "application/zip"
		case "tar.gz":
			filename, ctype = base+".tar.gz", "application/gzip"
		default:
			writeErr(w, http.StatusBadRequest, "不支持的打包格式，仅支持 zip 或 tar.gz")
			return
		}
		if cd := mime.FormatMediaType("attachment", map[string]string{"filename": filename}); cd != "" {
			w.Header().Set("Content-Disposition", cd)
		}
		w.Header().Set("Content-Type", ctype)
		w.Header().Set("Cache-Control", "no-store")
		var out io.Writer = w
		if rl := newRateLimiter(limit); rl != nil {
			out = &throttledWriter{w: w, rl: rl}
		}
		var serr error
		if format == "tar.gz" {
			serr = streamTarGz(out, sess.sftpClient, p, base)
		} else {
			serr = streamZip(out, sess.sftpClient, p, base)
		}
		if serr != nil {
			log.Printf("目录打包下载中断 %s: %v", p, serr)
		}
		return
	}

	// 文件：支持 Range 断点续传
	f, err := sess.sftpClient.Open(p)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "打开文件失败："+err.Error())
		return
	}
	defer f.Close()
	size := fi.Size()
	start, end := int64(0), size-1
	status := http.StatusOK
	if rh := r.Header.Get("Range"); rh != "" {
		if s, e, ok := parseRange(rh, size); ok {
			start, end = s, e
			status = http.StatusPartialContent
		} else if size > 0 {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", size))
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
	}
	if start > 0 {
		if _, err := f.Seek(start, io.SeekStart); err != nil {
			writeErr(w, http.StatusInternalServerError, "定位文件失败："+err.Error())
			return
		}
	}
	length := int64(0)
	if end >= start {
		length = end - start + 1
	}
	if cd := mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(p)}); cd != "" {
		w.Header().Set("Content-Disposition", cd)
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
	if status == http.StatusPartialContent {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, size))
	}
	w.WriteHeader(status)
	if r.Method == http.MethodHead || length == 0 {
		return
	}
	if err := copyWithLimit(w, io.LimitReader(f, length), limit); err != nil {
		log.Printf("下载中断 %s: %v", p, err)
	}
}

func streamZip(w io.Writer, c *sftp.Client, root, base string) error {
	zw := zip.NewWriter(w)
	var walk func(dir, rel string) error
	walk = func(dir, rel string) error {
		entries, err := c.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, e := range entries {
			cp := path.Join(dir, e.Name())
			cr := path.Join(rel, e.Name())
			mode := e.Mode()
			mt := e.ModTime()
			if mode&os.ModeSymlink != 0 {
				st, err := c.Stat(cp)
				if err != nil || st.IsDir() {
					continue
				}
				mode = st.Mode()
				mt = st.ModTime()
			}
			if mode.IsDir() {
				hdr := &zip.FileHeader{Name: cr + "/", Method: zip.Store}
				hdr.SetMode(mode | os.ModeDir)
				hdr.Modified = mt
				if _, err := zw.CreateHeader(hdr); err != nil {
					return err
				}
				if err := walk(cp, cr); err != nil {
					return err
				}
				continue
			}
			if !mode.IsRegular() {
				continue
			}
			f, err := c.Open(cp)
			if err != nil {
				return err
			}
			hdr := &zip.FileHeader{Name: cr, Method: zip.Deflate}
			hdr.SetMode(mode)
			hdr.Modified = mt
			wr, err := zw.CreateHeader(hdr)
			if err != nil {
				f.Close()
				return err
			}
			_, cerr := io.Copy(wr, f)
			f.Close()
			if cerr != nil {
				return cerr
			}
		}
		return nil
	}
	if err := walk(root, base); err != nil {
		_ = zw.Close()
		return err
	}
	return zw.Close()
}

func streamTarGz(w io.Writer, c *sftp.Client, root, base string) error {
	gw := gzip.NewWriter(w)
	tw := tar.NewWriter(gw)
	var walk func(dir, rel string) error
	walk = func(dir, rel string) error {
		entries, err := c.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, e := range entries {
			cp := path.Join(dir, e.Name())
			cr := path.Join(rel, e.Name())
			mode := e.Mode()
			mt := e.ModTime()
			if mode&os.ModeSymlink != 0 {
				st, err := c.Stat(cp)
				if err != nil || st.IsDir() {
					continue
				}
				mode = st.Mode()
				mt = st.ModTime()
			}
			if mode.IsDir() {
				if err := tw.WriteHeader(&tar.Header{
					Name:     cr + "/",
					Typeflag: tar.TypeDir,
					Mode:     int64(mode.Perm()),
					ModTime:  mt,
				}); err != nil {
					return err
				}
				if err := walk(cp, cr); err != nil {
					return err
				}
				continue
			}
			if !mode.IsRegular() {
				continue
			}
			f, err := c.Open(cp)
			if err != nil {
				return err
			}
			if err := tw.WriteHeader(&tar.Header{
				Name:     cr,
				Typeflag: tar.TypeReg,
				Mode:     int64(mode.Perm()),
				Size:     e.Size(),
				ModTime:  mt,
			}); err != nil {
				f.Close()
				return err
			}
			_, cerr := io.Copy(tw, f)
			f.Close()
			if cerr != nil {
				return cerr
			}
		}
		return nil
	}
	if err := walk(root, base); err != nil {
		_ = tw.Close()
		_ = gw.Close()
		return err
	}
	if err := tw.Close(); err != nil {
		_ = gw.Close()
		return err
	}
	return gw.Close()
}

var errUnsupportedArchive = errors.New("不支持的压缩格式")
