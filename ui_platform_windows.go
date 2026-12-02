//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"github.com/jchv/go-webview2"
)

var (
	user32               = syscall.NewLazyDLL("user32.dll")
	comdlg32             = syscall.NewLazyDLL("comdlg32.dll")
	procLoadImageW       = user32.NewProc("LoadImageW")
	procSendMessageW     = user32.NewProc("SendMessageW")
	procGetOpenFileNameW = comdlg32.NewProc("GetOpenFileNameW")
	procGetSaveFileNameW = comdlg32.NewProc("GetSaveFileNameW")
)

type openFileNameW struct {
	lStructSize       uint32
	hwndOwner         uintptr
	hInstance         uintptr
	lpstrFilter       *uint16
	lpstrCustomFilter *uint16
	nMaxCustFilter    uint32
	nFilterIndex      uint32
	lpstrFile         *uint16
	nMaxFile          uint32
	lpstrFileTitle    *uint16
	nMaxFileTitle     uint32
	lpstrInitialDir   *uint16
	lpstrTitle        *uint16
	flags             uint32
	nFileOffset       uint16
	nFileExtension    uint16
	lpstrDefExt       *uint16
	lCustData         uintptr
	lpfnHook          uintptr
	lpTemplateName    *uint16
	pvReserved        uintptr
	dwReserved        uint32
	flagsEx           uint32
}

func nativeOpenFileDialog() string {
	buf := make([]uint16, 4096)
	ofn := openFileNameW{
		lStructSize: uint32(unsafe.Sizeof(openFileNameW{})),
		lpstrFile:   &buf[0],
		nMaxFile:    uint32(len(buf)),
		flags:       0x00080000 | 0x00001000 | 0x00000008, // OFN_EXPLORER | OFN_FILEMUSTEXIST | OFN_NOCHANGEDIR
	}
	ret, _, _ := procGetOpenFileNameW.Call(uintptr(unsafe.Pointer(&ofn)))
	if ret == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf)
}

func nativeSaveFileDialog() string {
	buf := make([]uint16, 4096)
	ofn := openFileNameW{
		lStructSize: uint32(unsafe.Sizeof(openFileNameW{})),
		lpstrFile:   &buf[0],
		nMaxFile:    uint32(len(buf)),
		flags:       0x00080000 | 0x00000002 | 0x00000008, // OFN_EXPLORER | OFN_OVERWRITEPROMPT | OFN_NOCHANGEDIR
	}
	ret, _, _ := procGetSaveFileNameW.Call(uintptr(unsafe.Pointer(&ofn)))
	if ret == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf)
}

func loadZynsIcon() uintptr {
	var candidates []string
	if activeUIOptions.Icon != "" {
		candidates = append(candidates, activeUIOptions.Icon)
	}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		candidates = append(candidates, filepath.Join(exeDir, "zyns.ico"), filepath.Join(exeDir, "assets", "zyns.ico"))
	}
	if home := os.Getenv("ZYNS_HOME"); home != "" {
		candidates = append(candidates, filepath.Join(home, "zyns.ico"))
	}
	candidates = append(candidates, filepath.Join("assets", "zyns.ico"), "zyns.ico")
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			ptr, _ := syscall.UTF16PtrFromString(p)
			h, _, _ := procLoadImageW.Call(0, uintptr(unsafe.Pointer(ptr)), 1, 0, 0, 0x0010|0x0040)
			if h != 0 {
				return h
			}
		}
	}
	return 0
}

type webviewPlatform struct {
	wv webview2.WebView
}

func (p *webviewPlatform) evalJS(js string) {
	if p.wv != nil {
		p.wv.Dispatch(func() {
			p.wv.Eval(js)
		})
	}
}

func (p *webviewPlatform) reloadHTML(html string) {
	if p.wv != nil {
		p.wv.Dispatch(func() {
			p.wv.SetHtml(html)
		})
	}
}

func (p *webviewPlatform) setTitle(title string) {
	if p.wv != nil {
		p.wv.Dispatch(func() {
			p.wv.SetTitle(title)
		})
	}
}

func (p *webviewPlatform) resize(w, h int) {
	if p.wv != nil {
		p.wv.Dispatch(func() {
			p.wv.SetSize(w, h, webview2.HintNone)
		})
	}
}

func (p *webviewPlatform) closeWin() {
	if p.wv != nil {
		p.wv.Terminate()
	}
}

func RunZynsUIApp(uiFile string) {
	runtime.LockOSThread()

	app := &UIApp{
		clickHandlers: make(map[string]*CompiledFunc),
		domState:      make(map[string]*NodeState),
	}

	app.loadUIFile(uiFile)

	w := webview2.New(true)
	if w == nil {
		fmt.Println("Notice: Microsoft Edge WebView2 Runtime not found — launching browser fallback UI.")
		runBrowserFallbackUI(uiFile)
		return
	}
	defer w.Destroy()
	app.platform = &webviewPlatform{wv: w}

	title := activeUIOptions.Title
	if title == "" {
		title = "Zyns UI — " + filepath.Base(uiFile)
	}
	w.SetTitle(title)

	winW, winH := activeUIOptions.Width, activeUIOptions.Height
	if winW <= 0 {
		winW = 1080
	}
	if winH <= 0 {
		winH = 720
	}
	hint := webview2.HintNone
	if !activeUIOptions.Resizable {
		hint = webview2.HintFixed
	}
	w.SetSize(winW, winH, hint)

	if hwnd := uintptr(w.Window()); hwnd != 0 {
		if icon := loadZynsIcon(); icon != 0 {
			const WM_SETICON = 0x0080
			procSendMessageW.Call(hwnd, WM_SETICON, 0, icon)
			procSendMessageW.Call(hwnd, WM_SETICON, 1, icon)
		}
	}

	_ = w.Bind("__zyns_click", func(id string, stateMap map[string]*NodeState) {
		for k, st := range stateMap {
			app.domState[k] = st
		}
		app.triggerClick(id)
	})

	_ = w.Bind("__zyns_sync", func(stateMap map[string]*NodeState) {
		for k, st := range stateMap {
			app.domState[k] = st
		}
	})

	_ = w.Bind("__zyns_ready", func(stateMap map[string]*NodeState) {
		for k, st := range stateMap {
			app.domState[k] = st
		}
		app.ready = true
		app.flushJS()
	})

	if activeWatchMode {
		startProjectWatcher(app.baseDir, func() {
			app.reloadUI()
		})
	}

	htmlDoc := app.buildFullHTML()
	w.SetHtml(htmlDoc)
	w.Run()
}
