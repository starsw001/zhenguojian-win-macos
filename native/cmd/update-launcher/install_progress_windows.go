package main

import (
	"fmt"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type installPoint struct {
	x int32
	y int32
}

type installRect struct {
	left   int32
	top    int32
	right  int32
	bottom int32
}

type installPaint struct {
	dc       uintptr
	erase    int32
	rect     installRect
	restore  int32
	inc      int32
	reserved [32]byte
}

type installMessage struct {
	window  uintptr
	message uint32
	pad     uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	point   installPoint
	private uint32
}

type installWindowClass struct {
	size       uint32
	style      uint32
	procedure  uintptr
	classExtra int32
	winExtra   int32
	instance   uintptr
	icon       uintptr
	cursor     uintptr
	background uintptr
	menu       uintptr
	name       uintptr
	smallIcon  uintptr
}

type installVisualState struct {
	window    uintptr
	brand     string
	started   time.Time
	finished  bool
	remaining int
}

var installVisual installVisualState

var installUser = windows.NewLazySystemDLL("user32.dll")
var installGDI = windows.NewLazySystemDLL("gdi32.dll")
var installKernel = windows.NewLazySystemDLL("kernel32.dll")

func installColor(red, green, blue byte) uintptr {
	return uintptr(red) | uintptr(green)<<8 | uintptr(blue)<<16
}

func installDrawRounded(dc uintptr, rect installRect, radius int32, fill, border uintptr) {
	brush, _, _ := installGDI.NewProc("CreateSolidBrush").Call(fill)
	pen, _, _ := installGDI.NewProc("CreatePen").Call(0, 1, border)
	oldBrush, _, _ := installGDI.NewProc("SelectObject").Call(dc, brush)
	oldPen, _, _ := installGDI.NewProc("SelectObject").Call(dc, pen)
	installGDI.NewProc("RoundRect").Call(dc, uintptr(rect.left), uintptr(rect.top), uintptr(rect.right), uintptr(rect.bottom), uintptr(radius), uintptr(radius))
	installGDI.NewProc("SelectObject").Call(dc, oldBrush)
	installGDI.NewProc("SelectObject").Call(dc, oldPen)
	installGDI.NewProc("DeleteObject").Call(brush)
	installGDI.NewProc("DeleteObject").Call(pen)
}

func installDrawText(dc uintptr, value string, rect installRect, size, weight int32, color uintptr) {
	face, _ := windows.UTF16PtrFromString("Microsoft YaHei")
	font, _, _ := installGDI.NewProc("CreateFontW").Call(uintptr(size), 0, 0, 0, uintptr(weight), 0, 0, 0, 134, 0, 0, 5, 0, uintptr(unsafe.Pointer(face)))
	oldFont, _, _ := installGDI.NewProc("SelectObject").Call(dc, font)
	installGDI.NewProc("SetBkMode").Call(dc, 1)
	installGDI.NewProc("SetTextColor").Call(dc, color)
	characters, _ := windows.UTF16FromString(value)
	installUser.NewProc("DrawTextW").Call(dc, uintptr(unsafe.Pointer(&characters[0])), uintptr(len(characters)-1), uintptr(unsafe.Pointer(&rect)), 0x20|0x4)
	installGDI.NewProc("SelectObject").Call(dc, oldFont)
	installGDI.NewProc("DeleteObject").Call(font)
}

func installDrawLogo(dc uintptr) {
	installDrawRounded(dc, installRect{26, 27, 74, 75}, 24, installColor(255, 118, 95), installColor(255, 118, 95))
	points := [3]installPoint{{42, 39}, {42, 63}, {61, 51}}
	white, _, _ := installGDI.NewProc("CreateSolidBrush").Call(installColor(255, 255, 255))
	whitePen, _, _ := installGDI.NewProc("CreatePen").Call(0, 1, installColor(255, 255, 255))
	oldBrush, _, _ := installGDI.NewProc("SelectObject").Call(dc, white)
	oldPen, _, _ := installGDI.NewProc("SelectObject").Call(dc, whitePen)
	installGDI.NewProc("Polygon").Call(dc, uintptr(unsafe.Pointer(&points[0])), 3)
	installGDI.NewProc("SelectObject").Call(dc, oldBrush)
	installGDI.NewProc("SelectObject").Call(dc, oldPen)
	installGDI.NewProc("DeleteObject").Call(white)
	installGDI.NewProc("DeleteObject").Call(whitePen)
}

func installPaintWindow(window uintptr) {
	var paint installPaint
	dc, _, _ := installUser.NewProc("BeginPaint").Call(window, uintptr(unsafe.Pointer(&paint)))
	if dc == 0 {
		return
	}
	defer installUser.NewProc("EndPaint").Call(window, uintptr(unsafe.Pointer(&paint)))
	background := installColor(250, 248, 246)
	white := installColor(255, 255, 255)
	red := installColor(173, 56, 38)
	muted := installColor(104, 99, 108)
	ink := installColor(37, 35, 40)
	border := installColor(227, 223, 220)
	warm := installColor(255, 224, 216)
	installDrawRounded(dc, installRect{0, 0, 500, 240}, 26, background, border)
	installDrawRounded(dc, installRect{12, 12, 488, 228}, 22, white, white)
	installDrawLogo(dc)
	title := installVisual.brand + "正在更新"
	subtitle := "正在将新版安装到原目录"
	if installVisual.finished {
		title = installVisual.brand + "更新完成"
		subtitle = "新版已安装到原目录"
	}
	installDrawText(dc, title, installRect{90, 29, 345, 58}, -20, 600, ink)
	installDrawText(dc, subtitle, installRect{90, 59, 345, 83}, -13, 400, muted)
	installDrawRounded(dc, installRect{361, 36, 469, 65}, 15, warm, warm)
	installDrawText(dc, "签名已验证", installRect{375, 38, 461, 62}, -12, 600, red)
	if installVisual.finished {
		installDrawText(dc, "安装完成，请手动打开新版", installRect{26, 106, 345, 135}, -16, 600, ink)
		installDrawText(dc, fmt.Sprintf("%d 秒后关闭", installVisual.remaining), installRect{371, 106, 474, 135}, -13, 400, muted)
	} else {
		installDrawText(dc, "正在替换运行文件", installRect{26, 106, 345, 135}, -16, 600, ink)
		installDrawText(dc, fmt.Sprintf("已用 %d 秒", int(time.Since(installVisual.started).Seconds())), installRect{371, 106, 474, 135}, -13, 400, muted)
	}
	installDrawRounded(dc, installRect{26, 149, 474, 159}, 10, warm, warm)
	if installVisual.finished {
		installDrawRounded(dc, installRect{26, 149, 474, 159}, 10, red, red)
	} else {
		travel := int(time.Since(installVisual.started).Milliseconds()/10) % 540
		left := 26 + travel - 92
		right := left + 92
		if left < 26 {
			left = 26
		}
		if right > 474 {
			right = 474
		}
		if right > left {
			installDrawRounded(dc, installRect{int32(left), 149, int32(right), 159}, 10, red, red)
		}
	}
	footer := "请保持窗口开启；安装完成后会自动关闭"
	if installVisual.finished {
		footer = "请从原安装目录重新打开软件"
	}
	installDrawText(dc, footer, installRect{26, 176, 474, 201}, -13, 400, ink)
	installDrawText(dc, "已下载剧集、设置和日志都会保留", installRect{26, 199, 474, 222}, -12, 400, muted)
}

func installWindowProc(window uintptr, message uint32, wParam, lParam uintptr) uintptr {
	switch message {
	case 0x000f:
		installPaintWindow(window)
		return 0
	case 0x0014:
		return 1
	case 0x0010:
		return 0
	}
	result, _, _ := installUser.NewProc("DefWindowProcW").Call(window, uintptr(message), wParam, lParam)
	return result
}

func installWindowBrand() string {
	if edition == "hongguoshang" {
		return "红果赏"
	}
	return "真果赏"
}

func installCreateWindow() uintptr {
	instance, _, _ := installKernel.NewProc("GetModuleHandleW").Call(0)
	name, _ := windows.UTF16PtrFromString("GuoInstallProgressWindow")
	class := installWindowClass{
		size:      uint32(unsafe.Sizeof(installWindowClass{})),
		style:     0x20003,
		procedure: syscall.NewCallback(installWindowProc),
		instance:  instance,
		name:      uintptr(unsafe.Pointer(name)),
	}
	if atom, _, _ := installUser.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&class))); atom == 0 {
		return 0
	}
	width, height := int32(500), int32(240)
	screenWidth, _, _ := installUser.NewProc("GetSystemMetrics").Call(0)
	screenHeight, _, _ := installUser.NewProc("GetSystemMetrics").Call(1)
	title, _ := windows.UTF16PtrFromString(installWindowBrand() + "正在安装更新")
	window, _, _ := installUser.NewProc("CreateWindowExW").Call(0x00040008, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(title)), 0x80000000, uintptr((int32(screenWidth)-width)/2), uintptr((int32(screenHeight)-height)/2), uintptr(width), uintptr(height), 0, 0, instance, 0)
	if window == 0 {
		return 0
	}
	region, _, _ := installGDI.NewProc("CreateRoundRectRgn").Call(0, 0, uintptr(width+1), uintptr(height+1), 28, 28)
	if region != 0 {
		if applied, _, _ := installUser.NewProc("SetWindowRgn").Call(window, region, 1); applied == 0 {
			installGDI.NewProc("DeleteObject").Call(region)
		}
	}
	installUser.NewProc("ShowWindow").Call(window, 5)
	installUser.NewProc("ShowWindow").Call(window, 5)
	installUser.NewProc("SetWindowPos").Call(window, ^uintptr(0), 0, 0, 0, 0, 0x43)
	installUser.NewProc("UpdateWindow").Call(window)
	return window
}

