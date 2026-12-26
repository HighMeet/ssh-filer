package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// rdAgentOptions 控制被控端 Agent 启动参数（由服务端通过 SSH exec 传入）
type rdAgentOptions struct {
	Display     string
	AutoApprove bool
	Preset      string
}

// rdPresetDef 画质档位
type rdPresetDef struct {
	Name        string
	MaxWidth    int
	FPS         int
	BitrateKbps int
	Background  bool
}

var rdPresets = map[string]rdPresetDef{
	"smooth":   {Name: "smooth", MaxWidth: 1280, FPS: 30, BitrateKbps: 1800},
	"balanced": {Name: "balanced", MaxWidth: 1920, FPS: 60, BitrateKbps: 5000},
	"sharp":    {Name: "sharp", MaxWidth: 2560, FPS: 60, BitrateKbps: 10000},
	// 高帧率档位：降低采集采样等待，受显示器刷新率与编码能力限制。
	"fps90":  {Name: "fps90", MaxWidth: 1280, FPS: 90, BitrateKbps: 3000},
	"fps120": {Name: "fps120", MaxWidth: 1280, FPS: 120, BitrateKbps: 4000},
}

func rdPresetOf(name string) rdPresetDef {
	if p, ok := rdPresets[name]; ok {
		return p
	}
	return rdPresets["balanced"]
}

// quality 始终携带原档位；只对本次编码的副本降采样，普通 quality 仍强制刷新关键帧。
func rdStreamPreset(cmd rdInputCmd) rdPresetDef {
	p := rdPresetOf(cmd.Preset)
	if cmd.Action == "background" {
		p.Background = true
		p.FPS = 4
		p.BitrateKbps = 600
	}
	return p
}

type rdEncoderKind string

const (
	rdEncVAAPI rdEncoderKind = "vaapi"
	rdEncNVENC rdEncoderKind = "nvenc"
	rdEncQSV   rdEncoderKind = "qsv"
	rdEncAMF   rdEncoderKind = "amf"
	rdEncX264  rdEncoderKind = "x264"
)

// rdEncoderCandidate 描述一种编码后端；探测顺序即优先级（硬件低延迟优先，x264 兜底）
type rdEncoderCandidate struct {
	Kind  rdEncoderKind
	Label string
	Extra string
}

var rdEncoderCandidates = []rdEncoderCandidate{
	{Kind: rdEncVAAPI, Label: "VAAPI"},
	{Kind: rdEncNVENC, Label: "NVENC ULL", Extra: "ull"},
	{Kind: rdEncNVENC, Label: "NVENC LL", Extra: "ll"},
	{Kind: rdEncQSV, Label: "QSV low-power", Extra: "lowpower"},
	{Kind: rdEncQSV, Label: "QSV"},
	{Kind: rdEncAMF, Label: "AMF"},
	{Kind: rdEncX264, Label: "x264"},
}

const (
	rdControlReadOnly = "readonly"
	rdControlPending  = "pending"
	rdControlGranted  = "granted"
)

type rdAgent struct {
	opts         rdAgentOptions
	display      string
	screenW      int
	screenH      int
	xauth        string
	outMu        sync.Mutex
	out          *bufio.Writer
	encMu        sync.Mutex
	encStop      context.CancelFunc
	encDone      chan struct{}
	preset       rdPresetDef
	ctlMu        sync.Mutex
	control      string
	xdoMu        sync.Mutex
	xdo          *xdoStream
	keysMu       sync.Mutex
	keys         map[string]bool
	buttons      map[int]bool
	shutdownCh   chan struct{}
	shutOnce     sync.Once
	enc          rdEncoderCandidate
	dialogMu     sync.Mutex
	dialogCancel context.CancelFunc
	dialogSeq    uint64
	rtcMu        sync.Mutex
	rtc          *rdRTCPeer
	rtcActive    atomic.Bool
	helperMu     sync.Mutex
	helper       *rdHelper
	clipAuto     bool
	statsCh      chan []byte // 统计 JSON 异步合并发送，慢 SSH 不再阻塞采集循环
}

