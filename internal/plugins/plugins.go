// Package plugins describes Plumber step plugins (`uses:`).
//
// Three kinds exist:
//   - built-in plugins implemented in the runner (checkout, docker-build, slack…)
//   - manifest plugins: small YAML files that wrap a script, a container image or a
//     Jenkins snippet, registered through the UI/API
//   - Jenkins plugins, reached through the bridge with `uses: jenkins` or `uses: jenkins/<step>`
package plugins

import (
	"fmt"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Input documents one plugin input (`with:` key).
type Input struct {
	Name        string `yaml:"-" json:"name"`
	Description string `yaml:"description" json:"description"`
	Required    bool   `yaml:"required" json:"required"`
	Default     string `yaml:"default" json:"default,omitempty"`
}

// Info describes a plugin for the catalogue.
type Info struct {
	Name        string  `json:"name"`
	Kind        string  `json:"kind"` // builtin | manifest | jenkins
	Description string  `json:"description"`
	Inputs      []Input `json:"inputs"`
	Example     string  `json:"example"`
	Category    string  `json:"category"`
}

// Manifest is a user-defined plugin.
//
//	name: semver-tag
//	description: Tag the repo with the next version
//	inputs:
//	  bump: { description: major|minor|patch, default: patch }
//	image: alpine/git:2.45          # optional (docker only)
//	run: |
//	  echo "bumping $INPUT_BUMP"
//
// or, to package a Jenkins plugin step:
//
//	jenkins: |
//	  recordIssues tools: [checkStyle(pattern: '${{ inputs.pattern }}')]
type Manifest struct {
	Name        string            `yaml:"name" json:"name"`
	Description string            `yaml:"description" json:"description"`
	Category    string            `yaml:"category" json:"category"`
	Inputs      map[string]Input  `yaml:"inputs" json:"inputs"`
	Image       string            `yaml:"image" json:"image,omitempty"`
	Run         string            `yaml:"run" json:"run,omitempty"`
	Jenkins     string            `yaml:"jenkins" json:"jenkins,omitempty"`
	Env         map[string]string `yaml:"env" json:"env,omitempty"`
}

// ParseManifest parses and validates a manifest.
func ParseManifest(src string) (*Manifest, error) {
	var m Manifest
	dec := yaml.NewDecoder(strings.NewReader(src))
	dec.KnownFields(true)
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("manifest: %w", err)
	}
	if m.Name == "" {
		return nil, fmt.Errorf("manifest: name is required")
	}
	for _, r := range m.Name {
		if !(r == '-' || r == '_' || r == '/' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9') {
			return nil, fmt.Errorf("manifest: name may contain lowercase letters, digits, '-', '_' and '/'")
		}
	}
	if IsBuiltin(m.Name) || m.Name == "jenkins" || strings.HasPrefix(m.Name, "jenkins/") {
		return nil, fmt.Errorf("manifest: %q is reserved", m.Name)
	}
	if (m.Run == "") == (m.Jenkins == "") {
		return nil, fmt.Errorf("manifest: exactly one of 'run' or 'jenkins' is required")
	}
	return &m, nil
}

// Info converts a manifest to catalogue info.
func (m *Manifest) Info() Info {
	in := make([]Input, 0, len(m.Inputs))
	for k, v := range m.Inputs {
		v.Name = k
		in = append(in, v)
	}
	sort.Slice(in, func(i, j int) bool { return in[i].Name < in[j].Name })
	cat := m.Category
	if cat == "" {
		cat = "Custom"
	}
	ex := "- uses: " + m.Name
	if len(in) > 0 {
		ex += "\n  with:"
		for _, i := range in {
			v := i.Default
			if v == "" {
				v = "..."
			}
			ex += "\n    " + i.Name + ": " + v
		}
	}
	return Info{Name: m.Name, Kind: "manifest", Description: m.Description, Inputs: in, Example: ex, Category: cat}
}

