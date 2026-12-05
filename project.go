package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

//go:embed docs/llms.txt
var embeddedLLMsTxt string

type WindowConfig struct {
	Title     string `json:"title"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	Resizable bool   `json:"resizable"`
	Icon      string `json:"icon"`
}

type BuildConfig struct {
	Output string `json:"output"`
}

type ZynsConfig struct {
	Name         string            `json:"name"`
	Version      string            `json:"version"`
	Entry        string            `json:"entry"`
	Watch        bool              `json:"watch"`
	AllowFS      bool              `json:"allowFs,omitempty"`
	Window       WindowConfig      `json:"window"`
	Build        BuildConfig       `json:"build"`
	Dependencies map[string]string `json:"dependencies,omitempty"`
}

var activeUIOptions = WindowConfig{
	Width:     1080,
	Height:    720,
	Resizable: true,
}

var activeWatchMode = false

func defaultZynsConfig(dirName string) ZynsConfig {
	if dirName == "" || dirName == "." {
		dirName = "zyns-app"
	}
	return ZynsConfig{
		Name:    dirName,
		Version: "1.0.0",
		Entry:   "index.ui.zyns",
		Watch:   true,
		Window: WindowConfig{
			Title:     dirName + " — Zyns App",
			Width:     1080,
			Height:    720,
			Resizable: true,
			Icon:      "",
		},
	}
}

func writeIfMissing(path, content string) bool {
	if _, err := os.Stat(path); err == nil {
		return false
	}
	_ = os.MkdirAll(filepath.Dir(path), 0755)
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		fmt.Printf("InitError: cannot write %s: %v\n", path, err)
		return false
	}
	return true
}

func cmdInitProject() {
	cwd, _ := os.Getwd()
	dirName := filepath.Base(cwd)

	// 1. Create folders
	for _, dir := range []string{"src", "styles", "assets"} {
		_ = os.MkdirAll(filepath.Join(cwd, dir), 0755)
	}

	// 2. zyns.json
	cfg := defaultZynsConfig(dirName)
	cfg.Build.Output = "dist/" + strings.ReplaceAll(cfg.Name, " ", "_") + ".exe"
	cfgData, _ := json.MarshalIndent(cfg, "", "  ")
	if writeIfMissing(filepath.Join(cwd, "zyns.json"), string(cfgData)+"\n") {
		fmt.Println("  + zyns.json (project config & entry: index.ui.zyns)")
	}

	// 3. .env & .gitignore
	envContent := fmt.Sprintf(`# Environment variables for %s
# Loaded automatically in src/app.zyns using env_load()
APP_NAME="%s"
APP_ENV="development"
DB_PATH="app.db"
API_URL="https://jsonplaceholder.typicode.com/todos/1"
`, dirName, dirName)
	if writeIfMissing(filepath.Join(cwd, ".env"), envContent) {
		fmt.Println("  + .env (environment variables)")
	}

	gitignoreContent := `.env
*.db
*.exe
dist/
zyns_modules/
`
	if writeIfMissing(filepath.Join(cwd, ".gitignore"), gitignoreContent) {
		fmt.Println("  + .gitignore")
	}

	// 4. styles/theme.css (Separated CSS)
	cssContent := `* { box-sizing: border-box; }
body {
    margin: 0;
    background: #121418;
    color: #f3f4f6;
    font-family: "Segoe UI", system-ui, sans-serif;
}
#app {
    min-height: 100vh;
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 24px;
}
#card {
    background: #1a1d24;
    border: 1px solid #2a2f3a;
    border-radius: 16px;
    padding: 32px;
    max-width: 500px;
    width: 100%;
    display: flex;
    flex-direction: column;
    gap: 14px;
}
#badge { font-size: 11px; font-weight: 700; color: #10b981; letter-spacing: 0.6px; }
#title { margin: 0; font-size: 28px; color: #ffffff; }
#sub { margin: 0; font-size: 14px; color: #9ca3af; }
#env_tag { font-size: 12px; color: #06b6d4; }
#counter_row { display: flex; align-items: center; gap: 16px; margin-top: 8px; }
#btn_inc { background: #10b981; color: #07140f; font-weight: 700; }
#lbl_count { font-size: 15px; color: #e5e7eb; }
`
	if writeIfMissing(filepath.Join(cwd, "styles", "theme.css"), cssContent) {
		fmt.Println("  + styles/theme.css (UI styles)")
	}

	// 5. src/utils.zyns (Reusable helpers)
	utilsContent := `# Reusable helper functions for your Zyns app

