//go:build windows

package main

import (
	"errors"
	"image"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	winUser32 = windows.NewLazySystemDLL("user32.dll")
	winGdi32  = windows.NewLazySystemDLL("gdi32.dll")

	procGetDC              = winUser32.NewProc("GetDC")
	procReleaseDC          = winUser32.NewProc("ReleaseDC")
	procGetSystemMetric    = winUser32.NewProc("GetSystemMetrics")
	procSetProcessDPIAware = winUser32.NewProc("SetProcessDPIAware")

	procCreateCompatibleDC     = winGdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBitmap = winGdi32.NewProc("CreateCompatibleBitmap")
	procSelectObject           = winGdi32.NewProc("SelectObject")
	procDeleteObject           = winGdi32.NewProc("DeleteObject")
	procDeleteDC               = winGdi32.NewProc("DeleteDC")
	procBitBlt                 = winGdi32.NewProc("BitBlt")
	procStretchBlt             = winGdi32.NewProc("StretchBlt")
	procSetStretchBltMode      = winGdi32.NewProc("SetStretchBltMode")
	procGetDIBits              = winGdi32.NewProc("GetDIBits")
)

const (
	winSRCCOPY    = 0x00CC0020
	winCAPTUREBLT = 0x40000000
	winHALFTONE   = 4
	winDIBRGB     = 0
)

type winBitmapInfoHeader struct {
	biSize          uint32
	biWidth         int32
	biHeight        int32
	biPlanes        uint16
	biBitCount      uint16
	biCompression   uint32
	biSizeImage     uint32
	biXPelsPerMeter int32
	biYPelsPerMeter int32
	biClrUsed       uint32
	biClrImportant  uint32
}

type winBitmapInfo struct {
	bmiHeader winBitmapInfoHeader
	bmiColors [1]uint32
}

func initWinDPI() {
	_, _, _ = procSetProcessDPIAware.Call()
}

func winScreenMetrics() (int, int) {
	w, _, _ := procGetSystemMetric.Call(0) // SM_CXSCREEN
	h, _, _ := procGetSystemMetric.Call(1) // SM_CYSCREEN
	return int(w), int(h)
}

// winCapture 复用 GDI 设备上下文、位图和像素缓冲，避免逐帧创建系统对象
type winCapture struct {
	screenW int
	screenH int
	width   int
	height  int

	hdcScreen uintptr
	hdcMem    uintptr
	hBitmap   uintptr
	oldBitmap uintptr
	dib       []byte
	img       *image.RGBA
	changed   bool
	bi        winBitmapInfo
}

func newWinCapture(screenW, screenH, width, height int) (*winCapture, error) {
	hdcScreen, _, _ := procGetDC.Call(0)
	if hdcScreen == 0 {
		return nil, errors.New("GetDC 失败")
	}
	hdcMem, _, _ := procCreateCompatibleDC.Call(hdcScreen)
	if hdcMem == 0 {
		_, _, _ = procReleaseDC.Call(0, hdcScreen)
		return nil, errors.New("CreateCompatibleDC 失败")
	}
	hBitmap, _, _ := procCreateCompatibleBitmap.Call(hdcScreen, uintptr(width), uintptr(height))
	if hBitmap == 0 {
		_, _, _ = procDeleteDC.Call(hdcMem)
		_, _, _ = procReleaseDC.Call(0, hdcScreen)
		return nil, errors.New("CreateCompatibleBitmap 失败")
	}
	oldBitmap, _, _ := procSelectObject.Call(hdcMem, hBitmap)
	c := &winCapture{
		screenW:   screenW,
		screenH:   screenH,
		width:     width,
		height:    height,
		hdcScreen: hdcScreen,
		hdcMem:    hdcMem,
		hBitmap:   hBitmap,
		oldBitmap: oldBitmap,
		dib:       make([]byte, width*height*4),
		img:       image.NewRGBA(image.Rect(0, 0, width, height)),
	}
	c.bi.bmiHeader = winBitmapInfoHeader{
		biSize:        uint32(unsafe.Sizeof(winBitmapInfoHeader{})),
		biWidth:       int32(width),
		biHeight:      -int32(height),
		biPlanes:      1,
		biBitCount:    32,
		biCompression: 0, // BI_RGB
	}
	return c, nil
}

func (c *winCapture) grab() (*image.RGBA, error) {
	var ok uintptr
	if c.width == c.screenW && c.height == c.screenH {
		ok, _, _ = procBitBlt.Call(c.hdcMem, 0, 0, uintptr(c.width), uintptr(c.height),
			c.hdcScreen, 0, 0, uintptr(winSRCCOPY|winCAPTUREBLT))
	} else {
		_, _, _ = procSetStretchBltMode.Call(c.hdcMem, uintptr(winHALFTONE))
		ok, _, _ = procStretchBlt.Call(c.hdcMem, 0, 0, uintptr(c.width), uintptr(c.height),
			c.hdcScreen, 0, 0, uintptr(c.screenW), uintptr(c.screenH), uintptr(winSRCCOPY|winCAPTUREBLT))
	}
	if ok == 0 {
		return nil, errors.New("桌面抓屏失败")
	}
	// GetDIBits 要求位图未选入任何 DC：先恢复旧位图，取完像素后再选回以便下一帧绘制
	if c.oldBitmap != 0 {
		_, _, _ = procSelectObject.Call(c.hdcMem, c.oldBitmap)
	}
	lines, _, _ := procGetDIBits.Call(c.hdcMem, c.hBitmap, 0, uintptr(c.height),
		uintptr(unsafe.Pointer(&c.dib[0])), uintptr(unsafe.Pointer(&c.bi)), uintptr(winDIBRGB))
	if c.oldBitmap != 0 {
		_, _, _ = procSelectObject.Call(c.hdcMem, c.hBitmap)
	}
	if lines == 0 {
		return nil, errors.New("读取屏幕位图失败")
	}
	c.changed = updateRGBA(c.img.Pix, c.dib)
	return c.img, nil
}

// 复用上一帧 RGBA，忽略 DIB 的保留字节。首个差异之后只转换，不再比较。
func updateRGBA(dst, src []byte) bool {
	i := 0
	for ; i < len(src); i += 4 {
		if dst[i] != src[i+2] || dst[i+1] != src[i+1] || dst[i+2] != src[i] || dst[i+3] != 255 {
			break
		}
	}
	if i == len(src) {
		return false
	}
	for ; i < len(src); i += 4 {
		dst[i] = src[i+2]
		dst[i+1] = src[i+1]
		dst[i+2] = src[i]
		dst[i+3] = 255
	}
	return true
}

func (c *winCapture) close() {
	if c.hdcMem != 0 {
		if c.oldBitmap != 0 {
			_, _, _ = procSelectObject.Call(c.hdcMem, c.oldBitmap)
		}
		if c.hBitmap != 0 {
			_, _, _ = procDeleteObject.Call(c.hBitmap)
		}
		_, _, _ = procDeleteDC.Call(c.hdcMem)
		c.hdcMem = 0
	}
	if c.hdcScreen != 0 {
		_, _, _ = procReleaseDC.Call(0, c.hdcScreen)
		c.hdcScreen = 0
	}
}