// runRDAgent 是被控端入口：由 `filebridge -agent` 启动，通过 stdin/stdout 与服务端通信。
func runRDAgent(opts rdAgentOptions) error {
	display := strings.TrimSpace(opts.Display)
	if display == "" {
		display = rdDetectXDisplay()
	}
	if display == "" {
		return errors.New("未找到可用的 X11 显示（当前版本暂不支持纯 Wayland 桌面）")
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return errors.New("被控端未安装 ffmpeg，无法采集桌面画面")
	}
	sw, sh, err := rdDetectScreenSize(display)
	if err != nil {
		return fmt.Errorf("无法获取屏幕分辨率：%w", err)
	}
	a := &rdAgent{
		opts:       opts,
		display:    display,
		screenW:    sw,
		screenH:    sh,
		xauth:      os.Getenv("XAUTHORITY"),
		out:        bufio.NewWriterSize(os.Stdout, 256*1024),
		control:    rdControlReadOnly,
		keys:       map[string]bool{},
		buttons:    map[int]bool{},
		shutdownCh: make(chan struct{}),
		statsCh:    make(chan []byte, 1),
	}
	go a.statsLoop()
	a.enc = rdDetectEncoder(a.display, a.xauth)
	if x, err := startXdo(a.display, a.xauth); err == nil {
		a.xdo = x
	}
	if h, err := startRDHelper(a); err == nil {
		a.helperMu.Lock()
		a.helper = h
		a.helperMu.Unlock()
		go a.helperLoop(h)
	}
	defer a.stop()
	// SSH 通道关闭/服务重启时可能收到 SIGHUP/SIGTERM：先清理子进程（ffmpeg/xdotool/确认弹窗）再退出
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGHUP, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		<-sigCh
		a.stop()
		os.Exit(0)
	}()
	a.writeJSON(map[string]any{
		"type":          "ready",
		"display":       display,
		"screenWidth":   sw,
		"screenHeight":  sh,
		"control":       a.control,
		"encoder":       a.enc.Label,
		"rtcSupported":  true,
		"inputReliable": true,
		"clipboard":     a.helperAvailable(),
		"tray":          a.helperAvailable(),
	})
	a.startEncoder(rdPresetOf(opts.Preset))

	reader := bufio.NewReaderSize(os.Stdin, 64*1024)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			line = []byte(strings.TrimSpace(string(line)))
			if len(line) > 0 {
				var cmd rdInputCmd
				if jerr := json.Unmarshal(line, &cmd); jerr == nil {
					if cmd.Type == "rtc" {
						a.handleRTCSignal(line)
					} else {
						a.handleCommand(cmd)
					}
				}
			}
		}
		if err != nil {
			return nil
		}
	}
}

func (a *rdAgent) stop() {
	a.shutOnce.Do(func() {
		close(a.shutdownCh)
		a.cancelDialog()
		a.closeRTC()
		a.encMu.Lock()
		if a.encStop != nil {
			a.encStop()
			if a.encDone != nil {
				<-a.encDone
			}
			a.encStop = nil
			a.encDone = nil
		}
		a.encMu.Unlock()
		a.releaseAllInputs()
		a.helperMu.Lock()
		h := a.helper
		a.helper = nil
		a.helperMu.Unlock()
		if h != nil {
			h.close()
		}
		a.xdoMu.Lock()
		if a.xdo != nil {
			a.xdo.close()
			a.xdo = nil
		}
		a.xdoMu.Unlock()
	})
}

func (a *rdAgent) writeFrame(typ byte, payload []byte) error {
	a.outMu.Lock()
	defer a.outMu.Unlock()
	if err := rdWriteFrame(a.out, typ, payload); err != nil {
		// SSH 输出通道已断开：直接退出，Pdeathsig 会回收 ffmpeg/helper/xdotool。
		os.Exit(0)
	}
	if err := a.out.Flush(); err != nil {
		os.Exit(0)
	}
	return nil
}

func (a *rdAgent) writeJSON(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	_ = a.writeFrame(rdMsgJSON, b)
}

// queueStats 只保留最新一条统计；由独立协程写 stdout，避免 SSH 拥塞拖住编码帧。
func (a *rdAgent) queueStats(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	select {
	case <-a.statsCh:
	default:
	}
	select {
	case a.statsCh <- b:
	default:
	}
}

func (a *rdAgent) statsLoop() {
	for {
		select {
		case b := <-a.statsCh:
			_ = a.writeFrame(rdMsgJSON, b)
		case <-a.shutdownCh:
			return
		}
	}
}

func (a *rdAgent) writeError(msg string) {
	a.writeJSON(map[string]any{"type": "error", "message": msg})
}

func (a *rdAgent) handleCommand(cmd rdInputCmd) {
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
		a.startEncoder(rdStreamPreset(cmd))
	case "clipboard":
		a.handleClipboard(cmd)
	}
}

// ---------- 控制授权 ----------

func (a *rdAgent) requestControl() {
	a.ctlMu.Lock()
	if a.control == rdControlGranted {
		a.ctlMu.Unlock()
		a.writeJSON(map[string]any{"type": "control", "state": "granted"})
		return
	}
	if a.control == rdControlPending {
		a.ctlMu.Unlock()
		return
	}
	a.control = rdControlPending
	a.ctlMu.Unlock()
	a.updateTrayState()
	a.writeJSON(map[string]any{"type": "control", "state": "pending"})
	go a.promptControl()
}