func installPumpMessages() {
	var message installMessage
	for {
		found, _, _ := installUser.NewProc("PeekMessageW").Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0, 1)
		if found == 0 {
			return
		}
		installUser.NewProc("TranslateMessage").Call(uintptr(unsafe.Pointer(&message)))
		installUser.NewProc("DispatchMessageW").Call(uintptr(unsafe.Pointer(&message)))
	}
}

func withInstallProgress(job func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	installVisual = installVisualState{brand: installWindowBrand(), started: time.Now()}
	window := installCreateWindow()
	if window == 0 {
		return job()
	}
	installVisual.window = window
	defer installUser.NewProc("DestroyWindow").Call(window)
	result := make(chan error, 1)
	go func() { result <- job() }()
	for {
		installPumpMessages()
		select {
		case err := <-result:
			if err != nil {
				return err
			}
			installVisual.finished = true
			for seconds := 5; seconds >= 1; seconds-- {
				installVisual.remaining = seconds
				installUser.NewProc("InvalidateRect").Call(window, 0, 0)
				until := time.Now().Add(time.Second)
				for time.Now().Before(until) {
					installPumpMessages()
					time.Sleep(40 * time.Millisecond)
				}
			}
			return nil
		default:
			installUser.NewProc("InvalidateRect").Call(window, 0, 0)
			time.Sleep(50 * time.Millisecond)
		}
	}
}
