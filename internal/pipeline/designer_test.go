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

func TestDesignerCommitStatusRoundTrip(t *testing.T) {
	for _, in := range []string{
		"commit_status: false\njobs:\n  a:\n    steps: [echo]\n",
		"commit_status:\n  context: ci/x\n  provider: gitea\njobs:\n  a:\n    steps: [echo]\n",
	} {
		s, order, _, err := Decode([]byte(in))
		if err != nil {
			t.Fatal(err)
		}
		out, err := Render(s, order)
		if err != nil {
			t.Fatal(err)
		}
		again, err := Parse([]byte(out))
		if err != nil {
			t.Fatalf("re-parse:\n%s\n%v", out, err)
		}
		if *again.CommitStatus != *s.CommitStatus {
			t.Errorf("round trip changed commit_status: %+v -> %+v\n%s", s.CommitStatus, again.CommitStatus, out)
		}
	}
}

func TestDesignerParallelRoundTrip(t *testing.T) {
	src := "jobs:\n  a:\n    steps:\n      - npm ci\n      - name: Checks\n        fail_fast: true\n        parallel:\n          - npm run lint\n          - { name: unit, run: npm test }\n"
	s, order, problems, err := Decode([]byte(src))
	if err != nil || len(problems) > 0 {
		t.Fatal(err, problems)
	}
	out, err := Render(s, order)
	if err != nil {
		t.Fatal(err)
	}
	back, err := Parse([]byte(out))
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	g := back.Jobs["a"].Steps[1]
	if !g.FailFast || len(g.Parallel) != 2 || g.Parallel[0].Run != "npm run lint" || g.Parallel[1].Name != "unit" {
		t.Fatalf("round trip lost the group:\n%s", out)
	}
	if !strings.Contains(out, "- npm run lint") {
		t.Errorf("plain child should render as a bare string:\n%s", out)
	}
}
