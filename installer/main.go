package main

import (
	"embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"github.com/jchv/go-webview2"
	"golang.org/x/sys/windows/registry"
)

//go:embed payload/zyns.exe payload/zyns.ico payload/zyns_icon.png payload/vscode-zyns-icons
var payloadFS embed.FS

var (
	user32                 = syscall.NewLazyDLL("user32.dll")
	shell32                = syscall.NewLazyDLL("shell32.dll")
	procLoadImageW         = user32.NewProc("LoadImageW")
	procSendMessageW       = user32.NewProc("SendMessageW")
	procSendMessageTimeout = user32.NewProc("SendMessageTimeoutW")
	procSHChangeNotify     = shell32.NewProc("SHChangeNotify")
)

func main() {
	defaultDir := filepath.Join(os.Getenv("LOCALAPPDATA"), "Zyns")
	if defaultDir == "Zyns" || defaultDir == "\\Zyns" {
		defaultDir = `C:\Zyns`
	}

	for _, arg := range os.Args[1:] {
		if arg == "--install" {
			err := performInstall(defaultDir, true, true, true, func(p float64, s string) {
				fmt.Printf("[%.0f%%] %s\n", p*100, s)
			})
			if err != nil {
				fmt.Printf("Install failed: %v\n", err)
				os.Exit(1)
			}
			return
		}
		if arg == "--uninstall" {
			err := performUninstall(defaultDir, func(p float64, s string) {
				fmt.Printf("[%.0f%%] %s\n", p*100, s)
			})
			if err != nil {
				fmt.Printf("Uninstall failed: %v\n", err)
				os.Exit(1)
			}
			return
		}
	}

	runtime.LockOSThread()
	w := webview2.New(false)
	if w == nil {
		os.Exit(1)
	}
	defer w.Destroy()

	w.SetTitle("Zyns Language Installer")
	w.SetSize(780, 620, webview2.HintNone)

	if hwnd := uintptr(w.Window()); hwnd != 0 {
		if icoBytes, err := payloadFS.ReadFile("payload/zyns.ico"); err == nil {
			tmpIco := filepath.Join(os.TempDir(), "zyns_installer_icon.ico")
			if os.WriteFile(tmpIco, icoBytes, 0644) == nil {
				ptr, _ := syscall.UTF16PtrFromString(tmpIco)
				if hIcon, _, _ := procLoadImageW.Call(0, uintptr(unsafe.Pointer(ptr)), 1, 0, 0, 0x0010|0x0040); hIcon != 0 {
					const WM_SETICON = 0x0080
					procSendMessageW.Call(hwnd, WM_SETICON, 0, hIcon)
					procSendMessageW.Call(hwnd, WM_SETICON, 1, hIcon)
				}
			}
		}
	}

	reportUI := func(p float64, msg string) {
		msgJSON, _ := json.Marshal(msg)
		w.Dispatch(func() {
			w.Eval(fmt.Sprintf(`window.__onProgress(%v, %s);`, p*100, msgJSON))
		})
	}

	_ = w.Bind("__install", func(dir string, env, assoc, shortcut bool) {
		go func() {
			err := performInstall(dir, env, assoc, shortcut, reportUI)
			if err != nil {
				errJSON, _ := json.Marshal("Error: " + err.Error())
				w.Dispatch(func() {
					w.Eval(fmt.Sprintf(`window.__onError(%s);`, errJSON))
				})
			}
		}()
	})

	_ = w.Bind("__uninstall", func(dir string) {
		go func() {
			err := performUninstall(dir, reportUI)
			if err != nil {
				errJSON, _ := json.Marshal("Error: " + err.Error())
				w.Dispatch(func() {
					w.Eval(fmt.Sprintf(`window.__onError(%s);`, errJSON))
				})
			}
		}()
	})

	_ = w.Bind("__close", func() {
		w.Terminate()
	})

	logoB64 := ""
	if pngBytes, err := payloadFS.ReadFile("payload/zyns_icon.png"); err == nil {
		logoB64 = base64.StdEncoding.EncodeToString(pngBytes)
	}
	dirJSON, _ := json.Marshal(defaultDir)

	w.SetHtml(buildInstallerHTML(logoB64, string(dirJSON)))
	w.Run()
}

