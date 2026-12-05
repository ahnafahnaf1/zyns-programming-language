package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// ==========================================
// 1. PLATFORM-AGNOSTIC UI ENGINE + ZYNS VM BRIDGE
// ==========================================

type UIPlatform interface {
	evalJS(js string)
	reloadHTML(html string)
	setTitle(title string)
	resize(w, h int)
	closeWin()
}

type NodeState struct {
	Value   string `json:"value"`
	Text    string `json:"text"`
	Checked bool   `json:"checked"`
	Visible bool   `json:"visible"`
}

type UIApp struct {
	platform      UIPlatform
	uiFile        string
	rawTemplate   string
	cssCode       string
	baseDir       string
	assetURL      string
	sessionToken  string
	vm            *VM
	symTable      *SymbolTable
	clickHandlers map[string]*CompiledFunc
	domState      map[string]*NodeState
	jsMu          sync.Mutex
	jsQueue       []string
	ready         bool
}

func generateSessionToken() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "fallback-token"
	}
	return hex.EncodeToString(b[:])
}

func (app *UIApp) startAssetServer() {
	if app.sessionToken == "" {
		app.sessionToken = generateSessionToken()
	}
	if app.assetURL != "" || app.baseDir == "" {
		return
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return
	}
	origin := "http://" + ln.Addr().String()
	app.assetURL = origin + "/"
	fs := http.FileServer(http.Dir(app.baseDir))
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Vary", "Origin")
		w.Header().Set("Access-Control-Allow-Headers", "X-Zyns-Token, Content-Type")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		fs.ServeHTTP(w, r)
	})
	go func() {
		_ = http.Serve(ln, handler)
	}()
}

func (app *UIApp) reloadUI() {
	if app.uiFile == "" || app.platform == nil {
		return
	}
	fmt.Println("[zyns] File change detected — hot-reloading UI & code...")
	app.jsMu.Lock()
	app.ready = false
	app.jsQueue = nil
	app.jsMu.Unlock()
	app.clickHandlers = make(map[string]*CompiledFunc)
	app.domState = make(map[string]*NodeState)
	app.loadUIFile(app.uiFile)
	app.platform.reloadHTML(app.buildFullHTML())
}

func (app *UIApp) loadUIFile(filename string) {
	absPath, err := filepath.Abs(filename)
	if err != nil {
		fmt.Printf("UIError: invalid path '%s'\n", filename)
		os.Exit(1)
	}
	app.uiFile = absPath
	app.baseDir = filepath.Dir(absPath)
	app.startAssetServer()

	rawBytes, err := os.ReadFile(absPath)
	if err != nil {
		fmt.Printf("UIError: cannot read file '%s': %v\n", filename, err)
		os.Exit(1)
	}
	content := string(rawBytes)

	var cssBuilder strings.Builder
	var zynsBuilder strings.Builder

	styleSrcRe := regexp.MustCompile(`(?is)<style\s+src=["']([^"']+)["']\s*/?>`)
	content = styleSrcRe.ReplaceAllStringFunc(content, func(match string) string {
		sub := styleSrcRe.FindStringSubmatch(match)
		b, err := os.ReadFile(filepath.Join(app.baseDir, sub[1]))
		if err != nil {
			fmt.Printf("ZynsStyleError: cannot load '%s'\n", sub[1])
			os.Exit(1)
		}
		cssBuilder.WriteString(string(b) + "\n")
		return ""
	})

	styleBlockRe := regexp.MustCompile(`(?is)<style>(.*?)</style>`)
	content = styleBlockRe.ReplaceAllStringFunc(content, func(match string) string {
		sub := styleBlockRe.FindStringSubmatch(match)
		cssBuilder.WriteString(sub[1] + "\n")
		return ""
	})

	zynsSrcRe := regexp.MustCompile(`(?is)<zyns\s+src=["']([^"']+)["']\s*/?>`)
	content = zynsSrcRe.ReplaceAllStringFunc(content, func(match string) string {
		sub := zynsSrcRe.FindStringSubmatch(match)
		b, err := os.ReadFile(filepath.Join(app.baseDir, sub[1]))
		if err != nil {
			fmt.Printf("ZynsUIError: cannot load '%s'\n", sub[1])
			os.Exit(1)
		}
		zynsBuilder.WriteString(string(b) + "\n")
		return ""
	})

	zynsBlockRe := regexp.MustCompile(`(?is)<zyns>(.*?)</zyns>`)
	content = zynsBlockRe.ReplaceAllStringFunc(content, func(match string) string {
		sub := zynsBlockRe.FindStringSubmatch(match)
		zynsBuilder.WriteString(sub[1] + "\n")
		return ""
	})

	app.rawTemplate = content
	app.cssCode = cssBuilder.String()
	app.seedInitialState()
	app.initVM(zynsBuilder.String())
}

