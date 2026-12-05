package main

import (
	"bufio"
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/crypto/bcrypt"
	_ "modernc.org/sqlite"
)

// ==========================================
// 1. LEXER (Tokens & Python Indentation)
// ==========================================

type TokenType string

const (
	ILLEGAL TokenType = "ILLEGAL"
	EOF     TokenType = "EOF"
	NEWLINE TokenType = "NEWLINE"
	INDENT  TokenType = "INDENT"
	DEDENT  TokenType = "DEDENT"

	IDENT   TokenType = "IDENT"
	NUMBER  TokenType = "NUMBER"
	STRING  TokenType = "STRING"
	FSTRING TokenType = "FSTRING"

	ASSIGN   TokenType = "="
	PLUS     TokenType = "+"
	MINUS    TokenType = "-"
	ASTERISK TokenType = "*"
	SLASH    TokenType = "/"
	MOD      TokenType = "%"
	COLON    TokenType = ":"
	COMMA    TokenType = ","
	DOT      TokenType = "."

	EQ     TokenType = "=="
	NOT_EQ TokenType = "!="
	LT     TokenType = "<"
	GT     TokenType = ">"
	LTE    TokenType = "<="
	GTE    TokenType = ">="

	LPAREN   TokenType = "("
	RPAREN   TokenType = ")"
	LBRACKET TokenType = "["
	RBRACKET TokenType = "]"
	LBRACE   TokenType = "{"
	RBRACE   TokenType = "}"

	IF       TokenType = "IF"
	ELIF     TokenType = "ELIF"
	ELSE     TokenType = "ELSE"
	WHILE    TokenType = "WHILE"
	FOR      TokenType = "FOR"
	IN       TokenType = "IN"
	BREAK    TokenType = "BREAK"
	CONTINUE TokenType = "CONTINUE"
	DEF      TokenType = "DEF"
	RETURN   TokenType = "RETURN"
	CLASS    TokenType = "CLASS"
	IMPORT   TokenType = "IMPORT"
	AND      TokenType = "AND"
	OR       TokenType = "OR"
	NOT      TokenType = "NOT"
	TRUE     TokenType = "TRUE"
	FALSE    TokenType = "FALSE"
	NONE     TokenType = "NONE"
	TRY      TokenType = "TRY"
	EXCEPT   TokenType = "EXCEPT"
	RAISE    TokenType = "RAISE"
	LAMBDA   TokenType = "LAMBDA"
)

type Token struct {
	Type    TokenType
	Literal string
	Line    int
}

var keywords = map[string]TokenType{
	"if":       IF,
	"elif":     ELIF,
	"else":     ELSE,
	"while":    WHILE,
	"for":      FOR,
	"in":       IN,
	"break":    BREAK,
	"continue": CONTINUE,
	"def":      DEF,
	"return":   RETURN,
	"class":    CLASS,
	"import":   IMPORT,
	"and":      AND,
	"or":       OR,
	"not":      NOT,
	"True":     TRUE,
	"False":    FALSE,
	"None":     NONE,
	"try":      TRY,
	"except":   EXCEPT,
	"raise":    RAISE,
	"lambda":   LAMBDA,
}

func Tokenize(input string) []Token {
	var tokens []Token
	lines := strings.Split(strings.ReplaceAll(input, "\r\n", "\n"), "\n")
	indentStack := []int{0}
	bracketDepth := 0

	for lineIdx, rawLine := range lines {
		lineNum := lineIdx + 1
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}

		if bracketDepth == 0 {
			indent := 0
			for _, ch := range rawLine {
				if ch == ' ' {
					indent++
				} else if ch == '\t' {
					indent += 4
				} else {
					break
				}
			}

			currentIndent := indentStack[len(indentStack)-1]
			if indent > currentIndent {
				indentStack = append(indentStack, indent)
				tokens = append(tokens, Token{Type: INDENT, Literal: "INDENT", Line: lineNum})
			} else {
				for indent < indentStack[len(indentStack)-1] {
					indentStack = indentStack[:len(indentStack)-1]
					tokens = append(tokens, Token{Type: DEDENT, Literal: "DEDENT", Line: lineNum})
				}
				if indent != indentStack[len(indentStack)-1] {
					fmt.Printf("IndentationError (line %d): unindent does not match any outer level\n", lineNum)
					os.Exit(1)
				}
			}
		}

		lineTokens, delta := tokenizeLine(trimmed, lineNum)
		bracketDepth += delta
		tokens = append(tokens, lineTokens...)
		if bracketDepth == 0 {
			tokens = append(tokens, Token{Type: NEWLINE, Literal: "\\n", Line: lineNum})
		}
	}

	for len(indentStack) > 1 {
		indentStack = indentStack[:len(indentStack)-1]
		tokens = append(tokens, Token{Type: DEDENT, Literal: "DEDENT", Line: len(lines)})
	}

	tokens = append(tokens, Token{Type: EOF, Literal: "", Line: len(lines)})
	return tokens
}

func tokenizeLine(line string, lineNum int) ([]Token, int) {
	var tokens []Token
	delta := 0
	i := 0
	for i < len(line) {
		ch := line[i]

		if ch == ' ' || ch == '\t' {
			i++
			continue
		}
		if ch == '#' {
			break
		}

		switch ch {
		case '=':
			if i+1 < len(line) && line[i+1] == '=' {
				tokens = append(tokens, Token{Type: EQ, Literal: "==", Line: lineNum})
				i += 2
			} else {
				tokens = append(tokens, Token{Type: ASSIGN, Literal: "=", Line: lineNum})
				i++
			}
		case '!':
			if i+1 < len(line) && line[i+1] == '=' {
				tokens = append(tokens, Token{Type: NOT_EQ, Literal: "!=", Line: lineNum})
				i += 2
			} else {
				tokens = append(tokens, Token{Type: ILLEGAL, Literal: "!", Line: lineNum})
				i++
			}
		case '<':
			if i+1 < len(line) && line[i+1] == '=' {
				tokens = append(tokens, Token{Type: LTE, Literal: "<=", Line: lineNum})
				i += 2
			} else {
				tokens = append(tokens, Token{Type: LT, Literal: "<", Line: lineNum})
				i++
			}
		case '>':
			if i+1 < len(line) && line[i+1] == '=' {
				tokens = append(tokens, Token{Type: GTE, Literal: ">=", Line: lineNum})
				i += 2
			} else {
				tokens = append(tokens, Token{Type: GT, Literal: ">", Line: lineNum})
				i++
			}
		case '+':
			tokens = append(tokens, Token{Type: PLUS, Literal: "+", Line: lineNum})
			i++
		case '-':
			tokens = append(tokens, Token{Type: MINUS, Literal: "-", Line: lineNum})
			i++
		case '*':
			tokens = append(tokens, Token{Type: ASTERISK, Literal: "*", Line: lineNum})
			i++
		case '/':
			tokens = append(tokens, Token{Type: SLASH, Literal: "/", Line: lineNum})
			i++
		case '%':
			tokens = append(tokens, Token{Type: MOD, Literal: "%", Line: lineNum})
			i++
		case ':':
			tokens = append(tokens, Token{Type: COLON, Literal: ":", Line: lineNum})
			i++
		case ',':
			tokens = append(tokens, Token{Type: COMMA, Literal: ",", Line: lineNum})
			i++
		case '.':
			tokens = append(tokens, Token{Type: DOT, Literal: ".", Line: lineNum})
			i++
		case '(':
			tokens = append(tokens, Token{Type: LPAREN, Literal: "(", Line: lineNum})
			delta++
			i++
		case ')':
			tokens = append(tokens, Token{Type: RPAREN, Literal: ")", Line: lineNum})
			delta--
			i++
		case '[':
			tokens = append(tokens, Token{Type: LBRACKET, Literal: "[", Line: lineNum})
			delta++
			i++
		case ']':
			tokens = append(tokens, Token{Type: RBRACKET, Literal: "]", Line: lineNum})
			delta--
			i++
		case '{':
			tokens = append(tokens, Token{Type: LBRACE, Literal: "{", Line: lineNum})
			delta++
			i++
		case '}':
			tokens = append(tokens, Token{Type: RBRACE, Literal: "}", Line: lineNum})
			delta--
			i++
		case '"', '\'':
			quote := ch
			i++
			var sb strings.Builder
			for i < len(line) && line[i] != quote {
				if line[i] == '\\' && i+1 < len(line) {
					i++
					switch line[i] {
					case 'n':
						sb.WriteByte('\n')
					case 't':
						sb.WriteByte('\t')
					case '"':
						sb.WriteByte('"')
					case '\'':
						sb.WriteByte('\'')
					case '\\':
						sb.WriteByte('\\')
					default:
						sb.WriteByte(line[i])
					}
				} else {
					sb.WriteByte(line[i])
				}
				i++
			}
			tokens = append(tokens, Token{Type: STRING, Literal: sb.String(), Line: lineNum})
			i++
		default:
			if (ch == 'f' || ch == 'F') && i+1 < len(line) && (line[i+1] == '"' || line[i+1] == '\'') {
				i++
				quote := line[i]
				i++
				var sb strings.Builder
				for i < len(line) && line[i] != quote {
					if line[i] == '\\' && i+1 < len(line) {
						i++
						switch line[i] {
						case 'n':
							sb.WriteByte('\n')
						case 't':
							sb.WriteByte('\t')
						default:
							sb.WriteByte(line[i])
						}
					} else {
						sb.WriteByte(line[i])
					}
					i++
				}
				tokens = append(tokens, Token{Type: FSTRING, Literal: sb.String(), Line: lineNum})
				i++
			} else if unicode.IsLetter(rune(ch)) || ch == '_' {
				start := i
				for i < len(line) && (unicode.IsLetter(rune(line[i])) || unicode.IsDigit(rune(line[i])) || line[i] == '_') {
					i++
				}
				word := line[start:i]
				if kw, ok := keywords[word]; ok {
					tokens = append(tokens, Token{Type: kw, Literal: word, Line: lineNum})
				} else {
					tokens = append(tokens, Token{Type: IDENT, Literal: word, Line: lineNum})
				}
			} else if unicode.IsDigit(rune(ch)) {
				start := i
				for i < len(line) && (unicode.IsDigit(rune(line[i])) || line[i] == '.') {
					i++
				}
				tokens = append(tokens, Token{Type: NUMBER, Literal: line[start:i], Line: lineNum})
			} else {
				tokens = append(tokens, Token{Type: ILLEGAL, Literal: string(ch), Line: lineNum})
				i++
			}
		}
	}
	return tokens, delta
}

// ==========================================
// 2. AST NODES & PARSER
// ==========================================

type Node interface{}
type Stmt interface{ Node }
type Expr interface{ Node }

type ExprStmt struct{ Expression Expr }
type AssignStmt struct {
	Target Expr
	Value  Expr
}
type IfBranch struct {
	Cond Expr
	Body []Stmt
}
type IfStmt struct {
	Branches []IfBranch
	ElseBody []Stmt
}
type WhileStmt struct {
	Cond Expr
	Body []Stmt
}
type ForStmt struct {
	VarName  string
	Iterable Expr
	Body     []Stmt
}
type BreakStmt struct{}
type ContinueStmt struct{}
type ReturnStmt struct{ Value Expr }
type DefStmt struct {
	Name   string
	Params []string
	Body   []Stmt
}
type ClassStmt struct {
	Name    string
	Methods []*DefStmt
}
type ImportStmt struct{ Path string }
type TryStmt struct {
	TryBody    []Stmt
	ErrVar     string
	ExceptBody []Stmt
}
type RaiseStmt struct{ Value Expr }
type LineStmt struct {
	Line  int
	Inner Stmt
}

