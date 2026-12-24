package main

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ---------- 通用文件信息 ----------

type repoFileInfo struct {
	name string
	size int64
	mode os.FileMode
	mod  time.Time
}

func (i repoFileInfo) Name() string       { return i.name }
func (i repoFileInfo) Size() int64        { return i.size }
func (i repoFileInfo) Mode() os.FileMode  { return i.mode }
func (i repoFileInfo) ModTime() time.Time { return i.mod }
func (i repoFileInfo) IsDir() bool        { return i.mode.IsDir() }
func (i repoFileInfo) Sys() any           { return nil }

func repoNotExist(p string) error {
	return &os.PathError{Op: "stat", Path: p, Err: os.ErrNotExist}
}

func repoDirInfo(name string, mod time.Time) repoFileInfo {
	if mod.IsZero() {
		mod = time.Unix(0, 0)
	}
	return repoFileInfo{name: name, mode: os.ModeDir | 0o755, mod: mod}
}

func repoFileInfoOf(name string, size int64, mod time.Time, dir bool) repoFileInfo {
	if dir {
		return repoDirInfo(name, mod)
	}
	if mod.IsZero() {
		mod = time.Unix(0, 0)
	}
	return repoFileInfo{name: name, size: size, mode: 0o644, mod: mod}
}

// ---------- HTTP 文件仓库（只读：目录索引 / 单文件链接） ----------

type remoteFileBase struct {
	rawURL  string
	client  *http.Client
	user    string
	pass    string
	headers map[string]string
}

func newRemoteHTTPClient() *http.Client {
	tr := &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		TLSClientConfig:     &tls.Config{InsecureSkipVerify: false},
		ResponseHeaderTimeout: 20 * time.Second,
		IdleConnTimeout:     60 * time.Second,
	}
	return &http.Client{Transport: tr, Timeout: 0}
}

func (b *remoteFileBase) applyAuth(req *http.Request) {
	if b.user != "" || b.pass != "" {
		req.SetBasicAuth(b.user, b.pass)
	}
	for k, v := range b.headers {
		req.Header.Set(k, v)
	}
}

func (b *remoteFileBase) newReq(method, u string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequest(method, u, body)
	if err != nil {
		return nil, err
	}
	b.applyAuth(req)
	return req, nil
}

type httpRepoFS struct {
	*remoteFileBase
	base       *url.URL
	rootPath   string // 目录仓库的根路径（带末尾 /）
	singleFile bool
	fileName   string
	fileURL    string
}

func normalizeRepoRootPath(p string) string {
	if p == "" {
		return "/"
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	p = path.Clean(p)
	if !strings.HasSuffix(p, "/") {
		p += "/"
	}
	return p
}

func newHTTPRepoFS(rawURL, user, pass string) (*httpRepoFS, error) {
	raw := strings.TrimSpace(rawURL)
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, errors.New("URL 格式不正确，需以 http:// 或 https:// 开头")
	}
	if u.Host == "" {
		return nil, errors.New("URL 缺少主机名")
	}
	f := &httpRepoFS{
		remoteFileBase: &remoteFileBase{rawURL: raw, client: newRemoteHTTPClient(), user: user, pass: pass},
		base:           u,
	}
	// 先尝试按目录索引读取；若不像目录则按单文件链接处理
	f.singleFile = !strings.HasSuffix(u.Path, "/")
	if f.singleFile {
		// GET 前几 KB 判断是否目录索引页面
		req, rerr := f.newReq(http.MethodGet, u.String(), nil)
		if rerr != nil {
			return nil, rerr
		}
		req.Header.Set("Range", "bytes=0-65535")
		resp, rerr := f.client.Do(req)
		if rerr != nil {
			return nil, fmt.Errorf("无法访问 URL：%w", rerr)
		}
		ct := strings.ToLower(resp.Header.Get("Content-Type"))
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 128<<10))
		resp.Body.Close()
		if resp.StatusCode >= 400 {
			return nil, fmt.Errorf("URL 返回 HTTP %d", resp.StatusCode)
		}
		if strings.Contains(ct, "text/html") && looksLikeDirListing(body) {
			f.singleFile = false
		} else if resp.StatusCode == http.StatusPartialContent || strings.Contains(ct, "text/") || !strings.HasPrefix(ct, "text/html") {
			f.singleFile = true
		} else if strings.Contains(ct, "text/html") && !looksLikeDirListing(body) {
			// HTML 页面也可作为文件下载
			f.singleFile = true
		}
	}
	if f.singleFile {
		f.fileName = path.Base(u.Path)
		if f.fileName == "" || f.fileName == "/" || f.fileName == "." {
			f.fileName = "index"
		}
		f.fileURL = u.String()
		f.rootPath = "/"
	} else {
		f.base.RawQuery = ""
		f.base.Fragment = ""
		f.rootPath = normalizeRepoRootPath(u.Path)
		f.base.Path = f.rootPath
		f.base.RawPath = ""
	}
	return f, nil
}

