//go:build windows

package main

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image/jpeg"
	"io"
	"math"
	"os"
	"strings"
	"sync"
	"time"
)

// 远程桌面 Windows 被控端（纯 Go + Win32 API，无需安装 ffmpeg/xdotool）
// 与服务端之间使用与 Linux Agent 相同的帧协议：[4 字节长度][1 字节类型][payload]

const (
	msgVideo byte = 'V'
	msgJSON  byte = 'J'

	controlReadOnly = "readonly"
	controlPending  = "pending"
	controlGranted  = "granted"
)

type inputCmd struct {
	Type    string  `json:"type"`
	Kind    string  `json:"kind"`
	Action  string  `json:"action"`
	X       float64 `json:"x"`
	Y       float64 `json:"y"`
	Button  int     `json:"button"`
	DeltaX  int     `json:"deltaX"`
	DeltaY  int     `json:"deltaY"`
	Code    string  `json:"code"`
	Preset  string  `json:"preset"`
	Text    string  `json:"text"`
	Enabled bool    `json:"enabled"`
	Message string  `json:"message"`
}

type presetDef struct {
	Name       string
	MaxWidth   int
	FPS        int
	Quality    int
	Background bool
}

var winPresets = map[string]presetDef{
	"smooth":   {Name: "smooth", MaxWidth: 1280, FPS: 20, Quality: 55},
	"balanced": {Name: "balanced", MaxWidth: 1920, FPS: 25, Quality: 65},
	"sharp":    {Name: "sharp", MaxWidth: 2560, FPS: 30, Quality: 80},
}

func winPresetOf(name string) presetDef {
	if p, ok := winPresets[name]; ok {
		return p
	}
	return winPresets["balanced"]
}

func winStreamPreset(cmd inputCmd) presetDef {
	p := winPresetOf(cmd.Preset)
	if cmd.Action == "background" {
		p.Background = true
		p.FPS = 4
	}
	return p
}

type options struct {
	Display     string
	AutoApprove bool
	Preset      string
}

type winAgent struct {
	opts    options
	screenW int
	screenH int

	outMu sync.Mutex
	out   *bufio.Writer

	encMu     sync.Mutex
	encCancel func()
	encDone   chan struct{}
	preset    presetDef

	ctlMu   sync.Mutex
	control string

	keysMu  sync.Mutex
	keys    map[uint8]bool
	buttons map[int]bool

	// ctlMu 同时保护控制权限和剪贴板轮询会话。
	clipAuto bool
	clipStop chan struct{}
	clipLast *string

	shutdown chan struct{}
	shutOnce sync.Once
}

func main() {
	var opt options
	var agentMode bool
	flag.BoolVar(&agentMode, "agent", false, "以远程桌面被控端模式运行")
	flag.StringVar(&opt.Display, "display", "", "兼容参数（Windows 下忽略）")
	flag.BoolVar(&opt.AutoApprove, "auto-approve", false, "自动同意远程控制请求")
	flag.StringVar(&opt.Preset, "preset", "", "初始画质档位")
	flag.Parse()
	if !agentMode {
		fmt.Fprintln(os.Stderr, "Windows 远程桌面被控端仅支持 -agent 模式，由主程序通过 SSH 自动启动")
		os.Exit(2)
	}
	initWinDPI()
	sw, sh := winScreenMetrics()
	if sw <= 0 || sh <= 0 {
		fmt.Fprintln(os.Stderr, "远程桌面被控端错误：无法获取屏幕分辨率")
		os.Exit(1)
	}
	a := &winAgent{
		opts:     opt,
		screenW:  sw,
		screenH:  sh,
		out:      bufio.NewWriterSize(os.Stdout, 256*1024),
		control:  controlReadOnly,
		keys:     map[uint8]bool{},
		buttons:  map[int]bool{},
		shutdown: make(chan struct{}),
	}
	defer a.stop()
	a.writeJSON(map[string]any{
		"type":         "ready",
		"os":           "windows",
		"display":      "Windows 桌面",
		"screenWidth":  sw,
		"screenHeight": sh,
		"control":      a.control,
		"encoder":      "Windows GDI/JPEG",
		"rtcSupported": false,
		"clipboard":    true,
		"tray":         false,
	})
	a.startEncoder(winPresetOf(opt.Preset))

	reader := bufio.NewReaderSize(os.Stdin, 64*1024)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			line = []byte(strings.TrimSpace(string(line)))
			if len(line) > 0 {
				var cmd inputCmd
				if jerr := json.Unmarshal(line, &cmd); jerr == nil {
					a.handleCommand(cmd)
				}
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return
			}
			return
		}
	}
}

