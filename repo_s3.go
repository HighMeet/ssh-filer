package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
)

type s3Config struct {
	Endpoint  string
	Region    string
	Bucket    string
	AccessKey string
	SecretKey string
	Token     string
	Prefix    string
	PathStyle bool
}

type s3RepoFS struct {
	cfg    s3Config
	base   *url.URL
	client *http.Client
	prefix string // 统一以 / 结尾或为空
}

func newS3RepoFS(cfg s3Config) (*s3RepoFS, error) {
	cfg.Endpoint = strings.TrimSpace(cfg.Endpoint)
	cfg.Bucket = strings.TrimSpace(cfg.Bucket)
	if cfg.Endpoint == "" {
		return nil, errors.New("S3 Endpoint 不能为空")
	}
	if !strings.Contains(cfg.Endpoint, "://") {
		cfg.Endpoint = "https://" + cfg.Endpoint
	}
	u, err := url.Parse(cfg.Endpoint)
	if err != nil || u.Host == "" {
		return nil, errors.New("S3 Endpoint 格式不正确")
	}
	if cfg.Bucket == "" {
		return nil, errors.New("S3 Bucket 不能为空")
	}
	if cfg.Region == "" {
		cfg.Region = "us-east-1"
	}
	if cfg.AccessKey == "" || cfg.SecretKey == "" {
		return nil, errors.New("S3 Access Key / Secret Key 不能为空")
	}
	prefix := strings.Trim(cfg.Prefix, "/")
	if prefix != "" {
		prefix += "/"
	}
	return &s3RepoFS{
		cfg:    cfg,
		base:   u,
		client: newRemoteHTTPClient(),
		prefix: prefix,
	}, nil
}

func (f *s3RepoFS) hostLabel() string { return f.base.Host + "/" + f.cfg.Bucket }
func (f *s3RepoFS) Getwd() (string, error)             { return "/", nil }
func (f *s3RepoFS) RealPath(p string) (string, error) { return cleanRepoPath(p), nil }
func (f *s3RepoFS) Chmod(string, os.FileMode) error   { return nil }
func (f *s3RepoFS) Chtimes(string, time.Time, time.Time) error { return nil }

func (f *s3RepoFS) keyFor(p string, dir bool) string {
	p = cleanRepoPath(p)
	rel := strings.TrimPrefix(p, "/")
	key := f.prefix + rel
	if dir && key != "" && !strings.HasSuffix(key, "/") {
		key += "/"
	}
	return key
}

