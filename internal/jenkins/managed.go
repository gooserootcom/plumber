package jenkins

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Managed runs a Jenkins controller in Docker purely as a plugin host.
type Managed struct {
	Container string // container name
	Image     string // e.g. jenkins/jenkins:lts-jdk21
	Port      int    // host port bound on 127.0.0.1
	User      string
	Password  string
	DataDir   string   // Plumber data dir (init scripts live here)
	WorkDir   string   // agent work dir, bind-mounted at the same path
	Plugins   []string // installed on first boot
}

// BasePlugins are required for the bridge to work.
var BasePlugins = []string{"workflow-aggregator", "pipeline-utility-steps", "junit", "credentials-binding", "timestamper"}

const initGroovy = `import jenkins.model.*
import hudson.security.*
def j = Jenkins.get()
def user = System.getenv('GOOSE_JENKINS_USER')
def pass = System.getenv('GOOSE_JENKINS_PASSWORD')
def realm = j.getSecurityRealm()
if (!(realm instanceof HudsonPrivateSecurityRealm)) {
  realm = new HudsonPrivateSecurityRealm(false)
  j.setSecurityRealm(realm)
}
def u = realm.getUser(user)
if (u == null) { realm.createAccount(user, pass) } else {
  u.addProperty(HudsonPrivateSecurityRealm.Details.fromPlainPassword(pass))
}
def strategy = new FullControlOnceLoggedInAuthorizationStrategy()
strategy.setAllowAnonymousRead(false)
j.setAuthorizationStrategy(strategy)
j.setNumExecutors(Integer.parseInt(System.getenv('GOOSE_JENKINS_EXECUTORS') ?: '4'))
j.setSystemMessage('Managed by Plumber - plugin host for Jenkins bridge steps.')
j.save()
`

// URL returns the controller URL.
func (m *Managed) URL() string { return fmt.Sprintf("http://127.0.0.1:%d", m.Port) }

// Status returns "running", "stopped", "missing" or an error string.
func (m *Managed) Status(ctx context.Context) string {
	out, err := exec.CommandContext(ctx, "docker", "inspect", "-f", "{{.State.Status}}", m.Container).CombinedOutput()
	if err != nil {
		if strings.Contains(string(out), "No such") {
			return "missing"
		}
		if _, lerr := exec.LookPath("docker"); lerr != nil {
			return "docker-unavailable"
		}
		return "missing"
	}
	return strings.TrimSpace(string(out))
}

// Start creates (or starts) the controller container.
func (m *Managed) Start(ctx context.Context) error {
	if _, err := exec.LookPath("docker"); err != nil {
		return fmt.Errorf("docker is required for the managed Jenkins bridge")
	}
	switch m.Status(ctx) {
	case "running":
		return nil
	case "exited", "created", "paused":
		return run(ctx, "docker", "start", m.Container)
	}
	initDir := filepath.Join(m.DataDir, "jenkins", "init.groovy.d")
	if err := os.MkdirAll(initDir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(initDir, "goose-security.groovy"), []byte(initGroovy), 0o644); err != nil {
		return err
	}
	if err := os.MkdirAll(m.WorkDir, 0o777); err != nil {
		return err
	}
	plugins := append(append([]string{}, BasePlugins...), m.Plugins...)
	image := m.Image
	if image == "" {
		image = "jenkins/jenkins:lts-jdk21"
	}
	absInit, _ := filepath.Abs(initDir)
	absWork, _ := filepath.Abs(m.WorkDir)
	args := []string{"run", "-d", "--name", m.Container, "--restart", "unless-stopped",
		"-p", fmt.Sprintf("127.0.0.1:%d:8080", m.Port),
		"-v", m.Container + "-home:/var/jenkins_home",
		"-v", absInit + ":/usr/share/jenkins/ref/init.groovy.d:ro",
		"-v", absWork + ":" + absWork,
		"-e", "JAVA_OPTS=-Djenkins.install.runSetupWizard=false -Dhudson.model.DirectoryBrowserSupport.CSP=",
		"-e", "GOOSE_JENKINS_USER=" + m.User,
		"-e", "GOOSE_JENKINS_PASSWORD=" + m.Password,
		"--label", "goosecicd=jenkins-bridge",
		"--entrypoint", "bash",
		image, "-c",
		"jenkins-plugin-cli --plugins " + strings.Join(plugins, " ") + " && exec /usr/bin/tini -- /usr/local/bin/jenkins.sh",
	}
	return run(ctx, "docker", args...)
}

// Stop stops the controller.
func (m *Managed) Stop(ctx context.Context) error { return run(ctx, "docker", "stop", m.Container) }

// Remove deletes the container (the home volume is kept).
func (m *Managed) Remove(ctx context.Context) error {
	_ = run(ctx, "docker", "rm", "-f", m.Container)
	return nil
}

// Logs returns the tail of the container log.
func (m *Managed) Logs(ctx context.Context, lines int) string {
	out, _ := exec.CommandContext(ctx, "docker", "logs", "--tail", fmt.Sprint(lines), m.Container).CombinedOutput()
	return string(out)
}

// WaitReady polls until the controller answers authenticated requests.
func (m *Managed) WaitReady(ctx context.Context, timeout time.Duration) error {
	c := New(Config{URL: m.URL(), User: m.User, Token: m.Password})
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := c.Ping(ctx); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
	return fmt.Errorf("jenkins did not become ready within %s", timeout)
}

func run(ctx context.Context, name string, args ...string) error {
	var buf bytes.Buffer
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout, cmd.Stderr = &buf, &buf
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s %s: %v: %s", name, args[0], err, strings.TrimSpace(buf.String()))
	}
	return nil
}
