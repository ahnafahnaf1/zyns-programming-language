package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
)

func checkZynsSource(code string) (int, string) {
	// Basic structural & indentation checks without calling os.Exit on Parser errors
	lines := strings.Split(strings.ReplaceAll(code, "\r\n", "\n"), "\n")
	paren := 0
	bracket := 0
	brace := 0
	for idx, l := range lines {
		inStr := byte(0)
		for i := 0; i < len(l); i++ {
			c := l[i]
			if inStr != 0 {
				if c == '\\' {
					i++
					continue
				}
				if c == inStr {
					inStr = 0
				}
				continue
			}
			if c == '"' || c == '\'' {
				inStr = c
			} else if c == '#' {
				break
			} else if c == '(' {
				paren++
			} else if c == ')' {
				paren--
			} else if c == '[' {
				bracket++
			} else if c == ']' {
				bracket--
			} else if c == '{' {
				brace++
			} else if c == '}' {
				brace--
			}
		}
		if inStr != 0 {
			return idx + 1, "Unterminated string literal"
		}
		if paren < 0 || bracket < 0 || brace < 0 {
			return idx + 1, "Unmatched closing bracket or parenthesis"
		}
	}
	if paren > 0 || bracket > 0 || brace > 0 {
		return len(lines), "Unclosed bracket or parenthesis"
	}
	return 0, ""
}

func cmdCheckSyntax(filename string) {
	b, err := os.ReadFile(filename)
	if err != nil {
		fmt.Printf("CheckError: %v\n", err)
		os.Exit(1)
	}
	src := string(b)
	if strings.HasSuffix(filename, ".ui.zyns") {
		zynsRe := regexp.MustCompile(`(?is)<zyns>(.*?)</zyns>`)
		var sb strings.Builder
		for _, m := range zynsRe.FindAllStringSubmatch(src, -1) {
			sb.WriteString(m[1] + "\n")
		}
		src = preprocessZynsUIScript(sb.String())
	}
	if line, msg := checkZynsSource(src); line > 0 {
		fmt.Printf("%s:%d: %s\n", filename, line, msg)
		os.Exit(1)
	}
	fmt.Printf("%s: OK\n", filename)
}

func runLSPServer() {
	reader := bufio.NewReader(os.Stdin)
	for {
		contentLen := 0
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimSpace(line)
			if line == "" {
				break
			}
			if strings.HasPrefix(strings.ToLower(line), "content-length:") {
				v := strings.TrimSpace(line[len("content-length:"):])
				contentLen, _ = strconv.Atoi(v)
			}
		}
		if contentLen <= 0 {
			continue
		}
		buf := make([]byte, contentLen)
		if _, err := io.ReadFull(reader, buf); err != nil {
			return
		}
		var req map[string]interface{}
		if err := json.Unmarshal(buf, &req); err != nil {
			continue
		}
		method, _ := req["method"].(string)
		id := req["id"]

		switch method {
		case "initialize":
			sendLSPResponse(id, map[string]interface{}{
				"capabilities": map[string]interface{}{
					"textDocumentSync": 1,
					"completionProvider": map[string]interface{}{
						"triggerCharacters": []string{".", "#"},
					},
				},
			})
		case "shutdown":
			sendLSPResponse(id, nil)
		case "exit":
			return
		case "textDocument/completion":
			_, builtinNames := createBuiltins()
			var items []map[string]interface{}
			for _, name := range builtinNames {
				items = append(items, map[string]interface{}{"label": name, "kind": 3})
			}
			for kw := range keywords {
				items = append(items, map[string]interface{}{"label": kw, "kind": 14})
			}
			sendLSPResponse(id, items)
		case "textDocument/didOpen", "textDocument/didChange":
			params, _ := req["params"].(map[string]interface{})
			td, _ := params["textDocument"].(map[string]interface{})
			uri, _ := td["uri"].(string)
			text, _ := td["text"].(string)
			if text == "" {
				if changes, ok := params["contentChanges"].([]interface{}); ok && len(changes) > 0 {
					if c0, ok := changes[0].(map[string]interface{}); ok {
						text, _ = c0["text"].(string)
					}
				}
			}
			var diags []map[string]interface{}
			if line, msg := checkZynsSource(text); line > 0 {
				diags = append(diags, map[string]interface{}{
					"range": map[string]interface{}{
						"start": map[string]int{"line": line - 1, "character": 0},
						"end":   map[string]int{"line": line - 1, "character": 80},
					},
					"severity": 1,
					"message":  msg,
				})
			}
			sendLSPNotification("textDocument/publishDiagnostics", map[string]interface{}{
				"uri":         uri,
				"diagnostics": diags,
			})
		}
	}
}

func sendLSPResponse(id interface{}, result interface{}) {
	payload, _ := json.Marshal(map[string]interface{}{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  result,
	})
	fmt.Printf("Content-Length: %d\r\n\r\n%s", len(payload), payload)
}

func sendLSPNotification(method string, params interface{}) {
	payload, _ := json.Marshal(map[string]interface{}{
		"jsonrpc": "2.0",
		"method":  method,
		"params":  params,
	})
	fmt.Printf("Content-Length: %d\r\n\r\n%s", len(payload), payload)
}