type NumberExpr struct{ Value float64 }
type StringExpr struct{ Value string }
type BoolExpr struct{ Value bool }
type NoneExpr struct{}
type IdentExpr struct{ Name string }
type ListExpr struct{ Elements []Expr }
type DictEntry struct {
	Key   Expr
	Value Expr
}
type DictExpr struct{ Entries []DictEntry }
type UnaryExpr struct {
	Op    TokenType
	Right Expr
}
type BinaryExpr struct {
	Left  Expr
	Op    TokenType
	Right Expr
}
type CallExpr struct {
	Callee Expr
	Args   []Expr
}
type IndexExpr struct {
	Left  Expr
	Index Expr
}
type AttrExpr struct {
	Left Expr
	Attr string
}
type LambdaExpr struct {
	Params []string
	Body   Expr
}

type Parser struct {
	tokens []Token
	pos    int
}

func NewParser(tokens []Token) *Parser {
	return &Parser{tokens: tokens, pos: 0}
}

func (p *Parser) cur() Token {
	if p.pos >= len(p.tokens) {
		return Token{Type: EOF}
	}
	return p.tokens[p.pos]
}

func (p *Parser) eat(t TokenType) Token {
	tok := p.cur()
	if tok.Type != t {
		fmt.Printf("SyntaxError (line %d): Expected %s, got %s ('%s')\n", tok.Line, t, tok.Type, tok.Literal)
		os.Exit(1)
	}
	p.pos++
	return tok
}

func (p *Parser) skipNewlines() {
	for p.cur().Type == NEWLINE {
		p.pos++
	}
}

func (p *Parser) ParseProgram() []Stmt {
	var stmts []Stmt
	p.skipNewlines()
	for p.cur().Type != EOF {
		stmts = append(stmts, p.parseStmt())
		p.skipNewlines()
	}
	return stmts
}

func (p *Parser) parseBlock() []Stmt {
	p.eat(INDENT)
	var stmts []Stmt
	for p.cur().Type != DEDENT && p.cur().Type != EOF {
		p.skipNewlines()
		if p.cur().Type == DEDENT || p.cur().Type == EOF {
			break
		}
		stmts = append(stmts, p.parseStmt())
		p.skipNewlines()
	}
	if p.cur().Type == DEDENT {
		p.eat(DEDENT)
	}
	return stmts
}

func (p *Parser) parseStmt() Stmt {
	line := p.cur().Line
	var inner Stmt
	switch p.cur().Type {
	case IF:
		inner = p.parseIf()
	case WHILE:
		p.eat(WHILE)
		cond := p.parseExpr()
		p.eat(COLON)
		p.eat(NEWLINE)
		inner = &WhileStmt{Cond: cond, Body: p.parseBlock()}
	case FOR:
		p.eat(FOR)
		varName := p.eat(IDENT).Literal
		p.eat(IN)
		iter := p.parseExpr()
		p.eat(COLON)
		p.eat(NEWLINE)
		inner = &ForStmt{VarName: varName, Iterable: iter, Body: p.parseBlock()}
	case DEF:
		inner = p.parseDef()
	case CLASS:
		inner = p.parseClass()
	case RETURN:
		p.eat(RETURN)
		if p.cur().Type == NEWLINE || p.cur().Type == EOF {
			inner = &ReturnStmt{Value: &NoneExpr{}}
		} else {
			inner = &ReturnStmt{Value: p.parseExpr()}
		}
	case BREAK:
		p.eat(BREAK)
		inner = &BreakStmt{}
	case CONTINUE:
		p.eat(CONTINUE)
		inner = &ContinueStmt{}
	case IMPORT:
		p.eat(IMPORT)
		path := p.eat(STRING).Literal
		inner = &ImportStmt{Path: path}
	case TRY:
		inner = p.parseTry()
	case RAISE:
		p.eat(RAISE)
		inner = &RaiseStmt{Value: p.parseExpr()}
	default:
		expr := p.parseExpr()
		if p.cur().Type == ASSIGN {
			p.eat(ASSIGN)
			val := p.parseExpr()
			inner = &AssignStmt{Target: expr, Value: val}
		} else {
			inner = &ExprStmt{Expression: expr}
		}
	}
	return &LineStmt{Line: line, Inner: inner}
}

func (p *Parser) parseIf() Stmt {
	var branches []IfBranch
	p.eat(IF)
	cond := p.parseExpr()
	p.eat(COLON)
	p.eat(NEWLINE)
	branches = append(branches, IfBranch{Cond: cond, Body: p.parseBlock()})
	p.skipNewlines()

	for p.cur().Type == ELIF {
		p.eat(ELIF)
		eCond := p.parseExpr()
		p.eat(COLON)
		p.eat(NEWLINE)
		branches = append(branches, IfBranch{Cond: eCond, Body: p.parseBlock()})
		p.skipNewlines()
	}

	var elseBody []Stmt
	if p.cur().Type == ELSE {
		p.eat(ELSE)
		p.eat(COLON)
		p.eat(NEWLINE)
		elseBody = p.parseBlock()
	}
	return &IfStmt{Branches: branches, ElseBody: elseBody}
}

func (p *Parser) parseTry() Stmt {
	p.eat(TRY)
	p.eat(COLON)
	p.eat(NEWLINE)
	tryBody := p.parseBlock()
	p.skipNewlines()

	p.eat(EXCEPT)
	errVar := ""
	if p.cur().Type == IDENT {
		errVar = p.eat(IDENT).Literal
	}
	p.eat(COLON)
	p.eat(NEWLINE)
	exceptBody := p.parseBlock()
	return &TryStmt{TryBody: tryBody, ErrVar: errVar, ExceptBody: exceptBody}
}

func (p *Parser) parseDef() *DefStmt {
	p.eat(DEF)
	name := p.eat(IDENT).Literal
	p.eat(LPAREN)
	var params []string
	for p.cur().Type != RPAREN {
		params = append(params, p.eat(IDENT).Literal)
		if p.cur().Type == COMMA {
			p.eat(COMMA)
		}
	}
	p.eat(RPAREN)
	p.eat(COLON)
	p.eat(NEWLINE)
	body := p.parseBlock()
	return &DefStmt{Name: name, Params: params, Body: body}
}

func (p *Parser) parseClass() Stmt {
	p.eat(CLASS)
	name := p.eat(IDENT).Literal
	p.eat(COLON)
	p.eat(NEWLINE)
	p.eat(INDENT)
	var methods []*DefStmt
	for p.cur().Type != DEDENT && p.cur().Type != EOF {
		p.skipNewlines()
		if p.cur().Type == DEDENT {
			break
		}
		methods = append(methods, p.parseDef())
		p.skipNewlines()
	}
	if p.cur().Type == DEDENT {
		p.eat(DEDENT)
	}
	return &ClassStmt{Name: name, Methods: methods}
}

func (p *Parser) parseExpr() Expr { return p.parseOr() }

func (p *Parser) parseOr() Expr {
	left := p.parseAnd()
	for p.cur().Type == OR {
		p.eat(OR)
		left = &BinaryExpr{Left: left, Op: OR, Right: p.parseAnd()}
	}
	return left
}

func (p *Parser) parseAnd() Expr {
	left := p.parseNot()
	for p.cur().Type == AND {
		p.eat(AND)
		left = &BinaryExpr{Left: left, Op: AND, Right: p.parseNot()}
	}
	return left
}

func (p *Parser) parseNot() Expr {
	if p.cur().Type == NOT {
		p.eat(NOT)
		return &UnaryExpr{Op: NOT, Right: p.parseNot()}
	}
	return p.parseComparison()
}

func (p *Parser) parseComparison() Expr {
	left := p.parseAddSub()
	for p.cur().Type == EQ || p.cur().Type == NOT_EQ ||
		p.cur().Type == LT || p.cur().Type == GT ||
		p.cur().Type == LTE || p.cur().Type == GTE {
		op := p.cur().Type
		p.pos++
		left = &BinaryExpr{Left: left, Op: op, Right: p.parseAddSub()}
	}
	return left
}

func (p *Parser) parseAddSub() Expr {
	left := p.parseMulDiv()
	for p.cur().Type == PLUS || p.cur().Type == MINUS {
		op := p.cur().Type
		p.pos++
		left = &BinaryExpr{Left: left, Op: op, Right: p.parseMulDiv()}
	}
	return left
}

func (p *Parser) parseMulDiv() Expr {
	left := p.parseUnary()
	for p.cur().Type == ASTERISK || p.cur().Type == SLASH || p.cur().Type == MOD {
		op := p.cur().Type
		p.pos++
		left = &BinaryExpr{Left: left, Op: op, Right: p.parseUnary()}
	}
	return left
}

func (p *Parser) parseUnary() Expr {
	if p.cur().Type == MINUS {
		p.eat(MINUS)
		return &UnaryExpr{Op: MINUS, Right: p.parseUnary()}
	}
	return p.parsePostfix()
}

func (p *Parser) parsePostfix() Expr {
	expr := p.parsePrimary()
	for {
		if p.cur().Type == LPAREN {
			p.eat(LPAREN)
			var args []Expr
			for p.cur().Type != RPAREN {
				args = append(args, p.parseExpr())
				if p.cur().Type == COMMA {
					p.eat(COMMA)
				}
			}
			p.eat(RPAREN)
			expr = &CallExpr{Callee: expr, Args: args}
		} else if p.cur().Type == LBRACKET {
			p.eat(LBRACKET)
			idx := p.parseExpr()
			p.eat(RBRACKET)
			expr = &IndexExpr{Left: expr, Index: idx}
		} else if p.cur().Type == DOT {
			p.eat(DOT)
			attr := p.eat(IDENT).Literal
			expr = &AttrExpr{Left: expr, Attr: attr}
		} else {
			break
		}
	}
	return expr
}

func (p *Parser) parsePrimary() Expr {
	tok := p.cur()
	switch tok.Type {
	case NUMBER:
		p.pos++
		v, _ := strconv.ParseFloat(tok.Literal, 64)
		return &NumberExpr{Value: v}
	case STRING:
		p.pos++
		return &StringExpr{Value: tok.Literal}
	case FSTRING:
		p.pos++
		return parseFString(tok.Literal)
	case LAMBDA:
		p.pos++
		var params []string
		for p.cur().Type != COLON && p.cur().Type != EOF {
			params = append(params, p.eat(IDENT).Literal)
			if p.cur().Type == COMMA {
				p.eat(COMMA)
			}
		}
		p.eat(COLON)
		body := p.parseExpr()
		return &LambdaExpr{Params: params, Body: body}
	case TRUE:
		p.pos++
		return &BoolExpr{Value: true}
	case FALSE:
		p.pos++
		return &BoolExpr{Value: false}
	case NONE:
		p.pos++
		return &NoneExpr{}
	case IDENT:
		p.pos++
		return &IdentExpr{Name: tok.Literal}
	case LPAREN:
		p.eat(LPAREN)
		e := p.parseExpr()
		p.eat(RPAREN)
		return e
	case LBRACKET:
		p.eat(LBRACKET)
		var elems []Expr
		for p.cur().Type != RBRACKET {
			elems = append(elems, p.parseExpr())
			if p.cur().Type == COMMA {
				p.eat(COMMA)
			}
		}
		p.eat(RBRACKET)
		return &ListExpr{Elements: elems}
	case LBRACE:
		p.eat(LBRACE)
		var entries []DictEntry
		for p.cur().Type != RBRACE {
			k := p.parseExpr()
			p.eat(COLON)
			v := p.parseExpr()
			entries = append(entries, DictEntry{Key: k, Value: v})
			if p.cur().Type == COMMA {
				p.eat(COMMA)
			}
		}
		p.eat(RBRACE)
		return &DictExpr{Entries: entries}
	}
	fmt.Printf("SyntaxError (line %d): Unexpected token '%s'\n", tok.Line, tok.Literal)
	os.Exit(1)
	return nil
}