func (app *UIApp) seedInitialState() {
	idRe := regexp.MustCompile(`(?is)<([a-zA-Z0-9_-]+)([^>]*)>`)
	attrRe := regexp.MustCompile(`([a-zA-Z0-9_-]+)=["']([^"']*)["']`)
	for _, m := range idRe.FindAllStringSubmatch(app.rawTemplate, -1) {
		tag := strings.ToLower(m[1])
		attrs := make(map[string]string)
		for _, am := range attrRe.FindAllStringSubmatch(m[2], -1) {
			attrs[strings.ToLower(am[1])] = am[2]
		}
		if id := attrs["id"]; id != "" {
			app.domState[id] = &NodeState{
				Value:   attrs["value"],
				Checked: attrs["checked"] == "true",
				Visible: tag != "modal",
			}
		}
	}
}

// ==========================================
// 3. BALANCED TEMPLATE EXPANDER (<for>, <if>, <icon>)
// ==========================================

func (app *UIApp) resolveScopeVar(expr string, scope map[string]interface{}) interface{} {
	parts := strings.Split(expr, ".")
	var cur interface{}
	if scope != nil {
		if v, ok := scope[parts[0]]; ok {
			cur = v
		}
	}
	if cur == nil {
		cur = app.getVMGlobal(parts[0])
	}
	for _, p := range parts[1:] {
		if d, ok := cur.(*ZynsDict); ok {
			cur = d.Map[p]
		} else {
			return nil
		}
	}
	return cur
}

func findBalancedBlock(s, openPrefix, openTag, closeTag string) (startIdx, openEnd, closeStart, closeEnd int, found bool) {
	lower := strings.ToLower(s)
	idx := strings.Index(lower, openPrefix)
	if idx < 0 {
		return 0, 0, 0, 0, false
	}
	gt := strings.IndexByte(s[idx:], '>')
	if gt < 0 {
		return 0, 0, 0, 0, false
	}
	openEnd = idx + gt + 1
	depth := 1
	pos := openEnd
	for pos < len(s) {
		nextOpen := strings.Index(lower[pos:], openTag)
		nextClose := strings.Index(lower[pos:], closeTag)
		if nextClose < 0 {
			return 0, 0, 0, 0, false
		}
		if nextOpen >= 0 && nextOpen < nextClose {
			// Verify it's an opening tag (<for ...> or <if ...>), not <input> etc.
			afterCharIdx := pos + nextOpen + len(openTag)
			if afterCharIdx < len(s) && (s[afterCharIdx] == ' ' || s[afterCharIdx] == '\t' || s[afterCharIdx] == '\n' || s[afterCharIdx] == '>') {
				depth++
			}
			pos += nextOpen + len(openTag)
			continue
		}
		depth--
		if depth == 0 {
			closeStart = pos + nextClose
			closeEnd = closeStart + len(closeTag)
			return idx, openEnd, closeStart, closeEnd, true
		}
		pos += nextClose + len(closeTag)
	}
	return 0, 0, 0, 0, false
}