// ==========================================
// INSTALL / UNINSTALL LOGIC
// ==========================================

func performInstall(installDir string, setEnv, setAssoc, createShortcut bool, report func(float64, string)) error {
	report(0.10, "Creating install directory: "+installDir)
	if err := os.MkdirAll(installDir, 0755); err != nil {
		return err
	}

	report(0.28, "Extracting zyns.exe...")
	exeBytes, err := payloadFS.ReadFile("payload/zyns.exe")
	if err != nil {
		return err
	}
	exePath := filepath.Join(installDir, "zyns.exe")
	if err := os.WriteFile(exePath, exeBytes, 0755); err != nil {
		return err
	}

	report(0.45, "Installing zyns.ico logo icon...")
	icoBytes, err := payloadFS.ReadFile("payload/zyns.ico")
	if err != nil {
		return err
	}
	icoPath := filepath.Join(installDir, "zyns.ico")
	if err := os.WriteFile(icoPath, icoBytes, 0644); err != nil {
		return err
	}

	if setEnv {
		report(0.65, "Setting ZYNS_HOME and User PATH environment variables...")
		if err := setUserEnv(installDir); err != nil {
			return err
		}
		broadcastEnvChange()
	}

	if setAssoc {
		report(0.78, "Registering .zyns & .ui.zyns file icons & associations...")
		if err := registerFileAssociations(exePath, icoPath); err != nil {
			return err
		}
		refreshShellIcons()
	}

	if !hasWebView2Runtime() {
		report(0.86, "WebView2 Runtime not detected (Zyns will use browser fallback or install Edge WebView2).")
	}

	if createShortcut {
		report(0.90, "Creating Start Menu shortcut...")
		createStartMenuShortcut(exePath, icoPath)
	}

	report(0.96, "Installing VS Code / Antigravity .zyns icon theme...")
	installIDEIconExtension()

	report(1.0, "Zyns installed successfully! Open a new terminal and run: zyns")
	return nil
}

func installIDEIconExtension() {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return
	}
	files := map[string]string{
		"package.json":                   "payload/vscode-zyns-icons/package.json",
		"zyns-icon-theme.json":           "payload/vscode-zyns-icons/zyns-icon-theme.json",
		"icons/zyns-logo.svg":            "payload/vscode-zyns-icons/icons/zyns-logo.svg",
		"syntaxes/zyns.tmLanguage.json":  "payload/vscode-zyns-icons/syntaxes/zyns.tmLanguage.json",
		"snippets/zyns.code-snippets":    "payload/vscode-zyns-icons/snippets/zyns.code-snippets",
	}
	for _, base := range []string{
		filepath.Join(home, ".vscode", "extensions"),
		filepath.Join(home, ".antigravity", "extensions"),
	} {
		if _, err := os.Stat(base); err != nil {
			continue
		}
		extDir := filepath.Join(base, "zyns.zyns-icons-1.0.0")
		_ = os.MkdirAll(filepath.Join(extDir, "icons"), 0755)
		_ = os.MkdirAll(filepath.Join(extDir, "syntaxes"), 0755)
		_ = os.MkdirAll(filepath.Join(extDir, "snippets"), 0755)
		for relDest, embSrc := range files {
			if b, err := payloadFS.ReadFile(embSrc); err == nil {
				_ = os.WriteFile(filepath.Join(extDir, relDest), b, 0644)
			}
		}
	}
}

