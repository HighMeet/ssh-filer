package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"io"
	"sync"
)

//go:generate sh -c "cd winagent && GOOS=windows GOARCH=amd64 go build -trimpath -ldflags '-s -w' -o ../winagent/rdagent_windows_amd64.exe . && gzip -9 -c ../winagent/rdagent_windows_amd64.exe > ../winagent/rdagent_windows_amd64.exe.gz && rm -f ../winagent/rdagent_windows_amd64.exe"

// rdWinAgentGZ 是内嵌的 Windows 被控端可执行文件（gzip 压缩），部署时按需解压后上传到被控端。
//
//go:embed winagent/rdagent_windows_amd64.exe.gz
var rdWinAgentGZ []byte

var rdWinAgentCache struct {
	sync.Mutex
	data []byte
	hash string
}

func rdWindowsAgentBytes() ([]byte, string, error) {
	rdWinAgentCache.Lock()
	defer rdWinAgentCache.Unlock()
	if rdWinAgentCache.data != nil {
		return rdWinAgentCache.data, rdWinAgentCache.hash, nil
	}
	zr, err := gzip.NewReader(bytes.NewReader(rdWinAgentGZ))
	if err != nil {
		return nil, "", errors.New("解压 Windows 被控端失败：" + err.Error())
	}
	data, err := io.ReadAll(zr)
	_ = zr.Close()
	if err != nil {
		return nil, "", errors.New("解压 Windows 被控端失败：" + err.Error())
	}
	sum := sha256.Sum256(data)
	rdWinAgentCache.data = data
	rdWinAgentCache.hash = hex.EncodeToString(sum[:])[:12]
	return data, rdWinAgentCache.hash, nil
}