func (app *UIApp) expandTemplate(markup string, scope map[string]interface{}) string {
	forAttrRe := regexp.MustCompile(`(?is)each=["']([a-zA-Z0-9_]+)["']\s+in=["']([a-zA-Z0-9_.]+)["']`)
	ifAttrRe := regexp.MustCompile(`(?is)cond=["']([^"']+)["']`)

	for {
		fStart, fOpenEnd, fCloseStart, fCloseEnd, hasFor := findBalancedBlock(markup, "<for ", "<for", "</for>")
		iStart, iOpenEnd, iCloseStart, iCloseEnd, hasIf := findBalancedBlock(markup, "<if ", "<if", "</if>")
		if !hasFor && !hasIf {
			break
		}

		// Process whichever outermost tag appears first
		if hasFor && (!hasIf || fStart < iStart) {
			openTagStr := markup[fStart:fOpenEnd]
			inner := markup[fOpenEnd:fCloseStart]
			var replacement string
			if m := forAttrRe.FindStringSubmatch(openTagStr); len(m) == 3 {
				eachVar, listExpr := m[1], m[2]
				if list, ok := app.resolveScopeVar(listExpr, scope).(*ZynsList); ok && len(list.Items) > 0 {
					var out strings.Builder
					for idx, item := range list.Items {
						childScope := make(map[string]interface{})
						for k, v := range scope {
							childScope[k] = v
						}
						childScope[eachVar] = item
						childScope["index"] = float64(idx)

						chunk := app.expandTemplate(inner, childScope)
						chunk = strings.ReplaceAll(chunk, "{index}", html.EscapeString(strconv.Itoa(idx)))
						if dict, isDict := item.(*ZynsDict); isDict {
							for k, v := range dict.Map {
								chunk = strings.ReplaceAll(chunk, "{"+eachVar+"."+k+"}", html.EscapeString(formatValue(v)))
							}
						}
						chunk = strings.ReplaceAll(chunk, "{"+eachVar+"}", html.EscapeString(formatValue(item)))
						out.WriteString(chunk)
					}
					replacement = out.String()
				}
			}
			markup = markup[:fStart] + replacement + markup[fCloseEnd:]
		} else {
			openTagStr := markup[iStart:iOpenEnd]
			inner := markup[iOpenEnd:iCloseStart]
			var replacement string
			if m := ifAttrRe.FindStringSubmatch(openTagStr); len(m) == 2 {
				condExpr := strings.TrimSpace(m[1])
				negate := false
				if strings.HasPrefix(condExpr, "not ") {
					negate = true
					condExpr = strings.TrimSpace(strings.TrimPrefix(condExpr, "not "))
				}
				truthy := isTruthy(app.resolveScopeVar(condExpr, scope))
				if negate {
					truthy = !truthy
				}
				if truthy {
					replacement = app.expandTemplate(inner, scope)
				}
			}
			markup = markup[:iStart] + replacement + markup[iCloseEnd:]
		}
	}
	return markup
}

func sanitizeHTMLAttributes(markup string) string {
	// Block inline on* event handlers (e.g. onerror=, onload=, onclick=)
	inlineEventRe := regexp.MustCompile(`(?is)\s+on[a-z]+\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+)`)
	markup = inlineEventRe.ReplaceAllString(markup, "")

	// Block javascript: URIs in href/src/action/formaction attributes
	jsURIRe := regexp.MustCompile(`(?is)\b(href|src|action|formaction)\s*=\s*(["'])\s*javascript:[^"']*["']`)
	markup = jsURIRe.ReplaceAllString(markup, `$1=$2#blocked$2`)
	return markup
}

