---
title: Jenkins bridge & migration
section: integrations
order: 20
summary: Use Jenkins plugins as steps, and convert declarative Jenkinsfiles to goose.yml.
---

Jenkins plugins are JARs that need the Jenkins runtime, so Plumber doesn't load them itself. It uses
a Jenkins controller as a **plugin host** and runs individual steps there, on the Plumber job's
workspace.

## Setting up the bridge

Under **Plugins → Jenkins bridge** (admin), choose a mode:

| Mode | How it works |
|---|---|
| **Managed** | Plumber starts `jenkins/jenkins:lts` in Docker, bound to 127.0.0.1, with an admin account and the Pipeline plugins, and mounts the agent work directory at the same path |
| **External** | Point Plumber at an existing Jenkins: URL, user, API token, optional path mapping and node label |

The same page searches the live Jenkins update center (1,900+ plugins), installs and uninstalls
plugins, and restarts the controller.

## Using Jenkins steps

```yaml
steps:
  - uses: jenkins/junit                     # one step; with: becomes named arguments
    with: { testResults: "reports/*.xml" }
  - uses: jenkins                           # any Pipeline snippet
    with:
      plugins: [warnings-ng]                # checked as installed before running
      script: recordIssues tools: [eslint(pattern: 'eslint.xml')]
```

Each such step becomes a short-lived Pipeline job on the controller. Its console streams into the
Plumber log, and Jenkins' result decides the step: SUCCESS passes; UNSTABLE and FAILURE fail it.
To tolerate UNSTABLE (for example a warnings threshold), add `continue_on_error: true` to the step.

## Importing a Jenkinsfile

**New pipeline → Import Jenkinsfile**, or on the command line:

```bash
goose import Jenkinsfile > goose.yml
```

| Jenkins | goose.yml |
|---|---|
| `stage` | a job; sequential stages become `needs` |
| `parallel` stages | sibling jobs that run at the same time |
| `when` | `if:` |
| `input` | `approval:` |
| `post { always / failure }` | jobs with `if: always()` / `if: failure()` |
| `environment` + `credentials()` | `env:` + `${{ secrets.… }}` |
| `sh` / `bat` steps | shell steps |
| any other step | a `uses: jenkins` bridge step, unchanged |

## Limitations

- Sharing the workspace needs the controller to see the agent's filesystem. That's true for the
  built-in agent in managed mode. Bridge steps from remote agents see the controller's own
  workspace.
- Scripted (non-declarative) Jenkinsfiles aren't converted. Wrap them in a `uses: jenkins` step.
