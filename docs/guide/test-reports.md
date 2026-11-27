---
title: Test reports & flaky tests
section: pipelines
order: 110
summary: Publish JUnit results, find flaky tests and quarantine them without hiding them.
---

Most test runners can write JUnit XML. Point `tests:` at the files:

```yaml
jobs:
  test:
    steps:
      - npx jest --ci --reporters=default --reporters=jest-junit
    tests: [junit.xml, "reports/**/*.xml"]
```

After the steps, Plumber parses every matching file and:

- prints a summary in the log: `Tests: 120 passed, 2 failed, 3 skipped`;
- lists every test case on the run's **Tests** tab, with suite, duration, failure message and
  pass, fail and skip filters;
- **fails the job** when any test failed, even if the test command exited 0.

| Runner | How to write JUnit XML |
|---|---|
| Jest | `jest-junit` reporter |
| Vitest | `--reporter=junit --outputFile=junit.xml` |
| pytest | `--junitxml=reports/junit.xml` |
| Go | `gotestsum --junitfile junit.xml` |
| Maven / Gradle | Written to `target/surefire-reports` / `build/test-results` by default |
| PHPUnit | `--log-junit junit.xml` |

To publish reports partway through, or without failing the step, use the `junit` plugin:

```yaml
- uses: junit
  with: { path: "reports/*.xml", allow_failures: "true" }
```

## Flaky tests

A flaky test passes and fails without the code changing. Plumber looks for them in each pipeline's
last 50 runs and lists them on the pipeline's **Test health** tab. A test is reported as flaky when,
in the same job, it:

- **passed and failed on the same commit**, for example a failure that went away on **Re-run** or on
  a job `retry`; or
- **flipped** between passing and failing at least twice.

Matrix variants are compared separately, so a test that always fails on one platform and passes on
another is a real bug, not flakiness, and isn't listed. A test that broke once and was then fixed
isn't listed either.

For each flaky test the tab shows why it was flagged, how often it failed, and a link to its last
failure with the error message.

## Quarantine

Quarantining a flaky test keeps your pipeline green while someone fixes it, without hiding the test:

- Maintainers click **Quarantine** on the Test health tab and can add a reason.
- A quarantined test **still runs and is reported**. Its failures show on the run's Tests tab with a
  *quarantined* badge, and the job log says
  `1 failure(s) ignored because the test is quarantined: …`.
- Its failures **don't fail the job**. Other failures still do.
- **Release** puts it back to normal once it's fixed.

Quarantine applies per pipeline and to every matrix variant of the test. Quarantining and releasing
are recorded in the audit log. Over the API:

```bash
curl -X POST https://ci.example.com/api/pipelines/42/quarantine -H "Authorization: Bearer $GOOSE_TOKEN" \
  -d '{"suite":"unit","name":"uploads a large file","reason":"times out on slow agents"}'
curl -X DELETE "https://ci.example.com/api/pipelines/42/quarantine?suite=unit&name=uploads%20a%20large%20file" \
  -H "Authorization: Bearer $GOOSE_TOKEN"
curl https://ci.example.com/api/pipelines/42/test-health -H "Authorization: Bearer $GOOSE_TOKEN"
```

Quarantine only affects failures reported through JUnit. A test command that exits non-zero still
fails its step. Let the runner write the report and exit 0 (most runners have a flag for this), or
add `continue_on_error: true` to the test step so the report decides.