func (app *UIApp) expandDynamicTags(markup string) string {
	markup = app.expandTemplate(markup, nil)
	markup = sanitizeHTMLAttributes(markup)

	// Transform <button ... type="check">Label</button> into real checkbox label
	chkRe := regexp.MustCompile(`(?is)<button([^>]*\btype=["']check["'][^>]*)>(.*?)</button>`)
	markup = chkRe.ReplaceAllStringFunc(markup, func(match string) string {
		sub := chkRe.FindStringSubmatch(match)
		attrs := sub[1]
		label := sub[2]
		cleanAttrs := regexp.MustCompile(`(?i)\btype=["']check["']`).ReplaceAllString(attrs, `type="checkbox"`)
		return `<label class="zyns-check-wrap"><input ` + cleanAttrs + ` /><span>` + label + `</span></label>`
	})

	// Transform <icon ... icon="name"></icon> into inline SVG
	iconRe := regexp.MustCompile(`(?is)<icon([^>]*)>(.*?)</icon>`)
	markup = iconRe.ReplaceAllStringFunc(markup, func(match string) string {
		sub := iconRe.FindStringSubmatch(match)
		attrs := sub[1]
		name := "star"
		if nm := regexp.MustCompile(`(?i)icon=["']([^"']+)["']`).FindStringSubmatch(attrs); len(nm) > 1 {
			name = strings.ToLower(nm[1])
		}
		svgInner := `<polygon points="12 2 15.09 8.26 22 9.27 17 14.14 18.18 21.02 12 17.77 5.82 21.02 7 14.14 2 9.27 8.91 8.26 12 2"/>`
		switch name {
		case "check":
			svgInner = `<polyline points="20 6 9 17 4 12"/>`
		case "close":
			svgInner = `<line x1="18" y1="6" x2="6" y2="18"/><line x1="6" y1="6" x2="18" y2="18"/>`
		case "search":
			svgInner = `<circle cx="11" cy="11" r="8"/><line x1="21" y1="21" x2="16.65" y2="16.65"/>`
		}
		return `<span ` + attrs + ` class="zyns-icon"><svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">` + svgInner + `</svg></span>`
	})

	return markup
}

func (app *UIApp) getVMGlobal(name string) interface{} {
	if app.vm == nil || app.symTable == nil {
		return nil
	}
	if sym, ok := app.symTable.Resolve(name); ok && sym.Scope == GlobalScope {
		return app.vm.globals[sym.Index]
	}
	return nil
}

// ==========================================
// 4. ZYNS VM <-> WEBVIEW2 BRIDGE
// ==========================================

func isIdentChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '-'
}

// String-literal and comment-aware preprocessor for #id.click(fn), #id.prop = val, #id.prop
func preprocessZynsUIScript(code string) string {
	var out strings.Builder
	n := len(code)
	i := 0
	for i < n {
		ch := code[i]
		// Preserve string literals verbatim
		if ch == '"' || ch == '\'' {
			quote := ch
			out.WriteByte(ch)
			i++
			for i < n {
				c := code[i]
				out.WriteByte(c)
				i++
				if c == '\\' && i < n {
					out.WriteByte(code[i])
					i++
					continue
				}
				if c == quote {
					break
				}
			}
			continue
		}

		// Rewrite #id.prop / #id.click(...) only when #id is followed by '.'
		if ch == '#' && i+1 < n && isIdentChar(code[i+1]) {
			j := i + 1
			for j < n && isIdentChar(code[j]) {
				j++
			}
			if j < n && code[j] == '.' && j+1 < n && (isIdentChar(code[j+1])) {
				id := code[i+1 : j]
				k := j + 1
				for k < n && (isIdentChar(code[k]) && code[k] != '-') {
					k++
				}
				prop := code[j+1 : k]

				// Check for #id.click(fn)
				if prop == "click" && k < n && code[k] == '(' {
					closeParen := strings.IndexByte(code[k+1:], ')')
					if closeParen >= 0 {
						fnName := strings.TrimSpace(code[k+1 : k+1+closeParen])
						out.WriteString(fmt.Sprintf(`__zyns_on_click("%s", %s)`, id, fnName))
						i = k + 1 + closeParen + 1
						continue
					}
				}

				// Check for #id.prop = <rhs> (not ==)
				m := k
				for m < n && (code[m] == ' ' || code[m] == '\t') {
					m++
				}
				if m < n && code[m] == '=' && (m+1 >= n || code[m+1] != '=') {
					rhsStart := m + 1
					rhsEnd := rhsStart
					for rhsEnd < n && code[rhsEnd] != '\r' && code[rhsEnd] != '\n' {
						rhsEnd++
					}
					rhs := preprocessZynsUIScript(strings.TrimSpace(code[rhsStart:rhsEnd]))
					out.WriteString(fmt.Sprintf(`__zyns_set_prop("%s", "%s", %s)`, id, prop, rhs))
					i = rhsEnd
					continue
				}

				// Otherwise #id.prop getter
				out.WriteString(fmt.Sprintf(`__zyns_get_prop("%s", "%s")`, id, prop))
				i = k
				continue
			}

			// Normal Python # comment to end of line
			for i < n && code[i] != '\n' {
				out.WriteByte(code[i])
				i++
			}
			continue
		}

		out.WriteByte(ch)
		i++
	}
	return out.String()
}

