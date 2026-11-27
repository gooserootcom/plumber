package pipeline

import (
	"reflect"
	"strings"
	"testing"
)

func TestDecodeRenderRoundTrip(t *testing.T) {
	spec, order, problems, err := Decode([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	if len(problems) != 0 {
		t.Fatalf("unexpected problems: %v", problems)
	}
	if want := []string{"test", "build", "deploy"}; !reflect.DeepEqual(order, want) {
		t.Fatalf("order = %v, want %v", order, want)
	}
	out, err := Render(spec, order)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Parse([]byte(out))
	if err != nil {
		t.Fatalf("rendered YAML does not parse: %v\n%s", err, out)
	}
	if !reflect.DeepEqual(again.Jobs, spec.Jobs) || !reflect.DeepEqual(again.On, spec.On) || !reflect.DeepEqual(again.Defaults, spec.Defaults) {
		t.Fatalf("round trip changed the spec:\n%s", out)
	}
	for _, want := range []string{"\non:\n", "  - npm test\n", "branches: [main, release/*]", "timeout: 10m", "\n\n  build:\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered YAML missing %q:\n%s", want, out)
		}
	}
	if strings.Index(out, "  test:") > strings.Index(out, "  deploy:") {
		t.Errorf("job order not preserved:\n%s", out)
	}
}

func TestDecodeKeepsInvalidSpecs(t *testing.T) {
	spec, _, problems, err := Decode([]byte("jobs:\n  a:\n    needs: missing\n"))
	if err != nil {
		t.Fatal(err)
	}
	if spec.Jobs["a"] == nil || len(problems) == 0 {
		t.Fatalf("want editable spec with problems, got %v %v", spec.Jobs, problems)
	}
	if _, _, _, err := Decode([]byte("jobs: [")); err == nil {
		t.Fatal("want YAML syntax error")
	}
}

func TestRenderMultilineAndOptions(t *testing.T) {
	no := false
	s := &Spec{Jobs: map[string]*Job{"build": {
		Checkout: &no,
		Steps:    []Step{{Name: "script", Run: "make\nmake test"}, {Uses: "slack", With: map[string]any{"message": "hi"}}},
	}}, On: Triggers{PullRequest: &RefFilter{}}}
	out, err := Render(s, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"run: |-\n", "checkout: false", "pull_request: {}", "with: {message: hi}"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	if _, err := Parse([]byte(out)); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
