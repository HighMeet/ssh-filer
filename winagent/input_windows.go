//go:build windows

package main

import (
	"errors"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procSetCursorPos       = winUser32.NewProc("SetCursorPos")
	procMouseEvent         = winUser32.NewProc("mouse_event")
	procKeybdEvent         = winUser32.NewProc("keybd_event")
	procMessageBoxTimeoutW = winUser32.NewProc("MessageBoxTimeoutW")

	procOpenClipboard     = winUser32.NewProc("OpenClipboard")
	procCloseClipboard    = winUser32.NewProc("CloseClipboard")
	procEmptyClipboard    = winUser32.NewProc("EmptyClipboard")
	procGetClipboardData  = winUser32.NewProc("GetClipboardData")
	procSetClipboardData  = winUser32.NewProc("SetClipboardData")
	procIsClipboardFormat = winUser32.NewProc("IsClipboardFormatAvailable")

	procGlobalAlloc  = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalAlloc")
	procGlobalLock   = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalLock")
	procGlobalUnlock = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalUnlock")
	procGlobalFree   = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalFree")
	procGlobalSize   = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalSize")
)

const (
	mouseLeftDown   = 0x0002
	mouseLeftUp     = 0x0004
	mouseRightDown  = 0x0008
	mouseRightUp    = 0x0010
	mouseMiddleDown = 0x0020
	mouseMiddleUp   = 0x0040
	mouseWheel      = 0x0800
	mouseHWheel     = 0x01000

	keyEventKeyUp       = 0x0002
	keyEventExtendedKey = 0x0001

	clipCFUnicodeText = 13
	gmemMoveable      = 0x0002
)

func (a *winAgent) handleInput(cmd inputCmd) {
	if !a.isControlGranted() {
		return
	}
	switch cmd.Kind {
	case "mouse":
		x := int(clamp01(cmd.X) * float64(a.screenW-1))
		y := int(clamp01(cmd.Y) * float64(a.screenH-1))
		switch cmd.Action {
		case "move":
			setCursor(x, y)
		case "down":
			setCursor(x, y)
			btn := clampButton(cmd.Button)
			a.markButton(btn, true)
			if fl := buttonDownFlag(btn); fl != 0 {
				mouseEvent(fl, 0, 0, 0)
			}
		case "up":
			btn := clampButton(cmd.Button)
			a.markButton(btn, false)
			if fl := buttonUpFlag(btn); fl != 0 {
				mouseEvent(fl, 0, 0, 0)
			}
		}
	case "wheel":
		x := int(clamp01(cmd.X) * float64(a.screenW-1))
		y := int(clamp01(cmd.Y) * float64(a.screenH-1))
		setCursor(x, y)
		if cmd.DeltaY != 0 {
			steps := clampInt(int(math.Abs(float64(cmd.DeltaY))), 1, 10)
			delta := int32(120 * steps)
			if cmd.DeltaY > 0 {
				delta = -delta // 浏览器 deltaY>0 表示向下滚动
			}
			for i := 0; i < steps; i++ {
				mouseEvent(mouseWheel, 0, 0, delta)
			}
		}
		if cmd.DeltaX != 0 {
			steps := clampInt(int(math.Abs(float64(cmd.DeltaX))), 1, 10)
			delta := int32(120 * steps)
			if cmd.DeltaX < 0 {
				delta = -delta
			}
			for i := 0; i < steps; i++ {
				mouseEvent(mouseHWheel, 0, 0, delta)
			}
		}
	case "key":
		if cmd.Action == "release-all" {
			a.releaseAllInputs()
			return
		}
		vk := winKeyVK(cmd.Code)
		if vk == 0 {
			return
		}
		switch cmd.Action {
		case "down":
			if a.markKey(vk, true) {
				keybdEvent(vk, true)
			}
		case "up":
			a.markKey(vk, false)
			keybdEvent(vk, false)
		}
	}
}

func (a *winAgent) markKey(vk uint8, down bool) bool {
	a.keysMu.Lock()
	defer a.keysMu.Unlock()
	if down {
		if a.keys[vk] {
			return false
		}
		a.keys[vk] = true
		return true
	}
	delete(a.keys, vk)
	return true
}

func (a *winAgent) markButton(btn int, down bool) {
	a.keysMu.Lock()
	defer a.keysMu.Unlock()
	if down {
		a.buttons[btn] = true
	} else {
		delete(a.buttons, btn)
	}
}

