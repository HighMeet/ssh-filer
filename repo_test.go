package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestHTTPRepoFSDirectoryAndSingleFile(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "sub"), 0o755)
	os.WriteFile(filepath.Join(dir, "hello.txt"), []byte("hello world"), 0o644)
	os.WriteFile(filepath.Join(dir, "sub", "a.bin"), []byte("abc"), 0o644)
	ts := httptest.NewServer(http.FileServer(http.Dir(dir)))
	defer ts.Close()

	for _, root := range []string{ts.URL + "/", ts.URL} {
		fs, err := newHTTPRepoFS(root, "", "")
		if err != nil {
			t.Fatal(err)
		}
		if fs.singleFile {
			t.Fatalf("expected directory mode for %s", root)
		}
		infos, err := fs.ReadDir("/")
		if err != nil {
			t.Fatalf("ReadDir: %v", err)
		}
		names := []string{}
		for _, fi := range infos {
			names = append(names, fi.Name())
		}
		sort.Strings(names)
		if strings.Join(names, ",") != "hello.txt,sub" {
			t.Fatalf("unexpected names %v", names)
		}
		fi, err := fs.Stat("/hello.txt")
		if err != nil || fi.IsDir() || fi.Size() != 11 {
			t.Fatalf("stat hello.txt: %+v %v", fi, err)
		}
		fh, err := fs.Open("/hello.txt")
		if err != nil {
			t.Fatal(err)
		}
		hdr := make([]byte, 5)
		if _, err := fh.Read(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := fh.Seek(6, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		rest, _ := io.ReadAll(fh)
		fh.Close()
		if string(hdr) != "hello" || string(rest) != "world" {
			t.Fatalf("read mismatch %q %q", hdr, rest)
		}
		if _, err := fs.OpenFile("/x.txt", os.O_WRONLY|os.O_CREATE); err == nil {
			t.Fatal("expected read-only error")
		}
	}

	// 单文件 URL
	sf, err := newHTTPRepoFS(ts.URL+"/hello.txt", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !sf.singleFile || sf.fileName != "hello.txt" {
		t.Fatalf("expected single file mode: %+v", sf)
	}
	infos, err := sf.ReadDir("/")
	if err != nil || len(infos) != 1 || infos[0].Name() != "hello.txt" {
		t.Fatalf("single file list: %v %v", infos, err)
	}
	fh, err := sf.Open("/hello.txt")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(fh)
	fh.Close()
	if string(data) != "hello world" {
		t.Fatalf("single file content %q", data)
	}
}

func TestHTTPRepoHTMLListMetaSizes(t *testing.T) {
	nginxHTML := `<html><head><title>Index of /aarch64/</title></head><body><h1>Index of /aarch64/</h1><hr><pre><a href="../">../</a>
<a href="ansible-3.3.0.tar.gz">ansible-3.3.0.tar.gz</a>                               24-Dec-2026 15:07    108K
<a href="big.tar.gz">big.tar.gz</a>                                         24-Dec-2026 15:08      2G
<a href="md5sum.txt">md5sum.txt</a>                                         24-Dec-2026 15:08     801
<a href="long-name-20261217-1317.iso">long-name-20261217-1317..&gt;</a> 24-Dec-2026 12:54    800M
</pre><hr></body></html>`
	apacheHTML := `<html><body><table><tr><th>Name</th><th>Size</th></tr>
<tr><td><a href="a.txt">a.txt</a></td><td>2026-12-24 15:07</td><td class="indexcolsize">12345</td></tr>
<tr><td><a href="b.tar.gz">b.tar.gz</a></td><td>2026-12-24 15:08</td><td>0</td></tr>
</table></body></html>`
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if strings.HasPrefix(r.URL.Path, "/aarch64") {
			io.WriteString(w, nginxHTML)
			return
		}
		io.WriteString(w, apacheHTML)
	}))
	defer ts.Close()

	check := func(root string, want map[string]int64) {
		fs, err := newHTTPRepoFS(root, "", "")
		if err != nil {
			t.Fatal(err)
		}
		infos, err := fs.ReadDir("/")
		if err != nil {
			t.Fatalf("ReadDir %s: %v", root, err)
		}
		got := map[string]int64{}
		for _, fi := range infos {
			got[fi.Name()] = fi.Size()
		}
		for name, size := range want {
			if got[name] != size {
				t.Errorf("%s size of %s = %d, want %d (all=%v)", root, name, got[name], size, got)
			}
		}
		if len(got) != len(want) {
			t.Errorf("%s entries = %v, want %v", root, got, want)
		}
	}
	check(ts.URL+"/aarch64/", map[string]int64{
		"ansible-3.3.0.tar.gz":      108 << 10,
		"big.tar.gz":                2 << 30,
		"md5sum.txt":                801,
		"long-name-20261217-1317.iso": 800 << 20,
	})
	check(ts.URL+"/apache/", map[string]int64{
		"a.txt":    12345,
		"b.tar.gz": 0,
	})

	// 修改时间也应被正确解析
	fs, _ := newHTTPRepoFS(ts.URL+"/aarch64/", "", "")
	infos, err := fs.ReadDir("/")
	if err != nil {
		t.Fatal(err)
	}
	for _, fi := range infos {
		if fi.Name() == "ansible-3.3.0.tar.gz" {
			want := time.Date(2026, 12, 24, 15, 7, 0, 0, time.UTC)
			if !fi.ModTime().Equal(want) {
				t.Errorf("mod time = %v, want %v", fi.ModTime(), want)
			}
		}
	}
}