var hrefRe = regexp.MustCompile(`(?i)<a\s+[^>]*href\s*=\s*["']([^"']+)["']`)
var dirListingHintRe = regexp.MustCompile(`(?i)(index of|directory listing|parent directory|\.\./|autoindex)`)

func looksLikeDirListing(body []byte) bool {
	if !dirListingHintRe.Match(body) && !bytes.Contains(body, []byte("href=")) {
		return false
	}
	s := string(body)
	ms := hrefRe.FindAllStringSubmatch(s, -1)
	for _, m := range ms {
		h := strings.TrimSpace(html.UnescapeString(m[1]))
		if h == "" || strings.HasPrefix(h, "#") || strings.HasPrefix(h, "?") || strings.HasPrefix(h, "javascript:") {
			continue
		}
		return true
	}
	return false
}

func (f *httpRepoFS) Getwd() (string, error)              { return "/", nil }
func (f *httpRepoFS) RealPath(p string) (string, error)  { return cleanRepoPath(p), nil }
func (f *httpRepoFS) Chmod(string, os.FileMode) error    { return errors.New("只读文件仓库不支持修改权限") }
func (f *httpRepoFS) Chtimes(string, time.Time, time.Time) error { return nil }
func (f *httpRepoFS) Mkdir(string) error                 { return errors.New("只读文件仓库不支持创建目录") }
func (f *httpRepoFS) MkdirAll(string) error              { return errors.New("只读文件仓库不支持创建目录") }
func (f *httpRepoFS) Remove(string) error                { return errors.New("只读文件仓库不支持删除") }
func (f *httpRepoFS) RemoveDirectory(string) error       { return errors.New("只读文件仓库不支持删除") }
func (f *httpRepoFS) Rename(string, string) error        { return errors.New("只读文件仓库不支持重命名") }
func (f *httpRepoFS) PosixRename(string, string) error   { return errors.New("只读文件仓库不支持重命名") }

func cleanRepoPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || p == "~" {
		return "/"
	}
	p = strings.ReplaceAll(p, "\\", "/")
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	p = path.Clean(p)
	if p == "." {
		return "/"
	}
	return p
}

func (f *httpRepoFS) urlForPath(p string) string {
	p = cleanRepoPath(p)
	if f.singleFile {
		return f.fileURL
	}
	rel := strings.TrimPrefix(p, "/")
	u := *f.base
	u.Path = path.Join(f.rootPath, rel)
	u.RawPath = ""
	if p == "/" || strings.HasSuffix(u.Path, "/") {
		u.Path = strings.TrimSuffix(path.Clean(u.Path), "/") + "/"
		if u.Path == "" {
			u.Path = "/"
		}
	}
	return u.String()
}