// Builtins is the catalogue of runner-native plugins.
var Builtins = []Info{
	{
		Name: "checkout", Kind: "builtin", Category: "Source",
		Description: "Clone a git repository. The pipeline repository is checked out automatically; use this for additional repositories or a different ref.",
		Inputs: []Input{
			{Name: "repo", Description: "Repository URL (default: the pipeline repository)"},
			{Name: "ref", Description: "Branch, tag or commit"},
			{Name: "path", Description: "Destination directory inside the workspace", Default: "."},
			{Name: "credential", Description: "Secret holding a token or SSH private key"},
			{Name: "depth", Description: "Clone depth (0 = full)", Default: "50"},
			{Name: "submodules", Description: "Initialise submodules", Default: "false"},
		},
		Example: "- uses: checkout\n  with:\n    repo: https://github.com/acme/infra.git\n    path: infra",
	},
	{
		Name: "docker-build", Kind: "builtin", Category: "Containers",
		Description: "Build (and optionally push) a Docker image using the host Docker daemon.",
		Inputs: []Input{
			{Name: "image", Description: "Image name, e.g. ghcr.io/acme/web", Required: true},
			{Name: "tags", Description: "Comma separated tags", Default: "latest"},
			{Name: "context", Description: "Build context", Default: "."},
			{Name: "dockerfile", Description: "Dockerfile path", Default: "Dockerfile"},
			{Name: "build_args", Description: "Map of build arguments"},
			{Name: "platform", Description: "Target platform, e.g. linux/amd64"},
			{Name: "push", Description: "Push after build", Default: "false"},
			{Name: "registry", Description: "Registry host for login"},
			{Name: "username", Description: "Registry username"},
			{Name: "password", Description: "Registry password (use a secret)"},
		},
		Example: "- uses: docker-build\n  with:\n    image: ghcr.io/acme/web\n    tags: ${{ commit.short }},latest\n    push: true\n    registry: ghcr.io\n    username: acme-bot\n    password: ${{ secrets.GHCR_TOKEN }}",
	},
	{
		Name: "junit", Kind: "builtin", Category: "Testing",
		Description: "Publish JUnit XML reports to the run's Tests tab. Fails the step on test failures unless allow_failures is true.",
		Inputs: []Input{
			{Name: "path", Description: "Glob of report files", Required: true},
			{Name: "allow_failures", Description: "Do not fail on failed tests", Default: "false"},
		},
		Example: "- uses: junit\n  with:\n    path: \"reports/**/*.xml\"",
	},
	{
		Name: "upload-artifact", Kind: "builtin", Category: "Artifacts",
		Description: "Upload files as run artifacts immediately (the job-level `artifacts:` uploads at the end).",
		Inputs:      []Input{{Name: "path", Description: "File glob(s), comma separated", Required: true}},
		Example:     "- uses: upload-artifact\n  with:\n    path: dist/*.tar.gz",
	},
	{
		Name: "slack", Kind: "builtin", Category: "Notifications",
		Description: "Post a message to a Slack incoming webhook.",
		Inputs: []Input{
			{Name: "webhook", Description: "Webhook URL (use a secret)", Required: true},
			{Name: "message", Description: "Message text (Slack mrkdwn)", Required: true},
		},
		Example: "- uses: slack\n  with:\n    webhook: ${{ secrets.SLACK_WEBHOOK }}\n    message: \"Deployed *${{ pipeline.name }}* #${{ run.number }}\"",
	},
	{
		Name: "http", Kind: "builtin", Category: "Integrations",
		Description: "Send an HTTP request, e.g. to trigger a deployment hook. Fails on unexpected status.",
		Inputs: []Input{
			{Name: "url", Description: "Request URL", Required: true},
			{Name: "method", Description: "HTTP method", Default: "POST"},
			{Name: "body", Description: "Request body"},
			{Name: "headers", Description: "Map of headers"},
			{Name: "expect", Description: "Expected status codes, comma separated", Default: "200,201,202,204"},
		},
		Example: "- uses: http\n  with:\n    url: https://deploy.example.com/hook\n    body: '{\"ref\": \"${{ commit.sha }}\"}'",
	},
	{
		Name: "ssh", Kind: "builtin", Category: "Deployment",
		Description: "Deploy to servers over SSH: upload files and run a script on one or more hosts (built-in client, no ssh binary needed). Stops at the first failing host.",
		Inputs: []Input{
			{Name: "host", Description: "Host or comma-separated hosts (host or host:port)", Required: true},
			{Name: "user", Description: "SSH user", Required: true},
			{Name: "key", Description: "Private key, PEM/OpenSSH (use a secret)"},
			{Name: "passphrase", Description: "Key passphrase (use a secret)"},
			{Name: "password", Description: "Password auth (prefer a key)"},
			{Name: "port", Description: "SSH port", Default: "22"},
			{Name: "script", Description: "Commands to run on the server (bash or sh, set -e)"},
			{Name: "upload", Description: "Files/dirs to copy first, `local:remote_dir`, comma separated"},
			{Name: "env", Description: "Map of variables exported before the script"},
			{Name: "fingerprint", Description: "Expected host key, e.g. SHA256:… (recommended)"},
			{Name: "known_hosts", Description: "known_hosts content to verify host keys"},
			{Name: "connect_timeout", Description: "Connection timeout", Default: "30s"},
		},
		Example: "- uses: ssh\n  with:\n    host: ${{ secrets.DEPLOY_HOST }}\n    user: deploy\n    key: ${{ secrets.DEPLOY_SSH_KEY }}\n    upload: dist:/srv/app/releases/${{ run.number }}\n    script: |\n      ln -sfn /srv/app/releases/${{ run.number }} /srv/app/current\n      sudo systemctl restart app",
	},
	{
		Name: "terraform", Kind: "builtin", Category: "Infrastructure",
		Description: "Run Terraform: init, then validate, fmt, plan, apply, destroy or output. `plan` sets the output has_changes and uploads tfplan.txt; `apply` exposes Terraform outputs as job outputs. Uses terraform on the agent or the hashicorp/terraform image.",
		Inputs: []Input{
			{Name: "command", Description: "init | validate | fmt | plan | apply | destroy | output", Default: "plan"},
			{Name: "dir", Description: "Directory with the configuration", Default: "."},
			{Name: "workspace", Description: "Terraform workspace (created if missing)"},
			{Name: "vars", Description: "Map of variables (passed as TF_VAR_*)"},
			{Name: "var_files", Description: "Comma separated .tfvars files"},
			{Name: "backend_config", Description: "Comma separated key=value backend settings"},
			{Name: "destroy", Description: "With plan: plan a destroy", Default: "false"},
			{Name: "upgrade", Description: "init -upgrade", Default: "false"},
			{Name: "args", Description: "Extra arguments for the command"},
			{Name: "image", Description: "Container image to use instead of the local binary", Default: "hashicorp/terraform:1.9"},
		},
		Example: "- uses: terraform\n  env:\n    AWS_ACCESS_KEY_ID: ${{ secrets.AWS_ACCESS_KEY_ID }}\n    AWS_SECRET_ACCESS_KEY: ${{ secrets.AWS_SECRET_ACCESS_KEY }}\n  with:\n    command: plan\n    dir: infra\n    workspace: staging\n    vars: { instance_count: 2 }",
	},
	{
		Name: "ansible", Kind: "builtin", Category: "Infrastructure",
		Description: "Run an Ansible playbook. Inventory can be a file, a comma-separated host list or inline INI. Uses ansible-playbook on the agent or the alpine/ansible image.",
		Inputs: []Input{
			{Name: "playbook", Description: "Playbook path", Required: true},
			{Name: "inventory", Description: "Inventory file, host list (a,b) or inline INI"},
			{Name: "private_key", Description: "SSH private key (use a secret)"},
			{Name: "user", Description: "Remote user"},
			{Name: "become", Description: "Run with privilege escalation", Default: "false"},
			{Name: "extra_vars", Description: "Map (or JSON string) of extra variables"},
			{Name: "limit", Description: "Limit to hosts/groups"},
			{Name: "tags", Description: "Only run these tags"},
			{Name: "check", Description: "Dry run (--check --diff)", Default: "false"},
			{Name: "vault_password", Description: "Ansible Vault password (use a secret)"},
			{Name: "requirements", Description: "ansible-galaxy requirements file to install first"},
			{Name: "host_key_checking", Description: "Verify SSH host keys", Default: "false"},
			{Name: "args", Description: "Extra ansible-playbook arguments"},
			{Name: "image", Description: "Container image to use instead of the local binary", Default: "alpine/ansible:latest"},
		},
		Example: "- uses: ansible\n  with:\n    playbook: deploy/site.yml\n    inventory: |\n      [web]\n      10.0.0.10\n      10.0.0.11\n    user: deploy\n    private_key: ${{ secrets.DEPLOY_SSH_KEY }}\n    become: true\n    extra_vars: { version: \"${{ commit.short }}\" }",
	},
	{
		Name: "sonarqube", Kind: "builtin", Category: "Code quality",
		Description: "Analyse the code with SonarQube / SonarCloud and (by default) fail the step when the quality gate fails. Uses sonar-scanner on the agent or the sonarsource/sonar-scanner-cli image.",
		Inputs: []Input{
			{Name: "host_url", Description: "SonarQube URL, e.g. https://sonar.example.com", Required: true},
			{Name: "token", Description: "Analysis token (use a secret)"},
			{Name: "project_key", Description: "Project key (or use sonar-project.properties)"},
			{Name: "sources", Description: "Source directories, comma separated"},
			{Name: "organization", Description: "Organization (SonarCloud)"},
			{Name: "version", Description: "Project version (default: run number)"},
			{Name: "wait_quality_gate", Description: "Wait for and enforce the quality gate", Default: "true"},
			{Name: "quality_gate_timeout", Description: "Seconds to wait for the quality gate", Default: "300"},
			{Name: "args", Description: "Extra -D arguments, comma separated"},
			{Name: "image", Description: "Container image to use instead of the local binary", Default: "sonarsource/sonar-scanner-cli:latest"},
		},
		Example: "- uses: sonarqube\n  with:\n    host_url: https://sonar.example.com\n    token: ${{ secrets.SONAR_TOKEN }}\n    project_key: acme-web\n    sources: src",
	},
	{
		Name: "trivy", Kind: "builtin", Category: "Code quality",
		Description: "Security scan with Trivy: dependency vulnerabilities, leaked secrets and IaC misconfigurations in the workspace, or a built Docker image. Fails on findings at the chosen severity. Uses trivy on the agent or the aquasec/trivy image.",
		Inputs: []Input{
			{Name: "scan_type", Description: "fs | image | config | repo | rootfs | sbom", Default: "fs"},
			{Name: "target", Description: "Path, or image reference for scan_type image", Default: "."},
			{Name: "severity", Description: "Severities that count as findings", Default: "HIGH,CRITICAL"},
			{Name: "scanners", Description: "For fs/repo: vuln, secret, misconfig, license", Default: "vuln,secret,misconfig"},
			{Name: "fail_on_findings", Description: "Fail the step when findings exist", Default: "true"},
			{Name: "ignore_unfixed", Description: "Skip vulnerabilities without a fix", Default: "false"},
			{Name: "format", Description: "table | json | sarif | cyclonedx | spdx-json"},
			{Name: "output", Description: "Write the report to this file (uploaded as an artifact)"},
			{Name: "skip_dirs", Description: "Directories to skip, comma separated"},
			{Name: "args", Description: "Extra trivy arguments"},
			{Name: "image", Description: "Container image to use instead of the local binary", Default: "aquasec/trivy:latest"},
		},
		Example: "- uses: trivy\n  with:\n    scan_type: image\n    target: ghcr.io/acme/web:${{ commit.short }}\n    severity: CRITICAL\n    ignore_unfixed: true",
	},
	{
		Name: "jenkins", Kind: "jenkins", Category: "Jenkins bridge",
		Description: "Run any Jenkins Pipeline snippet (any installed Jenkins plugin step) against this job's workspace through the Jenkins bridge.",
		Inputs: []Input{
			{Name: "script", Description: "Pipeline steps, e.g. `junit 'target/*.xml'`, or a full declarative pipeline", Required: true},
			{Name: "plugins", Description: "Jenkins plugins this snippet needs (checked before running)"},
		},
		Example: "- uses: jenkins\n  with:\n    plugins: [warnings-ng]\n    script: |\n      recordIssues tools: [eslint(pattern: 'eslint.xml')]",
	},
	{
		Name: "jenkins/<step>", Kind: "jenkins", Category: "Jenkins bridge",
		Description: "Call a single Jenkins plugin step with named arguments, e.g. `uses: jenkins/archiveArtifacts`. `with:` becomes the step's named arguments.",
		Inputs:      []Input{{Name: "<argument>", Description: "Any named argument of the Jenkins step; use `_` for a single positional argument"}},
		Example:     "- uses: jenkins/publishHTML\n  with:\n    target:\n      reportDir: coverage\n      reportFiles: index.html\n      reportName: Coverage",
	},
}

// IsBuiltin reports whether name is a built-in plugin.
func IsBuiltin(name string) bool {
	switch name {
	case "checkout", "docker-build", "junit", "upload-artifact", "slack", "http", "ssh", "terraform", "ansible", "sonarqube", "trivy":
		return true
	}
	return false
}