func parseFString(raw string) Expr {
	var parts []Expr
	i := 0
	n := len(raw)
	var lit strings.Builder
	flushLit := func() {
		if lit.Len() > 0 {
			parts = append(parts, &StringExpr{Value: lit.String()})
			lit.Reset()
		}
	}
	for i < n {
		if raw[i] == '{' {
			if i+1 < n && raw[i+1] == '{' {
				lit.WriteByte('{')
				i += 2
				continue
			}
			flushLit()
			end := strings.IndexByte(raw[i+1:], '}')
			if end < 0 {
				lit.WriteString(raw[i:])
				break
			}
			exprSrc := raw[i+1 : i+1+end]
			toks := Tokenize(exprSrc)
			subParser := NewParser(toks)
			expr := subParser.parseExpr()
			parts = append(parts, &CallExpr{Callee: &IdentExpr{Name: "str"}, Args: []Expr{expr}})
			i = i + 1 + end + 1
			continue
		}
		lit.WriteByte(raw[i])
		i++
	}
	flushLit()
	if len(parts) == 0 {
		return &StringExpr{Value: ""}
	}
	res := parts[0]
	for _, p := range parts[1:] {
		res = &BinaryExpr{Op: PLUS, Left: res, Right: p}
	}
	return res
}

// ==========================================
// 3. BYTECODE OPCODES & STRUCTURES
// ==========================================

type Opcode byte

const (
	OP_CONST Opcode = iota
	OP_POP
	OP_TRUE
	OP_FALSE
	OP_NONE

	OP_ADD
	OP_SUB
	OP_MUL
	OP_DIV
	OP_MOD
	OP_NEG
	OP_NOT

	OP_EQ
	OP_NOT_EQ
	OP_LT
	OP_GT
	OP_LTE
	OP_GTE

	OP_GET_GLOBAL
	OP_SET_GLOBAL
	OP_GET_LOCAL
	OP_SET_LOCAL
	OP_GET_BUILTIN

	OP_JUMP
	OP_JUMP_IF_FALSE
	OP_JUMP_IF_TRUE

	OP_CALL
	OP_RETURN

	OP_BUILD_LIST
	OP_BUILD_DICT
	OP_GET_INDEX
	OP_SET_INDEX
	OP_GET_ATTR
	OP_SET_ATTR

	OP_BUILD_CLASS
	OP_IMPORT
	OP_PUSH_TRY
	OP_POP_TRY
	OP_RAISE
	OP_LINE
)

type CompiledFunc struct {
	Name         string
	NumParams    int
	NumLocals    int
	Instructions []byte
	Constants    []interface{}
}

type ZynsList struct{ Items []interface{} }
type ZynsDict struct{ Map map[string]interface{} }
type ZynsClass struct {
	Name    string
	Methods map[string]*CompiledFunc
}
type ZynsInstance struct {
	Class  *ZynsClass
	Fields map[string]interface{}
}
type BoundMethod struct {
	Instance *ZynsInstance
	Method   *CompiledFunc
}
type BuiltinFunc func(args []interface{}) interface{}

// ==========================================
// 4. BYTECODE COMPILER (AST -> Bytecode)
// ==========================================

type SymbolScope string

const (
	GlobalScope  SymbolScope = "GLOBAL"
	LocalScope   SymbolScope = "LOCAL"
	BuiltinScope SymbolScope = "BUILTIN"
)

type Symbol struct {
	Name  string
	Scope SymbolScope
	Index int
}

type SymbolTable struct {
	Outer          *SymbolTable
	store          map[string]Symbol
	numDefinitions int
}

func NewSymbolTable(outer *SymbolTable) *SymbolTable {
	return &SymbolTable{Outer: outer, store: make(map[string]Symbol)}
}

func (s *SymbolTable) Define(name string) Symbol {
	if sym, ok := s.store[name]; ok {
		return sym
	}
	sym := Symbol{Name: name, Index: s.numDefinitions}
	if s.Outer == nil {
		sym.Scope = GlobalScope
	} else {
		sym.Scope = LocalScope
	}
	s.store[name] = sym
	s.numDefinitions++
	return sym
}

func (s *SymbolTable) DefineBuiltin(index int, name string) Symbol {
	sym := Symbol{Name: name, Index: index, Scope: BuiltinScope}
	s.store[name] = sym
	return sym
}

func (s *SymbolTable) Resolve(name string) (Symbol, bool) {
	obj, ok := s.store[name]
	if !ok && s.Outer != nil {
		obj, ok = s.Outer.Resolve(name)
		return obj, ok
	}
	return obj, ok
}

type LoopContext struct {
	breakPos    []int
	continuePos int
}

type Compiler struct {
	constants   []interface{}
	symbolTable *SymbolTable
	baseDir     string
	imported    map[string]bool
	scopes      []CompilationScope
	scopeIndex  int
	loops       []LoopContext
}

type CompilationScope struct {
	instructions []byte
}

func NewCompiler(symTable *SymbolTable) *Compiler {
	mainScope := CompilationScope{instructions: []byte{}}
	return &Compiler{
		constants:   []interface{}{},
		symbolTable: symTable,
		scopes:      []CompilationScope{mainScope},
		scopeIndex:  0,
	}
}

func (c *Compiler) curInstructions() []byte {
	return c.scopes[c.scopeIndex].instructions
}

func (c *Compiler) emit(op Opcode, operands ...int) int {
	pos := len(c.curInstructions())
	c.scopes[c.scopeIndex].instructions = append(c.scopes[c.scopeIndex].instructions, byte(op))
	for _, o := range operands {
		buf := make([]byte, 2)
		binary.BigEndian.PutUint16(buf, uint16(o))
		c.scopes[c.scopeIndex].instructions = append(c.scopes[c.scopeIndex].instructions, buf...)
	}
	return pos
}

func (c *Compiler) changeOperand(opPos int, operand int) {
	binary.BigEndian.PutUint16(c.scopes[c.scopeIndex].instructions[opPos+1:], uint16(operand))
}

func (c *Compiler) addConstant(obj interface{}) int {
	c.constants = append(c.constants, obj)
	return len(c.constants) - 1
}

func (c *Compiler) Compile(stmts []Stmt) *CompiledFunc {
	for _, s := range stmts {
		c.compileStmt(s)
	}
	c.emit(OP_NONE)
	c.emit(OP_RETURN)
	return &CompiledFunc{
		Name:         "__main__",
		NumLocals:    c.symbolTable.numDefinitions,
		Instructions: c.curInstructions(),
		Constants:    c.constants,
	}
}

func (c *Compiler) compileStmt(stmt Stmt) {
	switch s := stmt.(type) {
	case *LineStmt:
		c.emit(OP_LINE, s.Line)
		c.compileStmt(s.Inner)
	case *ExprStmt:
		c.compileExpr(s.Expression)
		c.emit(OP_POP)

	case *AssignStmt:
		switch t := s.Target.(type) {
		case *IdentExpr:
			c.compileExpr(s.Value)
			sym, ok := c.symbolTable.Resolve(t.Name)
			if !ok || sym.Scope == BuiltinScope {
				sym = c.symbolTable.Define(t.Name)
			}
			if sym.Scope == GlobalScope {
				c.emit(OP_SET_GLOBAL, sym.Index)
			} else {
				c.emit(OP_SET_LOCAL, sym.Index)
			}
		case *IndexExpr:
			c.compileExpr(t.Left)
			c.compileExpr(t.Index)
			c.compileExpr(s.Value)
			c.emit(OP_SET_INDEX)
		case *AttrExpr:
			c.compileExpr(t.Left)
			c.compileExpr(s.Value)
			nameIdx := c.addConstant(t.Attr)
			c.emit(OP_SET_ATTR, nameIdx)
		}

	case *IfStmt:
		var endJumps []int
		for _, br := range s.Branches {
			c.compileExpr(br.Cond)
			jumpIfFalsePos := c.emit(OP_JUMP_IF_FALSE, 9999)
			for _, st := range br.Body {
				c.compileStmt(st)
			}
			endJumpPos := c.emit(OP_JUMP, 9999)
			endJumps = append(endJumps, endJumpPos)
			c.changeOperand(jumpIfFalsePos, len(c.curInstructions()))
		}
		if s.ElseBody != nil {
			for _, st := range s.ElseBody {
				c.compileStmt(st)
			}
		}
		endPos := len(c.curInstructions())
		for _, pos := range endJumps {
			c.changeOperand(pos, endPos)
		}

	case *WhileStmt:
		loopStart := len(c.curInstructions())
		c.loops = append(c.loops, LoopContext{continuePos: loopStart})

		c.compileExpr(s.Cond)
		exitJump := c.emit(OP_JUMP_IF_FALSE, 9999)

		for _, st := range s.Body {
			c.compileStmt(st)
		}
		c.emit(OP_JUMP, loopStart)

		afterLoop := len(c.curInstructions())
		c.changeOperand(exitJump, afterLoop)

		curLoop := c.loops[len(c.loops)-1]
		for _, bp := range curLoop.breakPos {
			c.changeOperand(bp, afterLoop)
		}
		c.loops = c.loops[:len(c.loops)-1]

	case *ForStmt:
		iterSym := c.symbolTable.Define(fmt.Sprintf("__iter_%d", len(c.curInstructions())))
		idxSym := c.symbolTable.Define(fmt.Sprintf("__idx_%d", len(c.curInstructions())))
		varSym := c.symbolTable.Define(s.VarName)

		c.compileExpr(s.Iterable)
		c.emitStore(iterSym)

		c.emit(OP_CONST, c.addConstant(float64(0)))
		c.emitStore(idxSym)

		loopStart := len(c.curInstructions())
		c.emitLoad(idxSym)
		lenSym, _ := c.symbolTable.Resolve("len")
		c.emit(OP_GET_BUILTIN, lenSym.Index)
		c.emitLoad(iterSym)
		c.emit(OP_CALL, 1)
		c.emit(OP_LT)

		exitJump := c.emit(OP_JUMP_IF_FALSE, 9999)

		c.emitLoad(iterSym)
		c.emitLoad(idxSym)
		c.emit(OP_GET_INDEX)
		c.emitStore(varSym)

		incPosPlaceholder := len(c.curInstructions())
		c.loops = append(c.loops, LoopContext{continuePos: incPosPlaceholder})

		for _, st := range s.Body {
			c.compileStmt(st)
		}

		c.emitLoad(idxSym)
		c.emit(OP_CONST, c.addConstant(float64(1)))
		c.emit(OP_ADD)
		c.emitStore(idxSym)
		c.emit(OP_JUMP, loopStart)

		afterLoop := len(c.curInstructions())
		c.changeOperand(exitJump, afterLoop)

		curLoop := c.loops[len(c.loops)-1]
		for _, bp := range curLoop.breakPos {
			c.changeOperand(bp, afterLoop)
		}
		c.loops = c.loops[:len(c.loops)-1]

	case *BreakStmt:
		if len(c.loops) > 0 {
			pos := c.emit(OP_JUMP, 9999)
			c.loops[len(c.loops)-1].breakPos = append(c.loops[len(c.loops)-1].breakPos, pos)
		}

	case *ContinueStmt:
		if len(c.loops) > 0 {
			c.emit(OP_JUMP, c.loops[len(c.loops)-1].continuePos)
		}

	case *DefStmt:
		fnSym := c.symbolTable.Define(s.Name)
		fnObj := c.compileFunction(s, false)
		c.emit(OP_CONST, c.addConstant(fnObj))
		c.emitStore(fnSym)

	case *ClassStmt:
		clsSym := c.symbolTable.Define(s.Name)
		for _, m := range s.Methods {
			mObj := c.compileFunction(m, true)
			c.emit(OP_CONST, c.addConstant(m.Name))
			c.emit(OP_CONST, c.addConstant(mObj))
		}
		nameIdx := c.addConstant(s.Name)
		c.emit(OP_BUILD_CLASS, nameIdx, len(s.Methods))
		c.emitStore(clsSym)

	case *ReturnStmt:
		c.compileExpr(s.Value)
		c.emit(OP_RETURN)

	case *ImportStmt:
		base := c.baseDir
		if base == "" {
			base = "."
		}
		candidates := []string{
			filepath.Join(base, s.Path),
			filepath.Join(base, s.Path+".zyns"),
			filepath.Join(base, "zyns_modules", s.Path),
			filepath.Join(base, "zyns_modules", s.Path+".zyns"),
		}
		var content []byte
		var foundPath string
		for _, cand := range candidates {
			if b, err := os.ReadFile(cand); err == nil {
				content = b
				foundPath, _ = filepath.Abs(cand)
				break
			}
		}
		if foundPath != "" {
			if c.imported == nil {
				c.imported = make(map[string]bool)
			}
			if !c.imported[foundPath] {
				c.imported[foundPath] = true
				toks := Tokenize(string(content))
				stmts := NewParser(toks).ParseProgram()
				for _, st := range stmts {
					c.compileStmt(st)
				}
			}
		} else {
			pathIdx := c.addConstant(s.Path)
			c.emit(OP_IMPORT, pathIdx)
		}

	case *TryStmt:
		pushTryPos := c.emit(OP_PUSH_TRY, 9999)
		for _, st := range s.TryBody {
			c.compileStmt(st)
		}
		c.emit(OP_POP_TRY)
		endJumpPos := c.emit(OP_JUMP, 9999)

		catchStart := len(c.curInstructions())
		c.changeOperand(pushTryPos, catchStart)
		if s.ErrVar != "" {
			errSym := c.symbolTable.Define(s.ErrVar)
			c.emitStore(errSym)
		} else {
			c.emit(OP_POP)
		}
		for _, st := range s.ExceptBody {
			c.compileStmt(st)
		}
		c.changeOperand(endJumpPos, len(c.curInstructions()))

	case *RaiseStmt:
		c.compileExpr(s.Value)
		c.emit(OP_RAISE)
	}
}