// cancelDialog 取消当前正在等待用户确认的弹窗（释放控制或会话结束时调用，避免被控端残留弹窗）
func (a *rdAgent) cancelDialog() {
	a.dialogMu.Lock()
	cancel := a.dialogCancel
	a.dialogCancel = nil
	a.dialogMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// runConfirmDialog 运行确认弹窗；返回 approved（退出码 0）、canceled（被主动取消）、timedOut（超时）
func (a *rdAgent) runConfirmDialog(timeout time.Duration, build func(context.Context) *exec.Cmd) (approved, canceled, timedOut bool) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := build(ctx)
	cmd.Env = a.env()
	a.dialogMu.Lock()
	a.dialogSeq++
	seq := a.dialogSeq
	a.dialogCancel = cancel
	a.dialogMu.Unlock()
	err := cmd.Run()
	timedOut = ctx.Err() == context.DeadlineExceeded
	canceled = ctx.Err() == context.Canceled
	a.dialogMu.Lock()
	if a.dialogSeq == seq {
		a.dialogCancel = nil
	}
	a.dialogMu.Unlock()
	return err == nil, canceled, timedOut
}

func (a *rdAgent) dropPendingControl() {
	a.ctlMu.Lock()
	if a.control == rdControlPending {
		a.control = rdControlReadOnly
	}
	a.ctlMu.Unlock()
}

func (a *rdAgent) promptControl() {
	approved := false
	reason := ""
	if a.opts.AutoApprove {
		approved = true
	} else {
		_, zenityErr := exec.LookPath("zenity")
		_, xmessageErr := exec.LookPath("xmessage")
		switch {
		case zenityErr == nil:
			ok, canceled, timedOut := a.runConfirmDialog(25*time.Second, func(ctx context.Context) *exec.Cmd {
				return exec.CommandContext(ctx, "zenity",
					"--question",
					"--title=SSH 文件侠客 · 远程控制请求",
					"--text=远端用户请求控制这台电脑的桌面。\n允许其使用鼠标和键盘吗？",
					"--ok-label=允许控制",
					"--cancel-label=拒绝",
					"--width=380",
				)
			})
			if canceled {
				a.dropPendingControl()
				a.updateTrayState()
				return
			}
			if ok {
				approved = true
			} else if timedOut {
				reason = "被控端确认超时，已拒绝"
			} else {
				reason = "被控端拒绝了控制请求"
			}
		case xmessageErr == nil:
			// 部分精简系统没有 zenity，回退到 xmessage 弹窗；默认按钮为拒绝，超时由 context 终止，退出码 0 才视为允许
			ok, canceled, timedOut := a.runConfirmDialog(25*time.Second, func(ctx context.Context) *exec.Cmd {
				return exec.CommandContext(ctx, "xmessage",
					"-center",
					"-title", "SSH FileBridge - Remote Control Request",
					"-buttons", "Allow:0,Deny:1",
					"-default", "Deny:1",
					"Remote user requests control of this desktop.\nAllow mouse and keyboard control?",
				)
			})
			if canceled {
				a.dropPendingControl()
				a.updateTrayState()
				return
			}
			if ok {
				approved = true
			} else if timedOut {
				reason = "被控端确认超时，已拒绝"
			} else {
				reason = "被控端拒绝了控制请求"
			}
		default:
			reason = "被控端未安装 zenity 或 xmessage，无法弹出控制确认窗口"
		}
	}
	if approved {
		a.ctlMu.Lock()
		if a.control != rdControlPending {
			a.ctlMu.Unlock()
			return
		}
		a.control = rdControlGranted
		a.ctlMu.Unlock()
		a.updateTrayState()
		go rdNotify("SSH 文件侠客", "远程桌面控制已开启")
		a.writeJSON(map[string]any{"type": "control", "state": "granted"})
		return
	}
	a.ctlMu.Lock()
	wasPending := a.control == rdControlPending
	if wasPending {
		a.control = rdControlReadOnly
	}
	a.ctlMu.Unlock()
	if wasPending {
		a.writeJSON(map[string]any{"type": "control", "state": "denied", "message": reason})
	}
	a.updateTrayState()
}

func (a *rdAgent) releaseControl() {
	a.ctlMu.Lock()
	wasGranted := a.control == rdControlGranted
	if a.control == rdControlGranted || a.control == rdControlPending {
		a.control = rdControlReadOnly
	}
	a.ctlMu.Unlock()
	a.cancelDialog()
	a.releaseAllInputs()
	if wasGranted {
		go rdNotify("SSH 文件侠客", "远程桌面控制已结束")
	}
	a.updateTrayState()
	a.writeJSON(map[string]any{"type": "control", "state": "released"})
}

func (a *rdAgent) isControlGranted() bool {
	a.ctlMu.Lock()
	defer a.ctlMu.Unlock()
	return a.control == rdControlGranted
}

func rdNotify(summary, body string) {
	if _, err := exec.LookPath("notify-send"); err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "notify-send", "-a", "filebridge", summary, body)
	_ = cmd.Run()
}

// ---------- 输入注入（xdotool 常驻 stdin 模式） ----------

type xdoStream struct {
	mu    sync.Mutex
	stdin io.WriteCloser
	cmd   *exec.Cmd
}

func startXdo(display, xauth string) (*xdoStream, error) {
	cmd := exec.Command("xdotool", "-")
	rdSetPdeathsig(cmd)
	cmd.Env = rdWithEnv(os.Environ(), display, xauth)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &xdoStream{stdin: stdin, cmd: cmd}, nil
}

