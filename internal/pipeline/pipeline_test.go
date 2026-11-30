package pipeline

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const sample = `
name: web
on:
  push: { branches: [main, "release/*"] }
  cron: "0 2 * * *"
params:
  - { name: target, type: choice, options: [staging, prod] }
env: { CI: "true" }
defaults: { image: alpine:3.20, timeout: 10m }
jobs:
  test:
    matrix: { node: ["18", "20"] }
    steps:
      - npm test
      - name: lint
        run: npm run lint
  build:
    needs: test
    steps: [make build]
  deploy:
    needs: [build]
    if: branch == 'main' && params.target == 'prod'
    approval: { message: "ship it?" }
    steps:
      - uses: jenkins/junit
        with: { testResults: "reports/*.xml" }
`

func TestParse(t *testing.T) {
	s, err := Parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(s.Order(), ","); got != "test,build,deploy" {
		t.Fatalf("order = %s", got)
	}
	if s.Jobs["test"].Steps[0].Run != "npm test" || s.Defaults.Timeout.D().Minutes() != 10 {
		t.Fatal("decode mismatch")
	}
	if n := len(MatrixCombos(s.Jobs["test"].Matrix)); n != 2 {
		t.Fatalf("combos = %d", n)
	}
}

func TestValidate(t *testing.T) {
	_, err := Parse([]byte("jobs:\n  a: { needs: b, steps: [x] }\n  b: { needs: a, steps: [y] }\n"))
	if err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("want cycle error, got %v", err)
	}
	_, err = Parse([]byte("jobs:\n  a: { stepz: [x] }\n"))
	if err == nil {
		t.Fatal("want unknown field error")
	}
}

func TestExpr(t *testing.T) {
	ctx := &Context{Vars: map[string]any{
		"branch": "main", "params": map[string]string{"n": "3"}, "status": "failure",
	}}
	cases := map[string]bool{
		"branch == 'main'":                               true,
		"branch != 'main' || params.n > 2":               true,
		"!(branch == 'dev') && startsWith(branch, 'ma')": true,
		"failure()":                           true,
		"success()":                           false,
		"matches('release/1.2', 'release/*')": true,
		"contains('Hello World', 'world')":    true,
		"params.missing == ''":                true,
	}
	for src, want := range cases {
		got, err := EvalBool(src, ctx)
		if err != nil || got != want {
			t.Errorf("%s = %v (%v), want %v", src, got, err, want)
		}
	}
	out, err := Interpolate("deploy ${{ branch }} #${{ params.n }}", ctx)
	if err != nil || out != "deploy main #3" {
		t.Fatalf("interpolate = %q %v", out, err)
	}
	if !MatchAny([]string{"main", "release/**"}, "release/a/b") || MatchAny([]string{"*", "!wip/*"}, "wip/x") {
		t.Fatal("glob filters")
	}
}

const jenkinsfile = `
pipeline {
  agent { docker { image 'maven:3.9-eclipse-temurin-21' } }
  parameters {
    choice(name: 'ENV', choices: ['dev', 'prod'], description: 'Target')
    booleanParam(name: 'SKIP_TESTS', defaultValue: false)
  }
  environment {
    APP = 'shop'
    TOKEN = credentials('deploy-token')
  }
  triggers { cron('H 2 * * *') }
  stages {
    stage('Build') {
      steps {
        sh 'mvn -B package'
        archiveArtifacts artifacts: 'target/*.jar', fingerprint: true
      }
    }
    stage('Test') {
      parallel {
        stage('Unit') { steps { sh "mvn test" ; junit 'target/surefire-reports/*.xml' } }
        stage('Lint') { steps { echo "linting ${params.ENV}" } }
      }
    }
    stage('Deploy') {
      when { branch 'main' }
      input { message 'Deploy?' }
      steps {
        sh """
          ./deploy.sh ${params.ENV}
        """
      }
    }
  }
  post { failure { slackSend channel: '#ci', message: 'failed' } }
}
`

func TestImportJenkinsfile(t *testing.T) {
	out, warns, err := ImportJenkinsfile(jenkinsfile)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Parse([]byte(out))
	if err != nil {
		t.Fatalf("imported yaml invalid: %v\n%s", err, out)
	}
	if s.Defaults.Image != "maven:3.9-eclipse-temurin-21" {
		t.Errorf("image = %q", s.Defaults.Image)
	}
	if len(s.Jobs) != 5 {
		t.Errorf("jobs = %d\n%s", len(s.Jobs), out)
	}
	dep := s.Jobs["deploy"]
	if dep == nil || dep.Approval == nil || dep.If != "branch == 'main'" || len(dep.Needs) != 2 {
		t.Errorf("deploy job wrong: %+v\n%s", dep, out)
	}
	if s.Jobs["unit"].Steps[1].Uses != "jenkins" {
		t.Errorf("junit should map to jenkins bridge:\n%s", out)
	}
	if s.Env["TOKEN"] != "${{ secrets.DEPLOY_TOKEN }}" || len(warns) == 0 {
		t.Errorf("credentials mapping: %v %v", s.Env, warns)
	}
	if !strings.Contains(s.Jobs["deploy"].Steps[0].Run, "${{ params.ENV }}") {
		t.Errorf("param conversion: %q", s.Jobs["deploy"].Steps[0].Run)
	}
}

