# Zyns Programming Language

**Zyns** is a Python-inspired, bytecode-interpreted programming language and cross-platform desktop UI framework written in Go. It combines a lightweight stack-based VM, built-in SQLite, HTTP/JSON, file I/O, low-level Win32 DLL access, and a **WebView2** (with automatic local HTTP + browser fallback) HTML5/CSS3 UI engine in a single binary.

---

## Features

- **Python-Style Language & Bytecode VM**:
  - Indentation-based syntax (`if`/`elif`/`else`, `while`, `for ... in`, `def`, `class`, `import`, `try`/`except`/`raise`, `lambda`, `f"..."` f-strings).
  - Built-in string, list, and dict methods (`.upper()`, `.lower()`, `.strip()`, `.split()`, `.replace()`, `.join()`, `.append()`, `.pop()`, `.keys()`, `.values()`, `.has()`).
  - Thread-safe `spawn(fn)` & `sleep(ms)` for non-blocking background tasks.
- **Native Desktop UI Engine (`.ui.zyns`)**:
  - Full **HTML5 & CSS3** rendering via **Microsoft Edge WebView2** on Windows, with automatic **local HTTP + system browser fallback** on Linux, macOS, or systems without WebView2.
  - Reactive `<for each="..." in="...">`, `<if cond="...">`, `<modal>`, `<icon>`, and 2D `<canvas>` drawing (`canvas_clear`, `canvas_rect`, `canvas_circle`, `canvas_line`).
  - Simple VM-to-DOM bindings: `#id.click(fn)`, `#id.prop = val`, `#id.prop`, and `ui_refresh()`.
  - Built-in local asset server (`<img src="assets/...">`), native file dialogs (`pick_file()`, `save_file_dialog()`), and window controls (`win_set_title`, `win_resize`, `win_close`).
- **Batteries-Included Standard Library**:
  - **SQLite** (`modernc.org/sqlite`): `db_open`, `db_exec`, `db_query`
  - **REST & JSON**: `http_get`, `http_post`, `http_put`, `http_delete`, `json_parse`, `json_stringify`
  - **File I/O & OS**: `read_file`, `write_file`, `append_file`, `file_exists`, `delete_file`, `list_dir`, `sys_exec`, `sys_info`, `env_get`, `env_set`, `win_dll_call`
- **Project Workflow, Bundler & Tooling**:
  - `zyns init` — Scaffolds `zyns.json` and starter `index.ui.zyns`.
  - `zyns start` — Runs the project from `zyns.json` with **automatic live hot-reload** on file save.
  - `zyns build` — Bundles a multi-folder project into a **single standalone `.exe`**.
  - `zyns install <url|github.com/user/repo>` — Installs `.zyns` packages into `zyns_modules/`.
  - `zyns --debug <file.zyns>` — Interactive line-by-line CLI step-debugger (`n`, `c`, `b <line>`, `p <var>`, `vars`, `q`).
  - `zyns repl` — Interactive `>>> ` REPL.
  - `zyns check <file>` & `zyns lsp` — Syntax checker and JSON-RPC Language Server.
  - **Custom Windows Installer** (`installer/`) + **VS Code / Antigravity Extension** (`vscode-zyns-icons/`) with custom green **Z** icon, syntax highlighting, and snippets.

---

## Building from Source

Requires **Go 1.24+** (tested with Go 1.27.4):

```powershell
# Build Zyns CLI & UI runtime
go build -o zyns.exe .

# (Optional) Build standalone Windows GUI installer
Copy-Item "zyns.exe" "installer\payload\zyns.exe" -Force
go build -ldflags="-H windowsgui" -o zyns-installer.exe ./installer
```

Cross-compiling for Linux or macOS:
```powershell
$env:GOOS="linux"; $env:GOARCH="amd64"; go build -o zyns-linux .
$env:GOOS="darwin"; $env:GOARCH="amd64"; go build -o zyns-darwin .
```

---

## Quick Start

### 1. Create & Run a Project
```powershell
mkdir my-app
cd my-app
zyns init
zyns start
```
`zyns init` creates `zyns.json` and `index.ui.zyns`. Edit and save any `.ui.zyns`, `.zyns`, or `.css` file — `zyns start` hot-reloads the UI and code automatically.

### 2. Bundle into a Standalone `.exe`
```powershell
zyns build
```
Outputs `dist/<name>.exe` with all project files and assets embedded.

### 3. Run Standalone Scripts & Tools
```powershell
zyns app.ui.zyns            # Launch a UI file directly
zyns --watch app.ui.zyns    # Launch UI with hot-reload
zyns script.zyns            # Run a CLI script
zyns --debug script.zyns    # Debug a CLI script step-by-step
zyns repl                   # Start interactive REPL
```

---

## Example `.ui.zyns` App

```html
<div id="card">
    <h1 id="title">Zyns Counter</h1>
    <button id="btn_add">Increment</button>
    <text id="lbl">Count: 0</text>
</div>

<style>
#card {
    max-width: 420px;
    margin: 40px auto;
    padding: 24px;
    background: #1a1d24;
    border-radius: 12px;
    display: flex;
    flex-direction: column;
    gap: 12px;
}
#btn_add { background: #10b981; color: #07140f; font-weight: 700; }
</style>

<zyns>
count = 0

def on_add():
    count = count + 1
    #lbl.text = f"Count: {count}"

#btn_add.click(on_add)
</zyns>
```

---

## Project Structure

- `main.go` — Lexer, parser, bytecode compiler, stack VM, debugger, REPL, and builtins.
- `ui_engine.go` — WebView2/Browser UI engine, balanced `<for>`/`<if>` expander, and VM-to-DOM bridge.
- `ui_platform_windows.go` / `ui_platform_other.go` / `ui_browser_fallback.go` — Cross-platform UI & file dialog backends.
- `win_dll_windows.go` / `win_dll_other.go` — Platform-gated Win32 DLL FFI.
- `project.go` — `zyns init`, `zyns start`, `zyns build`, `zyns install`, and file watcher.
- `lsp.go` — `zyns check` and JSON-RPC `zyns lsp` server.
- `installer/` — Self-contained WebView2 Windows GUI installer (`zyns-installer.exe`).
- `vscode-zyns-icons/` — VS Code / Antigravity icon theme, TextMate grammar, and snippets.
- `app.ui.zyns` — Demo Zero-Trust Enclave Login UI.
