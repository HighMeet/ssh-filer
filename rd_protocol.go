package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"sync"
)

// 远程桌面：服务端与被控端 Agent 之间的二进制帧协议（走 SSH exec 的标准输入输出）。
// 每帧格式：[4 字节大端长度（含类型字节）][1 字节类型][payload]
// 类型 V：视频帧，payload = [1 字节 flags][8 字节毫秒级时间戳][AVCC 数据]
// 类型 J：JSON 事件 / 状态
const (
	rdMsgVideo byte = 'V'
	rdMsgJSON  byte = 'J'

	rdMaxFrameSize = 32 << 20
	// AVCC 帧头长度：flags + 8 字节时间戳
	rdVideoHeaderLen      = 9
	rdVideoFlagKey   byte = 1
)

func rdWriteFrame(w io.Writer, typ byte, payload []byte) error {
	var hdr [5]byte
	binary.BigEndian.PutUint32(hdr[:4], uint32(len(payload)+1))
	hdr[4] = typ
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	if len(payload) > 0 {
		if _, err := w.Write(payload); err != nil {
			return err
		}
	}
	return nil
}

func rdReadFrame(r io.Reader) (byte, []byte, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n == 0 || n > rdMaxFrameSize {
		return 0, nil, fmt.Errorf("远程桌面帧长度异常：%d", n)
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return 0, nil, err
	}
	return buf[0], buf[1:], nil
}

// rdLimitedBuffer 是只保留末尾 N 字节的并发安全缓冲区，用于捕获 stderr 末尾的报错信息。
type rdLimitedBuffer struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	Limit int
}

func (b *rdLimitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	limit := b.Limit
	if limit <= 0 {
		limit = 4096
	}
	if b.buf.Len()+len(p) > limit {
		data := append(b.buf.Bytes(), p...)
		if len(data) > limit {
			data = data[len(data)-limit:]
		}
		b.buf.Reset()
		b.buf.Write(data)
	} else {
		b.buf.Write(p)
	}
	return len(p), nil
}

func (b *rdLimitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// 被控端与服务端共用的命令消息（浏览器 -> 服务端 -> Agent）
type rdInputCmd struct {
	Type    string  `json:"type"` // input / control / quality
	Kind    string  `json:"kind"` // mouse / wheel / key
	Action  string  `json:"action"`
	X       float64 `json:"x"` // 归一化坐标 0~1
	Y       float64 `json:"y"`
	Button  int     `json:"button"` // 0 左键 1 中键 2 右键
	DeltaX  int     `json:"deltaX"`
	DeltaY  int     `json:"deltaY"`
	Code    string  `json:"code"` // KeyboardEvent.code
	Preset  string  `json:"preset"`
	Text    string  `json:"text"`
	Enabled bool    `json:"enabled"`
	Message string  `json:"message"`
	T       any     `json:"t"`
}