func (a *winAgent) stop() {
	a.shutOnce.Do(func() {
		close(a.shutdown)
		a.encMu.Lock()
		cancel := a.encCancel
		done := a.encDone
		a.encCancel = nil
		a.encDone = nil
		a.encMu.Unlock()
		if cancel != nil {
			cancel()
		}
		if done != nil {
			<-done
		}
		a.releaseAllInputs()
	})
}

func (a *winAgent) writeFrame(typ byte, payload []byte) error {
	a.outMu.Lock()
	defer a.outMu.Unlock()
	var hdr [5]byte
	binary.BigEndian.PutUint32(hdr[:4], uint32(len(payload)+1))
	hdr[4] = typ
	if _, err := a.out.Write(hdr[:]); err != nil {
		return err
	}
	if len(payload) > 0 {
		if _, err := a.out.Write(payload); err != nil {
			return err
		}
	}
	return a.out.Flush()
}

func (a *winAgent) writeJSON(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	_ = a.writeFrame(msgJSON, b)
}

func (a *winAgent) writeError(msg string) {
	a.writeJSON(map[string]any{"type": "error", "message": msg})
}

func (a *winAgent) handleCommand(cmd inputCmd) {
	switch cmd.Type {
	case "input":
		a.handleInput(cmd)
	case "control":
		switch cmd.Action {
		case "request":
			a.requestControl()
		case "release", "revoke":
			a.releaseControl()
		}
	case "quality":
		a.startEncoder(winStreamPreset(cmd))
	case "clipboard":
		a.handleClipboard(cmd)
	}
}

// ---------- 控制授权 ----------

func (a *winAgent) getControl() string {
	a.ctlMu.Lock()
	defer a.ctlMu.Unlock()
	return a.control
}

func (a *winAgent) isControlGranted() bool {
	return a.getControl() == controlGranted
}

func (a *winAgent) requestControl() {
	a.ctlMu.Lock()
	if a.control == controlGranted {
		a.ctlMu.Unlock()
		a.writeJSON(map[string]any{"type": "control", "state": "granted"})
		return
	}
	if a.control == controlPending {
		a.ctlMu.Unlock()
		return
	}
	a.control = controlPending
	a.ctlMu.Unlock()
	a.writeJSON(map[string]any{"type": "control", "state": "pending"})
	go a.promptControl()
}

func (a *winAgent) promptControl() {
	approved := false
	reason := ""
	if a.opts.AutoApprove {
		approved = true
	} else {
		ok, timedOut := winConfirmControlDialog(25 * time.Second)
		if timedOut {
			reason = "被控端确认超时，已拒绝"
		} else if ok {
			approved = true
		} else {
			reason = "被控端拒绝了控制请求"
		}
	}
	if approved {
		a.ctlMu.Lock()
		if a.control != controlPending {
			a.ctlMu.Unlock()
			return
		}
		a.control = controlGranted
		a.updateClipboardPollLocked()
		a.ctlMu.Unlock()
		a.writeJSON(map[string]any{"type": "control", "state": "granted"})
		return
	}
	a.ctlMu.Lock()
	wasPending := a.control == controlPending
	if wasPending {
		a.control = controlReadOnly
	}
	a.ctlMu.Unlock()
	if wasPending {
		a.writeJSON(map[string]any{"type": "control", "state": "denied", "message": reason})
	}
}