func (f *httpRepoFS) Stat(p string) (os.FileInfo, error) {
	p = cleanRepoPath(p)
	if f.singleFile {
		if p == "/" {
			return repoDirInfo("/", time.Now()), nil
		}
		if p == "/"+f.fileName {
			req, err := f.newReq(http.MethodHead, f.urlForPath(p), nil)
			if err != nil {
				return nil, err
			}
			resp, err := f.client.Do(req)
			if err != nil {
				return nil, err
			}
			resp.Body.Close()
			if resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusNotFound {
				req2, _ := f.newReq(http.MethodGet, f.urlForPath(p), nil)
				req2.Header.Set("Range", "bytes=0-0")
				resp2, err2 := f.client.Do(req2)
				if err2 != nil {
					return nil, err2
				}
				resp2.Body.Close()
				if resp2.StatusCode >= 400 {
					return nil, repoNotExist(p)
				}
				return f.infoFromResponse(path.Base(p), resp2, false), nil
			}
			if resp.StatusCode >= 400 {
				return nil, repoNotExist(p)
			}
			return f.infoFromResponse(path.Base(p), resp, false), nil
		}
		return nil, repoNotExist(p)
	}
	u := f.urlForPath(p)
	// 先尝试目录索引（对目录路径补 /）
	req, err := f.newReq(http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	if !strings.HasSuffix(u, "/") {
		req.Header.Set("Range", "bytes=0-65535")
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, repoNotExist(p)
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if strings.HasSuffix(u, "/") || (strings.Contains(ct, "text/html") && looksLikeDirListing(body)) {
		return repoDirInfo(path.Base(strings.TrimSuffix(p, "/")), f.modFromResponse(resp)), nil
	}
	return f.infoFromResponse(path.Base(p), resp, false), nil
}

func (f *httpRepoFS) Lstat(p string) (os.FileInfo, error) { return f.Stat(p) }

func (f *httpRepoFS) modFromResponse(resp *http.Response) time.Time {
	if lm := resp.Header.Get("Last-Modified"); lm != "" {
		if t, err := http.ParseTime(lm); err == nil {
			return t
		}
	}
	return time.Unix(0, 0)
}

func (f *httpRepoFS) infoFromResponse(name string, resp *http.Response, dir bool) repoFileInfo {
	size := int64(0)
	if cl := resp.Header.Get("Content-Length"); cl != "" {
		if v, err := strconv.ParseInt(cl, 10, 64); err == nil {
			size = v
		}
	}
	if cr := resp.Header.Get("Content-Range"); cr != "" {
		if idx := strings.LastIndex(cr, "/"); idx >= 0 {
			if total, err := strconv.ParseInt(cr[idx+1:], 10, 64); err == nil {
				size = total
			}
		}
	}
	return repoFileInfoOf(name, size, f.modFromResponse(resp), dir)
}

type dirEntry struct {
	name    string
	isDir   bool
	size    int64
	modTime time.Time
}

func (f *httpRepoFS) ReadDir(p string) ([]os.FileInfo, error) {
	p = cleanRepoPath(p)
	if f.singleFile {
		if p != "/" {
			return nil, repoNotExist(p)
		}
		info, err := f.Stat("/" + f.fileName)
		if err != nil {
			return nil, err
		}
		return []os.FileInfo{info}, nil
	}
	reqURL := f.urlForPath(p)
	if !strings.HasSuffix(reqURL, "/") {
		reqURL += "/"
	}
	req, err := f.newReq(http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		if resp.StatusCode == http.StatusNotFound {
			return nil, repoNotExist(p)
		}
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	// JSON 列表兼容：[{"name":"a.txt","isDir":false,"size":1,"modTime":...}] 或 ["a.txt"]
	if strings.Contains(ct, "application/json") || (len(bytes.TrimSpace(body)) > 0 && bytes.TrimSpace(body)[0] == '[') {
		var raw []json.RawMessage
		if json.Unmarshal(body, &raw) == nil {
			out := []os.FileInfo{}
			for _, item := range raw {
				var s string
				if json.Unmarshal(item, &s) == nil && s != "" {
					out = append(out, repoFileInfoOf(s, 0, time.Unix(0, 0), false))
					continue
				}
				var obj struct {
					Name    string `json:"name"`
					Path    string `json:"path"`
					IsDir   bool   `json:"isDir"`
					Dir     bool   `json:"dir"`
					Size    int64  `json:"size"`
					ModTime int64  `json:"modTime"`
				}
				if json.Unmarshal(item, &obj) == nil {
					n := obj.Name
					if n == "" {
						n = path.Base(obj.Path)
					}
					if n == "" || n == "." || n == "/" {
						continue
					}
					d := obj.IsDir || obj.Dir || strings.HasSuffix(obj.Path, "/")
					out = append(out, repoFileInfoOf(n, obj.Size, time.Unix(obj.ModTime, 0), d))
				}
			}
			sortRepoInfos(out)
			return out, nil
		}
	}
	// 标准 HTML 目录索引
	finalURL := resp.Request.URL
	basePath := finalURL.Path
	if !strings.HasSuffix(basePath, "/") {
		basePath += "/"
	}
	seen := map[string]bool{}
	out := []os.FileInfo{}
	for _, m := range hrefRe.FindAllStringSubmatch(string(body), -1) {
		href := strings.TrimSpace(html.UnescapeString(m[1]))
		if href == "" || strings.HasPrefix(href, "#") || strings.HasPrefix(href, "?") ||
			strings.HasPrefix(strings.ToLower(href), "javascript:") || strings.HasPrefix(strings.ToLower(href), "mailto:") {
			continue
		}
		ref, rerr := url.Parse(href)
		if rerr != nil {
			continue
		}
		if ref.IsAbs() && !strings.EqualFold(ref.Host, finalURL.Host) {
			continue
		}
		abs := finalURL.ResolveReference(ref)
		if !strings.EqualFold(abs.Host, finalURL.Host) {
			continue
		}
		if !strings.HasPrefix(abs.Path, basePath) || abs.Path == basePath {
			continue
		}
		rest := strings.TrimPrefix(abs.Path, basePath)
		isDir := strings.HasSuffix(rest, "/") || strings.HasSuffix(href, "/")
		rest = strings.TrimSuffix(rest, "/")
		if rest == "" || strings.Contains(rest, "/") {
			continue
		}
		name, uerr := url.PathUnescape(rest)
		if uerr != nil || name == "" || name == "." || name == ".." || seen[name] {
			continue
		}
		if strings.HasPrefix(name, "?") || strings.EqualFold(name, "parent directory") {
			continue
		}
		seen[name] = true
		// 尝试从紧随的文本中提取大小/时间（尽力而为，缺失为 0）
		size, mod := parseHTMLListMeta(string(body), m[1])
		out = append(out, repoFileInfoOf(name, size, mod, isDir))
	}
	if len(out) == 0 && !looksLikeDirListing(body) {
		return nil, fmt.Errorf("该 URL 不是可解析的目录索引")
	}
	sortRepoInfos(out)
	return out, nil
}

func sortRepoInfos(infos []os.FileInfo) {
	sort.Slice(infos, func(i, j int) bool {
		if infos[i].IsDir() != infos[j].IsDir() {
			return infos[i].IsDir()
		}
		return strings.ToLower(infos[i].Name()) < strings.ToLower(infos[j].Name())
	})
}

var (
	htmlTagRe  = regexp.MustCompile(`<[^>]*>`)
	htmlDateRe = regexp.MustCompile(`([0-9]{1,2}-[A-Za-z]{3}-[0-9]{4}\s+[0-9]{2}:[0-9]{2}(?::[0-9]{2})?)|([0-9]{4}-[0-9]{2}-[0-9]{2}\s+[0-9]{2}:[0-9]{2}(?::[0-9]{2})?)`)
	htmlSizeRe = regexp.MustCompile(`(?i)\b([0-9]+(?:\.[0-9]+)?)\s*([KMGT]i?B?)?`)
)

// parseHTMLListMeta 从 Apache/Nginx 风格目录列表行中解析大小与修改时间。
// 兼容 Apache 表格（大小在单元格中，单位为字节）与 Nginx autoindex（纯文本，大小带 K/M/G/T 单位）。
func parseHTMLListMeta(body, rawHref string) (int64, time.Time) {
	idx := strings.Index(body, rawHref)
	if idx < 0 {
		return 0, time.Time{}
	}
	tail := body[idx+len(rawHref):]
	// 跳过链接文本，避免文件名里的数字干扰大小解析
	if close := strings.Index(strings.ToLower(tail), "</a>"); close >= 0 && close < 400 {
		tail = tail[close+4:]
	}
	end := len(tail)
	lowerTail := strings.ToLower(tail)
	for _, marker := range []string{"</tr>", "\n", "<a "} {
		if i := strings.Index(lowerTail, marker); i >= 0 && i < end {
			end = i
		}
	}
	if end > 600 {
		end = 600
	}
	seg := html.UnescapeString(tail[:end])
	seg = htmlTagRe.ReplaceAllString(seg, " ")
	var mod time.Time
	if dm := htmlDateRe.FindString(seg); dm != "" {
		for _, layout := range []string{"02-Jan-2006 15:04:05", "2006-01-02 15:04:05", "02-Jan-2006 15:04", "2006-01-02 15:04"} {
			if t, err := time.Parse(layout, dm); err == nil {
				mod = t
				break
			}
		}
		seg = strings.Replace(seg, dm, " ", 1)
	}
	var size int64
	for _, m := range htmlSizeRe.FindAllStringSubmatch(seg, -1) {
		v, err := strconv.ParseFloat(m[1], 64)
		if err != nil {
			continue
		}
		mult := float64(1)
		switch strings.TrimSuffix(strings.TrimSuffix(strings.ToUpper(m[2]), "IB"), "B") {
		case "K":
			mult = 1 << 10
		case "M":
			mult = 1 << 20
		case "G":
			mult = 1 << 30
		case "T":
			mult = 1 << 40
		}
		if s := int64(v * mult); s > size {
			size = s
		}
	}
	return size, mod
}

func (f *httpRepoFS) Open(p string) (repoFile, error) {
	p = cleanRepoPath(p)
	info, err := f.Stat(p)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, fmt.Errorf("%s 是目录", p)
	}
	return &httpRepoFile{fs: f, path: p, info: info}, nil
}

func (f *httpRepoFS) OpenFile(p string, flags int) (repoFile, error) {
	if flags&(os.O_WRONLY|os.O_RDWR|os.O_CREATE|os.O_TRUNC|os.O_APPEND) != 0 {
		return nil, errors.New("只读文件仓库不支持写入")
	}
	return f.Open(p)
}

type httpRepoFile struct {
	fs     *httpRepoFS
	path   string
	info   os.FileInfo
	offset int64
	body   io.ReadCloser
	eof    bool
}

func (f *httpRepoFile) Stat() (os.FileInfo, error) { return f.info, nil }
func (f *httpRepoFile) Write([]byte) (int, error)  { return 0, errors.New("只读文件仓库不支持写入") }
func (f *httpRepoFile) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("negative offset")
	}
	req, err := f.fs.newReq(http.MethodGet, f.fs.urlForPath(f.path), nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", off, off+int64(len(p))-1))
	resp, err := f.fs.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent && resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	n, rerr := io.ReadFull(resp.Body, p)
	if rerr == io.EOF || rerr == io.ErrUnexpectedEOF {
		if n > 0 {
			return n, io.EOF
		}
		return 0, io.EOF
	}
	return n, rerr
}

func (f *httpRepoFile) Read(p []byte) (int, error) {
	if f.eof {
		return 0, io.EOF
	}
	if f.body == nil {
		req, err := f.fs.newReq(http.MethodGet, f.fs.urlForPath(f.path), nil)
		if err != nil {
			return 0, err
		}
		if f.offset > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", f.offset))
		}
		resp, err := f.fs.client.Do(req)
		if err != nil {
			return 0, err
		}
		if resp.StatusCode >= 400 {
			resp.Body.Close()
			return 0, fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		f.body = resp.Body
	}
	n, err := f.body.Read(p)
	f.offset += int64(n)
	if err == io.EOF {
		f.eof = true
		f.body.Close()
		f.body = nil
	}
	return n, err
}

func (f *httpRepoFile) Seek(offset int64, whence int) (int64, error) {
	var next int64
	switch whence {
	case io.SeekStart:
		next = offset
	case io.SeekCurrent:
		next = f.offset + offset
	case io.SeekEnd:
		next = f.info.Size() + offset
	default:
		return 0, errors.New("invalid whence")
	}
	if next < 0 {
		return 0, errors.New("negative position")
	}
	if f.body != nil {
		f.body.Close()
		f.body = nil
	}
	f.offset = next
	f.eof = false
	return next, nil
}

func (f *httpRepoFile) Close() error {
	if f.body != nil {
		_ = f.body.Close()
		f.body = nil
	}
	return nil
}

// ---------- WebDAV 文件仓库（可读写） ----------

type webdavFS struct {
	*remoteFileBase
	base     *url.URL
	rootPath string
}

func newWebDAVFS(rawURL, user, pass string) (*webdavFS, error) {
	raw := strings.TrimSpace(rawURL)
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("WebDAV 地址格式不正确，需以 http:// 或 https:// 开头")
	}
	u.RawQuery = ""
	u.Fragment = ""
	f := &webdavFS{
		remoteFileBase: &remoteFileBase{rawURL: raw, client: newRemoteHTTPClient(), user: user, pass: pass},
		base:           u,
		rootPath:       normalizeRepoRootPath(u.Path),
	}
	f.base.Path = f.rootPath
	f.base.RawPath = ""
	return f, nil
}