def format_counter(n):
    return f"Count: {n}"
`
	if writeIfMissing(filepath.Join(cwd, "src", "utils.zyns"), utilsContent) {
		fmt.Println("  + src/utils.zyns (helper module)")
	}

	// 6. src/app.zyns (Separated UI logic + .env loading)
	appZynsContent := `# Main application logic
import "src/utils.zyns"

# Load .env file into environment variables
env = env_load(".env")
app_name = env_get("APP_NAME")
app_env = env_get("APP_ENV")

if app_name != "":
    #title.text = app_name
if app_env != "":
    #env_tag.text = f"Environment: {app_env}"

count = 0

def on_inc():
    count = count + 1
    #lbl_count.text = format_counter(count)

#btn_inc.click(on_inc)
`
	if writeIfMissing(filepath.Join(cwd, "src", "app.zyns"), appZynsContent) {
		fmt.Println("  + src/app.zyns (application logic + env_load)")
	}

	// 7. index.ui.zyns (Clean HTML entry linking styles/ & src/)
	indexUIContent := `<div id="app">
    <div id="card">
        <text id="badge">ZYNS PROJECT // HOT-RELOAD READY</text>
        <h1 id="title">Welcome to Zyns</h1>
        <text id="env_tag">Environment: development</text>
        <p id="sub">Edit index.ui.zyns, styles/theme.css, or src/app.zyns and save — live reload runs automatically.</p>
        <div id="counter_row">
            <button id="btn_inc">Increment Counter</button>
            <text id="lbl_count">Count: 0</text>
        </div>
    </div>
</div>

<style src="styles/theme.css" />
<zyns src="src/app.zyns" />
`
	if writeIfMissing(filepath.Join(cwd, "index.ui.zyns"), indexUIContent) {
		fmt.Println("  + index.ui.zyns (entry UI)")
	}

	// 8. assets/README.txt
	if writeIfMissing(filepath.Join(cwd, "assets", "README.txt"), "Place images (.png, .jpg), icons (.ico), and media files here.\nReference them in HTML as <img src=\"assets/your-image.png\" />\n") {
		fmt.Println("  + assets/README.txt")
	}

	// 9. llms.txt (Full AI Instruction File)
	if writeIfMissing(filepath.Join(cwd, "llms.txt"), embeddedLLMsTxt) {
		fmt.Println("  + llms.txt (AI context & instructions)")
	}

	// 10. DEVELOPER_GUIDE.md
	devGuide := fmt.Sprintf(`# %s — Zyns Developer Guide

Welcome to your Zyns project! Everything is organized cleanly into separate folders so UI, styles, logic, and environment config are easy to maintain.

---

## 1. Folder & File Structure

