package main

import (
	"archive/zip"
	"github.com/pkg/sftp"
	"net"
	"os"
	"testing"
)

func TestProtectIsolated(t *testing.T) {
	d := t.TempDir()
	t.Chdir(d)
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	srv, e := sftp.NewServer(a)
	must(e)
	go srv.Serve()
	c, e := sftp.NewClientPipe(b, b)
	must(e)
	defer c.Close()
	sessions["stub"] = &Session{Home: d, sftpClient: c}
	defer delete(sessions, "stub")
	p := d + "/sample"
	must(os.WriteFile(p, []byte("old"), 0600))
	f, e := protectedOpen(newSSHRepoFS(c), p)
	must(e)
	_, e = f.Write([]byte("new"))
	must(e)
	must(f.Close())
	restore := func(prefix string) {
		q := protectRequest{Sid: "stub", Action: "list"}
		v, e := protectAction(q)
		must(e)
		for id := range v.(map[string]string) {
			if len(id) >= len(prefix) && id[:len(prefix)] == prefix {
				q.Action = "restore"
				q.ID = id
				_, e = protectAction(q)
				must(e)
				return
			}
		}
		t.Fatal(prefix)
	}
	restore("版本")
	must(preserve(newSSHRepoFS(c), p, true))
	restore("回收")
	data, e := os.ReadFile(p)
	must(e)
	if string(data) != "old" {
		t.Fatal(string(data))
	}
	out := d + "/out"
	must(os.Mkdir(out, 0700))
	_, e = previewTransfer(TransferRequest{SrcSid: "stub", DstSid: "stub", DstDir: out, Paths: []string{p}, Move: true})
	must(e)
	if _, e = os.Stat(p); e != nil {
		t.Fatal(e)
	}
	z, e := os.Create(d + "/a.zip")
	must(e)
	w := zip.NewWriter(z)
	for _, n := range []string{"../bad", "ok"} {
		r, e := w.Create(n)
		must(e)
		_, e = r.Write(data)
		must(e)
	}
	must(w.Close())
	must(z.Close())
	v, e := browseArchive(newSSHRepoFS(c), z.Name(), out, protectRequest{Action: "extract", Names: []string{"ok"}})
	must(e)
	if len(v.([]string)) != 1 {
		t.Fatal(v)
	}
	data, e = os.ReadFile(out + "/ok")
	must(e)
	if string(data) != "old" {
		t.Fatal(string(data))
	}
}