func (a *winAgent) releaseAllInputs() {
	a.keysMu.Lock()
	keys := make([]uint8, 0, len(a.keys))
	for k := range a.keys {
		keys = append(keys, k)
	}
	buttons := make([]int, 0, len(a.buttons))
	for b := range a.buttons {
		buttons = append(buttons, b)
	}
	a.keys = map[uint8]bool{}
	a.buttons = map[int]bool{}
	a.keysMu.Unlock()
	for _, vk := range keys {
		keybdEvent(vk, false)
	}
	for _, b := range buttons {
		if fl := buttonUpFlag(b); fl != 0 {
			mouseEvent(fl, 0, 0, 0)
		}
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

func clampButton(btn int) int {
	if btn < 0 {
		return 0
	}
	if btn > 2 {
		return 2
	}
	return btn
}

func buttonDownFlag(btn int) uintptr {
	switch btn {
	case 0:
		return mouseLeftDown
	case 1:
		return mouseMiddleDown
	case 2:
		return mouseRightDown
	}
	return 0
}

func buttonUpFlag(btn int) uintptr {
	switch btn {
	case 0:
		return mouseLeftUp
	case 1:
		return mouseMiddleUp
	case 2:
		return mouseRightUp
	}
	return 0
}

func setCursor(x, y int) {
	_, _, _ = procSetCursorPos.Call(uintptr(x), uintptr(y))
}

func mouseEvent(flags uintptr, dx, dy int, data int32) {
	_, _, _ = procMouseEvent.Call(flags, uintptr(dx), uintptr(dy), uintptr(uint32(data)), 0)
}

// keybdEvent 发送按键事件；extends 键附加 KEYEVENTF_EXTENDEDKEY
func keybdEvent(vk uint8, down bool) {
	var flags uintptr
	if winVKExtended(vk) {
		flags |= keyEventExtendedKey
	}
	if !down {
		flags |= keyEventKeyUp
	}
	_, _, _ = procKeybdEvent.Call(uintptr(vk), 0, flags, 0)
}

func winVKExtended(vk uint8) bool {
	switch vk {
	case 0x21, 0x22, 0x23, 0x24, 0x25, 0x26, 0x27, 0x28, // PgUp/PgDn/End/Home/方向键
		0x2D, 0x2E, // Insert/Delete
		0x5B, 0x5C, // Win 键
		0x6F,       // NumpadDivide
		0x90,       // NumLock
		0xA3, 0xA5: // 右 Ctrl/右 Alt
		return true
	}
	return false
}

// winKeyVK 把浏览器 KeyboardEvent.code 映射为 Windows 虚拟键码
func winKeyVK(code string) uint8 {
	if code == "" {
		return 0
	}
	switch code {
	case "Enter":
		return 0x0D
	case "NumpadEnter":
		return 0x0D
	case "Backspace":
		return 0x08
	case "Tab":
		return 0x09
	case "Space":
		return 0x20
	case "Escape":
		return 0x1B
	case "CapsLock":
		return 0x14
	case "ContextMenu":
		return 0x5D
	case "ShiftLeft":
		return 0xA0
	case "ShiftRight":
		return 0xA1
	case "ControlLeft":
		return 0xA2
	case "ControlRight":
		return 0xA3
	case "AltLeft":
		return 0xA4
	case "AltRight":
		return 0xA5
	case "MetaLeft":
		return 0x5B
	case "MetaRight":
		return 0x5C
	case "ArrowLeft":
		return 0x25
	case "ArrowUp":
		return 0x26
	case "ArrowRight":
		return 0x27
	case "ArrowDown":
		return 0x28
	case "Home":
		return 0x24
	case "End":
		return 0x23
	case "PageUp":
		return 0x21
	case "PageDown":
		return 0x22
	case "Insert":
		return 0x2D
	case "Delete":
		return 0x2E
	case "PrintScreen":
		return 0x2C
	case "ScrollLock":
		return 0x91
	case "Pause":
		return 0x13
	case "NumLock":
		return 0x90
	case "Minus":
		return 0xBD
	case "Equal":
		return 0xBB
	case "BracketLeft":
		return 0xDB
	case "BracketRight":
		return 0xDD
	case "Backslash", "IntlBackslash":
		return 0xDC
	case "Semicolon":
		return 0xBA
	case "Quote":
		return 0xDE
	case "Backquote":
		return 0xC0
	case "Comma":
		return 0xBC
	case "Period":
		return 0xBE
	case "Slash":
		return 0xBF
	case "IntlRo":
		return 0xDC
	case "IntlYen":
		return 0xDC
	case "NumpadAdd":
		return 0x6B
	case "NumpadSubtract":
		return 0x6D
	case "NumpadMultiply":
		return 0x6A
	case "NumpadDivide":
		return 0x6F
	case "NumpadDecimal":
		return 0x6E
	case "NumpadEqual":
		return 0xBB
	case "NumpadComma":
		return 0x6E
	}
	if strings.HasPrefix(code, "Key") && len(code) == 4 {
		ch := code[3]
		if ch >= 'A' && ch <= 'Z' {
			return uint8(ch)
		}
	}
	if strings.HasPrefix(code, "Digit") && len(code) == 6 {
		if d := code[5]; d >= '0' && d <= '9' {
			return uint8(d)
		}
	}
	if strings.HasPrefix(code, "Numpad") && len(code) == 7 {
		if d := code[6]; d >= '0' && d <= '9' {
			return uint8(0x60 + (d - '0'))
		}
	}
	if strings.HasPrefix(code, "F") {
		if n, err := strconv.Atoi(code[1:]); err == nil && n >= 1 && n <= 12 {
			return uint8(0x6F + n)
		}
	}
	return 0
}

// winConfirmControlDialog 使用 MessageBoxTimeoutW 弹出控制确认框，25 秒未操作视为拒绝
func winConfirmControlDialog(timeout time.Duration) (approved bool, timedOut bool) {
	text, err := windows.UTF16PtrFromString("远端用户请求控制这台电脑的桌面。\n允许其使用鼠标和键盘吗？")
	if err != nil {
		return false, false
	}
	title, err := windows.UTF16PtrFromString("SSH 文件侠客 · 远程控制请求")
	if err != nil {
		return false, false
	}
	const (
		mbYesNo         = 0x00000004
		mbIconQuestion  = 0x00000020
		mbSystemModal   = 0x00001000
		mbSetForeground = 0x00010000
		mbTopMost       = 0x00040000
		idtYes          = 6
		idtTimeout      = 32000
	)
	ms := uintptr(timeout / time.Millisecond)
	if ms == 0 {
		ms = 25000
	}
	ret, _, _ := procMessageBoxTimeoutW.Call(0,
		uintptr(unsafe.Pointer(text)),
		uintptr(unsafe.Pointer(title)),
		uintptr(mbYesNo|mbIconQuestion|mbSystemModal|mbSetForeground|mbTopMost),
		0, ms)
	if ret == idtYes {
		return true, false
	}
	if ret == idtTimeout {
		return false, true
	}
	return false, false
}

var clipboardMu sync.Mutex

// readWinClipboard 读取 Windows 剪贴板文本
func readWinClipboard() (string, bool) {
	clipboardMu.Lock()
	defer clipboardMu.Unlock()
	r, _, _ := procOpenClipboard.Call(0)
	if r == 0 {
		return "", false
	}
	defer procCloseClipboard.Call()
	if avail, _, _ := procIsClipboardFormat.Call(clipCFUnicodeText); avail == 0 {
		return "", false
	}
	h, _, _ := procGetClipboardData.Call(clipCFUnicodeText)
	if h == 0 {
		return "", false
	}
	p, _, _ := procGlobalLock.Call(h)
	if p == 0 {
		return "", false
	}
	defer procGlobalUnlock.Call(h)
	sz, _, _ := procGlobalSize.Call(h)
	n := int(sz)
	if n <= 0 {
		return "", true
	}
	count := n / 2
	raw := unsafe.Slice((*uint16)(unsafe.Pointer(p)), count)
	// 遇到 NUL 终止
	end := count
	for i, v := range raw {
		if v == 0 {
			end = i
			break
		}
	}
	return windows.UTF16ToString(raw[:end]), true
}

// writeWinClipboard 把文本写入 Windows 剪贴板
func writeWinClipboard(text string) error {
	u16, err := windows.UTF16FromString(text)
	if err != nil {
		return errors.New("剪贴板文本编码失败")
	}
	clipboardMu.Lock()
	defer clipboardMu.Unlock()
	var opened uintptr
	for attempt := 0; attempt < 5; attempt++ {
		opened, _, _ = procOpenClipboard.Call(0)
		if opened != 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if opened == 0 {
		return errors.New("打开剪贴板失败")
	}
	defer procCloseClipboard.Call()
	_, _, _ = procEmptyClipboard.Call()
	size := len(u16) * 2
	h, _, _ := procGlobalAlloc.Call(gmemMoveable, uintptr(size))
	if h == 0 {
		return errors.New("分配剪贴板内存失败")
	}
	p, _, _ := procGlobalLock.Call(h)
	if p == 0 {
		_, _, _ = procGlobalFree.Call(h)
		return errors.New("锁定剪贴板内存失败")
	}
	dst := unsafe.Slice((*byte)(unsafe.Pointer(p)), size)
	for i, v := range u16 {
		dst[i*2] = byte(v)
		dst[i*2+1] = byte(v >> 8)
	}
	_, _, _ = procGlobalUnlock.Call(h)
	if r, _, _ := procSetClipboardData.Call(clipCFUnicodeText, h); r == 0 {
		_, _, _ = procGlobalFree.Call(h)
		return errors.New("写入剪贴板失败")
	}
	return nil
}