| Path | Purpose |
| :--- | :--- |
| `+"`zyns.json`"+` | Project configuration: entry file (`+"`index.ui.zyns`"+`), window size/title/icon, hot-reload (`+"`watch`"+`), and `+"`build.output`"+`. |
| `+"`.env`"+` | Secret keys & environment config (`+"`APP_NAME`"+`, `+"`DB_PATH`"+`, `+"`API_URL`"+`). Loaded via `+"`env_load()`"+`. |
| `+"`index.ui.zyns`"+` | Main entry UI layout (HTML). Links `+"`styles/theme.css`"+` and `+"`src/app.zyns`"+`. |
| `+"`styles/theme.css`"+` | All CSS styling (Flexbox, Grid, colors, `+"`@media`"+` queries). |
| `+"`src/app.zyns`"+` | Main Zyns VM logic, `+"`.env`"+` loading, event handlers (`+"`#id.click(fn)`"+`), and database/API calls. |
| `+"`src/utils.zyns`"+` | Reusable helper functions imported into `+"`src/app.zyns`"+` via `+"`import \"src/utils.zyns\"`"+`. |
| `+"`assets/`"+` | Images, icons (`+"`.ico`"+`), and media files. Use `+"`<img src=\"assets/logo.png\" />`"+` in HTML. |
| `+"`llms.txt`"+` | Complete Zyns specification for AI assistants (ChatGPT, Claude, Gemini, Antigravity). |

---

## 2. How to Run, Debug & Build

### Start with Live Hot-Reload
`+"```powershell"+`
zyns start
`+"```"+`
- Reads `+"`zyns.json`"+`, opens the WebView2 desktop window, and **automatically reloads UI and code** whenever you save any `+"`.ui.zyns`"+`, `+"`.zyns`"+`, or `+"`.css`"+` file.

### Check Syntax
`+"```powershell"+`
zyns check index.ui.zyns
zyns check src/app.zyns
`+"```"+`

### Debug a CLI Script Step-by-Step
`+"```powershell"+`
zyns --debug src/utils.zyns
`+"```"+`

### Build a Single Standalone `+"`.exe`"+`
`+"```powershell"+`
zyns build
`+"```"+`
- Bundles `+"`zyns.json`"+`, `+"`index.ui.zyns`"+`, `+"`src/`"+`, `+"`styles/`"+`, `+"`assets/`"+`, and `+"`.env`"+` into `+"`dist/%s.exe`"+`.

---

## 3. How `+"`.env`"+` Works in Zyns

In `+"`src/app.zyns`"+`:
`+"```python"+`
env = env_load(".env")        # Loads .env into OS env and returns a dict
name = env_get("APP_NAME")    # Read via env_get()
url = env["API_URL"]          # Or read directly from the returned dict
`+"```"+`

---

## 4. Using AI to Build Faster

Attach or paste **`+"`llms.txt`"+`** into ChatGPT, Claude, Gemini, or Antigravity whenever asking AI to add pages, SQLite tables, or API integrations to this project.
`, dirName, strings.ReplaceAll(cfg.Name, " ", "_"))

	if writeIfMissing(filepath.Join(cwd, "DEVELOPER_GUIDE.md"), devGuide) {
		fmt.Println("  + DEVELOPER_GUIDE.md (project & folder guide)")
	}

	fmt.Println("\nZyns project initialized! Run 'zyns start' to launch with hot-reload.")
}

func loadZynsConfig(dir string) (*ZynsConfig, error) {
	cfgPath := filepath.Join(dir, "zyns.json")
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		return nil, err
	}
	cfg := defaultZynsConfig(filepath.Base(dir))
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	if cfg.Entry == "" {
		cfg.Entry = "index.ui.zyns"
	}
	if cfg.Window.Width <= 0 {
		cfg.Window.Width = 1080
	}
	if cfg.Window.Height <= 0 {
		cfg.Window.Height = 720
	}
	return &cfg, nil
}

func cmdStartProject() {
	cwd, _ := os.Getwd()
	cfg, err := loadZynsConfig(cwd)
	if err != nil {
		fmt.Printf("StartError: cannot load zyns.json (%v). Run 'zyns init' first.\n", err)
		return
	}

	entryPath := filepath.Join(cwd, cfg.Entry)
	if _, err := os.Stat(entryPath); err != nil {
		fmt.Printf("StartError: entry file '%s' not found.\n", cfg.Entry)
		return
	}

	activeUIOptions = cfg.Window
	activeWatchMode = cfg.Watch
	if cfg.AllowFS {
		allowUnsafeFS = true
	}

	if strings.HasSuffix(entryPath, ".ui.zyns") {
		RunZynsUIApp(entryPath)
		return
	}
	if strings.HasSuffix(entryPath, ".zyns") {
		runZynsCLIFile(entryPath, false)
		return
	}
	fmt.Printf("StartError: unsupported entry file '%s' (must be .ui.zyns or .zyns)\n", cfg.Entry)
}

func snapshotProjectModTimes(rootDir string) map[string]time.Time {
	times := make(map[string]time.Time)
	_ = filepath.WalkDir(rootDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "node_modules" || name == "dist" {
				return filepath.SkipDir
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		if ext == ".zyns" || ext == ".css" || ext == ".json" {
			if info, err := d.Info(); err == nil {
				times[path] = info.ModTime()
			}
		}
		return nil
	})
	return times
}

