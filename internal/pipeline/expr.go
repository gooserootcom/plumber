package pipeline

import (
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// Expressions power `if:` conditions and ${{ ... }} interpolation.
//
//   branch == 'main' && !contains(commit.message, '[skip deploy]')
//   startsWith(ref, 'refs/tags/') || params.force == 'true'
//   failure() || needs.test.status == 'failed'
//
// Supported: string/number/bool literals, dotted identifiers, == != < > <= >=,
// && || !, parentheses and functions (see builtinFuncs + Context.Funcs).

// Expr is a compiled expression.
type Expr struct{ root node }

// Context provides variables and functions to an expression.
type Context struct {
	Vars  map[string]any
	Funcs map[string]func(args []any) (any, error)
}

type node interface{ eval(*Context) (any, error) }

// ParseExpr compiles an expression.
func ParseExpr(src string) (*Expr, error) {
	src = strings.TrimSpace(src)
	if strings.HasPrefix(src, "${{") && strings.HasSuffix(src, "}}") {
		src = strings.TrimSpace(src[3 : len(src)-2])
	}
	toks, err := lex(src)
	if err != nil {
		return nil, err
	}
	p := &parser{toks: toks}
	n, err := p.parseOr()
	if err != nil {
		return nil, err
	}
	if p.pos < len(p.toks) {
		return nil, fmt.Errorf("unexpected %q", p.toks[p.pos].v)
	}
	return &Expr{root: n}, nil
}

// Eval evaluates to any value.
func (e *Expr) Eval(c *Context) (any, error) { return e.root.eval(c) }

// EvalBool evaluates an expression for truthiness.
func EvalBool(src string, c *Context) (bool, error) {
	if strings.TrimSpace(src) == "" {
		return true, nil
	}
	e, err := ParseExpr(src)
	if err != nil {
		return false, err
	}
	v, err := e.Eval(c)
	if err != nil {
		return false, err
	}
	return truthy(v), nil
}

var interpRe = regexp.MustCompile(`\$\{\{\s*(.*?)\s*\}\}`)

// Interpolate replaces ${{ expr }} occurrences in s. Unknown variables become "".
func Interpolate(s string, c *Context) (string, error) {
	var firstErr error
	out := interpRe.ReplaceAllStringFunc(s, func(m string) string {
		inner := interpRe.FindStringSubmatch(m)[1]
		e, err := ParseExpr(inner)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("%s: %w", m, err)
			}
			return m
		}
		v, err := e.Eval(c)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("%s: %w", m, err)
			}
			return ""
		}
		return toString(v)
	})
	return out, firstErr
}

// HasInterpolation reports whether s contains ${{ }}.
func HasInterpolation(s string) bool { return interpRe.MatchString(s) }

// ---- lexer ----

type tok struct {
	k string // id, str, num, op
	v string
}

func lex(s string) ([]tok, error) {
	var out []tok
	i := 0
	for i < len(s) {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '\'' || c == '"':
			q := c
			j := i + 1
			var b strings.Builder
			for j < len(s) && s[j] != q {
				if s[j] == '\\' && j+1 < len(s) {
					j++
				}
				b.WriteByte(s[j])
				j++
			}
			if j >= len(s) {
				return nil, fmt.Errorf("unterminated string")
			}
			out = append(out, tok{"str", b.String()})
			i = j + 1
		case c >= '0' && c <= '9':
			j := i
			for j < len(s) && (s[j] >= '0' && s[j] <= '9' || s[j] == '.') {
				j++
			}
			out = append(out, tok{"num", s[i:j]})
			i = j
		case isIdentStart(c):
			j := i
			for j < len(s) && (isIdentStart(s[j]) || s[j] >= '0' && s[j] <= '9' || s[j] == '.' || s[j] == '-') {
				j++
			}
			out = append(out, tok{"id", s[i:j]})
			i = j
		default:
			two := ""
			if i+1 < len(s) {
				two = s[i : i+2]
			}
			switch two {
			case "==", "!=", "<=", ">=", "&&", "||":
				out = append(out, tok{"op", two})
				i += 2
				continue
			}
			switch c {
			case '!', '<', '>', '(', ')', ',':
				out = append(out, tok{"op", string(c)})
				i++
			default:
				return nil, fmt.Errorf("unexpected character %q", c)
			}
		}
	}
	return out, nil
}