func (c *Compiler) compileFunction(s *DefStmt, isMethod bool) *CompiledFunc {
	c.symbolTable = NewSymbolTable(c.symbolTable)
	c.scopes = append(c.scopes, CompilationScope{instructions: []byte{}})
	c.scopeIndex++

	for _, param := range s.Params {
		c.symbolTable.Define(param)
	}

	for _, st := range s.Body {
		c.compileStmt(st)
	}
	c.emit(OP_NONE)
	c.emit(OP_RETURN)

	numLocals := c.symbolTable.numDefinitions
	ins := c.curInstructions()

	c.scopes = c.scopes[:len(c.scopes)-1]
	c.scopeIndex--
	c.symbolTable = c.symbolTable.Outer

	return &CompiledFunc{
		Name:         s.Name,
		NumParams:    len(s.Params),
		NumLocals:    numLocals,
		Instructions: ins,
		Constants:    c.constants,
	}
}

func (c *Compiler) emitLoad(sym Symbol) {
	switch sym.Scope {
	case GlobalScope:
		c.emit(OP_GET_GLOBAL, sym.Index)
	case LocalScope:
		c.emit(OP_GET_LOCAL, sym.Index)
	case BuiltinScope:
		c.emit(OP_GET_BUILTIN, sym.Index)
	}
}

func (c *Compiler) emitStore(sym Symbol) {
	if sym.Scope == GlobalScope {
		c.emit(OP_SET_GLOBAL, sym.Index)
	} else {
		c.emit(OP_SET_LOCAL, sym.Index)
	}
}

func (c *Compiler) compileExpr(expr Expr) {
	switch e := expr.(type) {
	case *NumberExpr:
		c.emit(OP_CONST, c.addConstant(e.Value))
	case *StringExpr:
		c.emit(OP_CONST, c.addConstant(e.Value))
	case *BoolExpr:
		if e.Value {
			c.emit(OP_TRUE)
		} else {
			c.emit(OP_FALSE)
		}
	case *NoneExpr:
		c.emit(OP_NONE)
	case *IdentExpr:
		sym, ok := c.symbolTable.Resolve(e.Name)
		if !ok {
			fmt.Printf("NameError: name '%s' is not defined\n", e.Name)
			os.Exit(1)
		}
		c.emitLoad(sym)
	case *ListExpr:
		for _, el := range e.Elements {
			c.compileExpr(el)
		}
		c.emit(OP_BUILD_LIST, len(e.Elements))
	case *DictExpr:
		for _, entry := range e.Entries {
			c.compileExpr(entry.Key)
			c.compileExpr(entry.Value)
		}
		c.emit(OP_BUILD_DICT, len(e.Entries))
	case *UnaryExpr:
		c.compileExpr(e.Right)
		if e.Op == MINUS {
			c.emit(OP_NEG)
		} else if e.Op == NOT {
			c.emit(OP_NOT)
		}
	case *BinaryExpr:
		if e.Op == AND {
			c.compileExpr(e.Left)
			jumpFalse := c.emit(OP_JUMP_IF_FALSE, 9999)
			c.compileExpr(e.Right)
			endJump := c.emit(OP_JUMP, 9999)
			c.changeOperand(jumpFalse, len(c.curInstructions()))
			c.emit(OP_FALSE)
			c.changeOperand(endJump, len(c.curInstructions()))
			return
		}
		if e.Op == OR {
			c.compileExpr(e.Left)
			jumpTrue := c.emit(OP_JUMP_IF_TRUE, 9999)
			c.compileExpr(e.Right)
			endJump := c.emit(OP_JUMP, 9999)
			c.changeOperand(jumpTrue, len(c.curInstructions()))
			c.emit(OP_TRUE)
			c.changeOperand(endJump, len(c.curInstructions()))
			return
		}
		c.compileExpr(e.Left)
		c.compileExpr(e.Right)
		switch e.Op {
		case PLUS:
			c.emit(OP_ADD)
		case MINUS:
			c.emit(OP_SUB)
		case ASTERISK:
			c.emit(OP_MUL)
		case SLASH:
			c.emit(OP_DIV)
		case MOD:
			c.emit(OP_MOD)
		case EQ:
			c.emit(OP_EQ)
		case NOT_EQ:
			c.emit(OP_NOT_EQ)
		case LT:
			c.emit(OP_LT)
		case GT:
			c.emit(OP_GT)
		case LTE:
			c.emit(OP_LTE)
		case GTE:
			c.emit(OP_GTE)
		}
	case *IndexExpr:
		c.compileExpr(e.Left)
		c.compileExpr(e.Index)
		c.emit(OP_GET_INDEX)
	case *AttrExpr:
		c.compileExpr(e.Left)
		c.emit(OP_GET_ATTR, c.addConstant(e.Attr))
	case *CallExpr:
		c.compileExpr(e.Callee)
		for _, a := range e.Args {
			c.compileExpr(a)
		}
		c.emit(OP_CALL, len(e.Args))
	case *LambdaExpr:
		fnObj := c.compileFunction(&DefStmt{
			Name:   "<lambda>",
			Params: e.Params,
			Body:   []Stmt{&ReturnStmt{Value: e.Body}},
		}, false)
		c.emit(OP_CONST, c.addConstant(fnObj))
	}
}

// ==========================================
// 5. VIRTUAL MACHINE (Stack-Based Execution)
// ==========================================

const StackSize = 4096
const GlobalsSize = 2048
const MaxFrames = 1024

type Frame struct {
	fn          *CompiledFunc
	ip          int
	basePointer int
}

type BoundBuiltinMethod struct {
	Target interface{}
	Name   string
}

type TryHandler struct {
	frameIdx int
	catchIP  int
	sp       int
}

type VM struct {
	constants     []interface{}
	stack         []interface{}
	sp            int
	globals       []interface{}
	globalMu      *sync.RWMutex
	builtins      []BuiltinFunc
	frames        []Frame
	frameIdx      int
	baseDir       string
	symTable      *SymbolTable
	tryHandlers   []TryHandler
	debugMode     bool
	stepMode      bool
	breakpoints   map[int]bool
	lastDebugLine int
	sourceLines   []string
	debugReader   *bufio.Reader
}

var lastCreatedVM *VM

func NewVM(mainFn *CompiledFunc, builtins []BuiltinFunc, baseDir string, symTable *SymbolTable) *VM {
	frames := make([]Frame, MaxFrames)
	frames[0] = Frame{fn: mainFn, ip: 0, basePointer: 0}
	v := &VM{
		constants: mainFn.Constants,
		stack:     make([]interface{}, StackSize),
		sp:        mainFn.NumLocals,
		globals:   make([]interface{}, GlobalsSize),
		globalMu:  &sync.RWMutex{},
		builtins:  builtins,
		frames:    frames,
		frameIdx:  0,
		baseDir:   baseDir,
		symTable:  symTable,
	}
	lastCreatedVM = v
	return v
}

func callBuiltinTypeMethod(target interface{}, name string, args []interface{}) interface{} {
	switch t := target.(type) {
	case string:
		switch name {
		case "upper":
			return strings.ToUpper(t)
		case "lower":
			return strings.ToLower(t)
		case "strip", "trim":
			return strings.TrimSpace(t)
		case "split":
			sep := " "
			if len(args) > 0 {
				sep = formatValue(args[0])
			}
			parts := strings.Split(t, sep)
			items := make([]interface{}, len(parts))
			for i, p := range parts {
				items[i] = p
			}
			return &ZynsList{Items: items}
		case "replace":
			if len(args) >= 2 {
				return strings.ReplaceAll(t, formatValue(args[0]), formatValue(args[1]))
			}
			return t
		case "contains":
			if len(args) > 0 {
				return strings.Contains(t, formatValue(args[0]))
			}
			return false
		case "startswith":
			if len(args) > 0 {
				return strings.HasPrefix(t, formatValue(args[0]))
			}
			return false
		case "endswith":
			if len(args) > 0 {
				return strings.HasSuffix(t, formatValue(args[0]))
			}
			return false
		case "join":
			if len(args) > 0 {
				if list, ok := args[0].(*ZynsList); ok {
					strs := make([]string, len(list.Items))
					for i, it := range list.Items {
						strs[i] = formatValue(it)
					}
					return strings.Join(strs, t)
				}
			}
			return ""
		}
	case *ZynsList:
		switch name {
		case "append":
			if len(args) > 0 {
				t.Items = append(t.Items, args[0])
			}
			return nil
		case "pop":
			if len(t.Items) == 0 {
				return nil
			}
			last := t.Items[len(t.Items)-1]
			t.Items = t.Items[:len(t.Items)-1]
			return last
		case "join":
			sep := ""
			if len(args) > 0 {
				sep = formatValue(args[0])
			}
			strs := make([]string, len(t.Items))
			for i, it := range t.Items {
				strs[i] = formatValue(it)
			}
			return strings.Join(strs, sep)
		}
	case *ZynsDict:
		switch name {
		case "keys":
			items := make([]interface{}, 0, len(t.Map))
			for k := range t.Map {
				items = append(items, k)
			}
			return &ZynsList{Items: items}
		case "values":
			items := make([]interface{}, 0, len(t.Map))
			for _, v := range t.Map {
				items = append(items, v)
			}
			return &ZynsList{Items: items}
		case "has":
			if len(args) > 0 {
				_, ok := t.Map[formatValue(args[0])]
				return ok
			}
			return false
		}
	}
	return nil
}

