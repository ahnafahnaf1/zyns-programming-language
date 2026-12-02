package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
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

func cmdInitProject() {
	cwd, _ := os.Getwd()
	dirName := filepath.Base(cwd)

	cfgPath := filepath.Join(cwd, "zyns.json")
	if _, err := os.Stat(cfgPath); err == nil {
		fmt.Println("zyns.json already exists in this directory.")
	} else {
		cfg := defaultZynsConfig(dirName)
		data, err := json.MarshalIndent(cfg, "", "  ")
		if err != nil {
			fmt.Printf("InitError: %v\n", err)
			return
		}
		if err := os.WriteFile(cfgPath, data, 0644); err != nil {
			fmt.Printf("InitError: cannot write zyns.json: %v\n", err)
			return
		}
		fmt.Println("Created zyns.json (entry: index.ui.zyns)")
	}

	entryPath := filepath.Join(cwd, "index.ui.zyns")
	if _, err := os.Stat(entryPath); err != nil {
		starterUI := `<div id="app">
    <div id="card">
        <text id="badge">ZYNS PROJECT // HOT-RELOAD READY</text>
        <h1 id="title">Welcome to Zyns</h1>
        <p id="sub">Edit index.ui.zyns and save — the UI and code reload automatically.</p>
        <div id="counter_row">
            <button id="btn_inc">Increment Counter</button>
            <text id="lbl_count">Count: 0</text>
        </div>
    </div>
</div>

<style>
#app {
    min-height: 100vh;
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 24px;
    background: #121418;
}
#card {
    background: #1a1d24;
    border: 1px solid #2a2f3a;
    border-radius: 16px;
    padding: 32px;
    max-width: 480px;
    width: 100%;
    display: flex;
    flex-direction: column;
    gap: 14px;
}
#badge { font-size: 11px; font-weight: 700; color: #10b981; }
#title { margin: 0; font-size: 28px; color: #ffffff; }
#sub { margin: 0; font-size: 14px; color: #9ca3af; }
#counter_row { display: flex; align-items: center; gap: 16px; margin-top: 8px; }
#btn_inc { background: #10b981; color: #07140f; font-weight: 700; }
#lbl_count { font-size: 15px; color: #e5e7eb; }
</style>

<zyns>
count = 0

def on_inc():
    count = count + 1
    #lbl_count.text = "Count: " + str(count)

#btn_inc.click(on_inc)
</zyns>
`
		if err := os.WriteFile(entryPath, []byte(starterUI), 0644); err != nil {
			fmt.Printf("InitError: cannot write index.ui.zyns: %v\n", err)
			return
		}
		fmt.Println("Created starter index.ui.zyns")
	}
	fmt.Println("Run 'zyns start' to launch your project.")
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
