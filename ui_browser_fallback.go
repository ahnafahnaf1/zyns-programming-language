package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"runtime"
	"strings"
	"sync"
)

type browserPlatform struct {
	mu      sync.Mutex
	pending []string
	htmlDoc string
}

func (p *browserPlatform) evalJS(js string) {
	p.mu.Lock()
	p.pending = append(p.pending, js)
	p.mu.Unlock()
}

func (p *browserPlatform) reloadHTML(html string) {
	p.mu.Lock()
	p.htmlDoc = html
	p.pending = append(p.pending, "window.location.reload();")
	p.mu.Unlock()
}

func (p *browserPlatform) setTitle(title string) {
	b, _ := json.Marshal(title)
	p.evalJS("document.title = " + string(b) + ";")
}

func (p *browserPlatform) resize(w, h int) {
	p.evalJS(fmt.Sprintf("window.resizeTo(%d, %d);", w, h))
}

func (p *browserPlatform) closeWin() {
	p.evalJS("window.close();")
}

func buildBrowserBridgeShim(token string) string {
	return `<script>
(function() {
	const ZYNS_TOKEN = ` + fmt.Sprintf("%q", token) + `;
	window.__zyns_click = function(id, state) {
		fetch('/__zyns_click', {
			method: 'POST',
			headers: {'Content-Type': 'application/json', 'X-Zyns-Token': ZYNS_TOKEN},
			body: JSON.stringify({id, state})
		}).then(r => r.text()).then(js => { if (js) eval(js); });
	};
	window.__zyns_sync = function(state) {
		fetch('/__zyns_sync', {
			method: 'POST',
			headers: {'Content-Type': 'application/json', 'X-Zyns-Token': ZYNS_TOKEN},
			body: JSON.stringify({state})
		});
	};
	window.__zyns_ready = function(state) {
		fetch('/__zyns_ready', {
			method: 'POST',
			headers: {'Content-Type': 'application/json', 'X-Zyns-Token': ZYNS_TOKEN},
			body: JSON.stringify({state})
		}).then(r => r.text()).then(js => { if (js) eval(js); });
	};
	setInterval(() => {
		fetch('/__zyns_poll', { headers: {'X-Zyns-Token': ZYNS_TOKEN} })
			.then(r => r.text()).then(js => { if (js) eval(js); });
	}, 150);
})();
</script>`
}

func (p *browserPlatform) drainJS() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.pending) == 0 {
		return ""
	}
	out := ""
	for _, s := range p.pending {
		out += s + "\n"
	}
	p.pending = nil
	return out
}

func runBrowserFallbackUI(uiFile string) {
	app := &UIApp{
		clickHandlers: make(map[string]*CompiledFunc),
		domState:      make(map[string]*NodeState),
		sessionToken:  generateSessionToken(),
	}
	bp := &browserPlatform{}
	app.platform = bp
	app.loadUIFile(uiFile)

	shim := buildBrowserBridgeShim(app.sessionToken)
	bp.htmlDoc = app.buildFullHTML() + shim

	if activeWatchMode {
		startProjectWatcher(app.baseDir, func() {
			app.reloadUI()
		})
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Printf("UIError: %v\n", err)
		return
	}
	origin := "http://" + ln.Addr().String()

	setCORS := func(w http.ResponseWriter) {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Vary", "Origin")
		w.Header().Set("Access-Control-Allow-Headers", "X-Zyns-Token, Content-Type")
	}
	requireToken := func(w http.ResponseWriter, r *http.Request) bool {
		setCORS(w)
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return false
		}
		if r.Header.Get("X-Zyns-Token") != app.sessionToken {
			http.Error(w, "403 Forbidden: missing or invalid X-Zyns-Token", http.StatusForbidden)
			return false
		}
		return true
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		setCORS(w)
		bp.mu.Lock()
		doc := bp.htmlDoc
		if !strings.Contains(doc, "ZYNS_TOKEN") {
			doc += shim
		}
		bp.mu.Unlock()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(doc))
	})
	mux.HandleFunc("/__zyns_ready", func(w http.ResponseWriter, r *http.Request) {
		if !requireToken(w, r) {
			return
		}
		var req struct {
			State map[string]*NodeState `json:"state"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		for k, st := range req.State {
			app.domState[k] = st
		}
		app.ready = true
		app.flushJS()
		_, _ = w.Write([]byte(bp.drainJS()))
	})
	mux.HandleFunc("/__zyns_sync", func(w http.ResponseWriter, r *http.Request) {
		if !requireToken(w, r) {
			return
		}
		var req struct {
			State map[string]*NodeState `json:"state"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		for k, st := range req.State {
			app.domState[k] = st
		}
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/__zyns_click", func(w http.ResponseWriter, r *http.Request) {
		if !requireToken(w, r) {
			return
		}
		var req struct {
			ID    string                `json:"id"`
			State map[string]*NodeState `json:"state"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		for k, st := range req.State {
			app.domState[k] = st
		}
		app.triggerClick(req.ID)
		_, _ = w.Write([]byte(bp.drainJS()))
	})
	mux.HandleFunc("/__zyns_poll", func(w http.ResponseWriter, r *http.Request) {
		if !requireToken(w, r) {
			return
		}
		_, _ = w.Write([]byte(bp.drainJS()))
	})

	fmt.Println("Zyns UI running in browser fallback at:", origin)
	switch runtime.GOOS {
	case "windows":
		_ = exec.Command("cmd", "/C", "start", "", origin).Start()
	case "darwin":
		_ = exec.Command("open", origin).Start()
	default:
		_ = exec.Command("xdg-open", origin).Start()
	}
	_ = http.Serve(ln, mux)
}