type zynsPanic struct {
	msg string
}

func (vm *VM) callBuiltinSafe(fn BuiltinFunc, args []interface{}) (res interface{}, raised bool) {
	defer func() {
		if r := recover(); r != nil {
			if zp, ok := r.(zynsPanic); ok {
				vm.raiseError(zp.msg)
				raised = true
				return
			}
			panic(r)
		}
	}()
	return fn(args), false
}

func (vm *VM) raiseError(errVal interface{}) bool {
	if len(vm.tryHandlers) > 0 {
		h := vm.tryHandlers[len(vm.tryHandlers)-1]
		vm.tryHandlers = vm.tryHandlers[:len(vm.tryHandlers)-1]
		vm.frameIdx = h.frameIdx
		vm.sp = h.sp
		vm.frames[vm.frameIdx].ip = h.catchIP
		vm.push(errVal)
		return true
	}
	fmt.Printf("RuntimeError: %s\n", formatValue(errVal))
	vm.frameIdx = -1
	return false
}

func (vm *VM) push(obj interface{}) {
	vm.stack[vm.sp] = obj
	vm.sp++
}

func (vm *VM) pop() interface{} {
	vm.sp--
	return vm.stack[vm.sp]
}

func (vm *VM) Run() {
	for vm.frameIdx >= 0 {
		frame := &vm.frames[vm.frameIdx]
		ins := frame.fn.Instructions
		if frame.ip >= len(ins) {
			vm.frameIdx--
			continue
		}

		op := Opcode(ins[frame.ip])
		frame.ip++

		switch op {
		case OP_CONST:
			idx := int(binary.BigEndian.Uint16(ins[frame.ip:]))
			frame.ip += 2
			vm.push(frame.fn.Constants[idx])

		case OP_POP:
			vm.sp--

		case OP_TRUE:
			vm.push(true)

		case OP_FALSE:
			vm.push(false)

		case OP_NONE:
			vm.push(nil)

		case OP_ADD:
			b := vm.pop()
			a := vm.pop()
			if f1, ok1 := a.(float64); ok1 {
				if f2, ok2 := b.(float64); ok2 {
					vm.push(f1 + f2)
					continue
				}
			}
			vm.push(formatValue(a) + formatValue(b))

		case OP_SUB:
			b := vm.pop().(float64)
			a := vm.pop().(float64)
			vm.push(a - b)

		case OP_MUL:
			b := vm.pop().(float64)
			a := vm.pop().(float64)
			vm.push(a * b)

		case OP_DIV:
			b := vm.pop().(float64)
			a := vm.pop().(float64)
			if b == 0 {
				fmt.Println("ZeroDivisionError: division by zero")
				os.Exit(1)
			}
			vm.push(a / b)

		case OP_MOD:
			b := int(vm.pop().(float64))
			a := int(vm.pop().(float64))
			vm.push(float64(a % b))

		case OP_NEG:
			a := vm.pop().(float64)
			vm.push(-a)

		case OP_NOT:
			a := vm.pop()
			vm.push(!isTruthy(a))

		case OP_EQ:
			b := vm.pop()
			a := vm.pop()
			vm.push(a == b)

		case OP_NOT_EQ:
			b := vm.pop()
			a := vm.pop()
			vm.push(a != b)

		case OP_LT:
			b := vm.pop().(float64)
			a := vm.pop().(float64)
			vm.push(a < b)

		case OP_GT:
			b := vm.pop().(float64)
			a := vm.pop().(float64)
			vm.push(a > b)

		case OP_LTE:
			b := vm.pop().(float64)
			a := vm.pop().(float64)
			vm.push(a <= b)

		case OP_GTE:
			b := vm.pop().(float64)
			a := vm.pop().(float64)
			vm.push(a >= b)

		case OP_GET_GLOBAL:
			idx := int(binary.BigEndian.Uint16(ins[frame.ip:]))
			frame.ip += 2
			if vm.globalMu != nil {
				vm.globalMu.RLock()
				val := vm.globals[idx]
				vm.globalMu.RUnlock()
				vm.push(val)
			} else {
				vm.push(vm.globals[idx])
			}

		case OP_SET_GLOBAL:
			idx := int(binary.BigEndian.Uint16(ins[frame.ip:]))
			frame.ip += 2
			val := vm.pop()
			if vm.globalMu != nil {
				vm.globalMu.Lock()
				vm.globals[idx] = val
				vm.globalMu.Unlock()
			} else {
				vm.globals[idx] = val
			}

		case OP_GET_LOCAL:
			idx := int(binary.BigEndian.Uint16(ins[frame.ip:]))
			frame.ip += 2
			vm.push(vm.stack[frame.basePointer+idx])

		case OP_SET_LOCAL:
			idx := int(binary.BigEndian.Uint16(ins[frame.ip:]))
			frame.ip += 2
			vm.stack[frame.basePointer+idx] = vm.pop()

		case OP_GET_BUILTIN:
			idx := int(binary.BigEndian.Uint16(ins[frame.ip:]))
			frame.ip += 2
			vm.push(vm.builtins[idx])

		case OP_JUMP:
			target := int(binary.BigEndian.Uint16(ins[frame.ip:]))
			frame.ip = target

		case OP_JUMP_IF_FALSE:
			target := int(binary.BigEndian.Uint16(ins[frame.ip:]))
			frame.ip += 2
			if !isTruthy(vm.pop()) {
				frame.ip = target
			}

		case OP_JUMP_IF_TRUE:
			target := int(binary.BigEndian.Uint16(ins[frame.ip:]))
			frame.ip += 2
			if isTruthy(vm.pop()) {
				frame.ip = target
			}

		case OP_CALL:
			numArgs := int(binary.BigEndian.Uint16(ins[frame.ip:]))
			frame.ip += 2
			callee := vm.stack[vm.sp-1-numArgs]

			switch fn := callee.(type) {
			case BuiltinFunc:
				args := make([]interface{}, numArgs)
				copy(args, vm.stack[vm.sp-numArgs:vm.sp])
				vm.sp -= numArgs + 1
				res, raised := vm.callBuiltinSafe(fn, args)
				if !raised {
					vm.push(res)
				}

			case *BoundBuiltinMethod:
				args := make([]interface{}, numArgs)
				copy(args, vm.stack[vm.sp-numArgs:vm.sp])
				vm.sp -= numArgs + 1
				vm.push(callBuiltinTypeMethod(fn.Target, fn.Name, args))

			case *CompiledFunc:
				basePtr := vm.sp - numArgs
				vm.sp = basePtr + fn.NumLocals
				vm.frameIdx++
				vm.frames[vm.frameIdx] = Frame{fn: fn, ip: 0, basePointer: basePtr}

			case *BoundMethod:
				basePtr := vm.sp - numArgs
				for i := numArgs; i > 0; i-- {
					vm.stack[basePtr+i] = vm.stack[basePtr+i-1]
				}
				vm.stack[basePtr] = fn.Instance
				vm.sp = basePtr + fn.Method.NumLocals
				vm.frameIdx++
				vm.frames[vm.frameIdx] = Frame{fn: fn.Method, ip: 0, basePointer: basePtr}

			case *ZynsClass:
				inst := &ZynsInstance{Class: fn, Fields: make(map[string]interface{})}
				vm.stack[vm.sp-1-numArgs] = inst
				if initMethod, hasInit := fn.Methods["__init__"]; hasInit {
					basePtr := vm.sp - numArgs
					for i := numArgs; i > 0; i-- {
						vm.stack[basePtr+i] = vm.stack[basePtr+i-1]
					}
					vm.stack[basePtr] = inst
					vm.sp = basePtr + initMethod.NumLocals
					vm.frameIdx++
					vm.frames[vm.frameIdx] = Frame{fn: initMethod, ip: 0, basePointer: basePtr}
				} else {
					vm.sp -= numArgs
				}

			default:
				fmt.Println("TypeError: object is not callable")
				os.Exit(1)
			}

		case OP_RETURN:
			retVal := vm.pop()
			if vm.frameIdx == 0 {
				vm.frameIdx--
				return
			}
			basePtr := frame.basePointer
			vm.frameIdx--
			if frame.fn.Name == "__init__" {
				vm.sp = basePtr
			} else {
				vm.sp = basePtr - 1
				vm.push(retVal)
			}

		case OP_BUILD_LIST:
			count := int(binary.BigEndian.Uint16(ins[frame.ip:]))
			frame.ip += 2
			items := make([]interface{}, count)
			copy(items, vm.stack[vm.sp-count:vm.sp])
			vm.sp -= count
			vm.push(&ZynsList{Items: items})

		case OP_BUILD_DICT:
			count := int(binary.BigEndian.Uint16(ins[frame.ip:]))
			frame.ip += 2
			m := make(map[string]interface{})
			start := vm.sp - (count * 2)
			for i := 0; i < count; i++ {
				k := formatValue(vm.stack[start+(i*2)])
				v := vm.stack[start+(i*2)+1]
				m[k] = v
			}
			vm.sp = start
			vm.push(&ZynsDict{Map: m})

		case OP_GET_INDEX:
			idx := vm.pop()
			container := vm.pop()
			if list, ok := container.(*ZynsList); ok {
				i := int(idx.(float64))
				vm.push(list.Items[i])
			} else if dict, ok := container.(*ZynsDict); ok {
				vm.push(dict.Map[formatValue(idx)])
			} else if str, ok := container.(string); ok {
				vm.push(string(str[int(idx.(float64))]))
			}

		case OP_SET_INDEX:
			val := vm.pop()
			idx := vm.pop()
			container := vm.pop()
			if list, ok := container.(*ZynsList); ok {
				list.Items[int(idx.(float64))] = val
			} else if dict, ok := container.(*ZynsDict); ok {
				dict.Map[formatValue(idx)] = val
			}

		case OP_GET_ATTR:
			nameIdx := int(binary.BigEndian.Uint16(ins[frame.ip:]))
			frame.ip += 2
			attrName := frame.fn.Constants[nameIdx].(string)
			obj := vm.pop()
			if inst, ok := obj.(*ZynsInstance); ok {
				if val, exists := inst.Fields[attrName]; exists {
					vm.push(val)
				} else if method, exists := inst.Class.Methods[attrName]; exists {
					vm.push(&BoundMethod{Instance: inst, Method: method})
				} else {
					vm.raiseError(fmt.Sprintf("AttributeError: '%s' object has no attribute '%s'", inst.Class.Name, attrName))
					continue
				}
			} else {
				vm.push(&BoundBuiltinMethod{Target: obj, Name: attrName})
			}

		case OP_SET_ATTR:
			nameIdx := int(binary.BigEndian.Uint16(ins[frame.ip:]))
			frame.ip += 2
			attrName := frame.fn.Constants[nameIdx].(string)
			val := vm.pop()
			obj := vm.pop()
			if inst, ok := obj.(*ZynsInstance); ok {
				inst.Fields[attrName] = val
			}

		case OP_BUILD_CLASS:
			nameIdx := int(binary.BigEndian.Uint16(ins[frame.ip:]))
			frame.ip += 2
			numMethods := int(binary.BigEndian.Uint16(ins[frame.ip:]))
			frame.ip += 2
			clsName := frame.fn.Constants[nameIdx].(string)
			methods := make(map[string]*CompiledFunc)
			start := vm.sp - (numMethods * 2)
			for i := 0; i < numMethods; i++ {
				mName := vm.stack[start+(i*2)].(string)
				mFn := vm.stack[start+(i*2)+1].(*CompiledFunc)
				methods[mName] = mFn
			}
			vm.sp = start
			vm.push(&ZynsClass{Name: clsName, Methods: methods})

		case OP_IMPORT:
			pathIdx := int(binary.BigEndian.Uint16(ins[frame.ip:]))
			frame.ip += 2
			impPath := frame.fn.Constants[pathIdx].(string)
			candidates := []string{
				filepath.Join(vm.baseDir, impPath),
				filepath.Join(vm.baseDir, impPath+".zyns"),
				filepath.Join(vm.baseDir, "zyns_modules", impPath),
				filepath.Join(vm.baseDir, "zyns_modules", impPath+".zyns"),
			}
			var content []byte
			var err error
			for _, cand := range candidates {
				content, err = os.ReadFile(cand)
				if err == nil {
					break
				}
			}
			if err != nil {
				vm.raiseError(fmt.Sprintf("ImportError: cannot import '%s': %v", impPath, err))
				continue
			}
			tokens := Tokenize(string(content))
			stmts := NewParser(tokens).ParseProgram()
			subComp := NewCompiler(vm.symTable)
			subComp.constants = frame.fn.Constants
			subFn := subComp.Compile(stmts)
			frame.fn.Constants = subComp.constants
			vm.frameIdx++
			vm.frames[vm.frameIdx] = Frame{fn: subFn, ip: 0, basePointer: 0}

		case OP_PUSH_TRY:
			catchIP := int(binary.BigEndian.Uint16(ins[frame.ip:]))
			frame.ip += 2
			vm.tryHandlers = append(vm.tryHandlers, TryHandler{
				frameIdx: vm.frameIdx,
				catchIP:  catchIP,
				sp:       vm.sp,
			})

		case OP_POP_TRY:
			if len(vm.tryHandlers) > 0 {
				vm.tryHandlers = vm.tryHandlers[:len(vm.tryHandlers)-1]
			}

		case OP_RAISE:
			errVal := vm.pop()
			vm.raiseError(errVal)

		case OP_LINE:
			line := int(binary.BigEndian.Uint16(ins[frame.ip:]))
			frame.ip += 2
			if vm.debugMode && (vm.stepMode || (vm.breakpoints != nil && vm.breakpoints[line])) && line != vm.lastDebugLine {
				vm.lastDebugLine = line
				vm.runDebuggerPrompt(line)
			}
		}
	}
}