type fakeDAV struct {
	mu   sync.Mutex
	files map[string][]byte
	dirs  map[string]bool
}

func newFakeDAV() *fakeDAV {
	return &fakeDAV{files: map[string][]byte{}, dirs: map[string]bool{"/": true, "/dav": true, "/dav/": true}}
}

func davEscapePath(p string) string {
	parts := strings.Split(p, "/")
	for i, seg := range parts {
		parts[i] = url.PathEscape(seg)
	}
	return strings.Join(parts, "/")
}

func (d *fakeDAV) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	key := strings.TrimPrefix(r.URL.Path, "/dav")
	if key == "" {
		key = "/"
	}
	switch r.Method {
	case "PROPFIND":
		depth := r.Header.Get("Depth")
		exists := d.dirs[key] || d.files[key] != nil
		if !exists && key != "/" {
			// 也允许目录无显式记录但存在子项
			prefix := strings.TrimSuffix(key, "/") + "/"
			for k := range d.files {
				if strings.HasPrefix(k, prefix) {
					exists = true
					break
				}
			}
		}
		if !exists {
			http.NotFound(w, r)
			return
		}
		type resp struct {
			Href  string
			IsDir bool
			Size  int
			Mod   string
		}
		out := []resp{}
		isDir := d.dirs[key] || strings.HasSuffix(key, "/")
		if isDir {
			base := strings.TrimSuffix(key, "/")
			if base == "" {
				base = ""
			}
			out = append(out, resp{Href: "/dav" + davEscapePath(base+"/"), IsDir: true, Mod: time.Now().UTC().Format(http.TimeFormat)})
			if depth == "1" {
				seen := map[string]bool{}
				for k, v := range d.files {
					dir := strings.TrimSuffix(base, "/") + "/"
					if !strings.HasPrefix(k, dir) {
						continue
					}
					rest := strings.TrimPrefix(k, dir)
					if rest == "" || strings.Contains(rest, "/") {
						continue
					}
					seen[rest] = true
					out = append(out, resp{Href: "/dav" + davEscapePath(dir+rest), Size: len(v), Mod: time.Now().UTC().Format(http.TimeFormat)})
				}
				for dk := range d.dirs {
					if dk == "/" || dk == "/dav" || dk == "/dav/" {
						continue
					}
					dir := strings.TrimSuffix(base, "/") + "/"
					if !strings.HasPrefix(dk, dir) {
						continue
					}
					rest := strings.TrimPrefix(dk, dir)
					rest = strings.Trim(rest, "/")
					if rest == "" || strings.Contains(rest, "/") || seen[rest] {
						continue
					}
					seen[rest] = true
					out = append(out, resp{Href: "/dav" + davEscapePath(dir+rest+"/"), IsDir: true, Mod: time.Now().UTC().Format(http.TimeFormat)})
				}
			}
		} else {
			out = append(out, resp{Href: "/dav" + davEscapePath(key), Size: len(d.files[key]), Mod: time.Now().UTC().Format(http.TimeFormat)})
		}
		var b strings.Builder
		b.WriteString(`<?xml version="1.0" encoding="utf-8"?><d:multistatus xmlns:d="DAV:">`)
		for _, it := range out {
			b.WriteString("<d:response><d:href>" + it.Href + "</d:href><d:propstat><d:prop>")
			if it.IsDir {
				b.WriteString("<d:resourcetype><d:collection/></d:resourcetype>")
			} else {
				b.WriteString("<d:resourcetype/>")
			}
			b.WriteString(fmt.Sprintf(`<d:getcontentlength>%d</d:getcontentlength><d:getlastmodified>%s</d:getlastmodified>`, it.Size, it.Mod))
			b.WriteString("</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>")
		}
		b.WriteString("</d:multistatus>")
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(207)
		io.WriteString(w, b.String())
	case "MKCOL":
		d.dirs[strings.TrimSuffix(key, "/")] = true
		d.dirs[key] = true
		w.WriteHeader(201)
	case "PUT":
		data, _ := io.ReadAll(r.Body)
		d.files[key] = data
		w.WriteHeader(201)
	case "GET":
		data, ok := d.files[key]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Range") != "" {
			var start int
			fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-", &start)
			if start > len(data) {
				start = len(data)
			}
			w.WriteHeader(206)
			w.Write(data[start:])
			return
		}
		w.Write(data)
	case "DELETE":
		if _, ok := d.files[key]; ok {
			delete(d.files, key)
			w.WriteHeader(204)
			return
		}
		prefix := strings.TrimSuffix(key, "/") + "/"
		for k := range d.files {
			if strings.HasPrefix(k, prefix) {
				delete(d.files, k)
			}
		}
		for k := range d.dirs {
			if k == key || strings.HasPrefix(k, prefix) {
				delete(d.dirs, k)
			}
		}
		w.WriteHeader(204)
	case "MOVE":
		dest, _ := url.Parse(r.Header.Get("Destination"))
		dkey := strings.TrimPrefix(dest.Path, "/dav")
		if data, ok := d.files[key]; ok {
			d.files[dkey] = data
			delete(d.files, key)
		}
		w.WriteHeader(201)
	default:
		w.WriteHeader(405)
	}
}