func awsURIEncode(s string, encodeSlash bool) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
		} else if c == '/' && !encodeSlash {
			b.WriteByte('/')
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func hmacSHA256(key, data []byte) []byte {
	h := hmac.New(sha256.New, key)
	h.Write(data)
	return h.Sum(nil)
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (f *s3RepoFS) request(method, key string, q url.Values, body io.Reader, length int64, payloadHash string, headers map[string]string) (*http.Request, error) {
	var host, escapedPath string
	if f.cfg.PathStyle {
		host = f.base.Host
		escapedPath = "/" + awsURIEncode(f.cfg.Bucket, false) + "/" + awsURIEncode(key, false)
	} else {
		host = f.cfg.Bucket + "." + f.base.Host
		escapedPath = "/" + awsURIEncode(key, false)
	}
	if f.base.Path != "" && f.base.Path != "/" {
		escapedPath = strings.TrimSuffix(awsURIEncode(f.base.Path, false), "/") + escapedPath
	}
	if escapedPath == "" {
		escapedPath = "/"
	}
	// 规范化查询参数
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	qparts := []string{}
	for _, k := range keys {
		vals := append([]string(nil), q[k]...)
		sort.Strings(vals)
		for _, v := range vals {
			qparts = append(qparts, awsURIEncode(k, true)+"="+awsURIEncode(v, true))
		}
	}
	canonicalQuery := strings.Join(qparts, "&")
	reqURL := f.base.Scheme + "://" + host + escapedPath
	if canonicalQuery != "" {
		reqURL += "?" + canonicalQuery
	}
	req, err := http.NewRequest(method, reqURL, body)
	if err != nil {
		return nil, err
	}
	if length >= 0 && body != nil {
		req.ContentLength = length
	}
	now := time.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	shortDate := now.Format("20060102")
	hdrs := map[string]string{
		"host":                 host,
		"x-amz-content-sha256": payloadHash,
		"x-amz-date":           amzDate,
	}
	if f.cfg.Token != "" {
		hdrs["x-amz-security-token"] = f.cfg.Token
	}
	for k, v := range headers {
		if k == "" {
			continue
		}
		hdrs[strings.ToLower(k)] = strings.TrimSpace(v)
	}
	hk := make([]string, 0, len(hdrs))
	for k := range hdrs {
		hk = append(hk, k)
	}
	sort.Strings(hk)
	var canonH strings.Builder
	for _, k := range hk {
		canonH.WriteString(k)
		canonH.WriteString(":")
		canonH.WriteString(strings.Join(strings.Fields(hdrs[k]), " "))
		canonH.WriteString("\n")
	}
	signedHeaders := strings.Join(hk, ";")
	canonicalRequest := strings.Join([]string{
		method,
		escapedPath,
		canonicalQuery,
		canonH.String(),
		signedHeaders,
		payloadHash,
	}, "\n")
	scope := shortDate + "/" + f.cfg.Region + "/s3/aws4_request"
	stringToSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + sha256Hex([]byte(canonicalRequest))
	kDate := hmacSHA256([]byte("AWS4"+f.cfg.SecretKey), []byte(shortDate))
	kRegion := hmacSHA256(kDate, []byte(f.cfg.Region))
	kService := hmacSHA256(kRegion, []byte("s3"))
	kSigning := hmacSHA256(kService, []byte("aws4_request"))
	signature := hex.EncodeToString(hmacSHA256(kSigning, []byte(stringToSign)))
	req.Header.Set("x-amz-content-sha256", payloadHash)
	req.Header.Set("x-amz-date", amzDate)
	if f.cfg.Token != "" {
		req.Header.Set("x-amz-security-token", f.cfg.Token)
	}
	for k, v := range headers {
		if k == "" || strings.EqualFold(k, "host") {
			continue
		}
		req.Header.Set(k, v)
	}
	req.Header.Set("Authorization", fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s", f.cfg.AccessKey, scope, signedHeaders, signature))
	return req, nil
}

const emptySHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

func (f *s3RepoFS) do(method, key string, q url.Values, body io.Reader, length int64, payloadHash string, headers map[string]string) ([]byte, *http.Response, error) {
	req, err := f.request(method, key, q, body, length, payloadHash, headers)
	if err != nil {
		return nil, nil, err
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	data, rerr := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	resp.Body.Close()
	if rerr != nil {
		return nil, resp, rerr
	}
	return data, resp, nil
}

func s3Error(resp *http.Response, data []byte) error {
	if resp == nil {
		return errors.New("S3 请求失败")
	}
	var xe struct {
		Code    string `xml:"Code"`
		Message string `xml:"Message"`
	}
	if xml.Unmarshal(data, &xe) == nil && xe.Code != "" {
		return fmt.Errorf("S3 %s: %s (HTTP %d)", xe.Code, xe.Message, resp.StatusCode)
	}
	return fmt.Errorf("S3 返回 HTTP %d", resp.StatusCode)
}

type s3ListResult struct {
	IsTruncated           bool   `xml:"IsTruncated"`
	NextContinuationToken string `xml:"NextContinuationToken"`
	Contents              []struct {
		Key          string    `xml:"Key"`
		Size         int64     `xml:"Size"`
		LastModified time.Time `xml:"LastModified"`
	} `xml:"Contents"`
	CommonPrefixes []struct {
		Prefix string `xml:"Prefix"`
	} `xml:"CommonPrefixes"`
}

func (f *s3RepoFS) list(prefix, delimiter string, maxKeys int) (*s3ListResult, error) {
	var all s3ListResult
	token := ""
	for {
		q := url.Values{}
		q.Set("list-type", "2")
		q.Set("prefix", prefix)
		if delimiter != "" {
			q.Set("delimiter", delimiter)
		}
		if maxKeys > 0 {
			q.Set("max-keys", strconv.Itoa(maxKeys))
		}
		if token != "" {
			q.Set("continuation-token", token)
		}
		data, resp, err := f.do(http.MethodGet, "", q, nil, 0, emptySHA256, nil)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode >= 400 {
			return nil, s3Error(resp, data)
		}
		var res s3ListResult
		if err := xml.Unmarshal(data, &res); err != nil {
			return nil, fmt.Errorf("解析 S3 列表失败：%w", err)
		}
		all.Contents = append(all.Contents, res.Contents...)
		all.CommonPrefixes = append(all.CommonPrefixes, res.CommonPrefixes...)
		if !res.IsTruncated || res.NextContinuationToken == "" || maxKeys > 0 {
			break
		}
		token = res.NextContinuationToken
	}
	return &all, nil
}

func (f *s3RepoFS) ReadDir(p string) ([]os.FileInfo, error) {
	p = cleanRepoPath(p)
	dirPrefix := f.keyFor(p, true)
	res, err := f.list(dirPrefix, "/", 0)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	out := []os.FileInfo{}
	for _, cp := range res.CommonPrefixes {
		rel := strings.TrimPrefix(cp.Prefix, dirPrefix)
		rel = strings.TrimSuffix(rel, "/")
		if rel == "" || strings.Contains(rel, "/") {
			continue
		}
		if seen[rel] {
			continue
		}
		seen[rel] = true
		out = append(out, repoDirInfo(rel, time.Unix(0, 0)))
	}
	for _, obj := range res.Contents {
		rel := strings.TrimPrefix(obj.Key, dirPrefix)
		if rel == "" || strings.HasSuffix(rel, "/") {
			continue
		}
		if strings.Contains(rel, "/") {
			rel = strings.SplitN(rel, "/", 2)[0]
			if rel == "" || seen[rel] {
				continue
			}
			seen[rel] = true
			out = append(out, repoDirInfo(rel, obj.LastModified))
			continue
		}
		if seen[rel] {
			continue
		}
		seen[rel] = true
		out = append(out, repoFileInfoOf(rel, obj.Size, obj.LastModified, false))
	}
	sortRepoInfos(out)
	return out, nil
}

func (f *s3RepoFS) Stat(p string) (os.FileInfo, error) {
	p = cleanRepoPath(p)
	if p == "/" {
		if _, err := f.list("", "", 1); err != nil {
			return nil, err
		}
		return repoDirInfo("/", time.Unix(0, 0)), nil
	}
	key := f.keyFor(p, false)
	data, resp, err := f.do(http.MethodHead, key, url.Values{}, nil, 0, emptySHA256, nil)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusOK {
		size, _ := strconv.ParseInt(resp.Header.Get("Content-Length"), 10, 64)
		mod, _ := http.ParseTime(resp.Header.Get("Last-Modified"))
		return repoFileInfoOf(path.Base(p), size, mod, false), nil
	}
	if resp.StatusCode != http.StatusNotFound {
		return nil, s3Error(resp, data)
	}
	// 检查是否为虚拟目录（存在以 p/ 为前缀的对象）
	dirPrefix := f.keyFor(p, true)
	res, lerr := f.list(dirPrefix, "", 1)
	if lerr == nil && (len(res.Contents) > 0 || len(res.CommonPrefixes) > 0) {
		return repoDirInfo(path.Base(p), time.Unix(0, 0)), nil
	}
	return nil, repoNotExist(p)
}

func (f *s3RepoFS) Lstat(p string) (os.FileInfo, error) { return f.Stat(p) }

func (f *s3RepoFS) Open(p string) (repoFile, error) {
	p = cleanRepoPath(p)
	info, err := f.Stat(p)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, fmt.Errorf("%s 是目录", p)
	}
	return &s3RepoFile{fs: f, path: p, info: info}, nil
}

func (f *s3RepoFS) OpenFile(p string, flags int) (repoFile, error) {
	if flags&(os.O_WRONLY|os.O_RDWR|os.O_CREATE|os.O_TRUNC|os.O_APPEND) == 0 {
		return f.Open(p)
	}
	p = cleanRepoPath(p)
	tmp, err := os.CreateTemp("", "fb-s3-*")
	if err != nil {
		return nil, err
	}
	if flags&os.O_TRUNC == 0 {
		if old, oerr := f.Open(p); oerr == nil {
			_, _ = io.Copy(tmp, old)
			_ = old.Close()
			_, _ = tmp.Seek(0, io.SeekEnd)
		}
	}
	return &s3UploadFile{fs: f, path: p, tmp: tmp}, nil
}

type s3UploadFile struct {
	fs   *s3RepoFS
	path string
	tmp  *os.File
}

func (u *s3UploadFile) Read([]byte) (int, error)       { return 0, errors.New("write-only") }
func (u *s3UploadFile) Write(p []byte) (int, error)    { return u.tmp.Write(p) }
func (u *s3UploadFile) Seek(off int64, whence int) (int64, error) { return u.tmp.Seek(off, whence) }
func (u *s3UploadFile) ReadAt(p []byte, off int64) (int, error)   { return u.tmp.ReadAt(p, off) }
func (u *s3UploadFile) Stat() (os.FileInfo, error)                 { return u.tmp.Stat() }
func (u *s3UploadFile) Close() error {
	name := u.tmp.Name()
	defer os.Remove(name)
	if _, err := u.tmp.Seek(0, io.SeekStart); err != nil {
		u.tmp.Close()
		return err
	}
	h := sha256.New()
	if _, err := io.Copy(h, u.tmp); err != nil {
		u.tmp.Close()
		return err
	}
	hash := hex.EncodeToString(h.Sum(nil))
	fi, _ := u.tmp.Stat()
	size := int64(0)
	if fi != nil {
		size = fi.Size()
	}
	if _, err := u.tmp.Seek(0, io.SeekStart); err != nil {
		u.tmp.Close()
		return err
	}
	key := u.fs.keyFor(u.path, false)
	data, resp, err := u.fs.do(http.MethodPut, key, url.Values{}, u.tmp, size, hash, map[string]string{"Content-Type": "application/octet-stream"})
	u.tmp.Close()
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		return s3Error(resp, data)
	}
	return nil
}

func (f *s3RepoFS) Mkdir(p string) error {
	p = cleanRepoPath(p)
	if p == "/" {
		return nil
	}
	key := f.keyFor(p, true)
	data, resp, err := f.do(http.MethodPut, key, url.Values{}, bytes.NewReader(nil), 0, emptySHA256, map[string]string{"Content-Type": "application/x-directory"})
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		return s3Error(resp, data)
	}
	return nil
}

func (f *s3RepoFS) MkdirAll(p string) error { return f.Mkdir(p) }

func (f *s3RepoFS) deleteKey(key string) error {
	data, resp, err := f.do(http.MethodDelete, key, url.Values{}, nil, 0, emptySHA256, nil)
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 && resp.StatusCode != http.StatusNotFound {
		return s3Error(resp, data)
	}
	return nil
}

func (f *s3RepoFS) Remove(p string) error {
	p = cleanRepoPath(p)
	return f.deleteKey(f.keyFor(p, false))
}

func (f *s3RepoFS) RemoveDirectory(p string) error {
	p = cleanRepoPath(p)
	prefix := f.keyFor(p, true)
	res, err := f.list(prefix, "", 0)
	if err != nil {
		return err
	}
	for _, obj := range res.Contents {
		if err := f.deleteKey(obj.Key); err != nil {
			return err
		}
	}
	if prefix != "" && prefix != f.prefix {
		_ = f.deleteKey(prefix)
	}
	return nil
}

func (f *s3RepoFS) copyKey(srcKey, dstKey string) error {
	encodedSrc := "/" + f.cfg.Bucket + "/" + awsURIEncode(srcKey, false)
	data, resp, err := f.do(http.MethodPut, dstKey, url.Values{}, nil, 0, emptySHA256, map[string]string{"x-amz-copy-source": encodedSrc})
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		return s3Error(resp, data)
	}
	return nil
}

