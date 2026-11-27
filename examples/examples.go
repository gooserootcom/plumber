// Package examples embeds the example pipelines in this directory so the server can
// offer them in the UI ("New pipeline → From a template → Examples").
//
// To add an example, drop a new *.yml file here and rebuild. The leading comment block
// becomes its description (up to the first blank "#" line or indented command line).
package examples

import (
	"embed"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strings"

	"goosecicd/docs/example"
)

//go:embed *.yml
var files embed.FS

// nameLine matches the top-level `name:` of a pipeline.
var nameLine = regexp.MustCompile(`(?m)^name:\s*["']?([A-Za-z0-9._-]+)["']?\s*$`)

// Example is one embedded example pipeline.
type Example struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	File        string `json:"file"`
	Description string `json:"description"`
	YAML        string `json:"yaml"`
}

// List returns every embedded example: examples/*.yml sorted by file name, then the
// walkthrough pipelines from docs/example/*/goose.yml.
func List() []Example {
	entries, _ := fs.ReadDir(files, ".")
	out := make([]Example, 0, len(entries)+1)
	for _, e := range entries {
		if e.IsDir() || path.Ext(e.Name()) != ".yml" {
			continue
		}
		if b, err := files.ReadFile(e.Name()); err == nil {
			out = append(out, newExample(strings.TrimSuffix(e.Name(), ".yml"), "examples/"+e.Name(), b))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].File < out[j].File })

	dirs, _ := fs.ReadDir(docexample.Files, ".")
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		if b, err := docexample.Files.ReadFile(d.Name() + "/goose.yml"); err == nil {
			out = append(out, newExample(d.Name(), "docs/example/"+d.Name()+"/goose.yml", b))
		}
	}
	return out
}

func newExample(id, file string, b []byte) Example {
	name := id
	if m := nameLine.FindSubmatch(b); m != nil {
		name = string(m[1])
	}
	return Example{ID: id, Name: title(name), File: file, Description: describe(string(b)), YAML: string(b)}
}

// describe joins the leading comment lines, stopping at a blank comment or an indented one.
func describe(src string) string {
	var parts []string
	for _, line := range strings.Split(src, "\n") {
		line = strings.TrimRight(line, "\r")
		if !strings.HasPrefix(line, "#") {
			break
		}
		text := strings.TrimPrefix(line, "#")
		if strings.TrimSpace(text) == "" || strings.HasPrefix(text, "   ") {
			break
		}
		parts = append(parts, strings.TrimSpace(text))
	}
	return strings.Join(parts, " ")
}

// title turns "backend-ci" into "Backend CI".
func title(id string) string {
	words := strings.Fields(strings.NewReplacer("-", " ", "_", " ").Replace(id))
	for i, w := range words {
		switch strings.ToLower(w) {
		case "ci", "cd", "api", "ui":
			words[i] = strings.ToUpper(w)
		default:
			if i == 0 {
				words[i] = strings.ToUpper(w[:1]) + w[1:]
			}
		}
	}
	if len(words) == 0 {
		return id
	}
	return strings.Join(words, " ")
}