func TestWebDAVRepoFS(t *testing.T) {
	ts := httptest.NewServer(newFakeDAV())
	defer ts.Close()
	fs, err := newWebDAVFS(ts.URL+"/dav/", "u", "p")
	if err != nil {
		t.Fatal(err)
	}
	if err := fs.MkdirAll("/docs"); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	up, err := fs.OpenFile("/docs/a.txt", os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		t.Fatalf("OpenFile: %v", err)
	}
	if _, err := up.Write([]byte("dav-content")); err != nil {
		t.Fatal(err)
	}
	if err := up.Close(); err != nil {
		t.Fatalf("upload close: %v", err)
	}
	infos, err := fs.ReadDir("/docs")
	if err != nil || len(infos) != 1 || infos[0].Name() != "a.txt" {
		t.Fatalf("ReadDir: %+v %v", infos, err)
	}
	fh, err := fs.Open("/docs/a.txt")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(fh)
	fh.Close()
	if string(data) != "dav-content" {
		t.Fatalf("content %q", data)
	}
	if err := fs.Rename("/docs/a.txt", "/docs/b.txt"); err != nil {
		t.Fatalf("rename: %v", err)
	}
	if _, err := fs.Stat("/docs/b.txt"); err != nil {
		t.Fatalf("stat renamed: %v", err)
	}
	if err := removeAllRepo(fs, "/docs"); err != nil {
		t.Fatalf("removeAll: %v", err)
	}
	if _, err := fs.Stat("/docs"); !isNotExist(err) {
		t.Fatalf("expected not exist, got %v", err)
	}
}

type fakeS3 struct {
	mu     sync.Mutex
	objs   map[string][]byte
	sawSig bool
}