func performUninstall(installDir string, report func(float64, string)) error {
	report(0.25, "Removing Zyns from User PATH & ZYNS_HOME...")
	_ = removeUserEnv(installDir)
	broadcastEnvChange()

	report(0.55, "Removing .zyns & .ui.zyns file associations...")
	unregisterFileAssociations()
	refreshShellIcons()

	report(0.80, "Removing Start Menu shortcut & files...")
	smDir := filepath.Join(os.Getenv("APPDATA"), "Microsoft", "Windows", "Start Menu", "Programs")
	_ = os.Remove(filepath.Join(smDir, "Zyns.lnk"))
	_ = os.RemoveAll(installDir)

	report(1.0, "Zyns uninstalled cleanly.")
	return nil
}

func setUserEnv(installDir string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, `Environment`, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()

	if err := k.SetStringValue("ZYNS_HOME", installDir); err != nil {
		return err
	}

	curPath, _, err := k.GetStringValue("Path")
	if err != nil {
		curPath = ""
	}
	normTarget := strings.ToLower(strings.TrimRight(installDir, `\/`))
	found := false
	var parts []string
	for _, p := range strings.Split(curPath, ";") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		parts = append(parts, p)
		if strings.ToLower(strings.TrimRight(p, `\/`)) == normTarget {
			found = true
		}
	}
	if !found {
		parts = append(parts, installDir)
		return k.SetExpandStringValue("Path", strings.Join(parts, ";"))
	}
	return nil
}

func removeUserEnv(installDir string) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Environment`, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	_ = k.DeleteValue("ZYNS_HOME")

	curPath, _, err := k.GetStringValue("Path")
	if err != nil {
		return nil
	}
	normTarget := strings.ToLower(strings.TrimRight(installDir, `\/`))
	var kept []string
	for _, p := range strings.Split(curPath, ";") {
		p = strings.TrimSpace(p)
		if p == "" || strings.ToLower(strings.TrimRight(p, `\/`)) == normTarget {
			continue
		}
		kept = append(kept, p)
	}
	return k.SetExpandStringValue("Path", strings.Join(kept, ";"))
}

func registerFileAssociations(exePath, icoPath string) error {
	setProgID := func(ext, progID, desc string) error {
		ek, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Classes\`+ext, registry.SET_VALUE)
		if err != nil {
			return err
		}
		_ = ek.SetStringValue("", progID)
		ek.Close()

		pk, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Classes\`+progID, registry.SET_VALUE)
		if err != nil {
			return err
		}
		_ = pk.SetStringValue("", desc)
		pk.Close()

		ik, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Classes\`+progID+`\DefaultIcon`, registry.SET_VALUE)
		if err != nil {
			return err
		}
		_ = ik.SetStringValue("", icoPath+",0")
		ik.Close()

		ck, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Classes\`+progID+`\shell\open\command`, registry.SET_VALUE)
		if err != nil {
			return err
		}
		_ = ck.SetStringValue("", fmt.Sprintf(`"%s" "%%1"`, exePath))
		ck.Close()
		return nil
	}

	if err := setProgID(".zyns", "Zyns.Script", "Zyns Source Script"); err != nil {
		return err
	}
	return setProgID(".ui.zyns", "Zyns.UIApp", "Zyns Native UI Application")
}

func unregisterFileAssociations() {
	for _, sub := range []string{
		`Software\Classes\.zyns`,
		`Software\Classes\.ui.zyns`,
		`Software\Classes\Zyns.Script\DefaultIcon`,
		`Software\Classes\Zyns.Script\shell\open\command`,
		`Software\Classes\Zyns.Script\shell\open`,
		`Software\Classes\Zyns.Script\shell`,
		`Software\Classes\Zyns.Script`,
		`Software\Classes\Zyns.UIApp\DefaultIcon`,
		`Software\Classes\Zyns.UIApp\shell\open\command`,
		`Software\Classes\Zyns.UIApp\shell\open`,
		`Software\Classes\Zyns.UIApp\shell`,
		`Software\Classes\Zyns.UIApp`,
	} {
		_ = registry.DeleteKey(registry.CURRENT_USER, sub)
	}
}

func createStartMenuShortcut(exePath, icoPath string) {
	smDir := filepath.Join(os.Getenv("APPDATA"), "Microsoft", "Windows", "Start Menu", "Programs")
	lnkPath := filepath.Join(smDir, "Zyns.lnk")
	ps := fmt.Sprintf(`$s=(New-Object -COM WScript.Shell).CreateShortcut('%s');$s.TargetPath='%s';$s.IconLocation='%s,0';$s.Save()`,
		strings.ReplaceAll(lnkPath, "'", "''"),
		strings.ReplaceAll(exePath, "'", "''"),
		strings.ReplaceAll(icoPath, "'", "''"))
	_ = exec.Command("powershell", "-NoProfile", "-WindowStyle", "Hidden", "-Command", ps).Run()
}

func broadcastEnvChange() {
	envPtr, _ := syscall.UTF16PtrFromString("Environment")
	procSendMessageTimeout.Call(0xFFFF, 0x001A, 0, uintptr(unsafe.Pointer(envPtr)), 0x0002, 3000, 0)
}

func refreshShellIcons() {
	procSHChangeNotify.Call(0x08000000, 0x0000, 0, 0)
}

func hasWebView2Runtime() bool {
	const wv2GUID = `{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}`
	for _, root := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
		for _, sub := range []string{
			`SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\` + wv2GUID,
			`SOFTWARE\Microsoft\EdgeUpdate\Clients\` + wv2GUID,
		} {
			if k, err := registry.OpenKey(root, sub, registry.QUERY_VALUE); err == nil {
				pv, _, err := k.GetStringValue("pv")
				k.Close()
				if err == nil && pv != "" && pv != "0.0.0.0" {
					return true
				}
			}
		}
	}
	return false
}

func buildInstallerHTML(logoB64, defaultDirJSON string) string {
	return `<!DOCTYPE html>
