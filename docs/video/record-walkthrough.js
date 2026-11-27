// End-to-end Plumber walkthrough: records a video and saves documentation screenshots.
// Usage: node walk.js <baseURL> <imagesDir> <videoDir> <repoPath>
const { chromium } = require('playwright');

const [BASE, IMG, VID, REPO] = process.argv.slice(2);
const W = 1440, H = 900;
const PASSWORD = 'goose-demo-123';

(async () => {
  const browser = await chromium.launch({ channel: 'chrome' });
  const ctx = await browser.newContext({ viewport: { width: W, height: H }, deviceScaleFactor: 2, recordVideo: { dir: VID, size: { width: W, height: H } } });
  const page = await ctx.newPage();
  page.setDefaultTimeout(20000);
  const pause = (ms = 1200) => page.waitForTimeout(ms);
  const shot = async (name) => { await pause(500); await page.screenshot({ path: `${IMG}/${name}.png` }); console.log('shot', name); };

  // Caption bar drawn over the app so the video explains each step.
  const caption = async (text) => {
    await page.evaluate((t) => {
      let el = document.getElementById('__cap');
      if (!el) {
        el = document.createElement('div'); el.id = '__cap';
        Object.assign(el.style, { position: 'fixed', left: '50%', bottom: '28px', transform: 'translateX(-50%)', zIndex: 2147483647,
          background: 'rgba(20,20,24,.92)', color: '#fff', font: '600 20px/1.35 -apple-system, system-ui, sans-serif', padding: '14px 26px',
          borderRadius: '14px', boxShadow: '0 10px 30px rgba(0,0,0,.35)', maxWidth: '80%', textAlign: 'center', pointerEvents: 'none' });
        document.body.appendChild(el);
      }
      el.textContent = t; el.style.display = t ? 'block' : 'none';
    }, text);
  };
  const noCap = () => caption('');
  // Captions are hidden before every documentation screenshot.
  const docShot = async (name) => { await noCap(); await shot(name); };

  // Full-screen title / terminal cards for the parts that happen outside the browser.
  const card = async (title, lines, ms = 4500, terminal = false) => {
    const body = terminal
      ? `<pre>${lines.map((l) => l.startsWith('#') ? `<span class=c>${l}</span>` : `<span class=p>$</span> ${l}`).join('\n')}</pre>`
      : `<p>${lines.join('<br>')}</p>`;
    await page.setContent(`<style>
      body{margin:0;height:100vh;display:grid;place-items:center;background:linear-gradient(135deg,#e3141b,#b8002e);font-family:-apple-system,system-ui,sans-serif;color:#fff}
      .w{width:1040px} h1{font-size:54px;margin:0 0 26px;letter-spacing:-1px} p{font-size:26px;line-height:1.5;opacity:.95;margin:0}
      pre{background:#141418;border-radius:16px;padding:30px 34px;font:22px/1.7 ui-monospace,Menlo,monospace;color:#e8e8ea;box-shadow:0 20px 50px rgba(0,0,0,.35);white-space:pre-wrap}
      .p{color:#ff5a6a} .c{color:#8a8a94}</style><div class=w><h1>${title}</h1>${body}</div>`);
    await pause(ms);
  };

  // Moves a visible pointer to an element before clicking, so viewers can follow along.
  const point = async (loc) => {
    await loc.scrollIntoViewIfNeeded();
    const b = await loc.boundingBox();
    if (!b) return;
    await page.evaluate(({ x, y }) => {
      let d = document.getElementById('__ptr');
      if (!d) {
        d = document.createElement('div'); d.id = '__ptr';
        Object.assign(d.style, { position: 'fixed', width: '26px', height: '26px', borderRadius: '50%', background: 'rgba(255,200,0,.55)',
          border: '2px solid #ffb400', zIndex: 2147483646, pointerEvents: 'none', transition: 'left .45s ease, top .45s ease', left: '50%', top: '50%' });
        document.body.appendChild(d);
      }
      d.style.left = (x - 13) + 'px'; d.style.top = (y - 13) + 'px';
    }, { x: b.x + b.width / 2, y: b.y + b.height / 2 });
    await pause(650);
  };
  const click = async (loc) => { await point(loc); await loc.click(); };
  const type = async (loc, text) => { await point(loc); await loc.click(); await loc.fill(''); await loc.pressSequentially(text, { delay: 35 }); };
  const tab = (name) => page.getByRole('tab', { name: new RegExp('^' + name) }).first();
  const hidePtr = () => page.evaluate(() => { const d = document.getElementById('__ptr'); if (d) d.remove() });

  // ── Intro and setup ─────────────────────────────────────────────
  await card('Plumber', ['Self-hosted CI/CD: one Go binary, one YAML file per pipeline.', 'This video: setup, a first pipeline, a run with an approval gate, and results.'], 4500);
  await card('1 · Build and start the server', [
    '# from the repository root',
    'make all                 # builds web/dist and bin/goose',
    './bin/goose server       # listens on http://localhost:8080',
    '# or with Docker:',
    'docker build -t goosecicd/goose .',
    'docker run -d -p 8080:8080 -v goose-data:/data goosecicd/goose',
  ], 7000, true);
  await card('2 · Prepare an example repository', [
    'cp -R docs/example/demo-app ~/goose-demo/demo-app',
    'cd ~/goose-demo/demo-app',
    'git init -b main && git add . && git commit -m "Initial demo app"',
    '# optional: try the pipeline locally first',
    'goose validate goose.yml && goose run goose.yml --job test',
  ], 7000, true);

  // ── First-run admin account ─────────────────────────────────────
  await page.goto(BASE); await pause(1500);
  await caption('First visit: create the administrator account');
  await pause(1200);
  await docShot('01-setup');
  await caption('First visit: create the administrator account');
  const pw = page.locator('input[type=password]');
  await type(pw.nth(0), PASSWORD);
  await type(pw.nth(1), PASSWORD);
  await click(page.getByRole('button', { name: 'Create admin account' }));
  await page.waitForURL(BASE + '/'); await pause(1800);
  await hidePtr();
  await docShot('02-dashboard-empty');
  await caption('The dashboard: runs, pipelines, agents and queue at a glance');
  await pause(2500);

  // ── Create a pipeline ───────────────────────────────────────────
  await caption('Create a pipeline that reads goose.yml from the repository');
  await click(page.getByRole('link', { name: 'Pipelines' }).first());
  await pause(1200);
  await page.goto(BASE + '/pipelines/new'); await pause(1500);
  await click(tab('goose.yml in repository'));
  await type(page.getByPlaceholder('web-app'), 'demo-app');
  await type(page.getByPlaceholder('platform'), 'demos');
  await type(page.getByPlaceholder('What does this pipeline build or deploy?'), 'Walkthrough pipeline: lint, test matrix, package, approved deploy');
  await type(page.getByPlaceholder('https://github.com/acme/web.git'), REPO);
  await hidePtr();
  await docShot('03-new-pipeline');
  await caption('Name, folder, repository URL and branch. The config path defaults to goose.yml');
  await pause(2000);
  await click(page.getByRole('button', { name: 'Create pipeline' }));
  await page.waitForURL(/\/pipelines\/[^/]+$/); await pause(2000);
  const pipelineURL = page.url();

  await caption('Configuration: the job graph is read from goose.yml in the repo');
  await click(tab('Configuration'));
  await pause(3500);
  await hidePtr();
  await docShot('04-pipeline-config');
  await caption('lint → test (matrix of 2) → build → deploy (approval gate)');
  await pause(2500);

  await caption('Triggers & webhooks: payload URL and secret for GitHub, GitLab, Gitea, Bitbucket');
  await click(tab('Triggers & webhooks'));
  await pause(2000);
  await hidePtr();
  await docShot('05-triggers');
  await caption('Triggers & webhooks: payload URL and secret for GitHub, GitLab, Gitea, Bitbucket');
  await pause(2000);

  // ── Run it ──────────────────────────────────────────────────────
  await caption('Run the pipeline. Parameters from goose.yml appear as a form');
  await click(page.getByRole('button', { name: 'Run pipeline' }));
  await pause(1800);
  const sel = page.locator('.gr-modal select, [role=dialog] select');
  const n = await sel.count();
  for (let i = 0; i < n; i++) {
    const opts = await sel.nth(i).locator('option').allTextContents();
    if (opts.includes('production')) { await point(sel.nth(i)); await sel.nth(i).selectOption('production'); }
  }
  await pause(800); await hidePtr();
  await docShot('06-run-dialog');
  await caption('Choose the environment, then start the run');
  await click(page.getByRole('button', { name: 'Start run' }));
  await page.waitForURL(/\/runs\//); await pause(1500);
  await caption('Live logs stream in, split by job and step');
  await pause(2500);
  await hidePtr();
  await docShot('07-run-live');
  await caption('Jobs run as a graph: the test matrix runs in parallel');

  // Wait for the approval gate.
  await page.getByRole('button', { name: 'Approve' }).waitFor({ timeout: 60000 });
  await pause(1500);
  await caption('deploy waits for an approval before it runs');
  await point(page.getByRole('button', { name: 'Approve' }));
  await pause(1500);
  await hidePtr();
  await docShot('08-approval');
  await caption('deploy waits for an approval before it runs');
  await click(page.getByRole('button', { name: 'Approve' }));
  await pause(1500);
  await page.getByRole('button', { name: 'Re-run' }).waitFor({ timeout: 60000 });
  await pause(2000);
  await caption('Approved: deploy ran with the build output version and the chosen environment');
  // Open the deploy job's log if jobs are listed by name.
  const dep = page.getByText(/^deploy$/).first();
  if (await dep.count()) { await click(dep); await pause(1500); }
  await hidePtr();
  await docShot('09-run-success');
  await caption('Approved: deploy ran with the build output version and the chosen environment');
  await pause(2000);
  await page.locator('text=/Deploying demo-app/').last().scrollIntoViewIfNeeded().catch(() => {});
  await page.mouse.wheel(0, 250); await pause(1500);
  await docShot('10-deploy-log');
  await caption('The deploy log shows version 1.0.1 and environment production'); await pause(2500);
  await page.evaluate(() => window.scrollTo(0, 0)); await pause(600);

  await caption('Tests: JUnit reports collected from every matrix job');
  await click(tab('Tests')); await pause(2000);
  await hidePtr(); await docShot('11-tests');
  await caption('Tests: JUnit reports collected from every matrix job'); await pause(2000);

  await caption('Artifacts: files kept from the build job');
  await click(tab('Artifacts')); await pause(2000);
  await hidePtr(); await docShot('12-artifacts');
  await caption('Artifacts: files kept from the build job'); await pause(2000);

  await click(tab('Parameters')); await pause(1500);
  await hidePtr(); await docShot('13-parameters');

  // ── Around the app ──────────────────────────────────────────────
  await caption('Pipelines list, with folders and status');
  await page.goto(BASE + '/pipelines'); await pause(2000);
  await docShot('14-pipelines'); await caption('Pipelines list, with folders and status'); await pause(1800);

  await caption('Dashboard after the first run');
  await page.goto(BASE + '/'); await pause(2200);
  await docShot('15-dashboard'); await caption('Dashboard after the first run'); await pause(2000);

  await caption('Templates and examples to start a pipeline quickly');
  await page.goto(BASE + '/pipelines/new'); await pause(1200);
  await click(tab('From a template')); await pause(1500);
  await hidePtr(); await docShot('16-templates');
  await caption('Templates and examples to start a pipeline quickly'); await pause(1500);

  await caption('Or design visually: job blocks, links and a step palette');
  await click(tab('Design visually')); await pause(2000);
  await hidePtr(); await docShot('17-designer');
  await caption('Or design visually: job blocks, links and a step palette'); await pause(2000);

  await click(tab('Import Jenkinsfile')); await pause(1500);
  await hidePtr(); await docShot('18-import-jenkinsfile');

  for (const [path, name, text] of [
    ['/agents', '19-agents', 'Agents: the built-in agent plus any remote agents you connect'],
    ['/secrets', '20-secrets', 'Secrets: encrypted, masked in logs'],
    ['/plugins', '21-plugins', 'Plugins: built-ins, custom plugins and the Jenkins bridge'],
    ['/settings', '22-settings', 'Settings: users, tokens, notifications, retention'],
    ['/docs', '23-docs', 'Docs: the full goose.yml reference, inside the app'],
  ]) {
    await caption(text);
    await page.goto(BASE + path); await pause(2000);
    await docShot(name); await caption(text); await pause(2000);
  }

  await card('That’s Plumber', ['Docs: docs/USAGE.md in the repository', 'Example: docs/example/demo-app'], 3500);
  console.log('pipeline', pipelineURL);
  await ctx.close(); await browser.close();
})().catch((e) => { console.error(e); process.exit(1); });