func (f *s3RepoFS) Rename(oldPath, newPath string) error {
	oldPath, newPath = cleanRepoPath(oldPath), cleanRepoPath(newPath)
	fi, err := f.Stat(oldPath)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		if err := f.copyKey(f.keyFor(oldPath, false), f.keyFor(newPath, false)); err != nil {
			return err
		}
		return f.deleteKey(f.keyFor(oldPath, false))
	}
	oldPrefix := f.keyFor(oldPath, true)
	newPrefix := f.keyFor(newPath, true)
	res, err := f.list(oldPrefix, "", 0)
	if err != nil {
		return err
	}
	for _, obj := range res.Contents {
		rel := strings.TrimPrefix(obj.Key, oldPrefix)
		if err := f.copyKey(obj.Key, newPrefix+rel); err != nil {
			return err
		}
	}
	for _, obj := range res.Contents {
		_ = f.deleteKey(obj.Key)
	}
	return nil
}

func (f *s3RepoFS) PosixRename(a, b string) error { return f.Rename(a, b) }

type s3RepoFile struct {
	fs     *s3RepoFS
	path   string
	info   os.FileInfo
	offset int64
	body   io.ReadCloser
	eof    bool
}

func (f *s3RepoFile) Stat() (os.FileInfo, error) { return f.info, nil }
func (f *s3RepoFile) Write([]byte) (int, error)  { return 0, errors.New("请以写模式打开文件") }