func isIdentStart(c byte) bool { return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

// ---- parser ----

type parser struct {
	toks []tok
	pos  int
}

func (p *parser) peek() *tok {
	if p.pos < len(p.toks) {
		return &p.toks[p.pos]
	}
	return nil
}

func (p *parser) acceptOp(op string) bool {
	if t := p.peek(); t != nil && t.k == "op" && t.v == op {
		p.pos++
		return true
	}
	return false
}

func (p *parser) parseOr() (node, error) {
	l, err := p.parseAnd()
	if err != nil {
		return nil, err
	}
	for p.acceptOp("||") {
		r, err := p.parseAnd()
		if err != nil {
			return nil, err
		}
		l = &binNode{"||", l, r}
	}
	return l, nil
}

func (p *parser) parseAnd() (node, error) {
	l, err := p.parseCmp()
	if err != nil {
		return nil, err
	}
	for p.acceptOp("&&") {
		r, err := p.parseCmp()
		if err != nil {
			return nil, err
		}
		l = &binNode{"&&", l, r}
	}
	return l, nil
}

func (p *parser) parseCmp() (node, error) {
	l, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	for _, op := range []string{"==", "!=", "<=", ">=", "<", ">"} {
		if p.acceptOp(op) {
			r, err := p.parseUnary()
			if err != nil {
				return nil, err
			}
			return &binNode{op, l, r}, nil
		}
	}
	return l, nil
}

func (p *parser) parseUnary() (node, error) {
	if p.acceptOp("!") {
		n, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return &notNode{n}, nil
	}
	return p.parsePrimary()
}

func (p *parser) parsePrimary() (node, error) {
	t := p.peek()
	if t == nil {
		return nil, fmt.Errorf("unexpected end of expression")
	}
	p.pos++
	switch t.k {
	case "str":
		return litNode{t.v}, nil
	case "num":
		f, err := strconv.ParseFloat(t.v, 64)
		if err != nil {
			return nil, err
		}
		return litNode{f}, nil
	case "id":
		switch t.v {
		case "true":
			return litNode{true}, nil
		case "false":
			return litNode{false}, nil
		case "null":
			return litNode{nil}, nil
		}
		if p.acceptOp("(") {
			var args []node
			if !p.acceptOp(")") {
				for {
					a, err := p.parseOr()
					if err != nil {
						return nil, err
					}
					args = append(args, a)
					if p.acceptOp(")") {
						break
					}
					if !p.acceptOp(",") {
						return nil, fmt.Errorf("expected ',' or ')' in call to %s", t.v)
					}
				}
			}
			return &callNode{t.v, args}, nil
		}
		return varNode(t.v), nil
	case "op":
		if t.v == "(" {
			n, err := p.parseOr()
			if err != nil {
				return nil, err
			}
			if !p.acceptOp(")") {
				return nil, fmt.Errorf("missing ')'")
			}
			return n, nil
		}
	}
	return nil, fmt.Errorf("unexpected %q", t.v)
}

// ---- nodes ----

type litNode struct{ v any }

func (n litNode) eval(*Context) (any, error) { return n.v, nil }

type varNode string

func (n varNode) eval(c *Context) (any, error) {
	if c == nil {
		return nil, nil
	}
	var cur any = c.Vars
	for _, part := range strings.Split(string(n), ".") {
		switch m := cur.(type) {
		case map[string]any:
			cur = m[part]
		case map[string]string:
			v, ok := m[part]
			if !ok {
				return nil, nil
			}
			cur = v
		default:
			return nil, nil
		}
	}
	return cur, nil
}

type notNode struct{ n node }

func (n *notNode) eval(c *Context) (any, error) {
	v, err := n.n.eval(c)
	if err != nil {
		return nil, err
	}
	return !truthy(v), nil
}

type binNode struct {
	op   string
	l, r node
}

func (n *binNode) eval(c *Context) (any, error) {
	l, err := n.l.eval(c)
	if err != nil {
		return nil, err
	}
	switch n.op {
	case "&&":
		if !truthy(l) {
			return false, nil
		}
		r, err := n.r.eval(c)
		return truthy(r), err
	case "||":
		if truthy(l) {
			return true, nil
		}
		r, err := n.r.eval(c)
		return truthy(r), err
	}
	r, err := n.r.eval(c)
	if err != nil {
		return nil, err
	}
	switch n.op {
	case "==":
		return equal(l, r), nil
	case "!=":
		return !equal(l, r), nil
	}
	lf, lok := toNum(l)
	rf, rok := toNum(r)
	if !lok || !rok {
		ls, rs := toString(l), toString(r)
		switch n.op {
		case "<":
			return ls < rs, nil
		case ">":
			return ls > rs, nil
		case "<=":
			return ls <= rs, nil
		default:
			return ls >= rs, nil
		}
	}
	switch n.op {
	case "<":
		return lf < rf, nil
	case ">":
		return lf > rf, nil
	case "<=":
		return lf <= rf, nil
	default:
		return lf >= rf, nil
	}
}

type callNode struct {
	name string
	args []node
}

func (n *callNode) eval(c *Context) (any, error) {
	args := make([]any, len(n.args))
	for i, a := range n.args {
		v, err := a.eval(c)
		if err != nil {
			return nil, err
		}
		args[i] = v
	}
	if c != nil && c.Funcs != nil {
		if f, ok := c.Funcs[n.name]; ok {
			return f(args)
		}
	}
	if f, ok := builtinFuncs[n.name]; ok {
		return f(c, args)
	}
	return nil, fmt.Errorf("unknown function %s()", n.name)
}

var builtinFuncs = map[string]func(*Context, []any) (any, error){
	"contains": func(_ *Context, a []any) (any, error) {
		if len(a) != 2 {
			return nil, fmt.Errorf("contains(haystack, needle) takes 2 arguments")
		}
		switch h := a[0].(type) {
		case []any:
			for _, x := range h {
				if equal(x, a[1]) {
					return true, nil
				}
			}
			return false, nil
		case []string:
			for _, x := range h {
				if x == toString(a[1]) {
					return true, nil
				}
			}
			return false, nil
		}
		return strings.Contains(strings.ToLower(toString(a[0])), strings.ToLower(toString(a[1]))), nil
	},
	"startsWith": func(_ *Context, a []any) (any, error) {
		if len(a) != 2 {
			return nil, fmt.Errorf("startsWith takes 2 arguments")
		}
		return strings.HasPrefix(toString(a[0]), toString(a[1])), nil
	},
	"endsWith": func(_ *Context, a []any) (any, error) {
		if len(a) != 2 {
			return nil, fmt.Errorf("endsWith takes 2 arguments")
		}
		return strings.HasSuffix(toString(a[0]), toString(a[1])), nil
	},
	"matches": func(_ *Context, a []any) (any, error) {
		if len(a) != 2 {
			return nil, fmt.Errorf("matches(value, glob) takes 2 arguments")
		}
		return MatchGlob(toString(a[1]), toString(a[0])), nil
	},
	"lower": func(_ *Context, a []any) (any, error) { return strings.ToLower(toString(first(a))), nil },
	"upper": func(_ *Context, a []any) (any, error) { return strings.ToUpper(toString(first(a))), nil },
	"format": func(_ *Context, a []any) (any, error) {
		if len(a) == 0 {
			return "", nil
		}
		s := toString(a[0])
		for i, v := range a[1:] {
			s = strings.ReplaceAll(s, "{"+strconv.Itoa(i)+"}", toString(v))
		}
		return s, nil
	},
	"default": func(_ *Context, a []any) (any, error) {
		for _, v := range a {
			if toString(v) != "" {
				return v, nil
			}
		}
		return "", nil
	},
	// Status functions read the "status" variable set by the scheduler/runner.
	"success":   func(c *Context, _ []any) (any, error) { return statusIs(c, "success"), nil },
	"failure":   func(c *Context, _ []any) (any, error) { return statusIs(c, "failure"), nil },
	"cancelled": func(c *Context, _ []any) (any, error) { return statusIs(c, "cancelled"), nil },
	"always":    func(*Context, []any) (any, error) { return true, nil },
}

func statusIs(c *Context, want string) bool {
	s := "success"
	if c != nil {
		if v, ok := c.Vars["status"].(string); ok && v != "" {
			s = v
		}
	}
	return s == want
}

// HasStatusFunc reports whether an `if:` references a status function; when it
// does not, the job/step implicitly requires success().
func HasStatusFunc(src string) bool {
	for _, f := range []string{"success(", "failure(", "cancelled(", "always("} {
		if strings.Contains(src, f) {
			return true
		}
	}
	return false
}

func first(a []any) any {
	if len(a) == 0 {
		return nil
	}
	return a[0]
}

func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case float64:
		return x != 0
	case int:
		return x != 0
	case string:
		return x != "" && x != "false" && x != "0"
	}
	return true
}