const zynsBundleMagic = "ZYNSBND1"

func cmdBuildProject() {
	cwd, _ := os.Getwd()
	cfg, err := loadZynsConfig(cwd)
	if err != nil {
		fmt.Printf("BuildError: cannot load zyns.json (%v). Run 'zyns init' first.\n", err)
		return
	}

	outPath := cfg.Build.Output
	if outPath == "" {
		safeName := strings.ReplaceAll(cfg.Name, " ", "_")
		outPath = filepath.Join("dist", safeName+".exe")
	}
	if !filepath.IsAbs(outPath) {
		outPath = filepath.Join(cwd, outPath)
	}
	_ = os.MkdirAll(filepath.Dir(outPath), 0755)

	exePath, err := os.Executable()
	if err != nil {
		fmt.Printf("BuildError: cannot locate zyns executable: %v\n", err)
		return
	}
	stubBytes, err := os.ReadFile(exePath)
	if err != nil {
		fmt.Printf("BuildError: cannot read stub executable: %v\n", err)
		return
	}
	// Strip existing bundle if running from a bundled binary
	if idx := bytes.LastIndex(stubBytes, []byte(zynsBundleMagic)); idx >= 8 && idx == len(stubBytes)-8 {
		zipLen := binary.LittleEndian.Uint64(stubBytes[idx-8 : idx])
		if int(zipLen)+16 <= len(stubBytes) {
			stubBytes = stubBytes[:len(stubBytes)-int(zipLen)-16]
		}
	}

	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	fileCount := 0
	_ = filepath.WalkDir(cwd, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(cwd, path)
		if err != nil || rel == "." {
			return nil
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "dist" || name == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		if ext == ".exe" || ext == ".db" {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		w, err := zw.Create(filepath.ToSlash(rel))
		if err != nil {
			return nil
		}
		_, _ = w.Write(b)
		fileCount++
		return nil
	})
	_ = zw.Close()

	zipBytes := zipBuf.Bytes()
	var out bytes.Buffer
	out.Write(stubBytes)
	out.Write(zipBytes)
	_ = binary.Write(&out, binary.LittleEndian, uint64(len(zipBytes)))
	out.WriteString(zynsBundleMagic)

	if err := os.WriteFile(outPath, out.Bytes(), 0755); err != nil {
		fmt.Printf("BuildError: cannot write '%s': %v\n", outPath, err)
		return
	}
	fmt.Printf("Built standalone executable: %s (%d files bundled, %.2f MB)\n",
		outPath, fileCount, float64(out.Len())/(1024*1024))
}

func checkSelfContainedBundle() bool {
	exePath, err := os.Executable()
	if err != nil {
		return false
	}
	f, err := os.Open(exePath)
	if err != nil {
		return false
	}
	defer f.Close()

	stat, err := f.Stat()
	if err != nil || stat.Size() < 16 {
		return false
	}
	footer := make([]byte, 16)
	if _, err := f.ReadAt(footer, stat.Size()-16); err != nil {
		return false
	}
	if string(footer[8:]) != zynsBundleMagic {
		return false
	}
	zipLen := int64(binary.LittleEndian.Uint64(footer[:8]))
	zipStart := stat.Size() - 16 - zipLen
	if zipStart <= 0 || zipLen <= 0 {
		return false
	}

	zipData := make([]byte, zipLen)
	if _, err := f.ReadAt(zipData, zipStart); err != nil {
		return false
	}
	sum := sha256.Sum256(zipData)
	bundleDir := filepath.Join(os.TempDir(), "zyns_bundle_"+hex.EncodeToString(sum[:8]))

	if _, err := os.Stat(filepath.Join(bundleDir, "zyns.json")); err != nil {
		zr, err := zip.NewReader(bytes.NewReader(zipData), zipLen)
		if err != nil {
			return false
		}
		for _, zf := range zr.File {
			dest := filepath.Join(bundleDir, filepath.FromSlash(zf.Name))
			_ = os.MkdirAll(filepath.Dir(dest), 0755)
			rc, err := zf.Open()
			if err != nil {
				continue
			}
			b, _ := io.ReadAll(rc)
			rc.Close()
			_ = os.WriteFile(dest, b, 0644)
		}
	}

	_ = os.Chdir(bundleDir)
	cmdStartProject()
	return true
}

func cmdInstallPackage(rawURL string, alias string) {
	url := rawURL
	if strings.HasPrefix(url, "github.com/") {
		parts := strings.Split(strings.TrimPrefix(url, "github.com/"), "/")
		if len(parts) >= 2 {
			url = fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/main/index.zyns", parts[0], parts[1])
		}
	}

	cwd, _ := os.Getwd()
	modDir := filepath.Join(cwd, "zyns_modules")
	_ = os.MkdirAll(modDir, 0755)

	name := alias
	if name == "" {
		name = filepath.Base(strings.Split(url, "?")[0])
		if !strings.HasSuffix(name, ".zyns") {
			name += ".zyns"
		}
	} else if !strings.HasSuffix(name, ".zyns") {
		name += ".zyns"
	}

	var data []byte
	if strings.HasPrefix(url, "http://") || strings.HasPrefix(url, "https://") {
		resp, err := (&http.Client{Timeout: 30 * time.Second}).Get(url)
		if err != nil {
			fmt.Printf("InstallError: failed to fetch '%s': %v\n", url, err)
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			fmt.Printf("InstallError: HTTP %d fetching '%s'\n", resp.StatusCode, url)
			return
		}
		data, err = io.ReadAll(resp.Body)
		if err != nil {
			fmt.Printf("InstallError: %v\n", err)
			return
		}
	} else {
		var err error
		data, err = os.ReadFile(url)
		if err != nil {
			fmt.Printf("InstallError: cannot read '%s': %v\n", url, err)
			return
		}
	}

	// Security audit: warn on high-risk system calls before writing module
	srcText := string(data)
	var riskyCalls []string
	for _, risky := range []string{"win_dll_call", "sys_exec", "delete_file"} {
		if strings.Contains(srcText, risky) {
			riskyCalls = append(riskyCalls, risky)
		}
	}
	if len(riskyCalls) > 0 {
		fmt.Printf("SecurityWarning: package '%s' contains high-risk system calls: %s\n",
			strings.TrimSuffix(name, ".zyns"), strings.Join(riskyCalls, ", "))
		fmt.Print("Continue installation? (y/N): ")
		var ans string
		_, _ = fmt.Scanln(&ans)
		ans = strings.ToLower(strings.TrimSpace(ans))
		if ans != "y" && ans != "yes" {
			fmt.Println("Installation cancelled by user.")
			return
		}
	}

	destPath := filepath.Join(modDir, name)
	if err := os.WriteFile(destPath, data, 0644); err != nil {
		fmt.Printf("InstallError: cannot write '%s': %v\n", destPath, err)
		return
	}

	// Update zyns.json dependencies if present
	if cfg, err := loadZynsConfig(cwd); err == nil {
		if cfg.Dependencies == nil {
			cfg.Dependencies = make(map[string]string)
		}
		cfg.Dependencies[strings.TrimSuffix(name, ".zyns")] = rawURL
		if b, err := json.MarshalIndent(cfg, "", "  "); err == nil {
			_ = os.WriteFile(filepath.Join(cwd, "zyns.json"), b, 0644)
		}
	}

	fmt.Printf("Installed package '%s' -> zyns_modules/%s\n", strings.TrimSuffix(name, ".zyns"), name)
}

func startProjectWatcher(rootDir string, onChange func()) {
	prev := snapshotProjectModTimes(rootDir)
	go func() {
		for {
			time.Sleep(350 * time.Millisecond)
			curr := snapshotProjectModTimes(rootDir)
			changed := len(curr) != len(prev)
			if !changed {
				for k, v := range curr {
					if old, ok := prev[k]; !ok || !v.Equal(old) {
						changed = true
						break
					}
				}
			}
			if changed {
				prev = curr
				onChange()
			}
		}
	}()
}
