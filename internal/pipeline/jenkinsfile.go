package pipeline

import (
	"fmt"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// ImportJenkinsfile converts a declarative Jenkinsfile into goose.yml.
// Shell/echo steps become native steps; any other plugin step is kept verbatim as
// a `jenkins` bridge step so Jenkins plugins keep working. Warnings describe
// anything that needed approximation.
func ImportJenkinsfile(src string) (yml string, warnings []string, err error) {
	stmts, err := parseGroovy(src)
	if err != nil {
		return "", nil, err
	}
	pipe := findBlock(stmts, "pipeline")
	if pipe == nil {
		return "", nil, fmt.Errorf("no declarative `pipeline { }` block found (scripted pipelines are not supported; wrap them in a jenkins step)")
	}
	im := &importer{used: map[string]bool{}}
	root := omap{}
	root.set("name", "imported-pipeline")

	on := omap{}
	on.set("manual", true)
	if trg := findBlock(pipe.body, "triggers"); trg != nil {
		var crons []string
		for _, t := range trg.body {
			args := firstStringArg(t.header)
			switch t.name {
			case "cron":
				crons = append(crons, jenkinsCron(args))
			case "pollSCM":
				on.set("poll", jenkinsCron(args))
			case "upstream":
				im.warn("upstream trigger: configure `on.pipeline` manually")
			}
		}
		if len(crons) > 0 {
			on.set("cron", crons)
		}
	}
	on.set("push", omap{})
	root.set("on", on)

	if params := findBlock(pipe.body, "parameters"); params != nil {
		var list []omap
		for _, p := range params.body {
			args := namedArgs(p.header)
			pm := omap{}
			pm.set("name", args["name"])
			switch p.name {
			case "string", "password":
				pm.set("type", map[string]string{"string": "string", "password": "secret"}[p.name])
				if v := args["defaultValue"]; v != "" {
					pm.set("default", v)
				}
			case "text":
				pm.set("type", "text")
				if v := args["defaultValue"]; v != "" {
					pm.set("default", v)
				}
			case "booleanParam":
				pm.set("type", "bool")
				pm.set("default", orDefault(args["defaultValue"], "false"))
			case "choice":
				pm.set("type", "choice")
				opts := listArg(p.header, "choices")
				pm.set("options", opts)
				if len(opts) > 0 {
					pm.set("default", opts[0])
				}
			default:
				im.warn("parameter type %s imported as string", p.name)
				pm.set("type", "string")
			}
			if d := args["description"]; d != "" {
				pm.set("description", d)
			}
			list = append(list, pm)
		}
		if len(list) > 0 {
			root.set("params", list)
		}
	}

	if env := findBlock(pipe.body, "environment"); env != nil {
		if e := im.envBlock(env); len(e) > 0 {
			root.set("env", e)
		}
	}

	defaults := omap{}
	if ag := findStmt(pipe.body, "agent"); ag != nil {
		img, labels := im.agent(ag)
		if img != "" {
			defaults.set("image", img)
		}
		if len(labels) > 0 {
			defaults.set("runs_on", labels)
		}
	}
	if opts := findBlock(pipe.body, "options"); opts != nil {
		for _, o := range opts.body {
			if o.name == "timeout" {
				a := namedArgs(o.header)
				defaults.set("timeout", jenkinsTimeout(a["time"], a["unit"]))
			} else if o.name == "retry" {
				defaults.set("retry", firstStringArg(o.header))
			}
		}
	}
	if len(defaults) > 0 {
		root.set("defaults", defaults)
	}

	jobs := omap{}
	stages := findBlock(pipe.body, "stages")
	if stages == nil {
		return "", nil, fmt.Errorf("pipeline has no stages block")
	}
	prev := im.stages(stages.body, nil, &jobs)

	if post := findBlock(pipe.body, "post"); post != nil {
		for _, cond := range post.body {
			ifExpr := map[string]string{
				"always": "always()", "failure": "failure()", "success": "success()",
				"unstable": "failure()", "aborted": "cancelled()", "changed": "always()",
				"fixed": "success()", "regression": "failure()", "cleanup": "always()", "unsuccessful": "failure()",
			}[cond.name]
			if ifExpr == "" {
				im.warn("post condition %q skipped", cond.name)
				continue
			}
			job := omap{}
			job.set("stage", "post")
			if len(prev) > 0 {
				job.set("needs", prev)
			}
			job.set("if", ifExpr)
			steps, arts := im.steps(cond.body)
			job.set("steps", steps)
			if len(arts) > 0 {
				job.set("artifacts", arts)
			}
			jobs.set(im.id("post-"+cond.name), job)
		}
	}
	root.set("jobs", jobs)

	out, err := yaml.Marshal(root)
	if err != nil {
		return "", nil, err
	}
	header := "# Imported from Jenkinsfile. Steps without a native equivalent run through\n# the Jenkins bridge (uses: jenkins) so their plugins keep working.\n"
	return header + string(out), im.warnings, nil
}

type importer struct {
	warnings []string
	used     map[string]bool
}

func (im *importer) warn(f string, a ...any) { im.warnings = append(im.warnings, fmt.Sprintf(f, a...)) }

func (im *importer) id(name string) string {
	base := slug(name)
	id := base
	for i := 2; im.used[id]; i++ {
		id = fmt.Sprintf("%s-%d", base, i)
	}
	im.used[id] = true
	return id
}

// stages converts sequential stages; returns the ids of the last level.
func (im *importer) stages(list []*gstmt, needs []string, jobs *omap) []string {
	prev := needs
	for _, st := range list {
		if st.name != "stage" {
			continue
		}
		name := firstStringArg(st.header)
		if par := findBlock(st.body, "parallel"); par != nil {
			var level []string
			for _, sub := range par.body {
				if sub.name == "stage" {
					level = append(level, im.stageJob(sub, firstStringArg(sub.header), name, prev, jobs)...)
				}
			}
			prev = level
			continue
		}
		if nested := findBlock(st.body, "stages"); nested != nil {
			prev = im.stages(nested.body, prev, jobs)
			continue
		}
		prev = im.stageJob(st, name, name, prev, jobs)
	}
	return prev
}

func (im *importer) stageJob(st *gstmt, name, group string, needs []string, jobs *omap) []string {
	job := omap{}
	job.set("name", name)
	if group != "" && group != name {
		job.set("stage", group)
	}
	if len(needs) > 0 {
		job.set("needs", needs)
	}
	if ag := findStmt(st.body, "agent"); ag != nil {
		img, labels := im.agent(ag)
		if img != "" {
			job.set("image", img)
		}
		if len(labels) > 0 {
			job.set("runs_on", labels)
		}
	}
	if env := findBlock(st.body, "environment"); env != nil {
		if e := im.envBlock(env); len(e) > 0 {
			job.set("env", e)
		}
	}
	if w := findBlock(st.body, "when"); w != nil {
		if cond := im.when(w.body); cond != "" {
			job.set("if", cond)
		}
	}
	if in := findBlock(st.body, "input"); in != nil {
		ap := omap{}
		for _, s := range in.body {
			if s.name == "message" {
				ap.set("message", firstStringArg(s.header))
			}
			if s.name == "submitter" {
				ap.set("approvers", strings.Split(firstStringArg(s.header), ","))
			}
		}
		job.set("approval", ap)
	}
	var steps []any
	var arts []string
	if sb := findBlock(st.body, "steps"); sb != nil {
		steps, arts = im.steps(sb.body)
	}
	if post := findBlock(st.body, "post"); post != nil {
		for _, cond := range post.body {
			ps, pa := im.steps(cond.body)
			arts = append(arts, pa...)
			ifs := map[string]string{"always": "always()", "failure": "failure()", "success": "success()", "cleanup": "always()"}[cond.name]
			if ifs == "" {
				ifs = "always()"
			}
			for _, s := range ps {
				if m, ok := s.(omap); ok {
					m.set("if", ifs)
					steps = append(steps, m)
				} else {
					sm := omap{}
					sm.set("run", s)
					sm.set("if", ifs)
					steps = append(steps, sm)
				}
			}
		}
	}
	if len(steps) == 0 {
		steps = []any{"echo 'stage " + strings.ReplaceAll(name, "'", "") + " had no steps'"}
	}
	job.set("steps", steps)
	if len(arts) > 0 {
		job.set("artifacts", arts)
	}
	id := im.id(name)
	jobs.set(id, job)
	return []string{id}
}

func (im *importer) steps(list []*gstmt) (steps []any, artifacts []string) {
	for _, s := range list {
		switch s.name {
		case "sh", "bat", "powershell", "pwsh":
			script := firstStringArg(s.header)
			if a := namedArgs(s.header); a["script"] != "" {
				script = a["script"]
			}
			if s.name != "sh" {
				// Windows shells run on the Jenkins controller through the bridge.
				steps = append(steps, jenkinsStep(s.raw))
				continue
			}
			steps = append(steps, convertGroovyVars(script))
		case "echo":
			steps = append(steps, "echo "+shellQuote(convertGroovyVars(firstStringArg(s.header))))
		case "archiveArtifacts":
			a := namedArgs(s.header)
			p := a["artifacts"]
			if p == "" {
				p = firstStringArg(s.header)
			}
			for _, x := range strings.Split(p, ",") {
				if x = strings.TrimSpace(x); x != "" {
					artifacts = append(artifacts, x)
				}
			}
		case "dir":
			sub, arts := im.steps(s.body)
			artifacts = append(artifacts, arts...)
			d := firstStringArg(s.header)
			for _, x := range sub {
				m, ok := x.(omap)
				if !ok {
					m = omap{}
					m.set("run", x)
				}
				m.set("workdir", d)
				steps = append(steps, m)
			}
		case "checkout":
			if strings.Contains(s.raw, "scm") && !strings.Contains(s.raw, "[") {
				continue // implicit checkout
			}
			steps = append(steps, jenkinsStep(s.raw))
		case "deleteDir", "cleanWs":
			steps = append(steps, "find . -mindepth 1 -delete")
		case "sleep":
			steps = append(steps, "sleep "+firstStringArg(s.header))
		default:
			steps = append(steps, jenkinsStep(s.raw))
		}
	}
	return steps, artifacts
}

func jenkinsStep(raw string) omap {
	m := omap{}
	m.set("uses", "jenkins")
	w := omap{}
	w.set("script", strings.TrimSpace(dedent(raw)))
	m.set("with", w)
	return m
}

func (im *importer) agent(ag *gstmt) (image string, labels []string) {
	rest := strings.TrimSpace(strings.TrimPrefix(ag.header, "agent"))
	if rest == "any" || rest == "none" {
		return "", nil
	}
	if rest != "" && len(ag.body) == 0 {
		return "", []string{firstStringArg(rest)}
	}
	for _, s := range ag.body {
		switch s.name {
		case "docker":
			if len(s.body) == 0 {
				return firstStringArg(s.header), nil
			}
			for _, d := range s.body {
				if d.name == "image" {
					image = firstStringArg(d.header)
				}
				if d.name == "label" {
					labels = append(labels, firstStringArg(d.header))
				}
			}
		case "dockerfile":
			im.warn("agent dockerfile: build the image in a step and set `image:` manually")
		case "label":
			labels = append(labels, firstStringArg(s.header))
		case "node":
			for _, d := range s.body {
				if d.name == "label" {
					labels = append(labels, firstStringArg(d.header))
				}
			}
		case "kubernetes":
			im.warn("kubernetes agents are mapped to the default executor")
		}
	}
	return image, labels
}

var envLine = regexp.MustCompile(`^\s*([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(.+?)\s*$`)
var credCall = regexp.MustCompile(`credentials\(\s*['"]([^'"]+)['"]\s*\)`)

func (im *importer) envBlock(b *gstmt) omap {
	m := omap{}
	for _, s := range b.body {
		mm := envLine.FindStringSubmatch(s.raw)
		if mm == nil {
			continue
		}
		val := mm[2]
		if c := credCall.FindStringSubmatch(val); c != nil {
			m.set(mm[1], "${{ secrets."+secretName(c[1])+" }}")
			im.warn("credential %q mapped to secret %s; create it under Secrets", c[1], secretName(c[1]))
			continue
		}
		m.set(mm[1], convertGroovyVars(unquote(val)))
	}
	return m
}

func (im *importer) when(list []*gstmt) string {
	var conds []string
	for _, s := range list {
		arg := firstStringArg(s.header)
		switch s.name {
		case "branch":
			if strings.ContainsAny(arg, "*?") {
				conds = append(conds, fmt.Sprintf("matches(branch, '%s')", arg))
			} else {
				conds = append(conds, fmt.Sprintf("branch == '%s'", arg))
			}
		case "tag":
			if arg == "" {
				conds = append(conds, "tag != ''")
			} else {
				conds = append(conds, fmt.Sprintf("matches(tag, '%s')", arg))
			}
		case "buildingTag":
			conds = append(conds, "tag != ''")
		case "changeRequest":
			conds = append(conds, "event == 'pull_request'")
		case "environment":
			a := namedArgs(s.header)
			conds = append(conds, fmt.Sprintf("env.%s == '%s'", a["name"], a["value"]))
		case "not":
			if c := im.when(s.body); c != "" {
				conds = append(conds, "!("+c+")")
			}
		case "anyOf":
			var sub []string
			for _, x := range s.body {
				if c := im.when([]*gstmt{x}); c != "" {
					sub = append(sub, c)
				}
			}
			if len(sub) > 0 {
				conds = append(conds, "("+strings.Join(sub, " || ")+")")
			}
		case "allOf":
			if c := im.when(s.body); c != "" {
				conds = append(conds, "("+c+")")
			}
		case "expression":
			conds = append(conds, convertExpression(s))
			im.warn("when.expression converted heuristically: %s", strings.TrimSpace(s.raw))
		case "beforeAgent", "beforeInput", "beforeOptions":
		default:
			im.warn("when condition %q not supported", s.name)
		}
	}
	return strings.Join(conds, " && ")
}

func convertExpression(s *gstmt) string {
	code := ""
	for _, b := range s.body {
		code += b.raw
	}
	code = strings.TrimSpace(strings.TrimPrefix(code, "return "))
	code = strings.ReplaceAll(code, "env.BRANCH_NAME", "branch")
	code = strings.ReplaceAll(code, "BRANCH_NAME", "branch")
	if _, err := ParseExpr(code); err != nil {
		return "true"
	}
	return code
}

// convertGroovyVars rewrites ${params.X} → ${{ params.X }} and keeps $VAR for the shell.
func convertGroovyVars(s string) string {
	s = regexp.MustCompile(`\$\{params\.([A-Za-z0-9_]+)\}`).ReplaceAllString(s, "${{ params.$1 }}")
	s = regexp.MustCompile(`\$\{env\.([A-Za-z0-9_]+)\}`).ReplaceAllString(s, "$${$1}")
	s = strings.ReplaceAll(s, "${BUILD_NUMBER}", "${GOOSE_RUN_NUMBER}")
	s = strings.ReplaceAll(s, "$BUILD_NUMBER", "$GOOSE_RUN_NUMBER")
	s = strings.ReplaceAll(s, "${BRANCH_NAME}", "${GOOSE_BRANCH}")
	s = strings.ReplaceAll(s, "$BRANCH_NAME", "$GOOSE_BRANCH")
	s = strings.ReplaceAll(s, "${WORKSPACE}", "${GOOSE_WORKSPACE}")
	s = strings.ReplaceAll(s, "$WORKSPACE", "$GOOSE_WORKSPACE")
	return s
}

func jenkinsCron(s string) string {
	s = regexp.MustCompile(`H\(([0-9]+)-[0-9]+\)`).ReplaceAllString(s, "$1")
	s = strings.ReplaceAll(s, "H/", "*/")
	s = strings.ReplaceAll(s, "H", "0")
	switch s {
	case "@midnight":
		return "0 0 * * *"
	}
	return s
}

func jenkinsTimeout(t, unit string) string {
	if t == "" {
		return "1h"
	}
	switch strings.ToUpper(unit) {
	case "SECONDS":
		return t + "s"
	case "HOURS":
		return t + "h"
	case "DAYS":
		return t + "h" // approximation
	}
	return t + "m"
}

func secretName(id string) string {
	return strings.ToUpper(regexp.MustCompile(`[^A-Za-z0-9]+`).ReplaceAllString(id, "_"))
}

func slug(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if s == "" {
		s = "job"
	}
	return s
}

func shellQuote(s string) string {
	if strings.Contains(s, "${{") {
		return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func orDefault(v, d string) string {
	if v == "" {
		return d
	}
	return v
}

func dedent(s string) string {
	lines := strings.Split(s, "\n")
	min := -1
	for _, l := range lines[1:] {
		if strings.TrimSpace(l) == "" {
			continue
		}
		n := len(l) - len(strings.TrimLeft(l, " \t"))
		if min < 0 || n < min {
			min = n
		}
	}
	if min <= 0 {
		return s
	}
	for i := 1; i < len(lines); i++ {
		if len(lines[i]) >= min {
			lines[i] = lines[i][min:]
		}
	}
	return strings.Join(lines, "\n")
}

// ---- ordered map for YAML output ----

type kv struct {
	k string
	v any
}
type omap []kv

func (m *omap) set(k string, v any) {
	for i := range *m {
		if (*m)[i].k == k {
			(*m)[i].v = v
			return
		}
	}
	*m = append(*m, kv{k, v})
}

func (m omap) MarshalYAML() (any, error) {
	n := &yaml.Node{Kind: yaml.MappingNode}
	for _, e := range m {
		var vn yaml.Node
		if err := vn.Encode(e.v); err != nil {
			return nil, err
		}
		if s, ok := e.v.(string); ok && strings.Contains(s, "\n") {
			vn.Style = yaml.LiteralStyle
		}
		n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: e.k}, &vn)
	}
	return n, nil
}

// ---- minimal Groovy block parser ----

// gstmt is one statement: header text plus an optional { body }.
type gstmt struct {
	name   string
	header string
	body   []*gstmt
	raw    string
}

func findBlock(list []*gstmt, name string) *gstmt {
	for _, s := range list {
		if s.name == name && s.body != nil {
			return s
		}
	}
	return nil
}

func findStmt(list []*gstmt, name string) *gstmt {
	for _, s := range list {
		if s.name == name {
			return s
		}
	}
	return nil
}

func parseGroovy(src string) ([]*gstmt, error) {
	p := &gparser{s: src}
	list, err := p.block(false)
	if err != nil {
		return nil, err
	}
	return list, nil
}

type gparser struct {
	s string
	i int
}

func (p *gparser) block(inBrace bool) ([]*gstmt, error) {
	var out []*gstmt
	for {
		p.skipSpace(true)
		if p.i >= len(p.s) {
			if inBrace {
				return nil, fmt.Errorf("unbalanced braces: missing '}'")
			}
			return out, nil
		}
		if p.s[p.i] == '}' {
			if !inBrace {
				return nil, fmt.Errorf("unexpected '}' at offset %d", p.i)
			}
			p.i++
			return out, nil
		}
		st, err := p.stmt()
		if err != nil {
			return nil, err
		}
		if st != nil {
			out = append(out, st)
		}
	}
}

func (p *gparser) stmt() (*gstmt, error) {
	start := p.i
	depth := 0
	for p.i < len(p.s) {
		c := p.s[p.i]
		switch {
		case c == '\'' || c == '"':
			if err := p.skipString(); err != nil {
				return nil, err
			}
			continue
		case c == '/' && p.i+1 < len(p.s) && (p.s[p.i+1] == '/' || p.s[p.i+1] == '*'):
			if depth == 0 && p.s[p.i+1] == '/' {
				hdr := strings.TrimSpace(p.s[start:p.i])
				p.skipSpace(true)
				if hdr == "" {
					return nil, nil
				}
				return mkStmt(hdr, nil, hdr), nil
			}
			p.skipSpace(true)
			continue
		case c == '(' || c == '[':
			depth++
		case c == ')' || c == ']':
			depth--
		case depth == 0 && (c == '\n' || c == ';'):
			hdr := strings.TrimSpace(p.s[start:p.i])
			p.i++
			// Groovy allows the opening brace on the next line.
			save := p.i
			p.skipSpace(true)
			if p.i < len(p.s) && p.s[p.i] == '{' && hdr != "" && !strings.ContainsAny(hdr[len(hdr)-1:], "=,") {
				return p.withBody(start, hdr)
			}
			p.i = save
			if hdr == "" {
				return nil, nil
			}
			return mkStmt(hdr, nil, hdr), nil
		case depth == 0 && c == '{':
			hdr := strings.TrimSpace(p.s[start:p.i])
			return p.withBody(start, hdr)
		case depth == 0 && c == '}':
			hdr := strings.TrimSpace(p.s[start:p.i])
			if hdr == "" {
				return nil, nil
			}
			return mkStmt(hdr, nil, hdr), nil
		}
		p.i++
	}
	hdr := strings.TrimSpace(p.s[start:p.i])
	if hdr == "" {
		return nil, nil
	}
	return mkStmt(hdr, nil, hdr), nil
}

func (p *gparser) withBody(start int, hdr string) (*gstmt, error) {
	p.i++ // '{'
	body, err := p.block(true)
	if err != nil {
		return nil, err
	}
	if body == nil {
		body = []*gstmt{}
	}
	return mkStmt(hdr, body, p.s[start:p.i]), nil
}

func (p *gparser) skipString() error {
	q := p.s[p.i]
	triple := strings.HasPrefix(p.s[p.i:], strings.Repeat(string(q), 3))
	if triple {
		end := strings.Index(p.s[p.i+3:], strings.Repeat(string(q), 3))
		if end < 0 {
			return fmt.Errorf("unterminated triple-quoted string")
		}
		p.i += 3 + end + 3
		return nil
	}
	p.i++
	for p.i < len(p.s) && p.s[p.i] != q {
		if p.s[p.i] == '\\' {
			p.i++
		}
		p.i++
	}
	if p.i >= len(p.s) {
		return fmt.Errorf("unterminated string")
	}
	p.i++
	return nil
}

func (p *gparser) skipSpace(newlines bool) {
	for p.i < len(p.s) {
		c := p.s[p.i]
		if c == ' ' || c == '\t' || c == '\r' || (newlines && (c == '\n' || c == ';')) {
			p.i++
			continue
		}
		if strings.HasPrefix(p.s[p.i:], "//") {
			for p.i < len(p.s) && p.s[p.i] != '\n' {
				p.i++
			}
			continue
		}
		if strings.HasPrefix(p.s[p.i:], "/*") {
			end := strings.Index(p.s[p.i+2:], "*/")
			if end < 0 {
				p.i = len(p.s)
				return
			}
			p.i += end + 4
			continue
		}
		return
	}
}

var identRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*`)

func mkStmt(hdr string, body []*gstmt, raw string) *gstmt {
	return &gstmt{name: identRe.FindString(hdr), header: hdr, body: body, raw: raw}
}

var strLit = regexp.MustCompile(`(?s)'''(.*?)'''|"""(.*?)"""|'((?:[^'\\]|\\.)*)'|"((?:[^"\\]|\\.)*)"`)