func (f *webdavFS) Getwd() (string, error)             { return "/", nil }
func (f *webdavFS) RealPath(p string) (string, error) { return cleanRepoPath(p), nil }

func (f *webdavFS) urlForPath(p string) string {
	p = cleanRepoPath(p)
	rel := strings.TrimPrefix(p, "/")
	u := *f.base
	u.Path = path.Join(f.rootPath, rel)
	u.RawPath = ""
	if p == "/" {
		u.Path = f.rootPath
	}
	return u.String()
}

type davMultistatus struct {
	Responses []davResponse `xml:"response"`
}

type davResponse struct {
	Href      string `xml:"href"`
	Propstats []struct {
		Prop struct {
			ContentLength string `xml:"getcontentlength"`
			LastModified  string `xml:"getlastmodified"`
			ResourceType  struct {
				Collection *struct{} `xml:"collection"`
			} `xml:"resourcetype"`
		} `xml:"prop"`
	} `xml:"propstat"`
}

func (f *webdavFS) propfind(p string, depth string, matchPath string) (os.FileInfo, error) {
	u := f.urlForPath(p)
	body := `<?xml version="1.0" encoding="utf-8"?><d:propfind xmlns:d="DAV:"><d:prop><d:resourcetype/><d:getcontentlength/><d:getlastmodified/></d:prop></d:propfind>`
	req, err := f.newReq("PROPFIND", u, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Depth", depth)
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, repoNotExist(p)
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("WebDAV PROPFIND 返回 HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	var ms davMultistatus
	if err := xml.Unmarshal(data, &ms); err != nil {
		return nil, fmt.Errorf("解析 WebDAV 响应失败：%w", err)
	}
	baseURL := resp.Request.URL
	basePath := f.rootPath
	for _, r := range ms.Responses {
		href := strings.TrimSpace(r.Href)
		if href == "" {
			continue
		}
		hu, herr := url.Parse(href)
		if herr != nil {
			continue
		}
		abs := baseURL.ResolveReference(hu)
		hp := abs.Path
		if matchPath != "" && cleanDAVPath(hp, basePath) != cleanRepoPath(matchPath) && !(cleanRepoPath(matchPath) == "/" && cleanDAVPath(hp, basePath) == "/") {
			continue
		}
		isDir := false
		var size int64
		var mod time.Time
		for _, ps := range r.Propstats {
			if ps.Prop.ResourceType.Collection != nil {
				isDir = true
			}
			if ps.Prop.ContentLength != "" {
				if v, e := strconv.ParseInt(strings.TrimSpace(ps.Prop.ContentLength), 10, 64); e == nil {
					size = v
				}
			}
			if ps.Prop.LastModified != "" {
				if t, e := http.ParseTime(strings.TrimSpace(ps.Prop.LastModified)); e == nil {
					mod = t
				}
			}
		}
		cp := cleanDAVPath(hp, basePath)
		name := path.Base(cp)
		if cp == "/" {
			name = "/"
		}
		return repoFileInfoOf(name, size, mod, isDir), nil
	}
	return nil, repoNotExist(p)
}

func cleanDAVPath(hrefPath, basePath string) string {
	p := hrefPath
	if basePath != "" && basePath != "/" {
		trimmedBase := strings.TrimSuffix(basePath, "/")
		if strings.HasPrefix(p, trimmedBase) {
			p = strings.TrimPrefix(p, trimmedBase)
		}
	}
	if p == "" {
		return "/"
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	p = path.Clean(p)
	if p == "." {
		return "/"
	}
	return p
}

func (f *webdavFS) Stat(p string) (os.FileInfo, error) {
	p = cleanRepoPath(p)
	info, err := f.propfind(p, "0", p)
	if err == nil {
		return info, nil
	}
	// 部分服务不支持对文件 PROPFIND，用 HEAD 兜底
	req, rerr := f.newReq(http.MethodHead, f.urlForPath(p), nil)
	if rerr != nil {
		return nil, err
	}
	resp, rerr := f.client.Do(req)
	if rerr != nil {
		return nil, err
	}
	resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, err
	}
	size := int64(0)
	if cl := resp.Header.Get("Content-Length"); cl != "" {
		size, _ = strconv.ParseInt(cl, 10, 64)
	}
	isDir := strings.HasSuffix(f.urlForPath(p), "/") || strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "httpd/unix-directory")
	return repoFileInfoOf(path.Base(p), size, f.modFromResponse(resp), isDir), nil
}

func (f *webdavFS) Lstat(p string) (os.FileInfo, error) { return f.Stat(p) }

func (f *webdavFS) ReadDir(p string) ([]os.FileInfo, error) {
	p = cleanRepoPath(p)
	u := f.urlForPath(p)
	if !strings.HasSuffix(u, "/") {
		u += "/"
	}
	body := `<?xml version="1.0" encoding="utf-8"?><d:propfind xmlns:d="DAV:"><d:prop><d:resourcetype/><d:getcontentlength/><d:getlastmodified/></d:prop></d:propfind>`
	req, err := f.newReq("PROPFIND", u, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Depth", "1")
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, repoNotExist(p)
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("WebDAV PROPFIND 返回 HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	var ms davMultistatus
	if err := xml.Unmarshal(data, &ms); err != nil {
		return nil, fmt.Errorf("解析 WebDAV 响应失败：%w", err)
	}
	basePath := f.rootPath
	out := []os.FileInfo{}
	seen := map[string]bool{}
	for _, r := range ms.Responses {
		href := strings.TrimSpace(r.Href)
		if href == "" {
			continue
		}
		hu, herr := url.Parse(href)
		if herr != nil {
			continue
		}
		abs := resp.Request.URL.ResolveReference(hu)
		cp := cleanDAVPath(abs.Path, basePath)
		cpClean := strings.TrimSuffix(cp, "/")
		if cpClean == "" || cpClean == "/" || cpClean == cleanRepoPath(p) {
			continue
		}
		name := path.Base(cpClean)
		if name == "." || name == ".." || name == "/" || seen[name] {
			continue
		}
		// 仅列当前目录的直接子项
		if path.Dir(cpClean) != cleanRepoPath(p) && !(cleanRepoPath(p) == "/" && path.Dir(cpClean) == "/") {
			continue
		}
		seen[name] = true
		isDir := strings.HasSuffix(cp, "/")
		var size int64
		var mod time.Time
		for _, ps := range r.Propstats {
			if ps.Prop.ResourceType.Collection != nil {
				isDir = true
			}
			if ps.Prop.ContentLength != "" {
				if v, e := strconv.ParseInt(strings.TrimSpace(ps.Prop.ContentLength), 10, 64); e == nil {
					size = v
				}
			}
			if ps.Prop.LastModified != "" {
				if t, e := http.ParseTime(strings.TrimSpace(ps.Prop.LastModified)); e == nil {
					mod = t
				}
			}
		}
		out = append(out, repoFileInfoOf(name, size, mod, isDir))
	}
	sortRepoInfos(out)
	return out, nil
}

func (f *webdavFS) Open(p string) (repoFile, error) {
	p = cleanRepoPath(p)
	info, err := f.Stat(p)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, fmt.Errorf("%s 是目录", p)
	}
	return &httpRepoFile{fs: &httpRepoFS{remoteFileBase: f.remoteFileBase, base: f.base, rootPath: f.rootPath}, path: p, info: info}, nil
}

func (f *webdavFS) OpenFile(p string, flags int) (repoFile, error) {
	if flags&(os.O_WRONLY|os.O_RDWR|os.O_CREATE|os.O_TRUNC|os.O_APPEND) == 0 {
		return f.Open(p)
	}
	p = cleanRepoPath(p)
	tmp, err := os.CreateTemp("", "fb-dav-*")
	if err != nil {
		return nil, err
	}
	// 已有文件且未要求截断时，先下载旧内容作为基础
	if flags&os.O_TRUNC == 0 {
		if old, oerr := f.Open(p); oerr == nil {
			_, _ = io.Copy(tmp, old)
			_ = old.Close()
			_, _ = tmp.Seek(0, io.SeekEnd)
		}
	}
	return &davUploadFile{fs: f, path: p, tmp: tmp, trunc: flags&os.O_TRUNC != 0}, nil
}

type davUploadFile struct {
	fs    *webdavFS
	path  string
	tmp   *os.File
	trunc bool
}

func (u *davUploadFile) Read([]byte) (int, error) { return 0, errors.New("write-only") }
func (u *davUploadFile) Write(p []byte) (int, error) { return u.tmp.Write(p) }
func (u *davUploadFile) Seek(off int64, whence int) (int64, error) { return u.tmp.Seek(off, whence) }
func (u *davUploadFile) ReadAt(p []byte, off int64) (int, error) { return u.tmp.ReadAt(p, off) }
func (u *davUploadFile) Stat() (os.FileInfo, error) { return u.tmp.Stat() }
func (u *davUploadFile) Close() error {
	name := u.tmp.Name()
	defer os.Remove(name)
	if _, err := u.tmp.Seek(0, io.SeekStart); err != nil {
		u.tmp.Close()
		return err
	}
	// 读取全部内容以计算长度；大文件上传走临时文件，内存占用由调用场景控制
	data, err := io.ReadAll(u.tmp)
	u.tmp.Close()
	if err != nil {
		return err
	}
	req, err := u.fs.newReq(http.MethodPut, u.fs.urlForPath(u.path), bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.ContentLength = int64(len(data))
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := u.fs.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("WebDAV 上传返回 HTTP %d", resp.StatusCode)
	}
	return nil
}

func (f *webdavFS) Mkdir(p string) error {
	p = cleanRepoPath(p)
	u := f.urlForPath(p)
	if !strings.HasSuffix(u, "/") {
		u += "/"
	}
	req, err := f.newReq("MKCOL", u, nil)
	if err != nil {
		return err
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusCreated || resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusConflict {
		return nil
	}
	return fmt.Errorf("WebDAV MKCOL 返回 HTTP %d", resp.StatusCode)
}

func (f *webdavFS) MkdirAll(p string) error {
	p = cleanRepoPath(p)
	if p == "/" {
		return nil
	}
	parts := strings.Split(strings.Trim(p, "/"), "/")
	cur := "/"
	for _, part := range parts {
		if part == "" {
			continue
		}
		cur = path.Join(cur, part)
		if err := f.Mkdir(cur); err != nil {
			return err
		}
	}
	return nil
}

func (f *webdavFS) Remove(p string) error {
	p = cleanRepoPath(p)
	req, err := f.newReq(http.MethodDelete, f.urlForPath(p), nil)
	if err != nil {
		return err
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode >= 400 && resp.StatusCode != http.StatusNotFound {
		return fmt.Errorf("WebDAV DELETE 返回 HTTP %d", resp.StatusCode)
	}
	return nil
}

func (f *webdavFS) RemoveDirectory(p string) error { return f.Remove(p) }

func (f *webdavFS) Rename(oldPath, newPath string) error {
	oldPath, newPath = cleanRepoPath(oldPath), cleanRepoPath(newPath)
	req, err := f.newReq("MOVE", f.urlForPath(oldPath), nil)
	if err != nil {
		return err
	}
	dest := f.urlForPath(newPath)
	req.Header.Set("Destination", dest)
	req.Header.Set("Overwrite", "T")
	resp, err := f.client.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("WebDAV MOVE 返回 HTTP %d", resp.StatusCode)
	}
	return nil
}

func (f *webdavFS) PosixRename(a, b string) error { return f.Rename(a, b) }
func (f *webdavFS) Chmod(string, os.FileMode) error { return nil }
func (f *webdavFS) Chtimes(string, time.Time, time.Time) error { return nil }

func (f *webdavFS) modFromResponse(resp *http.Response) time.Time {
	if lm := resp.Header.Get("Last-Modified"); lm != "" {
		if t, err := http.ParseTime(lm); err == nil {
			return t
		}
	}
	return time.Unix(0, 0)
}

// ---------- 仓库创建接口 ----------

type repoOpenReq struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	URL       string `json:"url"`
	Username  string `json:"username"`
	Password  string `json:"password"`
	Token     string `json:"token"`
	Region    string `json:"region"`
	Bucket    string `json:"bucket"`
	AccessKey string `json:"accessKey"`
	SecretKey string `json:"secretKey"`
	Prefix    string `json:"prefix"`
	PathStyle *bool  `json:"pathStyle"`
}

func handleRepoOpen(w http.ResponseWriter, r *http.Request) {
	var req repoOpenReq
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	if kind == "" || kind == "url" {
		kind = "http"
	}
	var (
		fs   repoFS
		name = strings.TrimSpace(req.Name)
		host = ""
		user = strings.TrimSpace(req.Username)
		u    = strings.TrimSpace(req.URL)
		caps RepoCap
	)
	switch kind {
	case "http":
		parsed, err := url.Parse(u)
		if err != nil || parsed.Host == "" {
			writeErr(w, http.StatusBadRequest, "URL 格式不正确")
			return
		}
		host = parsed.Host
		f, err := newHTTPRepoFS(u, req.Username, req.Password)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := validateRepoRoot(f); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		fs = f
		caps = RepoCap{Read: true}
		if name == "" {
			name = parsed.Host + parsed.Path
		}
	case "webdav":
		parsed, err := url.Parse(u)
		if err != nil || parsed.Host == "" {
			writeErr(w, http.StatusBadRequest, "WebDAV 地址格式不正确")
			return
		}
		host = parsed.Host
		f, err := newWebDAVFS(u, req.Username, req.Password)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if _, err := f.Stat("/"); err != nil {
			writeErr(w, http.StatusBadRequest, "连接 WebDAV 失败："+err.Error())
			return
		}
		fs = f
		caps = RepoCap{Read: true, Write: true}
		if name == "" {
			name = parsed.Host + parsed.Path
		}
	case "s3":
		f, err := newS3RepoFS(s3Config{
			Endpoint: req.URL, Region: req.Region, Bucket: req.Bucket,
			AccessKey: req.AccessKey, SecretKey: req.SecretKey, Token: req.Token,
			Prefix: req.Prefix, PathStyle: req.PathStyle == nil || *req.PathStyle,
		})
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if _, err := f.Stat("/"); err != nil {
			writeErr(w, http.StatusBadRequest, "连接 S3 仓库失败："+err.Error())
			return
		}
		fs = f
		host = f.hostLabel()
		u = req.URL
		caps = RepoCap{Read: true, Write: true}
		if name == "" {
			name = "s3://" + req.Bucket + "/" + strings.Trim(req.Prefix, "/")
		}
	default:
		writeErr(w, http.StatusBadRequest, "不支持的仓库类型："+kind)
		return
	}
	sess := &Session{
		ID:   randomID(),
		Kind: kind,
		Name: name,
		URL:  u,
		Host: host,
		User: user,
		Home: "/",
		Caps: caps,
		fs:   fs,
	}
	sessMu.Lock()
	sessions[sess.ID] = sess
	sessMu.Unlock()
	writeJSON(w, map[string]any{
		"id":           sess.ID,
		"kind":         sess.Kind,
		"name":         sess.Name,
		"home":         sess.Home,
		"user":         sess.User,
		"host":         sess.Host,
		"port":         0,
		"url":          sess.URL,
		"capabilities": sess.Caps,
	})
}

func validateRepoRoot(f *httpRepoFS) error {
	if f.singleFile {
		if _, err := f.Stat("/" + f.fileName); err != nil {
			return fmt.Errorf("无法读取该 URL：%w", err)
		}
		return nil
	}
	if _, err := f.ReadDir("/"); err != nil {
		return fmt.Errorf("无法读取目录索引：%w", err)
	}
	return nil
}