func TestCommitStatusConfig(t *testing.T) {
	base := "jobs:\n  a: { steps: [echo] }\n"
	s, err := Parse([]byte(base))
	if err != nil || !s.CommitStatus.Enabled() {
		t.Fatalf("default must be enabled: %v", err)
	}
	s, err = Parse([]byte("commit_status: false\n" + base))
	if err != nil || s.CommitStatus.Enabled() {
		t.Fatalf("false must disable: %v %+v", err, s.CommitStatus)
	}
	s, err = Parse([]byte("commit_status: { context: ci/x, provider: gitlab, api_url: https://g/api/v4, token: t }\n" + base))
	if err != nil || s.CommitStatus.Context != "ci/x" || s.CommitStatus.Provider != "gitlab" || !s.CommitStatus.Enabled() {
		t.Fatalf("mapping: %v %+v", err, s.CommitStatus)
	}
	if _, err = Parse([]byte("commit_status: { provider: svn }\n" + base)); err == nil || !strings.Contains(err.Error(), "commit_status.provider") {
		t.Fatalf("bad provider must fail: %v", err)
	}
	if _, err = Parse([]byte("commit_status: { contxt: x }\n" + base)); err == nil || !strings.Contains(err.Error(), "contxt") {
		t.Fatalf("unknown key must fail: %v", err)
	}
	if _, err = Parse([]byte("commit_status: maybe\n" + base)); err == nil {
		t.Fatal("non-bool scalar must fail")
	}
	out, _ := yaml.Marshal(&Spec{CommitStatus: &CommitStatus{Disabled: true}, Jobs: map[string]*Job{}})
	if !strings.Contains(string(out), "commit_status: false") {
		t.Fatalf("disabled must marshal as false:\n%s", out)
	}
}

func TestParallelGroups(t *testing.T) {
	s, err := Parse([]byte(`
jobs:
  a:
    steps:
      - npm ci
      - name: Checks
        fail_fast: true
        parallel:
          - npm run lint
          - { name: unit, run: npm test, retry: 1 }
`))
	if err != nil {
		t.Fatal(err)
	}
	g := s.Jobs["a"].Steps[1]
	if !g.IsGroup() || len(g.Parallel) != 2 || !g.FailFast || g.Parallel[0].Run != "npm run lint" || g.Parallel[1].Retry != 1 {
		t.Fatalf("group parsed wrong: %+v", g)
	}
	if l := (Step{Parallel: []Step{{Run: "a"}, {Name: "b", Run: "x"}}}).Label(); l != "Parallel: a, b" {
		t.Errorf("label = %q", l)
	}
	bad := map[string]string{
		"nested":         "jobs: { a: { steps: [ { parallel: [ { parallel: [ x ] } ] } ] } }",
		"run on group":   "jobs: { a: { steps: [ { run: x, parallel: [ y ] } ] } }",
		"retry on group": "jobs: { a: { steps: [ { retry: 2, parallel: [ y ] } ] } }",
		"fail_fast step": "jobs: { a: { steps: [ { run: x, fail_fast: true } ] } }",
		"empty child":    "jobs: { a: { steps: [ { parallel: [ { name: n } ] } ] } }",
	}
	want := map[string]string{
		"nested": "cannot be nested", "run on group": "cannot have run", "retry on group": "cannot have run",
		"fail_fast step": "fail_fast only applies", "empty child": "parallel step 1 needs 'run' or 'uses'",
	}
	for name, src := range bad {
		_, err := Parse([]byte(src))
		if err == nil || !strings.Contains(err.Error(), want[name]) {
			t.Errorf("%s: err = %v, want %q", name, err, want[name])
		}
	}
}

func TestSelectParam(t *testing.T) {
	src := "params: [{ name: env, type: select, options: [dev, prod], default: prod }]\njobs: { a: { steps: [echo hi] } }\n"
	s, err := Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if p := s.Params[0]; p.Type != "choice" || len(p.Options) != 2 || p.Default != "prod" {
		t.Fatalf("param = %+v", p)
	}
	d, order, problems, err := Decode([]byte(src))
	if err != nil || len(problems) > 0 || d.Params[0].Type != "choice" {
		t.Fatalf("designer decode: %v %v", err, problems)
	}
	if out, err := Render(d, order); err != nil || !strings.Contains(out, "type: choice") {
		t.Fatalf("designer render: %v\n%s", err, out)
	}
	if _, err := Parse([]byte("params: [{ name: env, type: select }]\njobs: { a: { steps: [echo hi] } }\n")); err == nil || !strings.Contains(err.Error(), "needs options") {
		t.Fatalf("select without options: %v", err)
	}
}
