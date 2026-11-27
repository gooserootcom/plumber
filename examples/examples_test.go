package examples

import (
	"testing"

	"goosecicd/internal/pipeline"
)

// Every embedded example must parse and validate, and carry a description.
func TestExamplesAreValid(t *testing.T) {
	list := List()
	if len(list) == 0 {
		t.Fatal("no examples embedded")
	}
	seen := map[string]bool{}
	for _, ex := range list {
		if seen[ex.ID] {
			t.Errorf("%s: duplicate example id %q", ex.File, ex.ID)
		}
		seen[ex.ID] = true
		if ex.Description == "" {
			t.Errorf("%s: missing leading comment description", ex.File)
		}
		if _, err := pipeline.Parse([]byte(ex.YAML)); err != nil {
			t.Errorf("%s: %v", ex.File, err)
		}
	}
	if !seen["demo-app"] {
		t.Error("docs/example/demo-app walkthrough is not listed")
	}
}
