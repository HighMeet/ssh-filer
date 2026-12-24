package main

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"
)

// ---------- 访问密码（HTTP Basic Auth） ----------

func basicAuth(next http.Handler, password string) http.Handler {
	if password == "" {
		return next
	}
	pw := []byte(password)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, p, ok := r.BasicAuth()
		if !ok || subtle.ConstantTimeCompare([]byte(p), pw) != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="filebridge", charset="UTF-8"`)
			http.Error(w, "需要访问密码", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ---------- SSH 主机指纹（首次信任 TOFU，保存在本地 known_hosts.json） ----------

type KnownHostEntry struct {
	Key         string `json:"key"`         // ssh.MarshalAuthorizedKey 文本，用于比对公钥本身
	Fingerprint string `json:"fingerprint"` // SHA256:...
	Host        string `json:"host"`
	Port        int    `json:"port"`
	UpdatedAt   int64  `json:"updatedAt"`
}

var knownHostsMu sync.Mutex

func knownHostsPath() string {
	return filepath.Join(appConfigDir(), "known_hosts.json")
}

func loadKnownHosts() map[string]KnownHostEntry {
	out := map[string]KnownHostEntry{}
	b, err := os.ReadFile(knownHostsPath())
	if err != nil {
		return out
	}
	_ = json.Unmarshal(b, &out)
	return out
}

func saveKnownHosts(m map[string]KnownHostEntry) error {
	p := knownHostsPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func hostKeyID(host string, port int) string {
	return net.JoinHostPort(host, strconv.Itoa(port))
}

// verifyHostKey 校验握手捕获的主机公钥；返回 (需要用户确认的信息, error)。
// needConfirm != nil 时表示首次连接或指纹变化，需要调用方让用户确认。
type hostKeyChallenge struct {
	Unknown        bool
	Changed        bool
	Fingerprint    string
	OldFingerprint string
	Host           string
	Port           int
}

func verifyHostKey(host string, port int, presented ssh.PublicKey, trustedFingerprint string) (*hostKeyChallenge, error) {
	if presented == nil {
		return nil, fmt.Errorf("未能获取主机密钥")
	}
	fp := ssh.FingerprintSHA256(presented)
	keyLine := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(presented)))
	id := hostKeyID(host, port)
	knownHostsMu.Lock()
	defer knownHostsMu.Unlock()
	all := loadKnownHosts()
	entry, ok := all[id]
	if ok {
		if strings.TrimSpace(entry.Key) == keyLine {
			return nil, nil // 指纹一致
		}
		// 已记录但密钥变化
		if trustedFingerprint == "" {
			return &hostKeyChallenge{Changed: true, Fingerprint: fp, OldFingerprint: entry.Fingerprint, Host: host, Port: port}, nil
		}
		if trustedFingerprint != fp {
			return nil, fmt.Errorf("确认的主机指纹与本次连接不一致，已中止")
		}
		all[id] = KnownHostEntry{Key: keyLine, Fingerprint: fp, Host: host, Port: port, UpdatedAt: nowUnix()}
		if err := saveKnownHosts(all); err != nil {
			return nil, fmt.Errorf("保存主机指纹失败：%w", err)
		}
		return nil, nil
	}
	// 首次连接
	if trustedFingerprint == "" {
		return &hostKeyChallenge{Unknown: true, Fingerprint: fp, Host: host, Port: port}, nil
	}
	if trustedFingerprint != fp {
		return nil, fmt.Errorf("确认的主机指纹与本次连接不一致，已中止")
	}
	all[id] = KnownHostEntry{Key: keyLine, Fingerprint: fp, Host: host, Port: port, UpdatedAt: nowUnix()}
	if err := saveKnownHosts(all); err != nil {
		return nil, fmt.Errorf("保存主机指纹失败：%w", err)
	}
	return nil, nil
}

// ---------- 限速辅助（上传/下载） ----------

func parseLimitBps(kbps string) int64 {
	n, err := strconv.Atoi(strings.TrimSpace(kbps))
	if err != nil || n <= 0 {
		return 0
	}
	if n > 1024*1024 {
		n = 1024 * 1024
	}
	return int64(n) * 1024
}

type throttledReader struct {
	r  io.Reader
	rl *rateLimiter
}

func (t *throttledReader) Read(p []byte) (int, error) {
	n, err := t.r.Read(p)
	if n > 0 && t.rl != nil {
		if werr := t.rl.wait(int64(n), nil); werr != nil {
			return n, werr
		}
	}
	return n, err
}

type throttledWriter struct {
	w  io.Writer
	rl *rateLimiter
}

func (t *throttledWriter) Write(p []byte) (int, error) {
	if t.rl != nil {
		if err := t.rl.wait(int64(len(p)), nil); err != nil {
			return 0, err
		}
	}
	return t.w.Write(p)
}

// copyWithLimit 从 src 拷贝到 w，按 limitBps 限速（0 表示不限）。
func copyWithLimit(w io.Writer, src io.Reader, limitBps int64) error {
	rl := newRateLimiter(limitBps)
	buf := make([]byte, 256*1024)
	for {
		n, rerr := src.Read(buf)
		if n > 0 {
			if rl != nil {
				if werr := rl.wait(int64(n), nil); werr != nil {
					return werr
				}
			}
			if _, werr := w.Write(buf[:n]); werr != nil {
				return werr
			}
		}
		if rerr == io.EOF {
			return nil
		}
		if rerr != nil {
			return rerr
		}
	}
}
