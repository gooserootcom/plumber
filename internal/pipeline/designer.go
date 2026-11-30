package pipeline

import (
	"bytes"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// This file backs the visual pipeline designer: goose.yml is decoded into a
// Spec the UI edits as JSON, and the edited Spec is rendered back to tidy YAML.
// goose.yml stays the single source of truth; the designer is another editor of it.

// Decode parses goose.yml for editing. Unlike Parse it does not fail on
// validation problems (a half-built pipeline is still editable); it only fails
// when the YAML itself can't be read. It also returns job ids in the order they
// are written, which the Spec's map loses.
func Decode(src []byte) (spec *Spec, order []string, problems []string, err error) {
	spec = &Spec{}
	if strings.TrimSpace(string(src)) == "" {
		return spec, nil, nil, nil
	}
	dec := yaml.NewDecoder(bytes.NewReader(src))
	dec.KnownFields(true)
	if err := dec.Decode(spec); err != nil {
		return nil, nil, nil, &ValidationError{Problems: []string{cleanYAMLErr(err)}}
	}
	var root yaml.Node
	if err := yaml.Unmarshal(src, &root); err == nil {
		if jobs := mappingValue(&root, "jobs"); jobs != nil && jobs.Kind == yaml.MappingNode {
			for i := 0; i+1 < len(jobs.Content); i += 2 {
				order = append(order, jobs.Content[i].Value)
			}
		}
	}
	spec.normalizeParams()
	if verr := spec.Validate(); verr != nil {
		if ve, ok := verr.(*ValidationError); ok {
			problems = ve.Problems
		} else {
			problems = []string{verr.Error()}
		}
	}
	return spec, order, problems, nil
}

// Render writes a spec as canonical goose.yml. Jobs appear in the given order
// (unlisted jobs follow in topological order); empty fields are omitted,
// shell-only steps are written as bare strings and multi-line scripts as
// literal blocks.
func Render(s *Spec, order []string) (string, error) {
	if s.Jobs == nil {
		s.Jobs = map[string]*Job{}
	}
	for id, j := range s.Jobs {
		if j == nil {
			s.Jobs[id] = &Job{}
		}
	}
	var root yaml.Node
	if err := root.Encode(s); err != nil {
		return "", err
	}
	if jobs := mappingValue(&root, "jobs"); jobs != nil {
		reorderJobs(jobs, jobOrder(s, order))
	}
	tidy(&root)
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&root); err != nil {
		return "", err
	}
	_ = enc.Close()
	return spaceSections(buf.String()), nil
}

// MarshalYAML writes a step that is only a one-line command as a bare string.
func (s Step) MarshalYAML() (any, error) {
	if s.Run != "" && s.Uses == "" && s.Name == "" && s.If == "" && len(s.Env) == 0 && !s.ContinueOnError &&
		s.Retry == 0 && s.Timeout == 0 && s.WorkDir == "" && !strings.Contains(s.Run, "\n") {
		return s.Run, nil
	}
	type raw Step
	return raw(s), nil
}

func mappingValue(n *yaml.Node, key string) *yaml.Node {
	if n.Kind == yaml.DocumentNode && len(n.Content) > 0 {
		n = n.Content[0]
	}
	if n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

func jobOrder(s *Spec, order []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, id := range order {
		if _, ok := s.Jobs[id]; ok && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	rest, err := topo(s.Jobs)
	if err != nil { // cycle: fall back to alphabetical so rendering never fails
		rest = rest[:0]
		for id := range s.Jobs {
			rest = append(rest, id)
		}
		sort.Strings(rest)
	}
	for _, id := range rest {
		if !seen[id] {
			out = append(out, id)
		}
	}
	return out
}

func reorderJobs(m *yaml.Node, order []string) {
	pairs := map[string][2]*yaml.Node{}
	for i := 0; i+1 < len(m.Content); i += 2 {
		pairs[m.Content[i].Value] = [2]*yaml.Node{m.Content[i], m.Content[i+1]}
	}
	m.Content = m.Content[:0]
	for _, id := range order {
		if p, ok := pairs[id]; ok {
			m.Content = append(m.Content, p[0], p[1])
		}
	}
}

// tidy makes the encoded tree read like hand-written YAML.
func tidy(n *yaml.Node) {
	switch n.Kind {
	case yaml.ScalarNode:
		if strings.Contains(n.Value, "\n") && n.Tag == "!!str" {
			n.Style = yaml.LiteralStyle
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			// yaml.v3 quotes "on" (a YAML 1.1 boolean); goose.yml keys are always strings.
			if k.Value == "on" {
				k.Style = 0
				k.Tag = "!!str"
			}
			tidy(v)
			// Short scalar lists and small leaf maps read best inline: [main, dev], { node: "20" }.
			if (v.Kind == yaml.SequenceNode || v.Kind == yaml.MappingNode) && k.Value != "steps" && inlineable(v) {
				v.Style = yaml.FlowStyle
			}
		}
	default:
		for _, c := range n.Content {
			tidy(c)
		}
	}
}

func inlineable(n *yaml.Node) bool {
	if len(n.Content) == 0 {
		return true
	}
	total := 0
	for _, c := range n.Content {
		if c.Kind != yaml.ScalarNode || strings.Contains(c.Value, "\n") {
			return false
		}
		total += len(c.Value) + 2
	}
	limit := 60
	if n.Kind == yaml.MappingNode {
		limit = 50
		if len(n.Content) > 4 {
			return false
		}
	}
	return total <= limit
}

// spaceSections adds a blank line between top-level sections and between jobs.
func spaceSections(y string) string {
	lines := strings.Split(strings.TrimRight(y, "\n"), "\n")
	var out []string
	inJobs := false
	for i, l := range lines {
		top := l != "" && l[0] != ' ' && l[0] != '-' && l[0] != '#'
		if top {
			inJobs = strings.HasPrefix(l, "jobs:")
		}
		job := inJobs && strings.HasPrefix(l, "  ") && len(l) > 2 && l[2] != ' ' && l[2] != '-' && strings.HasSuffix(strings.SplitN(l, "#", 2)[0], ":")
		firstJob := job && i > 0 && strings.HasPrefix(lines[i-1], "jobs:")
		if i > 0 && (top || (job && !firstJob)) {
			out = append(out, "")
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n") + "\n"
}
