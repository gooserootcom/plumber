package docguide

import (
	"strings"
	"testing"
)

// Pages the UI renders itself rather than from Markdown.
var builtinPages = map[string]bool{"reference": true, "examples": true}

func TestGuideLoadsAndLinksResolve(t *testing.T) {
	g, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Pages) < 10 {
		t.Fatalf("only %d pages loaded", len(g.Pages))
	}
	slugs := map[string]bool{}
	perSection := map[string]int{}
	for _, p := range g.Pages {
		if builtinPages[p.Slug] {
			t.Errorf("%s.md clashes with a built-in Docs page", p.Slug)
		}
		slugs[p.Slug] = true
		perSection[p.Section]++
		if p.Summary == "" {
			t.Errorf("%s.md has no summary", p.Slug)
		}
		if strings.HasPrefix(strings.TrimSpace(p.Body), "# ") {
			t.Errorf("%s.md starts with an H1; the title comes from front matter", p.Slug)
		}
		if strings.Count(p.Body, "```")%2 != 0 {
			t.Errorf("%s.md has an unclosed code fence", p.Slug)
		}
	}
	for _, s := range g.Sections {
		if perSection[s.ID] == 0 {
			t.Errorf("section %q has no pages", s.ID)
		}
	}
	for _, p := range g.Pages {
		for _, l := range p.Links() {
			if !slugs[l] && !builtinPages[l] {
				t.Errorf("%s.md links to /docs/%s, which does not exist", p.Slug, l)
			}
		}
	}
}

func TestParseFrontMatter(t *testing.T) {
	p, err := parse("x", "---\ntitle: X\nsection: start\norder: 5\nsummary: S\n---\n\nBody\n")
	if err != nil || p.Title != "X" || p.Order != 5 || p.Body != "Body\n" {
		t.Fatalf("%+v %v", p, err)
	}
	for _, bad := range []string{"no front matter", "---\ntitle: X\n", "---\nsection: start\n---\n", "---\ntitle: X\nsection: s\nfoo: 1\n---\n"} {
		if _, err := parse("x", bad); err == nil {
			t.Errorf("want error for %q", bad)
		}
	}
}