func equal(a, b any) bool {
	if af, ok := toNum(a); ok {
		if bf, ok := toNum(b); ok {
			return af == bf
		}
	}
	if ab, ok := a.(bool); ok {
		return ab == truthy(b)
	}
	if bb, ok := b.(bool); ok {
		return bb == truthy(a)
	}
	return toString(a) == toString(b)
}

func toNum(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case string:
		f, err := strconv.ParseFloat(x, 64)
		return f, err == nil
	}
	return 0, false
}

func toString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int:
		return strconv.Itoa(x)
	}
	return fmt.Sprint(v)
}

// MatchGlob matches a branch/path glob. "**" matches across '/', "!" prefix negates.
func MatchGlob(pattern, s string) bool {
	if strings.HasPrefix(pattern, "!") {
		return !MatchGlob(pattern[1:], s)
	}
	if strings.Contains(pattern, "**") {
		re := "^" + regexp.QuoteMeta(pattern) + "$"
		re = strings.ReplaceAll(re, `\*\*`, ".*")
		re = strings.ReplaceAll(re, `\*`, "[^/]*")
		re = strings.ReplaceAll(re, `\?`, ".")
		ok, _ := regexp.MatchString(re, s)
		return ok
	}
	ok, _ := path.Match(pattern, s)
	return ok
}

// MatchAny evaluates a filter list: true if empty, otherwise positive patterns must
// match and no negative pattern may match.
func MatchAny(patterns []string, s string) bool {
	if len(patterns) == 0 {
		return true
	}
	positive, matched := false, false
	for _, p := range patterns {
		if strings.HasPrefix(p, "!") {
			if MatchGlob(p[1:], s) {
				return false
			}
			continue
		}
		positive = true
		if MatchGlob(p, s) {
			matched = true
		}
	}
	return !positive || matched
}