// firstStringArg returns the first string literal (or bare word) argument.
func firstStringArg(hdr string) string {
	if m := strLit.FindStringSubmatch(hdr); m != nil {
		for _, g := range m[1:] {
			if g != "" {
				return dedent(strings.TrimPrefix(g, "\n"))
			}
		}
		return ""
	}
	f := strings.Fields(hdr)
	if len(f) > 1 {
		return strings.Trim(f[1], "()")
	}
	if i := strings.Index(hdr, "("); i >= 0 {
		return strings.Trim(hdr[i+1:], "() ")
	}
	return ""
}

var namedArgRe = regexp.MustCompile(`([A-Za-z_][A-Za-z0-9_]*)\s*:\s*('''[\s\S]*?'''|"""[\s\S]*?"""|'(?:[^'\\]|\\.)*'|"(?:[^"\\]|\\.)*"|[^,)\]]+)`)

func namedArgs(hdr string) map[string]string {
	out := map[string]string{}
	for _, m := range namedArgRe.FindAllStringSubmatch(hdr, -1) {
		out[m[1]] = unquote(strings.TrimSpace(m[2]))
	}
	return out
}

func listArg(hdr, name string) []string {
	re := regexp.MustCompile(name + `\s*:\s*(\[[^\]]*\]|'[^']*'|"[^"]*")`)
	m := re.FindStringSubmatch(hdr)
	if m == nil {
		return nil
	}
	v := m[1]
	if strings.HasPrefix(v, "[") {
		var out []string
		for _, s := range strLit.FindAllStringSubmatch(v, -1) {
			for _, g := range s[1:] {
				if g != "" {
					out = append(out, g)
					break
				}
			}
		}
		return out
	}
	return strings.Split(strings.ReplaceAll(unquote(v), `\n`, "\n"), "\n")
}

func unquote(s string) string {
	s = strings.TrimSpace(s)
	for _, q := range []string{"'''", `"""`, "'", `"`} {
		if len(s) >= 2*len(q) && strings.HasPrefix(s, q) && strings.HasSuffix(s, q) {
			return s[len(q) : len(s)-len(q)]
		}
	}
	return s
}