func (a *winAgent) releaseControl() {
	a.ctlMu.Lock()
	if a.control == controlGranted || a.control == controlPending {
		a.control = controlReadOnly
		a.updateClipboardPollLocked()
	}
	a.ctlMu.Unlock()
	a.releaseAllInputs()
	a.writeJSON(map[string]any{"type": "control", "state": "released"})
}

// ---------- 采集与编码（GDI 抓屏 + JPEG） ----------

func (a *winAgent) startEncoder(preset presetDef) {
	a.encMu.Lock()
	cancelPrev := a.encCancel
	donePrev := a.encDone
	a.encCancel = nil
	a.encDone = nil
	a.encMu.Unlock()
	if cancelPrev != nil {
		cancelPrev()
		if donePrev != nil {
			<-donePrev
		}
	}
	done := make(chan struct{})
	cancel := make(chan struct{})
	var closeOnce sync.Once
	stop := func() {
		closeOnce.Do(func() { close(cancel) })
	}
	a.encMu.Lock()
	a.encCancel = stop
	a.encDone = done
	a.preset = preset
	a.encMu.Unlock()
	go func() {
		defer close(done)
		a.encodeOnce(cancel, preset)
	}()
}

func (a *winAgent) outputSize(preset presetDef) (int, int) {
	w, h := a.screenW, a.screenH
	if preset.MaxWidth > 0 && w > preset.MaxWidth {
		nw := preset.MaxWidth
		nh := h * nw / w
		w, h = nw, nh
	}
	w -= w % 2
	h -= h % 2
	if w < 2 {
		w = 2
	}
	if h < 2 {
		h = 2
	}
	return w, h
}

func (a *winAgent) encodeOnce(stop <-chan struct{}, preset presetDef) {
	ow, oh := a.outputSize(preset)
	capt, err := newWinCapture(a.screenW, a.screenH, ow, oh)
	if err != nil {
		a.writeError("初始化 Windows 屏幕采集失败：" + err.Error())
		return
	}
	defer capt.close()
	fps := preset.FPS
	if fps <= 0 {
		fps = 25
	}
	quality := preset.Quality
	if quality <= 0 {
		quality = 65
	}
	a.writeJSON(map[string]any{
		"type":       "config",
		"codec":      "jpeg",
		"width":      ow,
		"height":     oh,
		"fps":        fps,
		"background": preset.Background,
		"preset":     preset.Name,
		"encoder":    "Windows GDI/JPEG",
		"encoding":   "jpeg",
	})

	interval := time.Second / time.Duration(fps)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	const headerSize = 9
	payload := make([]byte, headerSize)
	payload[0] = 1
	w := &sliceWriter{buf: &payload}
	var lastSent time.Time
	var frames, encodedBytes, lastFrames, lastBytes int64
	lastStat := time.Now()
	for {
		select {
		case <-stop:
			return
		case now := <-ticker.C:
			img, gerr := capt.grab()
			if gerr != nil {
				a.writeError("Windows 屏幕采集失败：" + gerr.Error())
				return
			}
			if capt.changed || lastSent.IsZero() {
				payload = payload[:headerSize]
				if jerr := jpeg.Encode(w, img, &jpeg.Options{Quality: quality}); jerr != nil {
					a.writeError("Windows 画面编码失败：" + jerr.Error())
					return
				}
			}
			// 静止时定期重发完整 JPEG，丢帧后无需等待桌面变化即可恢复。
			if capt.changed || lastSent.IsZero() || now.Sub(lastSent) >= 500*time.Millisecond {
				binary.BigEndian.PutUint64(payload[1:9], uint64(now.UnixMicro()))
				if werr := a.writeFrame(msgVideo, payload); werr != nil {
					return
				}
				lastSent = now
				frames++
				encodedBytes += int64(len(payload) - headerSize)
			}
			if dt := now.Sub(lastStat).Seconds(); dt >= 1 {
				fpsNow := float64(frames-lastFrames) / dt
				kbps := float64(encodedBytes-lastBytes) * 8 / 1000 / dt
				a.writeJSON(map[string]any{
					"type":       "stats",
					"fps":        math.Round(fpsNow*10) / 10,
					"kbps":       math.Round(kbps),
					"frames":     frames,
					"width":      ow,
					"height":     oh,
					"preset":     preset.Name,
					"encoder":    "Windows GDI/JPEG",
					"transport":  "relay",
					"dropped":    0,
					"loss":       0,
					"incomplete": 0,
					"codec":      "jpeg",
				})
				lastStat = now
				lastFrames = frames
				lastBytes = encodedBytes
			}
		}
	}
}