func (f *s3RepoFile) fetchRange(off int64, end int64) (*http.Response, error) {
	key := f.fs.keyFor(f.path, false)
	headers := map[string]string{}
	if end >= 0 {
		headers["Range"] = fmt.Sprintf("bytes=%d-%d", off, end)
	} else if off > 0 {
		headers["Range"] = fmt.Sprintf("bytes=%d-", off)
	}
	req, err := f.fs.request(http.MethodGet, key, url.Values{}, nil, 0, emptySHA256, headers)
	if err != nil {
		return nil, err
	}
	resp, err := f.fs.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 && resp.StatusCode != http.StatusPartialContent {
		resp.Body.Close()
		return nil, fmt.Errorf("S3 GET 返回 HTTP %d", resp.StatusCode)
	}
	return resp, nil
}

func (f *s3RepoFile) ReadAt(p []byte, off int64) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	resp, err := f.fetchRange(off, off+int64(len(p))-1)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	n, rerr := io.ReadFull(resp.Body, p)
	if rerr == io.EOF || rerr == io.ErrUnexpectedEOF {
		if n > 0 {
			return n, io.EOF
		}
		return 0, io.EOF
	}
	return n, rerr
}

func (f *s3RepoFile) Read(p []byte) (int, error) {
	if f.eof {
		return 0, io.EOF
	}
	if f.body == nil {
		resp, err := f.fetchRange(f.offset, -1)
		if err != nil {
			return 0, err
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

func (f *s3RepoFile) Seek(offset int64, whence int) (int64, error) {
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

func (f *s3RepoFile) Close() error {
	if f.body != nil {
		_ = f.body.Close()
		f.body = nil
	}
	return nil
}
