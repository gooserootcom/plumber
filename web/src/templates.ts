// Starter goose.yml templates shown when creating a pipeline.
export interface Template { id: string; name: string; icon: string; description: string; yaml: string }

export const templates: Template[] = [
  {
    id: 'starter', name: 'Starter', icon: 'sparkle', description: 'Build → test → deploy with an approval gate.',
    yaml: `name: my-app

on:
  push: { branches: [main] }
  pull_request: {}
  manual: true

params:
  - name: environment
    type: choice
    options: [staging, production]

jobs:
  build:
    steps:
      - echo "Building commit \${{ commit.short }} on \${{ branch }}"
      - mkdir -p dist && date > dist/build.txt
    artifacts: [dist/**]

  test:
    needs: build
    steps:
      - echo "Running tests"

  deploy:
    needs: test
    if: branch == 'main'
    approval:
      message: Deploy to \${{ params.environment }}?
    steps:
      - echo "Deploying to \${{ params.environment }}"
`,
  },
  {
    id: 'node', name: 'Node.js', icon: 'code', description: 'npm ci, lint and tests on a Node version matrix, with caching.',
    yaml: `name: node-app

on:
  push: { branches: [main, "release/*"] }
  pull_request: {}

jobs:
  test:
    image: node:\${{ matrix.node }}
    matrix:
      node: ["20", "22"]
    cache:
      key: npm-\${{ matrix.node }}-\${{ hashFiles('package-lock.json') }}
      paths: [node_modules]
    steps:
      - npm ci
      - npm run lint --if-present
      - npm test
    tests: [reports/**/*.xml]

  build:
    needs: test
    image: node:22
    steps:
      - npm ci
      - npm run build
    artifacts: [dist/**]
`,
  },
  {
    id: 'go', name: 'Go', icon: 'box', description: 'go vet, race tests and a cross-compiled release binary.',
    yaml: `name: go-service

on:
  push: { branches: [main] }
  tag: { branches: ["v*"] }
  pull_request: {}

defaults:
  image: golang:1.23

jobs:
  test:
    steps:
      - go vet ./...
      - go test -race -coverprofile=coverage.out ./...
    artifacts: [coverage.out]

  release:
    needs: test
    if: tag != ''
    matrix:
      goos: [linux, darwin]
      goarch: [amd64, arm64]
    steps:
      - GOOS=\${{ matrix.goos }} GOARCH=\${{ matrix.goarch }} go build -o dist/app-\${{ matrix.goos }}-\${{ matrix.goarch }} .
    artifacts: [dist/*]
`,
  },
  {
    id: 'docker', name: 'Docker image', icon: 'layers', description: 'Build and push an image, then notify Slack.',
    yaml: `name: container

on:
  push: { branches: [main] }

jobs:
  image:
    steps:
      - uses: docker-build
        with:
          image: ghcr.io/acme/app
          tags: \${{ commit.short }},latest
          push: true
          registry: ghcr.io
          username: acme-bot
          password: \${{ secrets.GHCR_TOKEN }}

notify:
  - slack: \${{ secrets.SLACK_WEBHOOK }}
    on: [failure, fixed]
`,
  },
  {
    id: 'jenkins', name: 'Jenkins plugins', icon: 'link', description: 'Use Jenkins plugin steps through the Jenkins bridge.',
    yaml: `name: with-jenkins-plugins

on:
  push: { branches: [main] }

jobs:
  test:
    steps:
      - name: Run tests
        run: |
          mkdir -p reports
          echo '<testsuite name="demo"><testcase name="works"/></testsuite>' > reports/TEST-demo.xml
      # Any Jenkins plugin step, called with named arguments:
      - uses: jenkins/junit
        with:
          testResults: reports/*.xml
      # Or a free-form Pipeline snippet using installed plugins:
      - uses: jenkins
        with:
          plugins: [pipeline-utility-steps]
          script: |
            def files = findFiles(glob: 'reports/*.xml')
            echo "Found \${files.length} report(s)"
`,
  },
]