func (s *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 ") {
		s.sawSig = true
	}
	p := strings.TrimPrefix(r.URL.Path, "/")
	parts := strings.SplitN(p, "/", 2)
	key := ""
	if len(parts) == 2 {
		key = parts[1]
	}
	switch r.Method {
	case "GET":
		if r.URL.Query().Get("list-type") == "2" {
			prefix := r.URL.Query().Get("prefix")
			delim := r.URL.Query().Get("delimiter")
			type obj struct {
				Key  string `xml:"Key"`
				Size int    `xml:"Size"`
				Mod  string `xml:"LastModified"`
			}
			contents := []obj{}
			cps := []string{}
			seen := map[string]bool{}
			keys := make([]string, 0, len(s.objs))
			for k := range s.objs {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				if !strings.HasPrefix(k, prefix) {
					continue
				}
				rest := strings.TrimPrefix(k, prefix)
				if delim != "" && strings.Contains(rest, delim) {
					cp := prefix + strings.SplitN(rest, delim, 2)[0] + delim
					if !seen[cp] {
						seen[cp] = true
						cps = append(cps, cp)
					}
					continue
				}
				contents = append(contents, obj{Key: k, Size: len(s.objs[k]), Mod: time.Now().UTC().Format(time.RFC3339)})
			}
			var b strings.Builder
			b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/">`)
			b.WriteString("<IsTruncated>false</IsTruncated>")
			for _, o := range contents {
				b.WriteString(fmt.Sprintf("<Contents><Key>%s</Key><Size>%d</Size><LastModified>%s</LastModified></Contents>", o.Key, o.Size, o.Mod))
			}
			for _, cp := range cps {
				b.WriteString(fmt.Sprintf("<CommonPrefixes><Prefix>%s</Prefix></CommonPrefixes>", cp))
			}
			b.WriteString("</ListBucketResult>")
			w.Header().Set("Content-Type", "application/xml")
			io.WriteString(w, b.String())
			return
		}
		data, ok := s.objs[key]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if rng := r.Header.Get("Range"); rng != "" {
			var start, end int
			fmt.Sscanf(rng, "bytes=%d-%d", &start, &end)
			if end == 0 || end >= len(data) {
				end = len(data) - 1
			}
			if start > len(data)-1 {
				w.WriteHeader(416)
				return
			}
			w.WriteHeader(206)
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(data)))
			w.Write(data[start : end+1])
			return
		}
		w.Write(data)
	case "HEAD":
		data, ok := s.objs[key]
		if !ok {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(data)))
		w.Header().Set("Last-Modified", time.Now().UTC().Format(http.TimeFormat))
		w.WriteHeader(200)
	case "PUT":
		if cs := r.Header.Get("x-amz-copy-source"); cs != "" {
			src := strings.TrimPrefix(strings.TrimPrefix(cs, "/"), parts[0]+"/")
			if dec, err := url.PathUnescape(src); err == nil {
				src = dec
			}
			data, ok := s.objs[src]
			if !ok {
				w.WriteHeader(404)
				return
			}
			s.objs[key] = append([]byte(nil), data...)
			io.WriteString(w, "<CopyObjectResult/>")
			return
		}
		data, _ := io.ReadAll(r.Body)
		if !strings.HasSuffix(key, "/") {
			s.objs[key] = data
		}
		w.WriteHeader(200)
	case "DELETE":
		delete(s.objs, key)
		w.WriteHeader(204)
	}
}

func TestS3RepoFS(t *testing.T) {
	mock := &fakeS3{objs: map[string][]byte{"root/stock.txt": []byte("s3-data")}}
	ts := httptest.NewServer(mock)
	defer ts.Close()
	fs, err := newS3RepoFS(s3Config{Endpoint: ts.URL, Region: "us-east-1", Bucket: "bkt", AccessKey: "ak", SecretKey: "sk", Prefix: "root", PathStyle: true})
	if err != nil {
		t.Fatal(err)
	}
	infos, err := fs.ReadDir("/")
	if err != nil || len(infos) != 1 || infos[0].Name() != "stock.txt" {
		t.Fatalf("ReadDir: %+v %v", infos, err)
	}
	fh, err := fs.Open("/stock.txt")
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4)
	if _, err := fh.Read(buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != "s3-d" {
		t.Fatalf("read %q", buf)
	}
	// Seek 后 Range 读取
	if _, err := fh.Seek(3, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	rest, _ := io.ReadAll(fh)
	fh.Close()
	if string(rest) != "data" {
		t.Fatalf("seek read %q", rest)
	}
	up, err := fs.OpenFile("/docs/new.txt", os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		t.Fatal(err)
	}
	up.Write([]byte("uploaded"))
	if err := up.Close(); err != nil {
		t.Fatalf("upload: %v", err)
	}
	if string(mock.objs["root/docs/new.txt"]) != "uploaded" {
		t.Fatalf("uploaded key missing: %+v", mock.objs)
	}
	if err := fs.Rename("/docs/new.txt", "/docs/renamed.txt"); err != nil {
		t.Fatalf("rename: %v", err)
	}
	if string(mock.objs["root/docs/renamed.txt"]) != "uploaded" {
		t.Fatalf("renamed key missing")
	}
	if _, ok := mock.objs["root/docs/new.txt"]; ok {
		t.Fatalf("old key still exists")
	}
	if err := removeAllRepo(fs, "/docs"); err != nil {
		t.Fatalf("removeAll: %v", err)
	}
	if len(mock.objs) != 1 {
		t.Fatalf("cleanup failed: %+v", mock.objs)
	}
	if !mock.sawSig {
		t.Fatal("expected AWS4-HMAC-SHA256 Authorization header")
	}
}