<html>
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width, initial-scale=1.0" />
<style>
*, *::before, *::after { box-sizing: border-box; }
body {
	margin: 0;
	padding: 24px;
	min-height: 100vh;
	background: #121418;
	color: #f3f4f6;
	font-family: "Segoe UI", system-ui, sans-serif;
	display: flex;
	align-items: center;
	justify-content: center;
}
.container {
	width: 100%;
	max-width: 780px;
	display: flex;
	flex-direction: column;
	gap: 16px;
}
.card {
	background: #1a1d24;
	border: 1px solid #2a2f3a;
	border-radius: 14px;
	padding: 20px 22px;
}
.header {
	display: flex;
	align-items: center;
	gap: 18px;
}
.logo {
	width: 64px;
	height: 64px;
	border-radius: 12px;
	flex-shrink: 0;
}
.title { font-size: 20px; font-weight: 700; color: #ffffff; margin: 0; }
.sub { font-size: 13px; color: #10b981; margin: 4px 0 2px; font-weight: 600; }
.desc { font-size: 12px; color: #9ca3af; margin: 0; }
label.lbl { display: block; font-size: 13px; color: #d1d5db; margin-bottom: 8px; }
input[type="text"] {
	width: 100%;
	padding: 10px 12px;
	border-radius: 8px;
	border: 1px solid #373e4e;
	background: #101217;
	color: #f3f4f6;
	font-size: 14px;
	outline: none;
	margin-bottom: 16px;
}
input[type="text"]:focus { border-color: #10b981; }
.opts { display: flex; flex-direction: column; gap: 10px; margin-bottom: 18px; }
.chk {
	display: flex;
	align-items: center;
	gap: 10px;
	font-size: 13.5px;
	color: #e5e7eb;
	cursor: pointer;
	user-select: none;
}
.chk input { width: 16px; height: 16px; accent-color: #10b981; cursor: pointer; }
.status { font-size: 12.5px; color: #9ca3af; margin-bottom: 8px; }
.bar-bg { width: 100%; height: 12px; background: #262a34; border-radius: 999px; overflow: hidden; }
.bar-fill { width: 0%; height: 100%; background: #10b981; transition: width 0.2s ease; }
.logs {
	background: #101217;
	border: 1px solid #262a34;
	border-radius: 10px;
	padding: 12px 14px;
	font-family: Consolas, monospace;
	font-size: 12px;
	color: #9ca3af;
	height: 110px;
	overflow-y: auto;
	line-height: 1.5;
}
.actions { display: flex; gap: 12px; flex-wrap: wrap; }
button {
	padding: 11px 22px;
	border-radius: 8px;
	border: none;
	font-size: 14px;
	font-weight: 600;
	cursor: pointer;
	transition: filter 0.15s ease;
}
button:hover { filter: brightness(1.1); }
.btn-primary { background: #10b981; color: #07140f; flex: 2; min-width: 160px; }
.btn-sec { background: #262a34; color: #e5e7eb; flex: 1; min-width: 120px; }
.btn-close { background: #262a34; color: #e5e7eb; min-width: 100px; }
</style>
</head>
<body>
<div class="container">
	<div class="card header">
		<img class="logo" src="data:image/png;base64,` + logoB64 + `" alt="Zyns Logo" />
		<div>
			<h1 class="title">ZYNS LANGUAGE INSTALLER</h1>
			<div class="sub">v3.0 // WebView2 UI Engine + VM + SQLite + Win32</div>
			<p class="desc">Installs zyns.exe, sets PATH &amp; ZYNS_HOME, and registers .zyns file icons</p>
		</div>
	</div>

	<div class="card">
		<label class="lbl" for="inp_dir">Installation Directory</label>
		<input id="inp_dir" type="text" />

		<div class="opts">
			<label class="chk"><input id="chk_env" type="checkbox" checked /> Automatically set ZYNS_HOME &amp; add Zyns to User PATH</label>
			<label class="chk"><input id="chk_assoc" type="checkbox" checked /> Associate .zyns &amp; .ui.zyns files with the Zyns logo icon</label>
			<label class="chk"><input id="chk_shortcut" type="checkbox" checked /> Create Start Menu shortcut</label>
		</div>

		<div id="status_txt" class="status">Ready to install Zyns Programming Language</div>
		<div class="bar-bg"><div id="bar_fill" class="bar-fill"></div></div>
	</div>

	<div id="log_box" class="logs">&gt; Payload verified: zyns.exe + zyns.ico</div>

	<div class="actions">
		<button class="btn-primary" onclick="startInstall()">Install Zyns</button>
		<button class="btn-sec" onclick="startUninstall()">Uninstall</button>
		<button class="btn-close" onclick="window.__close()">Close</button>
	</div>
</div>

<script>
document.getElementById('inp_dir').value = ` + defaultDirJSON + `;
const logBox = document.getElementById('log_box');
const statusTxt = document.getElementById('status_txt');
const barFill = document.getElementById('bar_fill');

function addLog(msg) {
	const div = document.createElement('div');
	div.textContent = '> ' + msg;
	logBox.appendChild(div);
	logBox.scrollTop = logBox.scrollHeight;
}

window.__onProgress = function(pct, msg) {
	barFill.style.width = pct + '%';
	statusTxt.textContent = msg;
	addLog(msg);
};

window.__onError = function(msg) {
	statusTxt.textContent = msg;
	statusTxt.style.color = '#ef4444';
	addLog(msg);
};

function startInstall() {
	logBox.innerHTML = '';
	statusTxt.style.color = '#9ca3af';
	window.__install(
		document.getElementById('inp_dir').value,
		document.getElementById('chk_env').checked,
		document.getElementById('chk_assoc').checked,
		document.getElementById('chk_shortcut').checked
	);
}

function startUninstall() {
	logBox.innerHTML = '';
	statusTxt.style.color = '#9ca3af';
	window.__uninstall(document.getElementById('inp_dir').value);
}
</script>
</body>
</html>`
}