func (app *UIApp) queueJS(js string) {
	app.jsMu.Lock()
	app.jsQueue = append(app.jsQueue, js)
	app.jsMu.Unlock()
}

func (app *UIApp) flushJS() {
	app.jsMu.Lock()
	if !app.ready || app.platform == nil || len(app.jsQueue) == 0 {
		app.jsMu.Unlock()
		return
	}
	combined := strings.Join(app.jsQueue, "\n")
	app.jsQueue = nil
	app.jsMu.Unlock()
	app.platform.evalJS(combined)
}

func (app *UIApp) triggerClick(id string) {
	if fn, exists := app.clickHandlers[id]; exists {
		app.vm.sp = fn.NumLocals
		app.vm.frameIdx = 0
		app.vm.frames[0] = Frame{fn: fn, ip: 0, basePointer: 0}
		app.vm.Run()
		app.flushJS()
	}
}

func (app *UIApp) initVM(zynsCode string) {
	builtinFuncs, builtinNames := createBuiltins()
	builtinNames = append(builtinNames,
		"__zyns_on_click", "__zyns_set_prop", "__zyns_get_prop",
		"ui_refresh", "canvas_clear", "canvas_rect", "canvas_circle", "canvas_line",
		"pick_file", "save_file_dialog", "win_set_title", "win_resize", "win_close",
	)

	// 1. __zyns_on_click
	builtinFuncs = append(builtinFuncs, func(args []interface{}) interface{} {
		id := args[0].(string)
		if fn, ok := args[1].(*CompiledFunc); ok {
			app.clickHandlers[id] = fn
		}
		return nil
	})

	// 2. __zyns_set_prop
	builtinFuncs = append(builtinFuncs, func(args []interface{}) interface{} {
		id := args[0].(string)
		prop := args[1].(string)
		val := args[2]
		strVal := formatValue(val)

		st, ok := app.domState[id]
		if !ok {
			st = &NodeState{Visible: true}
			app.domState[id] = st
		}
		switch prop {
		case "text":
			st.Text = strVal
		case "value":
			st.Value = strVal
		case "checked":
			st.Checked = (strVal == "True" || strVal == "true")
		case "visible":
			st.Visible = (strVal == "True" || strVal == "true")
		}

		idJSON, _ := json.Marshal(id)
		propJSON, _ := json.Marshal(prop)
		valJSON, _ := json.Marshal(val)
		app.queueJS(fmt.Sprintf(`window.__zynsSetProp(%s, %s, %s);`, idJSON, propJSON, valJSON))
		return nil
	})

	// 3. __zyns_get_prop
	builtinFuncs = append(builtinFuncs, func(args []interface{}) interface{} {
		id := args[0].(string)
		prop := args[1].(string)
		st, ok := app.domState[id]
		if !ok {
			return ""
		}
		switch prop {
		case "text":
			return st.Text
		case "value":
			return st.Value
		case "checked":
			return st.Checked
		case "visible":
			return st.Visible
		}
		return ""
	})

	// 4. ui_refresh()
	builtinFuncs = append(builtinFuncs, func(args []interface{}) interface{} {
		htmlChunk := app.expandDynamicTags(app.rawTemplate)
		htmlJSON, _ := json.Marshal(htmlChunk)
		stateJSON, _ := json.Marshal(app.domState)
		app.queueJS(fmt.Sprintf(`window.__zynsReplaceDOM(%s, %s);`, htmlJSON, stateJSON))
		app.flushJS()
		return nil
	})

	// 5. Canvas API: canvas_clear(id)
	builtinFuncs = append(builtinFuncs, func(args []interface{}) interface{} {
		idJSON, _ := json.Marshal(formatValue(args[0]))
		app.queueJS(fmt.Sprintf(`window.__zynsCanvasClear(%s);`, idJSON))
		return nil
	})

	// 6. Canvas API: canvas_rect(id, x, y, w, h, color)
	builtinFuncs = append(builtinFuncs, func(args []interface{}) interface{} {
		if len(args) >= 6 {
			idJSON, _ := json.Marshal(formatValue(args[0]))
			colJSON, _ := json.Marshal(formatValue(args[5]))
			app.queueJS(fmt.Sprintf(`window.__zynsCanvasRect(%s, %v, %v, %v, %v, %s);`,
				idJSON, args[1], args[2], args[3], args[4], colJSON))
		}
		return nil
	})

	// 7. Canvas API: canvas_circle(id, cx, cy, r, color)
	builtinFuncs = append(builtinFuncs, func(args []interface{}) interface{} {
		if len(args) >= 5 {
			idJSON, _ := json.Marshal(formatValue(args[0]))
			colJSON, _ := json.Marshal(formatValue(args[4]))
			app.queueJS(fmt.Sprintf(`window.__zynsCanvasCircle(%s, %v, %v, %v, %s);`,
				idJSON, args[1], args[2], args[3], colJSON))
		}
		return nil
	})

	// 8. Canvas API: canvas_line(id, x1, y1, x2, y2, color)
	builtinFuncs = append(builtinFuncs, func(args []interface{}) interface{} {
		if len(args) >= 6 {
			idJSON, _ := json.Marshal(formatValue(args[0]))
			colJSON, _ := json.Marshal(formatValue(args[5]))
			app.queueJS(fmt.Sprintf(`window.__zynsCanvasLine(%s, %v, %v, %v, %v, %s);`,
				idJSON, args[1], args[2], args[3], args[4], colJSON))
		}
		return nil
	})

	// 9. Native File Dialogs & Window Controls
	builtinFuncs = append(builtinFuncs, func(args []interface{}) interface{} {
		return nativeOpenFileDialog()
	})
	builtinFuncs = append(builtinFuncs, func(args []interface{}) interface{} {
		return nativeSaveFileDialog()
	})
	builtinFuncs = append(builtinFuncs, func(args []interface{}) interface{} {
		if len(args) > 0 && app.platform != nil {
			app.platform.setTitle(formatValue(args[0]))
		}
		return nil
	})
	builtinFuncs = append(builtinFuncs, func(args []interface{}) interface{} {
		if len(args) >= 2 && app.platform != nil {
			if w, ok1 := args[0].(float64); ok1 {
				if h, ok2 := args[1].(float64); ok2 {
					app.platform.resize(int(w), int(h))
				}
			}
		}
		return nil
	})
	builtinFuncs = append(builtinFuncs, func(args []interface{}) interface{} {
		if app.platform != nil {
			app.platform.closeWin()
		}
		return nil
	})

	symTable := NewSymbolTable(nil)
	for i, name := range builtinNames {
		symTable.DefineBuiltin(i, name)
	}
	app.symTable = symTable

	processed := preprocessZynsUIScript(zynsCode)
	tokens := Tokenize(processed)
	stmts := NewParser(tokens).ParseProgram()
	comp := NewCompiler(symTable)
	comp.baseDir = app.baseDir
	mainFn := comp.Compile(stmts)

	app.vm = NewVM(mainFn, builtinFuncs, app.baseDir, symTable)
	app.vm.Run()
}