// ==========================================
// 6. BUILTINS (Core + HTTP + File I/O + SQLite + OS Low-Level)
// ==========================================

var activeDB *sql.DB
var allowUnsafeFS = false

func resolveSafePath(rawPath string) string {
	clean := filepath.Clean(rawPath)
	if allowUnsafeFS {
		return clean
	}
	base := "."
	if lastCreatedVM != nil && lastCreatedVM.baseDir != "" {
		base = lastCreatedVM.baseDir
	}
	absBase, err := filepath.Abs(base)
	if err != nil {
		panic(zynsPanic{msg: fmt.Sprintf("SecurityError: invalid base directory: %v", err)})
	}
	var absTarget string
	if filepath.IsAbs(clean) {
		absTarget = clean
	} else {
		absTarget, err = filepath.Abs(filepath.Join(absBase, clean))
		if err != nil {
			panic(zynsPanic{msg: fmt.Sprintf("SecurityError: invalid path '%s'", rawPath)})
		}
	}
	rel, err := filepath.Rel(absBase, absTarget)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		panic(zynsPanic{msg: fmt.Sprintf("SecurityError: path traversal blocked for '%s' (use --allow-fs to override)", rawPath)})
	}
	return absTarget
}

func hasMultipleSQLStatements(query string) bool {
	inSingle := false
	inDouble := false
	foundSemi := false
	n := len(query)
	for i := 0; i < n; i++ {
		c := query[i]
		if inSingle {
			if c == '\'' {
				if i+1 < n && query[i+1] == '\'' {
					i++
				} else {
					inSingle = false
				}
			}
			continue
		}
		if inDouble {
			if c == '"' {
				if i+1 < n && query[i+1] == '"' {
					i++
				} else {
					inDouble = false
				}
			}
			continue
		}
		if c == '-' && i+1 < n && query[i+1] == '-' {
			for i < n && query[i] != '\n' {
				i++
			}
			continue
		}
		if c == '/' && i+1 < n && query[i+1] == '*' {
			i += 2
			for i+1 < n && !(query[i] == '*' && query[i+1] == '/') {
				i++
			}
			i++
			continue
		}
		if c == '\'' {
			inSingle = true
			continue
		}
		if c == '"' {
			inDouble = true
			continue
		}
		if c == ';' {
			foundSemi = true
			continue
		}
		if foundSemi && !unicode.IsSpace(rune(c)) {
			return true
		}
	}
	return false
}

