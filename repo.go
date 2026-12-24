package main

import (
	"errors"
	"io"
	"os"
	"path"
	"time"

	"github.com/pkg/sftp"
)

// RepoCap 描述一个文件仓库支持的能力，前端据此启用/隐藏写操作。
type RepoCap struct {
	Read    bool `json:"read"`
	Write   bool `json:"write"`
	Exec    bool `json:"exec"`
	Desktop bool `json:"desktop"`
}

// repoFile 是仓库内文件句柄的统一抽象：可顺序/随机读写，也可读取目录与元信息。
type repoFile interface {
	io.Reader
	io.Writer
	io.Seeker
	io.ReaderAt
	io.Closer
	Stat() (os.FileInfo, error)
}

// repoFS 是文件仓库的统一文件系统接口；SSH/SFTP、HTTP 目录、WebDAV、S3 均实现该接口。
type repoFS interface {
	Getwd() (string, error)
	RealPath(string) (string, error)
	Stat(string) (os.FileInfo, error)
	Lstat(string) (os.FileInfo, error)
	ReadDir(string) ([]os.FileInfo, error)
	Open(string) (repoFile, error)
	OpenFile(string, int) (repoFile, error)
	Mkdir(string) error
	MkdirAll(string) error
	Remove(string) error
	RemoveDirectory(string) error
	Rename(string, string) error
	PosixRename(string, string) error
	Chmod(string, os.FileMode) error
	Chtimes(string, time.Time, time.Time) error
}

// sshRepoFS 将现有 SFTP 客户端适配为 repoFS。
type sshRepoFS struct{ c *sftp.Client }

func newSSHRepoFS(c *sftp.Client) *sshRepoFS { return &sshRepoFS{c: c} }

func (f *sshRepoFS) Getwd() (string, error)                  { return f.c.Getwd() }
func (f *sshRepoFS) RealPath(p string) (string, error)       { return f.c.RealPath(p) }
func (f *sshRepoFS) Stat(p string) (os.FileInfo, error)      { return f.c.Stat(p) }
func (f *sshRepoFS) Lstat(p string) (os.FileInfo, error)     { return f.c.Lstat(p) }
func (f *sshRepoFS) ReadDir(p string) ([]os.FileInfo, error) { return f.c.ReadDir(p) }
func (f *sshRepoFS) Mkdir(p string) error                    { return f.c.Mkdir(p) }
func (f *sshRepoFS) MkdirAll(p string) error                { return f.c.MkdirAll(p) }
func (f *sshRepoFS) Remove(p string) error                   { return f.c.Remove(p) }
func (f *sshRepoFS) RemoveDirectory(p string) error          { return f.c.RemoveDirectory(p) }
func (f *sshRepoFS) Rename(a, b string) error                { return f.c.Rename(a, b) }
func (f *sshRepoFS) PosixRename(a, b string) error           { return f.c.PosixRename(a, b) }
func (f *sshRepoFS) Chmod(p string, m os.FileMode) error     { return f.c.Chmod(p, m) }
func (f *sshRepoFS) Chtimes(p string, a, m time.Time) error  { return f.c.Chtimes(p, a, m) }
func (f *sshRepoFS) Open(p string) (repoFile, error) {
	fh, err := f.c.Open(p)
	if err != nil {
		return nil, err
	}
	return fh, nil
}
func (f *sshRepoFS) OpenFile(p string, flags int) (repoFile, error) {
	fh, err := f.c.OpenFile(p, flags)
	if err != nil {
		return nil, err
	}
	return fh, nil
}

func (s *Session) isSSH() bool { return s.Kind == "" || s.Kind == "ssh" }

func (s *Session) files() repoFS {
	if s.fs != nil {
		return s.fs
	}
	if s.sftpClient != nil {
		s.fs = newSSHRepoFS(s.sftpClient)
		return s.fs
	}
	return nil
}

func (s *Session) requireFS() (repoFS, error) {
	f := s.files()
	if f == nil {
		return nil, errors.New("仓库未连接或不可用")
	}
	return f, nil
}

func requireWrite(s *Session) error {
	if !s.Caps.Write {
		return errors.New("该文件仓库为只读，不支持写入操作")
	}
	return nil
}

// removeAllRepo 递归删除仓库路径。
func removeAllRepo(c repoFS, p string) error {
	fi, err := c.Lstat(p)
	if err != nil {
		if isNotExist(err) {
			return nil
		}
		return err
	}
	if !fi.IsDir() {
		return c.Remove(p)
	}
	entries, err := c.ReadDir(p)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if err := removeAllRepo(c, path.Join(p, e.Name())); err != nil {
			return err
		}
	}
	return c.RemoveDirectory(p)
}