// sliceWriter 复用 JPEG 编码输出缓冲区，避免每帧额外分配大块内存
type sliceWriter struct {
	buf *[]byte
}

func (s *sliceWriter) Write(p []byte) (int, error) {
	*s.buf = append(*s.buf, p...)
	return len(p), nil
}

// ---------- 剪贴板 ----------

func (a *winAgent) updateClipboardPollLocked() {
	enabled := a.clipAuto && a.control == controlGranted
	if enabled == (a.clipStop != nil) {
		return
	}
	a.clipLast = nil
	if !enabled {
		close(a.clipStop)
		a.clipStop = nil
		return
	}
	a.clipStop = make(chan struct{})
	go a.clipboardPoll(a.clipStop, readWinClipboard)
}

func (a *winAgent) clipboardPoll(stop <-chan struct{}, read func() (string, bool)) {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		a.ctlMu.Lock()
		if a.clipStop != stop {
			a.ctlMu.Unlock()
			return
		}
		last := a.clipLast
		a.ctlMu.Unlock()

		if text, ok := read(); ok {
			// 首次成功读取只建基线。读取期间停用或手动写入时丢弃旧结果。
			a.ctlMu.Lock()
			changed := false
			if a.clipStop == stop && a.clipLast == last {
				changed = last != nil && *last != text
				a.clipLast = &text
			}
			a.ctlMu.Unlock()
			if changed {
				a.writeJSON(map[string]any{"type": "clipboard", "action": "change", "text": text})
			}
		}
		select {
		case <-a.shutdown:
			return
		case <-stop:
			return
		case <-ticker.C:
		}
	}
}

func (a *winAgent) handleClipboard(cmd inputCmd) {
	switch cmd.Action {
	case "auto":
		a.ctlMu.Lock()
		a.clipAuto = cmd.Enabled
		a.updateClipboardPollLocked()
		a.ctlMu.Unlock()
		msg := "自动同步已开启"
		if !cmd.Enabled {
			msg = "自动同步已关闭"
		}
		a.writeJSON(map[string]any{"type": "clipboard", "action": "ack", "ok": true, "message": msg})
	case "get":
		if !a.isControlGranted() {
			a.writeJSON(map[string]any{"type": "clipboard", "action": "ack", "ok": false, "message": "请先获得控制权限再读取远端剪贴板"})
			return
		}
		text, ok := readWinClipboard()
		if !ok {
			a.writeJSON(map[string]any{"type": "clipboard", "action": "ack", "ok": false, "message": "读取远端剪贴板失败"})
			return
		}
		a.writeJSON(map[string]any{"type": "clipboard", "action": "data", "text": text})
	case "set":
		if !a.isControlGranted() {
			a.writeJSON(map[string]any{"type": "clipboard", "action": "ack", "ok": false, "message": "请先获得控制权限再写入远端剪贴板"})
			return
		}
		if len(cmd.Text) > 256*1024 {
			a.writeJSON(map[string]any{"type": "clipboard", "action": "ack", "ok": false, "message": "剪贴板文本超过 256KB 限制"})
			return
		}
		a.ctlMu.Lock()
		err := writeWinClipboard(cmd.Text)
		if err == nil && a.clipStop != nil {
			a.clipLast = &cmd.Text
		}
		a.ctlMu.Unlock()
		if err != nil {
			a.writeJSON(map[string]any{"type": "clipboard", "action": "ack", "ok": false, "message": err.Error()})
			return
		}
		a.writeJSON(map[string]any{"type": "clipboard", "action": "ack", "ok": true, "message": ""})
	}
}