func (app *UIApp) buildFullHTML() string {
	bodyHTML := app.expandDynamicTags(app.rawTemplate)
	baseTag := ""
	if app.assetURL != "" {
		baseTag = `<base href="` + app.assetURL + `" />`
	}
	return `<!DOCTYPE html>
<html>
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width, initial-scale=1.0" />
` + baseTag + `
<style>
*, *::before, *::after { box-sizing: border-box; }
html, body {
	margin: 0;
	padding: 0;
	min-height: 100vh;
	background: #121216;
	color: #f5f5f5;
	font-family: "Segoe UI", system-ui, -apple-system, sans-serif;
	font-size: 15px;
	overflow-x: hidden;
	overflow-y: auto;
}
text { display: block; white-space: pre-line; }
scroll { display: block; overflow-y: auto; }
grid { display: grid; grid-auto-flow: column; gap: 16px; }
button {
	cursor: pointer;
	border: none;
	border-radius: 8px;
	padding: 10px 18px;
	font-family: inherit;
	font-size: 14px;
	background: #333333;
	color: #f5f5f5;
	transition: filter 0.15s ease, transform 0.08s ease;
}
button:hover { filter: brightness(1.12); }
button:active { transform: scale(0.99); }
input, textarea, select {
	font-family: inherit;
	font-size: 14px;
	background: #1c1c1c;
	color: #f5f5f5;
	border: 1px solid #3a3a3a;
	border-radius: 6px;
	padding: 9px 12px;
	outline: none;
}
input:focus, textarea:focus, select:focus { border-color: #10b981; }
progress {
	width: 100%;
	height: 12px;
	accent-color: #10b981;
	border-radius: 999px;
}
canvas { display: block; background: #121212; }
table { width: 100%; border-collapse: collapse; }
td, th { padding: 8px 12px; border: 1px solid #3a3a3a; text-align: left; }
modal {
	display: none;
	position: fixed;
	inset: 0;
	z-index: 9999;
	background: rgba(0, 0, 0, 0.72);
	align-items: center;
	justify-content: center;
	padding: 24px;
}
modal[data-visible="true"] {
	display: flex;
	flex-direction: column;
	gap: 14px;
	margin: auto;
}
modal > * { max-width: 440px; width: 100%; }
.zyns-modal-card {
	background: #22252e;
	border: 1px solid #32374a;
	border-radius: 14px;
	padding: 24px;
	width: 100%;
	max-width: 440px;
	display: flex;
	flex-direction: column;
	gap: 14px;
	box-shadow: 0 24px 60px rgba(0,0,0,0.55);
}
.zyns-check-wrap {
	display: inline-flex;
	align-items: center;
	gap: 8px;
	cursor: pointer;
	user-select: none;
	font-size: 13px;
}
.zyns-check-wrap input[type="checkbox"] {
	width: 16px;
	height: 16px;
	accent-color: #10b981;
	cursor: pointer;
}
.zyns-icon { display: inline-flex; align-items: center; justify-content: center; }
` + app.cssCode + `
</style>
</head>
<body>
<div id="zyns-root">` + bodyHTML + `</div>
<script>
(function() {
	window.__zynsCanvasLog = window.__zynsCanvasLog || {};

	function collectState() {
		const state = {};
		document.querySelectorAll('[id]').forEach(el => {
			if (el.id === 'zyns-root') return;
			const tag = el.tagName.toLowerCase();
			state[el.id] = {
				value: (el.value !== undefined) ? String(el.value) : '',
				text: el.textContent || '',
				checked: !!el.checked,
				visible: tag === 'modal' ? (el.dataset.visible === 'true') : (el.style.display !== 'none')
			};
		});
		return state;
	}

	function wrapModals() {
		document.querySelectorAll('modal').forEach(m => {
			if (!m.querySelector('.zyns-modal-card')) {
				const card = document.createElement('div');
				card.className = 'zyns-modal-card';
				while (m.firstChild) card.appendChild(m.firstChild);
				m.appendChild(card);
			}
			if (!m.dataset.visible) m.dataset.visible = 'false';
		});
	}

	function bindEvents() {
		wrapModals();
		document.querySelectorAll('[id]').forEach(el => {
			if (el.id === 'zyns-root' || el.dataset.zynsBound) return;
			el.dataset.zynsBound = '1';
			el.addEventListener('click', (e) => {
				if (el.tagName.toLowerCase() === 'modal' && e.target === el) return;
				window.__zyns_click(el.id, collectState());
			});
			el.addEventListener('input', () => window.__zyns_sync(collectState()));
			el.addEventListener('change', () => window.__zyns_sync(collectState()));
		});
	}

	window.__zynsSetProp = function(id, prop, val) {
		const el = document.getElementById(id);
		if (!el) return;
		const tag = el.tagName.toLowerCase();
		if (prop === 'text') {
			el.textContent = String(val);
		} else if (prop === 'html') {
			el.innerHTML = String(val);
		} else if (prop === 'value') {
			el.value = val;
		} else if (prop === 'checked') {
			el.checked = (val === true || val === 'True' || val === 'true');
		} else if (prop === 'visible') {
			const vis = (val === true || val === 'True' || val === 'true');
			if (tag === 'modal') {
				el.dataset.visible = vis ? 'true' : 'false';
			} else {
				el.style.display = vis ? '' : 'none';
			}
		} else {
			el.style[prop] = String(val);
		}
	};

	window.__zynsReplaceDOM = function(html, stateMap) {
		const root = document.getElementById('zyns-root');
		if (!root) return;
		root.innerHTML = html;
		if (stateMap) {
			Object.keys(stateMap).forEach(id => {
				const el = document.getElementById(id);
				const st = stateMap[id];
				if (!el || !st) return;
				const tag = el.tagName.toLowerCase();
				if (tag === 'input' || tag === 'textarea' || tag === 'select') {
					if (el.type === 'checkbox') el.checked = !!st.checked;
					else if (st.value !== undefined) el.value = st.value;
				} else if (tag === 'progress') {
					if (st.value !== undefined && st.value !== '') el.value = Number(st.value);
				} else if (tag === 'modal') {
					el.dataset.visible = st.visible ? 'true' : 'false';
				}
			});
		}
		bindEvents();
		replayAllCanvases();
	};

	function ensureCanvasSize(cv) {
		const w = cv.clientWidth || 380;
		const h = cv.clientHeight || 175;
		if (cv.width !== w || cv.height !== h) {
			cv.width = w;
			cv.height = h;
		}
	}

	function runCanvasCmd(cv, c) {
		ensureCanvasSize(cv);
		const ctx = cv.getContext('2d');
		if (c.t === 'rect') {
			ctx.fillStyle = c.col;
			ctx.fillRect(c.x, c.y, c.w, c.h);
		} else if (c.t === 'circle') {
			ctx.fillStyle = c.col;
			ctx.beginPath();
			ctx.arc(c.x, c.y, c.r, 0, Math.PI * 2);
			ctx.fill();
		} else if (c.t === 'line') {
			ctx.strokeStyle = c.col;
			ctx.lineWidth = 1.5;
			ctx.beginPath();
			ctx.moveTo(c.x, c.y);
			ctx.lineTo(c.x2, c.y2);
			ctx.stroke();
		}
	}

	function replayAllCanvases() {
		Object.keys(window.__zynsCanvasLog).forEach(id => {
			const cv = document.getElementById(id);
			if (!cv) return;
			ensureCanvasSize(cv);
			const ctx = cv.getContext('2d');
			ctx.clearRect(0, 0, cv.width, cv.height);
			window.__zynsCanvasLog[id].forEach(c => runCanvasCmd(cv, c));
		});
	}

	window.__zynsCanvasClear = function(id) {
		window.__zynsCanvasLog[id] = [];
		const cv = document.getElementById(id);
		if (cv) {
			ensureCanvasSize(cv);
			cv.getContext('2d').clearRect(0, 0, cv.width, cv.height);
		}
	};
	window.__zynsCanvasRect = function(id, x, y, w, h, col) {
		window.__zynsCanvasLog[id] = window.__zynsCanvasLog[id] || [];
		const c = { t: 'rect', x, y, w, h, col };
		window.__zynsCanvasLog[id].push(c);
		const cv = document.getElementById(id);
		if (cv) runCanvasCmd(cv, c);
	};
	window.__zynsCanvasCircle = function(id, x, y, r, col) {
		window.__zynsCanvasLog[id] = window.__zynsCanvasLog[id] || [];
		const c = { t: 'circle', x, y, r, col };
		window.__zynsCanvasLog[id].push(c);
		const cv = document.getElementById(id);
		if (cv) runCanvasCmd(cv, c);
	};
	window.__zynsCanvasLine = function(id, x, y, x2, y2, col) {
		window.__zynsCanvasLog[id] = window.__zynsCanvasLog[id] || [];
		const c = { t: 'line', x, y, x2, y2, col };
		window.__zynsCanvasLog[id].push(c);
		const cv = document.getElementById(id);
		if (cv) runCanvasCmd(cv, c);
	};

	window.addEventListener('DOMContentLoaded', () => {
		bindEvents();
		window.__zyns_ready(collectState());
	});
})();
</script>
</body>
</html>`
}