func createBuiltins() ([]BuiltinFunc, []string) {
	reader := bufio.NewReader(os.Stdin)
	httpClient := &http.Client{Timeout: 30 * time.Second}

	names := []string{
		// Core
		"print", "input", "time", "int", "float", "str", "len", "append", "range",
		// JSON & HTTP
		"json_parse", "json_stringify", "http_get", "http_post", "http_put", "http_delete",
		// File I/O
		"read_file", "write_file", "append_file", "file_exists", "delete_file", "list_dir",
		// SQLite
		"db_open", "db_exec", "db_query",
		// OS & Low-Level System + Concurrency
		"sys_exec", "sys_info", "env_get", "env_set", "env_load", "win_dll_call", "sleep", "spawn",
		// Security & Cryptography
		"hash_password", "verify_password", "sha256", "hmac_sha256", "random_token", "uuid", "encrypt", "decrypt", "escape_html",
	}

	funcs := []BuiltinFunc{
		// --- CORE ---
		func(args []interface{}) interface{} {
			var out []string
			for _, a := range args {
				out = append(out, formatValue(a))
			}
			fmt.Println(strings.Join(out, " "))
			return nil
		},
		func(args []interface{}) interface{} {
			if len(args) > 0 {
				fmt.Print(formatValue(args[0]))
			}
			text, _ := reader.ReadString('\n')
			return strings.TrimRight(text, "\r\n")
		},
		func(args []interface{}) interface{} {
			return float64(time.Now().UnixNano()) / 1e9
		},
		func(args []interface{}) interface{} {
			if len(args) == 0 {
				return float64(0)
			}
			switch v := args[0].(type) {
			case float64:
				return float64(int(v))
			case string:
				i, err := strconv.Atoi(strings.TrimSpace(v))
				if err != nil {
					return float64(0)
				}
				return float64(i)
			}
			return float64(0)
		},
		func(args []interface{}) interface{} {
			if len(args) == 0 {
				return float64(0)
			}
			switch v := args[0].(type) {
			case float64:
				return v
			case string:
				f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
				if err != nil {
					return float64(0)
				}
				return f
			}
			return float64(0)
		},
		func(args []interface{}) interface{} {
			if len(args) == 0 {
				return ""
			}
			return formatValue(args[0])
		},
		func(args []interface{}) interface{} {
			switch v := args[0].(type) {
			case string:
				return float64(len(v))
			case *ZynsList:
				return float64(len(v.Items))
			case *ZynsDict:
				return float64(len(v.Map))
			}
			return float64(0)
		},
		func(args []interface{}) interface{} {
			if list, ok := args[0].(*ZynsList); ok {
				list.Items = append(list.Items, args[1])
			}
			return nil
		},
		func(args []interface{}) interface{} {
			var start, end, step float64 = 0, 0, 1
			if len(args) == 1 {
				end = args[0].(float64)
			} else if len(args) == 2 {
				start = args[0].(float64)
				end = args[1].(float64)
			} else if len(args) == 3 {
				start = args[0].(float64)
				end = args[1].(float64)
				step = args[2].(float64)
			}
			var items []interface{}
			if step > 0 {
				for i := start; i < end; i += step {
					items = append(items, i)
				}
			} else if step < 0 {
				for i := start; i > end; i += step {
					items = append(items, i)
				}
			}
			return &ZynsList{Items: items}
		},

		// --- JSON & HTTP ---
		func(args []interface{}) interface{} {
			if len(args) == 0 {
				return nil
			}
			var parsed interface{}
			if err := json.Unmarshal([]byte(formatValue(args[0])), &parsed); err != nil {
				return nil
			}
			return goToZynsValue(parsed)
		},
		func(args []interface{}) interface{} {
			if len(args) == 0 {
				return "{}"
			}
			b, err := json.Marshal(zynsToGoValue(args[0]))
			if err != nil {
				return "{}"
			}
			return string(b)
		},
		func(args []interface{}) interface{} {
			var headers *ZynsDict
			if len(args) > 1 {
				headers, _ = args[1].(*ZynsDict)
			}
			return executeHTTP(httpClient, "GET", formatValue(args[0]), nil, headers)
		},
		func(args []interface{}) interface{} {
			var body interface{}
			if len(args) > 1 {
				body = args[1]
			}
			var headers *ZynsDict
			if len(args) > 2 {
				headers, _ = args[2].(*ZynsDict)
			}
			return executeHTTP(httpClient, "POST", formatValue(args[0]), body, headers)
		},
		func(args []interface{}) interface{} {
			var body interface{}
			if len(args) > 1 {
				body = args[1]
			}
			var headers *ZynsDict
			if len(args) > 2 {
				headers, _ = args[2].(*ZynsDict)
			}
			return executeHTTP(httpClient, "PUT", formatValue(args[0]), body, headers)
		},
		func(args []interface{}) interface{} {
			var headers *ZynsDict
			if len(args) > 1 {
				headers, _ = args[1].(*ZynsDict)
			}
			return executeHTTP(httpClient, "DELETE", formatValue(args[0]), nil, headers)
		},

		// --- FILE I/O (Path-Traversal Sandboxed) ---
		// read_file(path)
		func(args []interface{}) interface{} {
			safePath := resolveSafePath(formatValue(args[0]))
			data, err := os.ReadFile(safePath)
			if err != nil {
				return ""
			}
			return string(data)
		},
		// write_file(path, content)
		func(args []interface{}) interface{} {
			safePath := resolveSafePath(formatValue(args[0]))
			content := formatValue(args[1])
			_ = os.MkdirAll(filepath.Dir(safePath), 0755)
			err := os.WriteFile(safePath, []byte(content), 0644)
			return err == nil
		},
		// append_file(path, content)
		func(args []interface{}) interface{} {
			safePath := resolveSafePath(formatValue(args[0]))
			content := formatValue(args[1])
			_ = os.MkdirAll(filepath.Dir(safePath), 0755)
			f, err := os.OpenFile(safePath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
			if err != nil {
				return false
			}
			defer f.Close()
			_, err = f.WriteString(content)
			return err == nil
		},
		// file_exists(path)
		func(args []interface{}) interface{} {
			safePath := resolveSafePath(formatValue(args[0]))
			_, err := os.Stat(safePath)
			return err == nil
		},
		// delete_file(path)
		func(args []interface{}) interface{} {
			safePath := resolveSafePath(formatValue(args[0]))
			err := os.Remove(safePath)
			return err == nil
		},
		// list_dir(path)
		func(args []interface{}) interface{} {
			dir := "."
			if len(args) > 0 {
				dir = formatValue(args[0])
			}
			safeDir := resolveSafePath(dir)
			entries, err := os.ReadDir(safeDir)
			if err != nil {
				return &ZynsList{Items: []interface{}{}}
			}
			var items []interface{}
			for _, e := range entries {
				items = append(items, e.Name())
			}
			return &ZynsList{Items: items}
		},

		// --- SQLITE DATABASE (Prepared + Stacked-Query Guard) ---
		// db_open(path)
		func(args []interface{}) interface{} {
			if activeDB != nil {
				activeDB.Close()
			}
			safePath := resolveSafePath(formatValue(args[0]))
			db, err := sql.Open("sqlite", safePath)
			if err != nil {
				return false
			}
			activeDB = db
			return true
		},
		// db_exec(sql, [params_list])
		func(args []interface{}) interface{} {
			if activeDB == nil {
				return false
			}
			query := formatValue(args[0])
			if hasMultipleSQLStatements(query) {
				panic(zynsPanic{msg: "SecurityError: stacked multi-statement SQL queries are blocked in db_exec"})
			}
			var sqlArgs []interface{}
			if len(args) > 1 {
				if list, ok := args[1].(*ZynsList); ok {
					sqlArgs = append(sqlArgs, list.Items...)
				}
			}
			stmt, err := activeDB.Prepare(query)
			if err != nil {
				return false
			}
			defer stmt.Close()
			_, err = stmt.Exec(sqlArgs...)
			return err == nil
		},
		// db_query(sql, [params_list]) -> List of Dicts
		func(args []interface{}) interface{} {
			if activeDB == nil {
				return &ZynsList{Items: []interface{}{}}
			}
			query := formatValue(args[0])
			if hasMultipleSQLStatements(query) {
				panic(zynsPanic{msg: "SecurityError: stacked multi-statement SQL queries are blocked in db_query"})
			}
			var sqlArgs []interface{}
			if len(args) > 1 {
				if list, ok := args[1].(*ZynsList); ok {
					sqlArgs = append(sqlArgs, list.Items...)
				}
			}
			stmt, err := activeDB.Prepare(query)
			if err != nil {
				return &ZynsList{Items: []interface{}{}}
			}
			defer stmt.Close()
			rows, err := stmt.Query(sqlArgs...)
			if err != nil {
				return &ZynsList{Items: []interface{}{}}
			}
			defer rows.Close()

			cols, _ := rows.Columns()
			var results []interface{}

			for rows.Next() {
				vals := make([]interface{}, len(cols))
				ptrs := make([]interface{}, len(cols))
				for i := range vals {
					ptrs[i] = &vals[i]
				}
				if err := rows.Scan(ptrs...); err == nil {
					rowMap := make(map[string]interface{})
					for i, colName := range cols {
						v := vals[i]
						switch b := v.(type) {
						case []byte:
							rowMap[colName] = string(b)
						case int64:
							rowMap[colName] = float64(b)
						default:
							rowMap[colName] = v
						}
					}
					results = append(results, &ZynsDict{Map: rowMap})
				}
			}
			return &ZynsList{Items: results}
		},

		// --- OS & LOW-LEVEL SYSTEM ---
		// sys_exec(cmd_str)
		func(args []interface{}) interface{} {
			cmdStr := formatValue(args[0])
			var cmd *exec.Cmd
			if runtime.GOOS == "windows" {
				cmd = exec.Command("cmd", "/C", cmdStr)
			} else {
				cmd = exec.Command("sh", "-c", cmdStr)
			}
			out, err := cmd.CombinedOutput()
			return &ZynsDict{Map: map[string]interface{}{
				"output": strings.TrimSpace(string(out)),
				"ok":     err == nil,
			}}
		},
		// sys_info()
		func(args []interface{}) interface{} {
			cwd, _ := os.Getwd()
			host, _ := os.Hostname()
			return &ZynsDict{Map: map[string]interface{}{
				"os":       runtime.GOOS,
				"arch":     runtime.GOARCH,
				"cpus":     float64(runtime.NumCPU()),
				"hostname": host,
				"cwd":      cwd,
			}}
		},
		// env_get(key)
		func(args []interface{}) interface{} {
			return os.Getenv(formatValue(args[0]))
		},
		// env_set(key, val)
		func(args []interface{}) interface{} {
			err := os.Setenv(formatValue(args[0]), formatValue(args[1]))
			return err == nil
		},
		// env_load([path]) -> Loads .env file into process env and returns dict
		func(args []interface{}) interface{} {
			path := ".env"
			if len(args) > 0 && formatValue(args[0]) != "" {
				path = formatValue(args[0])
			}
			result := make(map[string]interface{})
			data, err := os.ReadFile(path)
			if err != nil {
				return &ZynsDict{Map: result}
			}
			lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
			for _, raw := range lines {
				line := strings.TrimSpace(raw)
				if line == "" || strings.HasPrefix(line, "#") {
					continue
				}
				line = strings.TrimPrefix(line, "export ")
				parts := strings.SplitN(line, "=", 2)
				if len(parts) != 2 {
					continue
				}
				k := strings.TrimSpace(parts[0])
				v := strings.TrimSpace(parts[1])
				if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
					v = v[1 : len(v)-1]
				}
				if k != "" {
					_ = os.Setenv(k, v)
					result[k] = v
				}
			}
			return &ZynsDict{Map: result}
		},
		// win_dll_call(dll_name, proc_name, args_list) -> Direct Low-Level Win32 API Call (Windows only)
		func(args []interface{}) interface{} {
			return callWinDLL(args)
		},
		// sleep(ms) -> Pause execution for milliseconds
		func(args []interface{}) interface{} {
			if len(args) > 0 {
				if ms, ok := args[0].(float64); ok && ms > 0 {
					time.Sleep(time.Duration(ms) * time.Millisecond)
				}
			}
			return nil
		},
		// spawn(fn) -> Run function asynchronously in background goroutine
		func(args []interface{}) interface{} {
			if len(args) > 0 && lastCreatedVM != nil {
				if fn, ok := args[0].(*CompiledFunc); ok {
					parent := lastCreatedVM
					go func() {
						child := &VM{
							constants: fn.Constants,
							stack:     make([]interface{}, StackSize),
							sp:        fn.NumLocals,
							globals:   parent.globals,
							globalMu:  parent.globalMu,
							builtins:  parent.builtins,
							frames:    make([]Frame, MaxFrames),
							frameIdx:  0,
							baseDir:   parent.baseDir,
							symTable:  parent.symTable,
						}
						child.frames[0] = Frame{fn: fn, ip: 0, basePointer: 0}
						child.Run()
					}()
					return true
				}
			}
			return false
		},

		// --- SECURITY & CRYPTOGRAPHY ---
		// hash_password(plain_text) -> bcrypt cost 12
		func(args []interface{}) interface{} {
			if len(args) == 0 {
				return ""
			}
			hash, err := bcrypt.GenerateFromPassword([]byte(formatValue(args[0])), 12)
			if err != nil {
				panic(zynsPanic{msg: fmt.Sprintf("CryptoError: bcrypt hash failed: %v", err)})
			}
			return string(hash)
		},
		// verify_password(plain_text, hashed_str) -> bool
		func(args []interface{}) interface{} {
			if len(args) < 2 {
				return false
			}
			err := bcrypt.CompareHashAndPassword([]byte(formatValue(args[1])), []byte(formatValue(args[0])))
			return err == nil
		},
		// sha256(text) -> hex string
		func(args []interface{}) interface{} {
			if len(args) == 0 {
				return ""
			}
			sum := sha256.Sum256([]byte(formatValue(args[0])))
			return hex.EncodeToString(sum[:])
		},
		// hmac_sha256(key, message) -> hex string
		func(args []interface{}) interface{} {
			if len(args) < 2 {
				return ""
			}
			mac := hmac.New(sha256.New, []byte(formatValue(args[0])))
			mac.Write([]byte(formatValue(args[1])))
			return hex.EncodeToString(mac.Sum(nil))
		},
		// random_token(length) -> cryptographically secure hex token
		func(args []interface{}) interface{} {
			n := 32
			if len(args) > 0 {
				if v, ok := args[0].(float64); ok && v > 0 {
					n = int(v)
				}
			}
			if n > 4096 {
				n = 4096
			}
			buf := make([]byte, n)
			if _, err := rand.Read(buf); err != nil {
				panic(zynsPanic{msg: fmt.Sprintf("CryptoError: rand failed: %v", err)})
			}
			return hex.EncodeToString(buf)
		},
		// uuid() -> UUID v4
		func(args []interface{}) interface{} {
			var b [16]byte
			if _, err := rand.Read(b[:]); err != nil {
				panic(zynsPanic{msg: fmt.Sprintf("CryptoError: rand failed: %v", err)})
			}
			b[6] = (b[6] & 0x0f) | 0x40
			b[8] = (b[8] & 0x3f) | 0x80
			return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
		},
		// encrypt(plain_text, secret_key) -> AES-256-GCM base64
		func(args []interface{}) interface{} {
			if len(args) < 2 {
				panic(zynsPanic{msg: "CryptoError: encrypt(plain_text, secret_key) requires 2 arguments"})
			}
			key := sha256.Sum256([]byte(formatValue(args[1])))
			block, err := aes.NewCipher(key[:])
			if err != nil {
				panic(zynsPanic{msg: err.Error()})
			}
			gcm, err := cipher.NewGCM(block)
			if err != nil {
				panic(zynsPanic{msg: err.Error()})
			}
			nonce := make([]byte, gcm.NonceSize())
			if _, err := rand.Read(nonce); err != nil {
				panic(zynsPanic{msg: err.Error()})
			}
			ct := gcm.Seal(nonce, nonce, []byte(formatValue(args[0])), nil)
			return base64.StdEncoding.EncodeToString(ct)
		},
		// decrypt(encrypted_base64, secret_key) -> plain_text (raises catchable error on failure)
		func(args []interface{}) interface{} {
			if len(args) < 2 {
				panic(zynsPanic{msg: "CryptoError: decrypt(encrypted_base64, secret_key) requires 2 arguments"})
			}
			raw, err := base64.StdEncoding.DecodeString(formatValue(args[0]))
			if err != nil {
				panic(zynsPanic{msg: "CryptoError: invalid base64 ciphertext"})
			}
			key := sha256.Sum256([]byte(formatValue(args[1])))
			block, err := aes.NewCipher(key[:])
			if err != nil {
				panic(zynsPanic{msg: err.Error()})
			}
			gcm, err := cipher.NewGCM(block)
			if err != nil {
				panic(zynsPanic{msg: err.Error()})
			}
			ns := gcm.NonceSize()
			if len(raw) < ns {
				panic(zynsPanic{msg: "CryptoError: ciphertext too short or tampered"})
			}
			pt, err := gcm.Open(nil, raw[:ns], raw[ns:], nil)
			if err != nil {
				panic(zynsPanic{msg: "CryptoError: decryption failed (wrong key or tampered data)"})
			}
			return string(pt)
		},
		// escape_html(text) -> HTML-escaped string
		func(args []interface{}) interface{} {
			if len(args) == 0 {
				return ""
			}
			return html.EscapeString(formatValue(args[0]))
		},
	}
	return funcs, names
}

