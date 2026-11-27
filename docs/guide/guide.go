// Package docguide embeds the user guide shown in the app under Docs.
//
// Each page is a Markdown file in this directory with a small front matter block:
//
//	---
//	title: Parallel steps
//	section: pipelines
//	order: 50
//	summary: Run several steps of one job at the same time.
//	---
//
// To add a page, drop a new .md file here and rebuild; it appears in the Docs
// sidebar under its section, sorted by order. Link to another page with
// [text](/docs/<slug>), where the slug is the file name without .md.
// `go test ./docs/guide` checks the front matter and that every link resolves.
package docguide

import (
	"embed"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

//go:embed *.md
var files embed.FS

// Section groups pages in the sidebar.
type Section struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Icon  string `json:"icon"`
	Intro string `json:"intro"`
}

// Sections in sidebar order. A page's `section` must be one of these ids.
var Sections = []Section{
	{"start", "Getting started", "rocket", "Install Plumber, learn the moving parts and run a first pipeline."},
	{"pipelines", "Writing pipelines", "workflow", "Everything goose.yml can express: triggers, jobs, steps, data flow and gates."},
	{"running", "Running & agents", "monitor", "Where and how jobs execute: executors, agents and local runs."},
	{"integrations", "Integrations", "link", "Plugins, the Jenkins bridge, Git hosts and secret managers."},
	{"admin", "Administration", "settings", "Deploying, securing and operating a Plumber server."},
	{"reference", "Reference", "file", "Look-up material: CLI, environment variables and what's new."},
}

// Page is one guide page.
type Page struct {
	Slug    string `json:"slug"`
	Title   string `json:"title"`
	Section string `json:"section"`
	Order   int    `json:"order"`
	Summary string `json:"summary"`
	Body    string `json:"body"` // Markdown without the front matter
}

// Guide is what the Docs page loads.
type Guide struct {
	Sections []Section `json:"sections"`
	Pages    []Page    `json:"pages"`
}

// Load parses every embedded page, sorted by section then order.
func Load() (*Guide, error) {
	entries, err := fs.ReadDir(files, ".")
	if err != nil {
		return nil, err
	}
	rank := map[string]int{}
	for i, s := range Sections {
		rank[s.ID] = i
	}
	g := &Guide{Sections: Sections}
	for _, e := range entries {
		if e.IsDir() || path.Ext(e.Name()) != ".md" {
			continue
		}
		b, err := files.ReadFile(e.Name())
		if err != nil {
			return nil, err
		}
		p, err := parse(strings.TrimSuffix(e.Name(), ".md"), string(b))
		if err != nil {
			return nil, err
		}
		if _, ok := rank[p.Section]; !ok {
			return nil, fmt.Errorf("%s: unknown section %q", e.Name(), p.Section)
		}
		g.Pages = append(g.Pages, p)
	}
	sort.SliceStable(g.Pages, func(i, j int) bool {
		a, b := g.Pages[i], g.Pages[j]
		if a.Section != b.Section {
			return rank[a.Section] < rank[b.Section]
		}
		if a.Order != b.Order {
			return a.Order < b.Order
		}
		return a.Slug < b.Slug
	})
	return g, nil
}

func parse(slug, src string) (Page, error) {
	p := Page{Slug: slug}
	src = strings.ReplaceAll(src, "\r\n", "\n")
	if !strings.HasPrefix(src, "---\n") {
		return p, fmt.Errorf("%s.md: missing front matter", slug)
	}
	head, body, ok := strings.Cut(src[4:], "\n---\n")
	if !ok {
		return p, fmt.Errorf("%s.md: unterminated front matter", slug)
	}
	for _, line := range strings.Split(head, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch strings.TrimSpace(k) {
		case "title":
			p.Title = v
		case "section":
			p.Section = v
		case "summary":
			p.Summary = v
		case "order":
			n, err := strconv.Atoi(v)
			if err != nil {
				return p, fmt.Errorf("%s.md: order must be a number", slug)
			}
			p.Order = n
		default:
			return p, fmt.Errorf("%s.md: unknown front matter key %q", slug, k)
		}
	}
	if p.Title == "" || p.Section == "" {
		return p, fmt.Errorf("%s.md: title and section are required", slug)
	}
	p.Body = strings.TrimLeft(body, "\n")
	return p, nil
}

// docLink matches Markdown links into the guide: (/docs/slug) or (/docs/slug#anchor).
var docLink = regexp.MustCompile(`\]\(/docs/([a-z0-9-]+)(#[^)]*)?\)`)

// Links returns the guide slugs a page links to.
func (p Page) Links() []string {
	var out []string
	for _, m := range docLink.FindAllStringSubmatch(p.Body, -1) {
		out = append(out, m[1])
	}
	return out
}