func (x *xdoStream) send(line string) {
	if x == nil {
		return
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.stdin == nil {
		return
	}
	_, _ = io.WriteString(x.stdin, line+"\n")
}

func (x *xdoStream) close() {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.stdin != nil {
		_ = x.stdin.Close()
		x.stdin = nil
	}
	if x.cmd != nil && x.cmd.Process != nil {
		_ = x.cmd.Process.Kill()
		_ = x.cmd.Wait()
		x.cmd = nil
	}
}

func (a *rdAgent) xdoCmd(line string) {
	a.xdoMu.Lock()
	x := a.xdo
	a.xdoMu.Unlock()
	if x != nil {
		x.send(line)
	}
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func (a *rdAgent) handleInput(cmd rdInputCmd) {
	if !a.isControlGranted() {
		return
	}
	switch cmd.Kind {
	case "mouse":
		x := int(clamp01(cmd.X) * float64(a.screenW-1))
		y := int(clamp01(cmd.Y) * float64(a.screenH-1))
		switch cmd.Action {
		case "move":
			a.xdoCmd(fmt.Sprintf("mousemove %d %d", x, y))
		case "down":
			btn := clampInt(cmd.Button+1, 1, 3)
			a.xdoCmd(fmt.Sprintf("mousemove %d %d", x, y))
			a.markButton(btn, true)
			a.xdoCmd(fmt.Sprintf("mousedown %d", btn))
		case "up":
			btn := clampInt(cmd.Button+1, 1, 3)
			a.markButton(btn, false)
			a.xdoCmd(fmt.Sprintf("mouseup %d", btn))
		}
	case "wheel":
		x := int(clamp01(cmd.X) * float64(a.screenW-1))
		y := int(clamp01(cmd.Y) * float64(a.screenH-1))
		a.xdoCmd(fmt.Sprintf("mousemove %d %d", x, y))
		if cmd.DeltaY != 0 {
			btn := 4
			if cmd.DeltaY > 0 {
				btn = 5
			}
			steps := clampInt(int(math.Abs(float64(cmd.DeltaY))), 1, 10)
			for i := 0; i < steps; i++ {
				a.xdoCmd(fmt.Sprintf("click %d", btn))
			}
		}
		if cmd.DeltaX != 0 {
			btn := 6
			if cmd.DeltaX > 0 {
				btn = 7
			}
			steps := clampInt(int(math.Abs(float64(cmd.DeltaX))), 1, 10)
			for i := 0; i < steps; i++ {
				a.xdoCmd(fmt.Sprintf("click %d", btn))
			}
		}
	case "key":
		if cmd.Action == "release-all" {
			a.releaseAllInputs()
			return
		}
		keysym := rdKeySym(cmd.Code)
		if keysym == "" {
			return
		}
		switch cmd.Action {
		case "down":
			if a.markKey(keysym, true) {
				a.xdoCmd("keydown " + keysym)
			}
		case "up":
			a.markKey(keysym, false)
			a.xdoCmd("keyup " + keysym)
		}
	}
}

func (a *rdAgent) markKey(keysym string, down bool) bool {
	a.keysMu.Lock()
	defer a.keysMu.Unlock()
	if down {
		if a.keys[keysym] {
			return false
		}
		a.keys[keysym] = true
		return true
	}
	delete(a.keys, keysym)
	return true
}

func (a *rdAgent) markButton(btn int, down bool) {
	a.keysMu.Lock()
	defer a.keysMu.Unlock()
	if down {
		a.buttons[btn] = true
	} else {
		delete(a.buttons, btn)
	}
}

func (a *rdAgent) releaseAllInputs() {
	a.keysMu.Lock()
	keys := make([]string, 0, len(a.keys))
	for k := range a.keys {
		keys = append(keys, k)
	}
	buttons := make([]int, 0, len(a.buttons))
	for b := range a.buttons {
		buttons = append(buttons, b)
	}
	a.keys = map[string]bool{}
	a.buttons = map[int]bool{}
	a.keysMu.Unlock()
	for _, k := range keys {
		a.xdoCmd("keyup " + k)
	}
	for _, b := range buttons {
		a.xdoCmd(fmt.Sprintf("mouseup %d", b))
	}
}

// rdKeyMap 把浏览器的 KeyboardEvent.code 映射为 xdotool 接受的 keysym 名称
var rdKeyMap = func() map[string]string {
	m := map[string]string{
		"Enter": "Return", "NumpadEnter": "KP_Enter",
		"Backspace": "BackSpace", "Tab": "Tab", "Space": "space", "Escape": "Escape",
		"CapsLock": "Caps_Lock", "ContextMenu": "Menu",
		"ShiftLeft": "Shift_L", "ShiftRight": "Shift_R",
		"ControlLeft": "Control_L", "ControlRight": "Control_R",
		"AltLeft": "Alt_L", "AltRight": "Alt_R",
		"MetaLeft": "Super_L", "MetaRight": "Super_R",
		"ArrowLeft": "Left", "ArrowRight": "Right", "ArrowUp": "Up", "ArrowDown": "Down",
		"Home": "Home", "End": "End", "PageUp": "Prior", "PageDown": "Next",
		"Insert": "Insert", "Delete": "Delete",
		"PrintScreen": "Print", "ScrollLock": "Scroll_Lock", "Pause": "Pause", "NumLock": "Num_Lock",
		"Minus": "minus", "Equal": "equal",
		"BracketLeft": "bracketleft", "BracketRight": "bracketright",
		"Backslash": "backslash", "IntlBackslash": "backslash",
		"Semicolon": "semicolon", "Quote": "apostrophe",
		"Backquote": "grave", "Comma": "comma", "Period": "period", "Slash": "slash",
		"IntlRo": "backslash", "IntlYen": "yen",
		"NumpadAdd": "KP_Add", "NumpadSubtract": "KP_Subtract",
		"NumpadMultiply": "KP_Multiply", "NumpadDivide": "KP_Divide",
		"NumpadDecimal": "KP_Decimal", "NumpadEqual": "KP_Equal",
		"NumpadComma": "KP_Separator",
	}
	for c := 'A'; c <= 'Z'; c++ {
		m["Key"+string(c)] = strings.ToLower(string(c))
	}
	for d := '0'; d <= '9'; d++ {
		m["Digit"+string(d)] = string(d)
		m["Numpad"+string(d)] = "KP_" + string(d)
	}
	for i := 1; i <= 12; i++ {
		m["F"+strconv.Itoa(i)] = "F" + strconv.Itoa(i)
	}
	return m
}()

func rdKeySym(code string) string {
	return rdKeyMap[code]
}

// ---------- 环境探测 ----------

func rdWithEnv(base []string, display, xauth string) []string {
	out := make([]string, 0, len(base)+2)
	for _, kv := range base {
		if strings.HasPrefix(kv, "DISPLAY=") || strings.HasPrefix(kv, "XAUTHORITY=") {
			continue
		}
		out = append(out, kv)
	}
	if display != "" {
		out = append(out, "DISPLAY="+display)
	}
	if xauth != "" {
		out = append(out, "XAUTHORITY="+xauth)
	}
	return out
}

func (a *rdAgent) env() []string {
	return rdWithEnv(os.Environ(), a.display, a.xauth)
}

func rdDetectXDisplay() string {
	if d := strings.TrimSpace(os.Getenv("DISPLAY")); d != "" {
		return d
	}
	matches, _ := filepath.Glob("/tmp/.X11-unix/X*")
	if len(matches) == 0 {
		return ""
	}
	sort.Strings(matches)
	name := filepath.Base(matches[0])
	if strings.HasPrefix(name, "X") {
		return ":" + strings.TrimPrefix(name, "X")
	}
	return ""
}

var (
	rdXrandrRe = regexp.MustCompile(`current\s+(\d+)\s*x\s*(\d+)`)
	rdXdpyRe   = regexp.MustCompile(`dimensions:\s+(\d+)x(\d+) pixels`)
)

func rdDetectScreenSize(display string) (int, int, error) {
	env := rdWithEnv(os.Environ(), display, os.Getenv("XAUTHORITY"))
	cmd := exec.Command("xrandr", "--current")
	cmd.Env = env
	if out, err := cmd.Output(); err == nil {
		if m := rdXrandrRe.FindSubmatch(out); len(m) == 3 {
			w, _ := strconv.Atoi(string(m[1]))
			h, _ := strconv.Atoi(string(m[2]))
			if w > 0 && h > 0 {
				return w, h, nil
			}
		}
	}
	cmd = exec.Command("xdpyinfo")
	cmd.Env = env
	if out, err := cmd.Output(); err == nil {
		if m := rdXdpyRe.FindSubmatch(out); len(m) == 3 {
			w, _ := strconv.Atoi(string(m[1]))
			h, _ := strconv.Atoi(string(m[2]))
			if w > 0 && h > 0 {
				return w, h, nil
			}
		}
	}
	cmd = exec.Command("xrandr", "--current")
	cmd.Env = env
	if out, err := cmd.Output(); err == nil {
		if m := rdXrandrRe.FindSubmatch(out); len(m) == 3 {
			w, _ := strconv.Atoi(string(m[1]))
			h, _ := strconv.Atoi(string(m[2]))
			if w > 0 && h > 0 {
				return w, h, nil
			}
		}
	}
	return 0, 0, errors.New("无法获取屏幕分辨率（请确认当前用户有可用的 X11 桌面会话，且 xrandr 或 xdpyinfo 可用）")
}

// ---------- 采集与编码 ----------

func (a *rdAgent) startEncoder(preset rdPresetDef) {
	a.encMu.Lock()
	if a.encStop != nil {
		a.encStop()
		if a.encDone != nil {
			<-a.encDone
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	a.encStop = cancel
	a.encDone = done
	a.preset = preset
	a.encMu.Unlock()
	go func() {
		defer close(done)
		a.encodeOnce(ctx, preset)
	}()
}

func (a *rdAgent) outputSize(preset rdPresetDef) (int, int) {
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

// rdProbeEncoder 用 lavfi 测试输入探测指定硬件编码器是否可用（与实际编码参数保持一致）
func rdProbeEncoder(c rdEncoderCandidate, display, xauth string) bool {
	if c.Kind == rdEncX264 {
		return true
	}
	if c.Kind == rdEncVAAPI {
		if _, err := os.Stat("/dev/dri/renderD128"); err != nil {
			return false
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	args := []string{"-hide_banner", "-loglevel", "error"}
	if c.Kind == rdEncVAAPI {
		args = append(args, "-vaapi_device", "/dev/dri/renderD128")
	}
	args = append(args, "-f", "lavfi", "-i", "color=c=black:s=640x360:r=30")
	vf := ""
	switch c.Kind {
	case rdEncVAAPI:
		vf = "format=nv12,hwupload"
	case rdEncNVENC, rdEncQSV, rdEncAMF:
		vf = "format=nv12"
	}
	args = append(args, rdEncoderOutputArgs(c, 640, 360, 1000, 30, vf)...)
	args = append(args, "-frames:v", "5", "-f", "null", "-")
	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	cmd.Env = rdWithEnv(os.Environ(), display, xauth)
	return cmd.Run() == nil
}

func rdDetectEncoder(display, xauth string) rdEncoderCandidate {
	for _, c := range rdEncoderCandidates {
		if c.Kind == rdEncX264 {
			return c
		}
		if rdProbeEncoder(c, display, xauth) {
			return c
		}
	}
	return rdEncoderCandidate{Kind: rdEncX264, Label: "x264"}
}

// rdEncoderOutputArgs 生成编码器参数（从 -vf 开始，不含输入与 RTP 输出地址）
func rdEncoderOutputArgs(c rdEncoderCandidate, ow, oh, kbps, fps int, vf string) []string {
	// 1 秒一个关键帧：丢包或解码器重置后更快恢复，减少卡顿等待。
	gop := fps
	if gop <= 0 {
		gop = 60
	}
	args := make([]string, 0, 32)
	if vf != "" {
		args = append(args, "-vf", vf)
	}
	br := fmt.Sprintf("%dk", kbps)
	mrate := br
	bufsize := fmt.Sprintf("%dk", kbps/2)
	switch c.Kind {
	case rdEncVAAPI:
		args = append(args,
			"-c:v", "h264_vaapi", "-profile:v", "main", "-rc_mode", "CBR",
			"-b:v", br, "-maxrate", mrate, "-bufsize", bufsize,
			"-g", strconv.Itoa(gop), "-bf", "0", "-async_depth", "1",
			"-bsf:v", "h264_metadata=aud=insert",
		)
	case rdEncNVENC:
		tune := "ll"
		if c.Extra == "ull" {
			tune = "ull"
		}
		args = append(args,
			"-c:v", "h264_nvenc", "-preset", "p1", "-tune", tune,
			"-rc", "cbr", "-zerolatency", "1", "-delay", "0",
			"-profile:v", "main", "-b:v", br, "-maxrate", mrate, "-bufsize", bufsize,
			"-g", strconv.Itoa(gop), "-bf", "0",
		)
	case rdEncQSV:
		args = append(args,
			"-c:v", "h264_qsv", "-preset", "veryfast", "-async_depth", "1",
			"-look_ahead", "0", "-bf", "0", "-profile:v", "main",
			"-b:v", br, "-maxrate", mrate, "-bufsize", bufsize,
			"-g", strconv.Itoa(gop),
		)
		if c.Extra == "lowpower" {
			args = append(args, "-low_power", "1")
		}
	case rdEncAMF:
		args = append(args,
			"-c:v", "h264_amf", "-usage", "lowlatency", "-quality", "speed",
			"-rc", "cbr", "-profile:v", "main",
			"-b:v", br, "-maxrate", mrate, "-bufsize", bufsize,
			"-g", strconv.Itoa(gop), "-bf", "0",
		)
	default:
		args = append(args,
			"-c:v", "libx264", "-preset", "ultrafast", "-tune", "zerolatency",
			"-profile:v", "baseline", "-pix_fmt", "yuv420p",
			"-g", strconv.Itoa(gop), "-keyint_min", strconv.Itoa(gop), "-sc_threshold", "0", "-bf", "0",
			"-b:v", br, "-maxrate", mrate, "-bufsize", bufsize,
			"-x264-params", "repeat-headers=1:aud=1:sliced-threads=1:sync-lookahead=0:rc-lookahead=0:bframes=0",
		)
	}
	return args
}

func rdBuildEncodeArgs(display string, sw, sh, ow, oh int, preset rdPresetDef, c rdEncoderCandidate, port int) []string {
	fps := preset.FPS
	if fps <= 0 {
		fps = 30
	}
	kbps := preset.BitrateKbps
	if kbps <= 0 {
		kbps = 3500
	}
	args := []string{
		"-hide_banner", "-loglevel", "error", "-nostdin",
		// 关闭探测缓冲并把采集输入队列压到 1 帧，避免编码前积压旧画面。
		"-fflags", "nobuffer", "-flags", "low_delay",
		"-probesize", "32", "-analyzeduration", "0",
		"-thread_queue_size", "1",
	}
	if c.Kind == rdEncVAAPI {
		args = append(args, "-vaapi_device", "/dev/dri/renderD128")
	}
	args = append(args,
		"-f", "x11grab", "-draw_mouse", "1",
		"-framerate", strconv.Itoa(fps),
		"-video_size", fmt.Sprintf("%dx%d", sw, sh),
		"-i", display+"+0,0",
	)
	vf := ""
	switch c.Kind {
	case rdEncVAAPI:
		if ow != sw || oh != sh {
			vf = fmt.Sprintf("scale=%d:%d:flags=fast_bilinear,format=nv12,hwupload", ow, oh)
		} else {
			vf = "format=nv12,hwupload"
		}
	case rdEncNVENC, rdEncQSV, rdEncAMF:
		if ow != sw || oh != sh {
			vf = fmt.Sprintf("scale=%d:%d:flags=fast_bilinear,format=nv12", ow, oh)
		} else {
			vf = "format=nv12"
		}
	default:
		if ow != sw || oh != sh {
			vf = fmt.Sprintf("scale=%d:%d:flags=fast_bilinear", ow, oh)
		}
	}
	args = append(args, rdEncoderOutputArgs(c, ow, oh, kbps, fps, vf)...)
	args = append(args,
		"-flush_packets", "1",
		"-f", "rtp", "-payload_type", "96",
		fmt.Sprintf("rtp://127.0.0.1:%d?pkt_size=1200", port),
	)
	return args
}

func (a *rdAgent) encodeOnce(ctx context.Context, preset rdPresetDef) {
	ow, oh := a.outputSize(preset)
	udpConn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		a.writeError("创建本地 RTP 端口失败：" + err.Error())
		return
	}
	_ = udpConn.SetReadBuffer(8 << 20)
	port := udpConn.LocalAddr().(*net.UDPAddr).Port
	args := rdBuildEncodeArgs(a.display, a.screenW, a.screenH, ow, oh, preset, a.enc, port)
	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	rdSetPdeathsig(cmd)
	cmd.Env = a.env()
	var errBuf rdLimitedBuffer
	errBuf.Limit = 4096
	cmd.Stderr = &errBuf
	if err := cmd.Start(); err != nil {
		_ = udpConn.Close()
		if ctx.Err() == nil {
			a.writeError("启动 ffmpeg 失败：" + err.Error())
		}
		return
	}
	var waitErr error
	procDone := make(chan struct{})
	go func() {
		waitErr = cmd.Wait()
		_ = udpConn.Close()
		close(procDone)
	}()
	go func() {
		select {
		case <-ctx.Done():
			_ = udpConn.Close()
		case <-procDone:
		}
	}()

	var (
		frames, encodedBytes  int64
		lastFrames, lastBytes int64
		lastStat              = time.Now()
	)
	fps := preset.FPS
	if fps <= 0 {
		fps = 30
	}
	duration := time.Duration(time.Second / time.Duration(fps))
	encLabel := a.enc.Label
	var relayPayload []byte
	var asm *rdRTPAssembler
	asm = &rdRTPAssembler{
		width:       ow,
		height:      oh,
		configDirty: true,
		onConfig: func(codec, descB64 string) {
			a.writeJSON(map[string]any{
				"type":        "config",
				"codec":       codec,
				"description": descB64,
				"width":       ow,
				"height":      oh,
				"fps":         preset.FPS,
				"background":  preset.Background,
				"preset":      preset.Name,
				"encoder":     encLabel,
			})
		},
		onFrame: func(flags byte, pts int64, avcc, annexb []byte) {
			if !a.sendRTCFrame(annexb, duration) {
				n := rdVideoHeaderLen + len(avcc)
				if cap(relayPayload) < n {
					relayPayload = make([]byte, n, n+n/4)
				}
				payload := relayPayload[:n]
				payload[0] = flags
				binary.BigEndian.PutUint64(payload[1:9], uint64(pts))
				copy(payload[9:], avcc)
				if err := a.writeFrame(rdMsgVideo, payload); err != nil {
					return
				}
			}
			frames++
			encodedBytes += int64(len(avcc))
			now := time.Now()
			if dt := now.Sub(lastStat).Seconds(); dt >= 1 {
				fpsNow := float64(frames-lastFrames) / dt
				kbps := float64(encodedBytes-lastBytes) * 8 / 1000 / dt
				transport := "relay"
				if a.rtcActive.Load() {
					transport = "p2p"
				}
				a.queueStats(map[string]any{
					"type":       "stats",
					"fps":        math.Round(fpsNow*10) / 10,
					"kbps":       math.Round(kbps),
					"frames":     frames,
					"width":      ow,
					"height":     oh,
					"preset":     preset.Name,
					"encoder":    encLabel,
					"transport":  transport,
					"dropped":    asm.dropped,
					"loss":       asm.lossEvents,
					"incomplete": asm.incomplete,
				})
				lastStat = now
				lastFrames = frames
				lastBytes = encodedBytes
			}
		},
	}

	buf := make([]byte, 65536)
	for {
		n, _, rerr := udpConn.ReadFromUDP(buf)
		if rerr != nil {
			break
		}
		asm.pushPacket(buf[:n])
	}
	<-procDone
	if ctx.Err() != nil {
		return // 正常切换画质/退出
	}
	msg := strings.TrimSpace(errBuf.String())
	if msg == "" && waitErr != nil {
		msg = waitErr.Error()
	}
	if msg != "" {
		a.writeError("远端桌面采集失败：" + msg)
	}
}

// ---------- H.264 Annex-B 解析 ----------

type rdH264Parser struct {
	sps, pps    []byte
	avccData    []byte
	hasVCL      bool
	isKey       bool
	configDirty bool
	width       int
	height      int
	lastCodec   string
	nalBuf      []byte
	onConfig    func(codec, descB64 string)
	onFrame     func(flags byte, pts int64, avcc []byte)
}

func (p *rdH264Parser) push(data []byte) {
	for _, b := range data {
		n := len(p.nalBuf)
		if n >= 2 && p.nalBuf[n-2] == 0 && p.nalBuf[n-1] == 0 && b == 1 {
			nal := p.nalBuf[:n-2]
			for len(nal) > 0 && nal[len(nal)-1] == 0 {
				nal = nal[:len(nal)-1]
			}
			if len(nal) > 0 {
				p.handleNAL(nal)
			}
			p.nalBuf = p.nalBuf[:0]
			continue
		}
		p.nalBuf = append(p.nalBuf, b)
	}
}

func (p *rdH264Parser) flush() {
	if len(p.nalBuf) > 0 {
		nal := p.nalBuf
		for len(nal) > 0 && nal[len(nal)-1] == 0 {
			nal = nal[:len(nal)-1]
		}
		if len(nal) > 0 {
			p.handleNAL(nal)
		}
		p.nalBuf = p.nalBuf[:0]
	}
}

func (p *rdH264Parser) handleNAL(nal []byte) {
	typ := nal[0] & 0x1f
	switch typ {
	case 9: // AUD：访问单元分隔符，冲刷上一帧
		p.flushFrame()
	case 7: // SPS
		if !bytes.Equal(p.sps, nal) {
			p.sps = append(p.sps[:0], nal...)
			p.configDirty = true
		}
	case 8: // PPS
		if !bytes.Equal(p.pps, nal) {
			p.pps = append(p.pps[:0], nal...)
			p.configDirty = true
		}
	case 1, 5: // 非 IDR / IDR 切片
		if typ == 5 {
			p.isKey = true
		}
		p.hasVCL = true
		var lb [4]byte
		binary.BigEndian.PutUint32(lb[:], uint32(len(nal)))
		p.avccData = append(p.avccData, lb[:]...)
		p.avccData = append(p.avccData, nal...)
	default:
		// 丢弃 SEI 等元数据
	}
}

func (p *rdH264Parser) flushFrame() {
	if !p.hasVCL || len(p.avccData) == 0 {
		p.avccData = p.avccData[:0]
		p.hasVCL = false
		p.isKey = false
		return
	}
	if p.configDirty {
		if p.emitConfig() {
			p.configDirty = false
		}
	}
	flags := byte(0)
	if p.isKey {
		flags = rdVideoFlagKey
	}
	pts := time.Now().UnixMicro()
	p.onFrame(flags, pts, p.avccData)
	p.avccData = p.avccData[:0]
	p.hasVCL = false
	p.isKey = false
}

func (p *rdH264Parser) emitConfig() bool {
	if len(p.sps) < 4 || len(p.pps) < 1 {
		return false
	}
	avcC := rdBuildAvcC(p.sps, p.pps)
	if len(avcC) == 0 {
		return false
	}
	codec := fmt.Sprintf("avc1.%02X%02X%02X", p.sps[1], p.sps[2], p.sps[3])
	p.lastCodec = codec
	p.onConfig(codec, base64.StdEncoding.EncodeToString(avcC))
	return true
}

func rdBuildAvcC(sps, pps []byte) []byte {
	if len(sps) > 255 || len(pps) > 255 || len(sps) < 4 || len(pps) < 1 {
		return nil
	}
	out := make([]byte, 0, 16+len(sps)+len(pps))
	out = append(out, 1, sps[1], sps[2], sps[3], 0xFF, 0xE1, byte(len(sps)>>8), byte(len(sps)))
	out = append(out, sps...)
	out = append(out, 1, byte(len(pps)>>8), byte(len(pps)))
	out = append(out, pps...)
	return out
}