func executeHTTP(client *http.Client, method, url string, body interface{}, headers *ZynsDict) *ZynsDict {
	var bodyReader io.Reader
	isJSONBody := false

	if body != nil {
		switch b := body.(type) {
		case string:
			bodyReader = strings.NewReader(b)
		default:
			jsonBytes, _ := json.Marshal(zynsToGoValue(b))
			bodyReader = bytes.NewReader(jsonBytes)
			isJSONBody = true
		}
	}

	req, err := http.NewRequest(method, url, bodyReader)
	if err != nil {
		return &ZynsDict{Map: map[string]interface{}{
			"status": float64(0),
			"body":   "",
			"error":  err.Error(),
			"ok":     false,
		}}
	}

	if isJSONBody {
		req.Header.Set("Content-Type", "application/json")
	}
	if headers != nil {
		for k, v := range headers.Map {
			req.Header.Set(k, formatValue(v))
		}
	}

	resp, err := client.Do(req)
	if err != nil {
		return &ZynsDict{Map: map[string]interface{}{
			"status": float64(0),
			"body":   "",
			"error":  err.Error(),
			"ok":     false,
		}}
	}
	defer resp.Body.Close()

	respBytes, _ := io.ReadAll(resp.Body)
	return &ZynsDict{Map: map[string]interface{}{
		"status": float64(resp.StatusCode),
		"body":   string(respBytes),
		"error":  "",
		"ok":     resp.StatusCode >= 200 && resp.StatusCode < 300,
	}}
}

func goToZynsValue(v interface{}) interface{} {
	switch val := v.(type) {
	case map[string]interface{}:
		m := make(map[string]interface{})
		for k, item := range val {
			m[k] = goToZynsValue(item)
		}
		return &ZynsDict{Map: m}
	case []interface{}:
		var items []interface{}
		for _, item := range val {
			items = append(items, goToZynsValue(item))
		}
		return &ZynsList{Items: items}
	case float64:
		return val
	case string:
		return val
	case bool:
		return val
	default:
		return nil
	}
}

func zynsToGoValue(v interface{}) interface{} {
	switch val := v.(type) {
	case *ZynsDict:
		m := make(map[string]interface{})
		for k, item := range val.Map {
			m[k] = zynsToGoValue(item)
		}
		return m
	case *ZynsList:
		var items []interface{}
		for _, item := range val.Items {
			items = append(items, zynsToGoValue(item))
		}
		return items
	default:
		return val
	}
}

func isTruthy(v interface{}) bool {
	if v == nil {
		return false
	}
	if b, ok := v.(bool); ok {
		return b
	}
	if f, ok := v.(float64); ok {
		return f != 0
	}
	if s, ok := v.(string); ok {
		return s != ""
	}
	if l, ok := v.(*ZynsList); ok {
		return len(l.Items) > 0
	}
	return true
}

func formatValue(v interface{}) string {
	if v == nil {
		return "None"
	}
	switch val := v.(type) {
	case float64:
		if val == float64(int64(val)) {
			return strconv.FormatInt(int64(val), 10)
		}
		return strconv.FormatFloat(val, 'f', -1, 64)
	case bool:
		if val {
			return "True"
		}
		return "False"
	case string:
		return val
	case *ZynsList:
		var parts []string
		for _, item := range val.Items {
			parts = append(parts, formatValue(item))
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case *ZynsDict:
		var parts []string
		for k, item := range val.Map {
			parts = append(parts, fmt.Sprintf("\"%s\": %s", k, formatValue(item)))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case *ZynsInstance:
		return fmt.Sprintf("<%s object>", val.Class.Name)
	}
	return fmt.Sprintf("%v", v)
}

// ==========================================
// 7. MAIN CLI ENTRY
// ==========================================

func (vm *VM) runDebuggerPrompt(line int) {
	if vm.debugReader == nil {
		vm.debugReader = bufio.NewReader(os.Stdin)
	}
	srcTxt := ""
	if line > 0 && line <= len(vm.sourceLines) {
		srcTxt = strings.TrimSpace(vm.sourceLines[line-1])
	}
	fmt.Printf("\n[debug] line %d: %s\n", line, srcTxt)
	for {
		fmt.Print("(zyns-dbg) ")
		cmdLine, err := vm.debugReader.ReadString('\n')
		if err != nil {
			vm.stepMode = false
			return
		}
		parts := strings.Fields(strings.TrimSpace(cmdLine))
		if len(parts) == 0 || parts[0] == "n" || parts[0] == "next" || parts[0] == "s" || parts[0] == "step" {
			vm.stepMode = true
			return
		}
		switch parts[0] {
		case "c", "continue":
			vm.stepMode = false
			return
		case "b", "break":
			if len(parts) > 1 {
				if bp, err := strconv.Atoi(parts[1]); err == nil {
					if vm.breakpoints == nil {
						vm.breakpoints = make(map[int]bool)
					}
					vm.breakpoints[bp] = true
					fmt.Printf("Breakpoint set at line %d\n", bp)
				}
			}
		case "p", "print":
			if len(parts) > 1 && vm.symTable != nil {
				if sym, ok := vm.symTable.Resolve(parts[1]); ok && sym.Scope == GlobalScope {
					fmt.Printf("%s = %s\n", parts[1], formatValue(vm.globals[sym.Index]))
				} else {
					fmt.Printf("Undefined global '%s'\n", parts[1])
				}
			}
		case "vars":
			if vm.symTable != nil {
				for name, sym := range vm.symTable.store {
					if sym.Scope == GlobalScope {
						fmt.Printf("  %s = %s\n", name, formatValue(vm.globals[sym.Index]))
					}
				}
			}
		case "q", "quit":
			fmt.Println("Debugger exited.")
			vm.frameIdx = -1
			return
		default:
			fmt.Println("Commands: n(ext), c(ontinue), b <line>, p <var>, vars, q(uit)")
		}
	}
}

func runZynsCLIFile(filename string, debugMode bool) {
	content, err := os.ReadFile(filename)
	if err != nil {
		fmt.Printf("Error reading file: %v\n", err)
		return
	}

	absPath, _ := filepath.Abs(filename)
	baseDir := filepath.Dir(absPath)

	builtinFuncs, builtinNames := createBuiltins()
	symTable := NewSymbolTable(nil)
	for i, name := range builtinNames {
		symTable.DefineBuiltin(i, name)
	}

	tokens := Tokenize(string(content))
	stmts := NewParser(tokens).ParseProgram()

	compiler := NewCompiler(symTable)
	compiler.baseDir = baseDir
	mainFn := compiler.Compile(stmts)

	vm := NewVM(mainFn, builtinFuncs, baseDir, symTable)
	if debugMode {
		vm.debugMode = true
		vm.stepMode = true
		vm.breakpoints = make(map[int]bool)
		vm.sourceLines = strings.Split(strings.ReplaceAll(string(content), "\r\n", "\n"), "\n")
		fmt.Println("Zyns Step-Debugger attached. Commands: n(ext), c(ontinue), b <line>, p <var>, vars, q(uit)")
	}
	vm.Run()
}

func runREPL() {
	fmt.Println("Zyns Interactive REPL v3.0 (type 'exit' to quit)")
	cwd, _ := os.Getwd()
	builtinFuncs, builtinNames := createBuiltins()
	symTable := NewSymbolTable(nil)
	for i, name := range builtinNames {
		symTable.DefineBuiltin(i, name)
	}
	vm := NewVM(&CompiledFunc{Name: "__repl__"}, builtinFuncs, cwd, symTable)
	reader := bufio.NewReader(os.Stdin)
	for {
		fmt.Print(">>> ")
		line, err := reader.ReadString('\n')
		if err != nil {
			break
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if trimmed == "exit" || trimmed == "quit" {
			break
		}
		tokens := Tokenize(trimmed)
		stmts := NewParser(tokens).ParseProgram()
		comp := NewCompiler(symTable)
		comp.constants = vm.constants
		fn := comp.Compile(stmts)
		vm.constants = comp.constants
		vm.frameIdx = 0
		vm.frames[0] = Frame{fn: fn, ip: 0, basePointer: 0}
		vm.sp = fn.NumLocals
		vm.Run()
	}
}

func main() {
	if checkSelfContainedBundle() {
		return
	}

	// Filter global security flags like --allow-fs
	var cleanArgs []string
	cleanArgs = append(cleanArgs, os.Args[0])
	for _, a := range os.Args[1:] {
		if a == "--allow-fs" {
			allowUnsafeFS = true
		} else {
			cleanArgs = append(cleanArgs, a)
		}
	}
	os.Args = cleanArgs

	if len(os.Args) < 2 {
		fmt.Println("Zyns Programming Language v3.0 (VM + WebView2 UI + SQLite + Debugger)")
		fmt.Println("Usage:")
		fmt.Println("  zyns init                    Initialize zyns.json & index.ui.zyns")
		fmt.Println("  zyns start                   Run project from zyns.json with hot-reload")
		fmt.Println("  zyns build                   Bundle project into standalone .exe")
		fmt.Println("  zyns install <url> [name]    Install a .zyns package into zyns_modules/")
		fmt.Println("  zyns repl                    Start interactive Zyns REPL")
		fmt.Println("  zyns check <file>            Check syntax of a .zyns file")
		fmt.Println("  zyns lsp                     Start Language Server (JSON-RPC over stdio)")
		fmt.Println("  zyns <file.zyns>             Run CLI program")
		fmt.Println("  zyns --debug <file.zyns>     Run CLI program with interactive step-debugger")
		fmt.Println("  zyns <file.ui.zyns>          Launch Native UI Application")
		fmt.Println("  zyns --watch <file.ui.zyns>  Launch UI with auto hot-reload on save")
		return
	}

	cmd := os.Args[1]
	switch cmd {
	case "init":
		cmdInitProject()
		return
	case "start":
		cmdStartProject()
		return
	case "build":
		cmdBuildProject()
		return
	case "install":
		if len(os.Args) < 3 {
			fmt.Println("Usage: zyns install <url|github.com/user/repo> [name]")
			return
		}
		alias := ""
		if len(os.Args) >= 4 {
			alias = os.Args[3]
		}
		cmdInstallPackage(os.Args[2], alias)
		return
	case "repl":
		runREPL()
		return
	case "check":
		if len(os.Args) >= 3 {
			cmdCheckSyntax(os.Args[2])
		}
		return
	case "lsp":
		runLSPServer()
		return
	}

	debugMode := false
	filename := cmd
	if (cmd == "--debug" || cmd == "-d") && len(os.Args) >= 3 {
		debugMode = true
		filename = os.Args[2]
	} else if (cmd == "--watch" || cmd == "-w") && len(os.Args) >= 3 {
		activeWatchMode = true
		filename = os.Args[2]
	}

	if strings.HasSuffix(filename, ".ui.zyns") {
		RunZynsUIApp(filename)
		return
	}

	if !strings.HasSuffix(filename, ".zyns") {
		fmt.Println("Error: File must have a .zyns or .ui.zyns extension")
		return
	}

	runZynsCLIFile(filename, debugMode)
}
