package pipeline

import (
	"strings"
	"testing"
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
