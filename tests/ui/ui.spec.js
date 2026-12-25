// End-to-end UI tests: real desktop UI + real LocalSites service (isolated sandbox).
// Every test fails if the page logs any error.
const { test, expect } = require('@playwright/test');
const fs = require('fs');
const path = require('path');

const call = (page, method, params = {}) => page.evaluate(async ([m, p]) => {
  const r = await fetch('/__call/' + m, { method: 'POST', body: JSON.stringify(p) });
  const j = await r.json();
  if (!r.ok) throw new Error(j.error);
  return j;
}, [method, params]);
// The project pane is a list of places; each opens a page inside the pane
const placeBtn = (page, id) => page.locator(`#detail .place[data-push="${id}"]`);
const openPlace = async (page, id) => { await placeBtn(page, id).click(); await expect(page.locator('#detail .pback')).toBeVisible(); };
const editRow = async (page, field) => { await page.locator(`#detail [data-edit="${field}"]`).click(); return page.locator(`#detail [data-field="${field}"]`); };
const siteState = async (page, folder) => (await call(page, 'sites.list')).find(s => s.folder === folder);

test.beforeEach(async ({ page }) => {
  page.errors = [];
  // WebKit reports a request cancelled by a page reload (the events.wait long poll, a refresh in flight)
  // as "… due to access control checks": that is the test navigating, not an app error
  page.on('pageerror', e => { if (!/due to access control checks/.test(e.message)) page.errors.push(e.message); });
  // Validation errors are HTTP 400 responses shown in the UI; the browser also logs them as "Failed to load resource".
  // Ignored: expected 400 responses, and WebKit's message for requests cancelled by a page reload
  page.on('console', m => { if (m.type() === 'error' && !/Failed to load resource: .*status of 400|due to access control checks/.test(m.text())) page.errors.push(m.text()); });
  await page.goto('/');
  for (const f of ['hello', 'pubapp', 'blog']) await call(page, 'sites.update', { folder: f, enabled: false, php: '8.5' });
  await page.reload();
  await expect(page.locator('#statusbar')).toContainText('Apache');
});
test.afterEach(async ({ page }, info) => {
  // a failed run says what the app's own health checks found: the screenshot only shows how many
  if (info.status !== info.expectedStatus) console.log('health checks:', await page.evaluate(() => JSON.stringify(Object.entries(window.__localsites.state().checks).map(([f, c]) => [f, c.filter(x => x.status === 'fail')]))).catch(() => 'not available'));
  expect(page.errors, 'page errors').toEqual([]);
});

test('boots cleanly and never overwrites the Wails bridge globals', async ({ page }) => {
  // Regression: a top-level function named go() once replaced window.go and broke the Mac app
  expect(await page.evaluate(() => typeof window.go)).toBe('undefined');
  expect(await page.evaluate(() => typeof window.runtime)).toBe('undefined');
  for (const label of ['Overview', 'Projects', 'Databases', 'Agent', 'Services', 'Logs', 'Doctor', 'Import', 'Settings']) {
    await expect(page.locator('#side a', { hasText: label }).first()).toBeVisible();
  }
});

test('switch a project on from the list and it is really served', async ({ page }) => {
  await page.locator('#side a[data-view="projects"]').click();
  await page.locator('[data-toggle="hello"]').first().click();
  await expect(page.locator('.row[data-row="hello"] .ring.on')).toBeVisible();
  expect((await siteState(page, 'hello')).enabled).toBe(true);
  const checks = await call(page, 'sites.check', { folder: 'hello' });
  const https = checks.find(c => c.name.startsWith('HTTPS'));
  expect(https.detail).toContain('HTTP 200'); // served end to end through the front door
  await expect(page.locator('.sect-body', { hasText: 'hello' }).last()).toBeVisible(); // listed under Running
});

test('change PHP version from the detail panel', async ({ page }) => {
  await call(page, 'sites.update', { folder: 'hello', enabled: true });
  await page.goto('/#projects/hello');
  await expect(page.locator('#detail.open')).toBeVisible();
  await openPlace(page, 'settings');
  await (await editRow(page, 'php')).selectOption('8.3');
  await expect.poll(async () => (await siteState(page, 'hello')).php).toBe('8.3');
  await expect(page.locator('.row[data-row="hello"]')).toContainText('PHP 8.3');
});

test('command palette runs actions', async ({ page }) => {
  await page.keyboard.press('ControlOrMeta+k');
  await expect(page.locator('#overlay.open')).toBeVisible();
  await page.keyboard.type('switch on pubapp');
  await expect(page.locator('#pList .item.sel')).toContainText('Switch on pubapp');
  await page.keyboard.press('Enter');
  await expect.poll(async () => (await siteState(page, 'pubapp')).enabled).toBe(true);
});

test('keyboard: J/K move, E toggles, G then D navigates', async ({ page }) => {
  await page.goto('/#projects');
  await page.locator('#view').click({ position: { x: 5, y: 5 } }).catch(() => {});
  await page.keyboard.press('j');
  await expect(page.locator('.row.sel')).toHaveCount(1);
  const folder = await page.locator('.row.sel').getAttribute('data-row');
  await page.keyboard.press('e');
  await expect.poll(async () => (await siteState(page, folder)).enabled).toBe(true);
  await page.keyboard.press('g');
  await page.keyboard.press('d');
  await expect(page.locator('#ph .title')).toContainText('Databases');
});

test('tabs, back and forward', async ({ page }) => {
  await page.keyboard.press('ControlOrMeta+t');
  await expect(page.locator('.tab')).toHaveCount(2);
  await page.locator('#side a[data-view="doctor"]').click();
  await expect(page.locator('.tab.on')).toContainText('Doctor');
  await page.locator('#tbBack').click();
  await expect(page.locator('.tab.on')).toContainText('Overview');
  await page.locator('#tbFwd').click();
  await expect(page.locator('.tab.on')).toContainText('Doctor');
  await page.keyboard.press('ControlOrMeta+w');
  await expect(page.locator('.tab')).toHaveCount(1);
});

const wiz = (page) => page.locator('#keysDialog');
const openWizard = async (page) => { await page.locator('.switcher [data-cmd="newproject"]').click(); await expect(wiz(page)).toContainText('What are you starting from?'); };
const pickChoice = (page, id) => wiz(page).locator(`[data-npchoice="${id}"]`).click();

test('the new project wizard: four choices, keyboard, and Back keeps what was typed', async ({ page }) => {
  await openWizard(page);
  const dlg = wiz(page);
  await expect(dlg.locator('[data-npchoice]')).toHaveCount(4);
  await expect(dlg).toContainText('Step 1 of 3');
  await page.keyboard.press('ArrowRight'); // New project -> From Git
  await page.keyboard.press('Enter');
  await expect(dlg).toContainText('Step 2 of 3');
  await expect(dlg.locator('#npUrl')).toBeVisible();
  await dlg.locator('[data-np="back"]').click();
  await expect(dlg).toContainText('What are you starting from?');
  await pickChoice(page, 'new');
  await expect(dlg.locator('#npDb')).toBeChecked(); // Laravel: a database by default
  await expect(dlg.locator('#npPhp')).toHaveValue(/^\d+\.\d+$/);
  await dlg.locator('[data-npkind="static"]').click();
  await expect(dlg.locator('#npDb')).not.toBeChecked();
  await expect(dlg.locator('#npPhp')).toHaveCount(0);
  await dlg.locator('[data-npkind="nextjs"]').click();
  await dlg.locator('#npName').fill('My App');
  await expect(dlg).toContainText('lowercase letters');
  await expect(dlg.locator('#npGo')).toBeDisabled();
  await dlg.locator('#npName').fill('shop-x');
  await expect(dlg).toContainText('shop-x → https://shop-x.test');
  await dlg.locator('#npName').fill('hello'); // a project of that name is already there
  await expect(dlg).toContainText('already there');
  await expect(dlg.locator('#npGo')).toBeDisabled();
  await dlg.locator('#npName').fill('shop-x');
  await expect(dlg.locator('#npGo')).toBeEnabled();
  await dlg.locator('[data-np="back"]').click();
  await pickChoice(page, 'new');
  await expect(dlg.locator('#npName')).toHaveValue('shop-x');
  await expect(dlg.locator('[data-npkind="nextjs"]')).toHaveAttribute('aria-checked', 'true');
  await dlg.locator('[data-npkind="wordpress"]').click();
  await expect(dlg.locator('#npDb')).toBeDisabled();
  await expect(dlg.locator('#npWpUser')).toHaveValue('admin');
  await page.keyboard.press('Escape');
  await expect(dlg).not.toBeVisible();
});

test('every New project entry point opens the wizard', async ({ page }) => {
  await page.goto('/#projects');
  await page.keyboard.press('ControlOrMeta+k');
  await page.locator('#pInput').fill('new project');
  await page.keyboard.press('Enter');
  await expect(wiz(page)).toContainText('What are you starting from?');
  await page.keyboard.press('Escape');
});

test('the wizard checks a Git address and shows the branches or why it failed', async ({ page }) => {
  const home = process.env.LS_HOME, { execFileSync } = require('child_process');
  const env = { ...process.env, GIT_AUTHOR_NAME: 't', GIT_AUTHOR_EMAIL: 't@x', GIT_COMMITTER_NAME: 't', GIT_COMMITTER_EMAIL: 't@x' };
  const bare = path.join(home, 'bare-wiz.git'), work = path.join(home, 'bare-wiz-work'), empty = path.join(home, 'not-a-repo');
  for (const d of [bare, work, empty]) fs.rmSync(d, { recursive: true, force: true });
  fs.mkdirSync(empty, { recursive: true }); fs.mkdirSync(work, { recursive: true });
  const git = (cwd, ...a) => execFileSync('git', a, { cwd, env, stdio: 'ignore' });
  git(work, 'init', '-q', '-b', 'main'); fs.writeFileSync(path.join(work, 'index.php'), '<?php echo "from git";');
  git(work, 'add', '-A'); git(work, 'commit', '-qm', 'one'); git(work, 'branch', 'dev');
  git(home, 'init', '-q', '--bare', '-b', 'main', bare); git(work, 'push', '-q', bare, 'main', 'dev');
  await openWizard(page);
  const dlg = wiz(page);
  await pickChoice(page, 'git');
  await expect(dlg.locator('#npGo')).toBeDisabled();
  await dlg.locator('#npUrl').fill(empty); // not a repository
  await expect(dlg.locator('#npProbe')).toContainText(/\S/, { timeout: 20000 });
  await expect(dlg.locator('#npProbe .wt-err')).toBeVisible();
  await expect(dlg.locator('#npGo')).toBeDisabled();
  await dlg.locator('#npUrl').fill('https://user:secret@example.com/x/y.git'); // refused: no passwords in addresses
  await expect(dlg.locator('#npProbe')).toContainText('password or token');
  await page.route('**/__call/projects.probe_git', (r) => r.fulfill({ json: { ok: false, needs_auth: true, branches: [], error: 'denied' } }));
  await dlg.locator('#npUrl').fill('git@example.com:me/private.git');
  await expect(dlg.locator('#npProbe')).toContainText('Couldn’t access the repo. Check your SSH key or token');
  await page.unroute('**/__call/projects.probe_git');
  await dlg.locator('#npUrl').fill(bare);
  await expect(dlg.locator('#npProbe')).toContainText('Found: 2 branches, default main', { timeout: 20000 });
  await expect(dlg.locator('#npName')).toHaveValue('bare-wiz.git'.replace(/\.git$/, ''));
  await expect(dlg.locator('#npBranch')).toHaveValue('main');
  await expect(dlg).toContainText('Picked from composer.json after cloning');
  await expect(dlg.locator('#npGo')).toBeEnabled();
  // and the project really is made from it
  const name = 'wizgit';
  fs.rmSync(path.join(home, 'sites', name), { recursive: true, force: true });
  await dlg.locator('#npName').fill(name);
  await dlg.locator('#npGo').click();
  await expect(dlg).toContainText(`${name} is ready`, { timeout: 50000 });
  expect(fs.existsSync(path.join(home, 'sites', name, 'index.php'))).toBe(true);
  await dlg.locator('[data-np="show"]').click();
  await expect(page.locator(`.row[data-row="${name}"]`)).toBeVisible();
  expect(await siteState(page, name)).toBeTruthy();
  await call(page, 'sites.update', { folder: name, enabled: false });
  for (const d of [bare, work, empty, path.join(home, 'sites', name)]) fs.rmSync(d, { recursive: true, force: true });
});

test('create a PHP project from the wizard: steps, Ready, and it is in the list', async ({ page, browserName }) => {
  const name = 'demo-' + browserName;
  await openWizard(page);
  const dlg = wiz(page);
  await pickChoice(page, 'new');
  await dlg.locator('[data-npkind="php"]').click();
  await dlg.locator('#npName').fill(name);
  await dlg.locator('#npGo').click();
  await expect(dlg).toContainText('Step 3 of 3');
  await expect(dlg).toContainText(`${name} is ready`, { timeout: 50000 });
  await expect(dlg.locator('.wt-steps li.done').first()).toBeVisible();
  await expect(dlg.locator('[data-np="open"]')).toContainText(`https://${name}.test`);
  await dlg.locator('[data-np="viewlog"]').click();
  await expect(page.locator('#detail .pback')).toBeVisible();
  await expect(page.locator('#detail')).toContainText('Install output');
  await expect(page.locator(`.row[data-row="${name}"]`)).toBeVisible();
  const s = await siteState(page, name);
  expect(s).toBeTruthy();
  expect(s.enabled).toBe(true);
  await call(page, 'sites.update', { folder: name, enabled: false });
  fs.rmSync(path.join(process.env.LS_HOME, 'sites', name), { recursive: true, force: true });
});

test('closing the wizard while it works keeps going as a progress toast', async ({ page }) => {
  let state = 'running';
  const job = () => ({ id: 'fake', folder: 'slowpoke', url: 'https://slowpoke.test', state, log_tail: '',
    steps: [{ id: 'files', label: 'Create the files', state: state === 'running' ? 'running' : 'done' }, { id: 'enable', label: 'Switch the site on', state: state === 'running' ? 'pending' : 'done' }] });
  await page.route('**/__call/projects.new', (r) => r.fulfill({ json: { id: 'fake' } }));
  await page.route('**/__call/projects.new_status', (r) => r.fulfill({ json: job() }));
  await openWizard(page);
  await pickChoice(page, 'new');
  await wiz(page).locator('[data-npkind="static"]').click();
  await wiz(page).locator('#npName').fill('slowpoke');
  await wiz(page).locator('#npGo').click();
  await expect(wiz(page)).toContainText('Creating slowpoke');
  await expect(wiz(page).locator('[data-np="back"]')).toBeDisabled();
  await page.keyboard.press('Escape');
  await expect(wiz(page)).not.toBeVisible();
  await expect(page.locator('.toast.op')).toContainText('Creating slowpoke');
  state = 'done';
  await expect(page.locator('#toasts')).toContainText('slowpoke is ready', { timeout: 10000 });
});

test('a failed step can be retried from the wizard', async ({ page }) => {
  let failed = true, retried = '';
  const job = () => ({ id: 'fake', folder: 'retryme', url: 'https://retryme.test', state: failed ? 'failed' : 'done', log_tail: '',
    steps: [{ id: 'files', label: 'Create the files', state: 'done' }, { id: 'database', label: 'Create the database', state: failed ? 'failed' : 'done', detail: failed ? 'MySQL is not running' : '' }] });
  await page.route('**/__call/projects.new', (r) => r.fulfill({ json: { id: 'fake' } }));
  await page.route('**/__call/projects.new_status', (r) => r.fulfill({ json: job() }));
  await page.route('**/__call/projects.new_retry', async (r) => { retried = JSON.parse(r.request().postData()).step; failed = false; await r.fulfill({ json: { ok: true } }); });
  await openWizard(page);
  await pickChoice(page, 'new');
  await wiz(page).locator('[data-npkind="static"]').click();
  await wiz(page).locator('#npName').fill('retryme');
  await wiz(page).locator('#npGo').click();
  await expect(wiz(page)).toContainText('MySQL is not running');
  await wiz(page).locator('[data-npretry="database"]').click();
  await expect(wiz(page)).toContainText('retryme is ready', { timeout: 10000 });
  expect(retried).toBe('database');
});

test('the WordPress admin password is never shown; Copy password puts it on the clipboard', async ({ page }) => {
  const pw = 'S3cret-Pw-' + Date.now();
  await page.evaluate(() => { window.__copied = ''; navigator.clipboard.writeText = async (t) => { window.__copied = t; }; });
  await page.route('**/__call/projects.new', (r) => r.fulfill({ json: { id: 'fake' } }));
  await page.route('**/__call/projects.new_status', (r) => r.fulfill({ json: { id: 'fake', folder: 'wpfake', url: 'https://wpfake.test', state: 'done', log_tail: '',
    steps: [{ id: 'files', label: 'Download WordPress', state: 'done' }, { id: 'wpinstall', label: 'Install WordPress', state: 'done', detail: 'WordPress is installed' }] } }));
  await page.route('**/__call/projects.wp_admin_password', (r) => r.fulfill({ json: { password: pw } }));
  await openWizard(page);
  await pickChoice(page, 'new');
  await wiz(page).locator('[data-npkind="wordpress"]').click();
  await wiz(page).locator('#npName').fill('wpfake');
  await wiz(page).locator('#npWpUser').fill('boss');
  await wiz(page).locator('#npGo').click();
  await expect(wiz(page)).toContainText('wpfake is ready', { timeout: 10000 });
  await expect(wiz(page)).toContainText('boss');
  expect(await wiz(page).innerText()).not.toContain(pw);
  expect(await wiz(page).innerHTML()).not.toContain(pw);
  await wiz(page).locator('[data-np="copypw"]').click();
  await expect.poll(() => page.evaluate(() => window.__copied)).toBe(pw);
  expect(await page.content()).not.toContain(pw);
});

test('agent box turns plain words into actions', async ({ page }) => {
  await page.goto('/#agent');
  await page.locator('#agentInput').fill('switch hello to php 8.3');
  await expect(page.locator('.suggest .item.sel')).toContainText('Switch hello to PHP 8.3');
  await page.locator('#agentInput').press('Enter');
  await expect.poll(async () => (await siteState(page, 'hello')).php).toBe('8.3');
});

test('doctor shows checks', async ({ page }) => {
  await page.goto('/#doctor');
  await expect(page.locator('#view table')).toContainText('Apache running', { timeout: 30_000 });
});

test('favorites, sidebar toggle and shortcuts help', async ({ page }) => {
  await page.goto('/#projects/blog');
  await page.locator('#detail [data-fav="blog"]').click();
  await expect(page.locator('.sect[data-sect="favorites"] + .sect-body')).toContainText('blog');
  await page.keyboard.press('ControlOrMeta+\\');
  await expect(page.locator('#body.collapsed')).toHaveCount(1);
  await page.keyboard.press('ControlOrMeta+\\');
  await page.locator('#view').click({ position: { x: 5, y: 5 } }).catch(() => {});
  await page.keyboard.press('?');
  await expect(page.locator('#keysDialog')).toContainText('Keyboard shortcuts');
  await page.keyboard.press('Escape');
  await expect(page.locator('#keysOverlay.open')).toHaveCount(0);
});

test('activity feed records who changed what', async ({ page }) => {
  await call(page, 'sites.update', { folder: 'blog', enabled: true });
  await expect.poll(async () => (await call(page, 'activity'))[0]?.summary || '').toContain('"enabled":true');
  await page.goto('/#overview');
  await page.reload();
  const activity = page.locator('.ov-sec', { hasText: 'Recent activity' });
  await expect(activity).toContainText('Switched on blog');
  await expect(activity).toContainText('Dev');
});

test('icons and font are bundled (no network needed)', async ({ page }) => {
  expect(await page.locator('#side svg.svg-i').count()).toBeGreaterThan(8);
  expect(await page.evaluate(() => Object.keys(window.LS_ICONS || {}).length)).toBeGreaterThan(40);
});

test('settings: php.ini change saves and reaches the server; bad values show next to the field', async ({ page }) => {
  await page.goto('/#settings');
  await page.locator('[data-setsec="php"]').click();
  await page.locator('[data-setting="php_ini.memory_limit"]').fill('300M');
  await page.locator('[data-cmd="setsave"]').click();
  await expect(page.locator('.save-bar')).not.toContainText('Unsaved', { timeout: 30_000 }); // save finished
  await expect.poll(async () => (await call(page, 'settings.get')).php_ini?.memory_limit, { timeout: 30_000 }).toBe('300M');
  await page.locator('[data-setting="php_ini.memory_limit"]').fill('');
  await page.locator('[data-cmd="setsave"]').click();
  await expect(page.locator('.save-bar')).not.toContainText('Unsaved', { timeout: 30_000 });
  await expect.poll(async () => (await call(page, 'settings.get')).php_ini?.memory_limit ?? '', { timeout: 30_000 }).toBe('');

  await page.locator('[data-setsec="domains"]').click();
  await page.locator('[data-setting="apache_port"]').fill('80');
  await page.locator('[data-cmd="setsave"]').click();
  await expect(page.locator('.field-error')).toContainText('between 1024', { timeout: 15_000 });
  await expect(page.locator('[data-setting="apache_port"]')).toHaveClass(/invalid/);
  await page.locator('[data-cmd="setrevert"]').click();
});

test('a refresh that lands while you are in a field keeps the cursor there', async ({ page }) => {
  await page.goto('/#settings');
  await page.locator('[data-setsec="php"]').click();
  const f = page.locator('[data-setting="php_ini.memory_limit"]');
  await expect(f).toBeVisible();
  // a refresh starts, and its answer takes a while
  let release, asked; const held = new Promise(r => { release = r; }), started = new Promise(r => { asked = r; });
  await page.route('**/__call/sites.list', async r => { asked(); await held; await r.continue(); });
  await call(page, 'sites.update', { folder: 'hello', php: '8.5' });
  await started;
  await f.click();
  await page.keyboard.type('00M');
  for (let i = 0; i < 3; i++) await page.keyboard.press('ArrowLeft');
  await f.evaluate(el => { el.dataset.old = '1'; });
  release();
  await expect(page.locator('[data-old]')).toHaveCount(0); // the page was drawn again
  await page.keyboard.type('3');
  await expect(f).toHaveValue('300M');
  await page.unroute('**/__call/sites.list');
  await page.locator('[data-cmd="setrevert"]').click();
});

test('a refresh that lands while you are in the project search keeps the cursor there', async ({ page }) => {
  await page.goto('/#projects');
  const f = page.locator('#filter');
  await expect(page.locator('.row').first()).toBeVisible();
  let release, asked; const held = new Promise(r => { release = r; }), started = new Promise(r => { asked = r; });
  await page.route('**/__call/sites.list', async r => { asked(); await held; await r.continue(); });
  await call(page, 'sites.update', { folder: 'hello', php: '8.5' });
  await started;
  await f.click();
  await f.evaluate(el => { el.dataset.old = '1'; });
  release();
  await expect(page.locator('[data-old]')).toHaveCount(0); // the header was drawn again
  await page.keyboard.type('zzz');
  await expect(f).toHaveValue('zzz');
  await expect(page.locator('.empty-state')).toContainText('No matching projects');
  await page.unroute('**/__call/sites.list');
  await page.locator('.empty-state [data-cmd="clearfilter"]').click();
});

test('a refresh that lands while you press in the project search keeps the cursor there', async ({ page }) => {
  await page.goto('/#projects');
  const f = page.locator('#filter');
  await expect(page.locator('.row').first()).toBeVisible();
  let release, asked; const held = new Promise(r => { release = r; }), started = new Promise(r => { asked = r; });
  await page.route('**/__call/sites.list', async r => { asked(); await held; await r.continue(); });
  await call(page, 'sites.update', { folder: 'hello', php: '8.5' });
  await started;
  await page.keyboard.press('Shift'); // any key makes the next refresh draw everything again
  await f.evaluate(el => { el.dataset.old = '1'; });
  await f.hover();
  await page.mouse.down();
  const answered = page.waitForResponse('**/__call/sites.list');
  release();
  await answered;
  await page.waitForTimeout(300);
  await expect(page.locator('[data-old]')).toHaveCount(1); // the redraw waits for the press to end
  await page.mouse.up();
  await expect(page.locator('[data-old]')).toHaveCount(0);
  await page.keyboard.type('zzz');
  await expect(f).toHaveValue('zzz');
  await page.unroute('**/__call/sites.list');
  await f.fill('');
});

test('settings: appearance switch', async ({ page }) => {
  await page.goto('/#settings');
  await page.locator('[data-theme-set="light"]').click();
  expect(await page.evaluate(() => document.documentElement.dataset.theme)).toBe('light');
  await page.locator('[data-theme-set="system"]').click();
  expect(await page.evaluate(() => document.documentElement.dataset.theme)).toBeUndefined();
});

test('after an update the app starts on Overview and offers What\'s new; a normal restart keeps the tabs', async ({ page }) => {
  await page.waitForFunction(() => window.__localsites.state().version);
  const v = (await call(page, 'version')).version;
  // a normal restart: the same version as last time, Settings open, so Settings again and no notice
  await page.evaluate(([ver]) => { localStorage.setItem('ls.lastVersion', JSON.stringify(ver)); localStorage.setItem('ls.tabs', JSON.stringify([{ view: 'settings', sel: null }])); localStorage.setItem('ls.tab', '0'); }, [v]);
  await page.reload();
  await page.waitForFunction(() => window.__localsites.state().version);
  await expect(page.locator('#toasts .toast-act')).toHaveCount(0);
  expect(await page.evaluate(() => JSON.parse(localStorage.getItem('ls.tabs'))[0].view)).toBe('settings');
  // right after an update: an older last version, so Overview in the current tab, other tabs kept, and a notice
  await page.evaluate(() => { localStorage.setItem('ls.lastVersion', JSON.stringify('0.0.1')); localStorage.setItem('ls.tabs', JSON.stringify([{ view: 'settings', sel: null }, { view: 'logs', sel: null }])); localStorage.setItem('ls.tab', '0'); });
  await page.reload();
  await expect(page.locator('#toasts .toast')).toContainText('Updated to LocalSites ' + v);
  expect(await page.evaluate(() => JSON.parse(localStorage.getItem('ls.tabs')).map(t => t.view))).toEqual(['overview', 'logs']);
  expect(await page.evaluate(() => JSON.parse(localStorage.getItem('ls.lastVersion')))).toBe(v);
  await page.locator('#toasts .toast-act').click();
  await expect(page.locator('.settings .page h2')).toHaveText('Updates');
});

test("help menu shows What's new and opens the full changelog", async ({ page }) => {
  await page.waitForFunction(() => window.__localsites.state().version);
  await page.locator('.help').click();
  await expect(page.locator('#menu.open')).toContainText('Keyboard shortcuts');
  await expect(page.locator('#menu .timeline')).toBeVisible();
  await page.locator('#menu .timeline button', { hasText: 'Full changelog' }).click();
  await expect(page.locator('.settings .page h2')).toHaveText('Updates');
  await expect(page.locator('.release').first()).toContainText((await call(page, 'version')).version);
  await expect(page.locator('.help .unread')).toHaveCount(0);
});

test("What's new: this version open, the next five one line each, the rest folded away", async ({ page }) => {
  await page.waitForFunction(() => window.__localsites.state().version);
  const v = await call(page, 'version');
  await page.locator('.help').click();
  await expect(page.locator('#menu .timeline button')).toHaveCount(2);
  await expect(page.locator('#menu .timeline button').first()).toHaveText(`${v.changelog[0].version} · ${v.changelog[0].title}`);
  await page.locator('#menu .timeline button', { hasText: 'Full changelog' }).click();
  const top = page.locator('.settings .page > details.release');
  await expect(top).toHaveCount(7);
  await expect(top.first()).toHaveAttribute('open', '');
  await expect(page.locator('.settings .page > details.release[open]')).toHaveCount(1);
  await expect(top.first().locator('li')).toHaveCount(v.changelog[0].items.length);
  await expect(page.locator('details.older > summary')).toContainText(`${v.changelog.length - 6}`);
  // one line per release, 42 px, one left and one right edge
  const rows = await page.locator('.settings .page > details.release > summary').evaluateAll(els => els.map(e => { const r = e.getBoundingClientRect(); return [r.left, r.right, r.height].map(n => Math.round(n * 100) / 100); })); // WebKit says 42.0001
  for (const [l, r, h] of rows) { expect(l).toBe(rows[0][0]); expect(r).toBe(rows[0][1]); expect(h).toBe(42); }
  await page.locator('.settings .page > details.release').nth(1).locator('summary').click();
  await expect(page.locator('.settings .page > details.release').nth(1).locator('li').first()).toBeVisible();
  await page.locator('details.older > summary').click();
  await expect(page.locator('details.older > details.release').first()).toBeVisible();
  await page.evaluate(() => { const v = document.querySelector('#view'); v._html = ''; window.dispatchEvent(new Event('hashchange')); }); // drawn again
  await page.waitForFunction(() => document.querySelector('#view')._html);
  await expect(page.locator('details.older > details.release').first()).toBeVisible();
  await expect(top.nth(1).locator('li').first()).toBeVisible();
  for (const scheme of ['light', 'dark']) {
    await page.emulateMedia({ colorScheme: scheme });
    await page.screenshot({ path: `${process.env.SHOTS || 'test-results'}/whatsnew-${scheme}.png` });
  }
});

test('import: connect a project to its copied database, then undo', async ({ page }) => {
  const envFile = path.join(process.env.LS_HOME, 'sites', 'hello', '.env');
  const original = 'APP=1\nDB_HOST=localhost\nDB_NAME=helloshop\nDB_USER=root\nDB_PASS=secret\n';
  fs.writeFileSync(envFile, original);
  await call(page, 'db.create', { name: 'helloshop' });
  await page.goto('/#import');
  const row = page.locator('tr', { hasText: 'helloshop' }).last();
  await row.locator('[data-connectdb="hello"]').click();
  await page.locator('#keysDialog [data-dlg="ok"]').click();
  await expect(row).toContainText('Connected');
  expect(fs.readFileSync(envFile, 'utf8')).toContain('DB_USER=ls_helloshop');
  await row.locator('[data-restoreenv="hello"]').click();
  await expect(row.locator('[data-connectdb="hello"]')).toBeVisible();
  expect(fs.readFileSync(envFile, 'utf8')).toBe(original);
  fs.rmSync(envFile);
});

test('every icon-only button has an accessible label', async ({ page }) => {
  await call(page, 'sites.update', { folder: 'hello', enabled: true });
  for (const hash of ['overview', 'projects/hello', 'databases', 'services', 'logs', 'doctor', 'settings', 'data', 'import']) {
    await page.goto('/#' + hash);
    // wait for the page to have drawn what it shows, then for two frames so labelIconButtons has run on it
    await expect(page.locator('#statusbar')).toContainText('Apache');
    if (hash.startsWith('projects/')) await expect(page.locator('#detail .place').first()).toBeVisible();
    else await expect(page.locator('#ph .title')).toBeVisible();
    await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
    // labelIconButtons gives a nameless button a generic name and records it: a real label is needed at creation
    const unlabeled = await page.evaluate(() => window.__unlabeled || []);
    expect(unlabeled, hash).toEqual([]);
  }
});

// A row request landing while you type in a rule used to rebuild the page and drop the focus, so the rest of what you typed went nowhere
test('data browser: typing in a rule survives the rows reloading under it', async ({ page, browserName }) => {
  const id = 'uitype-' + browserName;
  const file = path.join(process.env.LS_HOME, id + '.sqlite');
  await call(page, 'data.connection.save', { connection: { id, name: 'UI type ' + browserName, driver: 'sqlite', file, read_only: false } });
  await call(page, 'data.query', { id, sql: 'CREATE TABLE IF NOT EXISTS items (id INTEGER PRIMARY KEY, name TEXT, qty INTEGER)', allow_write: true });
  await call(page, 'data.query', { id, sql: "DELETE FROM items", allow_write: true });
  await call(page, 'data.query', { id, sql: "INSERT INTO items (name, qty) VALUES ('bolt', 5), ('nut', 12), ('washer', NULL)", allow_write: true });
  await page.goto('/#data');
  await page.locator('#dConn').selectOption(id);
  await page.locator('.tlist [data-dtable="items"]').click();
  await expect(page.locator('table.grid tbody tr')).toHaveCount(3);
  await page.locator('[data-rbtoggle]').click();
  const input = page.locator('#rb input[data-rbval]').first();
  await page.locator('#rb [data-rbcol]').first().selectOption('name');
  let release;
  const held = new Promise(r => { release = r; });
  await page.route('**/__call/data.rows', async (route) => { await held; await route.continue(); });
  const sent = page.waitForRequest('**/__call/data.rows');
  await input.click();
  await page.keyboard.type('w');
  await sent; // the first letter has been applied: the grid shows its busy state now
  await page.keyboard.type('as'); // typed while the request is out
  release();
  await expect(input).toHaveValue('was');
  await expect(page.locator('table.grid tbody tr')).toHaveCount(1);
  // a space just typed is kept when the rows reload, and it all stays one undo step
  const loaded = page.waitForResponse('**/__call/data.rows');
  await page.keyboard.type('x ');
  await loaded;
  await expect(page.locator('table.grid tbody tr td.null')).toHaveCount(0);
  await page.keyboard.type('y');
  await expect(input).toHaveValue('wasx y');
  await page.locator('[data-rbundo="-1"]').click();
  await expect(input).toHaveValue('');
});

// Opening the filter moves focus to its first field after a moment; that must not undo a click the person made in between
test('data browser: opening the filter does not take focus from a field already chosen', async ({ page, browserName }) => {
  const id = 'uifocus-' + browserName;
  const file = path.join(process.env.LS_HOME, id + '.sqlite');
  await call(page, 'data.connection.save', { connection: { id, name: 'UI focus ' + browserName, driver: 'sqlite', file, read_only: false } });
  await call(page, 'data.query', { id, sql: 'CREATE TABLE IF NOT EXISTS items (id INTEGER PRIMARY KEY, name TEXT, qty INTEGER)', allow_write: true });
  await page.goto('/#data');
  await page.locator('#dConn').selectOption(id);
  await page.locator('.tlist [data-dtable="items"]').click();
  await expect(page.locator('[data-rbtoggle]')).toBeVisible();
  const kept = await page.evaluate(async () => {
    document.querySelector('[data-rbtoggle]').click();
    let input; while (!(input = document.querySelector('#rb input[data-rbval]'))) await new Promise(r => setTimeout(r));
    input.focus(); // the person is quicker than the app's own focus move
    await new Promise(r => setTimeout(r, 100));
    return document.activeElement.matches('#rb input[data-rbval]'); // not the same element: rows finishing to load may redraw it
  });
  expect(kept).toBe(true);
});

// An older rows answer arriving after a newer one must not replace it
test('data browser: a late answer to an older filter does not replace the newer rows', async ({ page, browserName }) => {
  const id = 'uistale-' + browserName;
  const file = path.join(process.env.LS_HOME, id + '.sqlite');
  await call(page, 'data.connection.save', { connection: { id, name: 'UI stale ' + browserName, driver: 'sqlite', file, read_only: false } });
  await call(page, 'data.query', { id, sql: 'CREATE TABLE IF NOT EXISTS items (id INTEGER PRIMARY KEY, name TEXT, qty INTEGER)', allow_write: true });
  await call(page, 'data.query', { id, sql: "DELETE FROM items", allow_write: true });
  await call(page, 'data.query', { id, sql: "INSERT INTO items (name, qty) VALUES ('bolt', 5), ('nut', 12), ('washer', NULL)", allow_write: true });
  await page.goto('/#data');
  await page.locator('#dConn').selectOption(id);
  await page.locator('.tlist [data-dtable="items"]').click();
  await expect(page.locator('table.grid tbody tr')).toHaveCount(3);
  await page.locator('[data-rbtoggle]').click();
  await page.locator('#rb [data-rbcol]').first().selectOption('name');
  let release; const held = new Promise(r => { release = r; });
  let n = 0;
  await page.route('**/__call/data.rows', async (route) => { if (n++ === 0) await held; await route.continue(); }); // the first request is slow
  const input = page.locator('#rb input[data-rbval]').first();
  await input.fill('nut'); // request 1 (held)
  await expect.poll(() => n).toBe(1);
  await input.fill('was'); // request 2 answers first
  await expect(page.locator('table.grid tbody tr')).toHaveCount(1);
  await expect(page.locator('table.grid tbody tr')).toContainText('washer');
  release(); // the older answer (nut) arrives now
  await page.waitForTimeout(300); // let it land; nothing observable changes when it is ignored
  await expect(page.locator('table.grid tbody tr')).toContainText('washer');
});

test('data browser: tables, rows, sort, filter, structure, SQL and read-only', async ({ page, browserName }) => {
  const id = 'uisqlite-' + browserName;
  const file = path.join(process.env.LS_HOME, id + '.sqlite');
  await call(page, 'data.connection.save', { connection: { id, name: 'UI ' + browserName, driver: 'sqlite', file, read_only: false } });
  await call(page, 'data.query', { id, sql: 'CREATE TABLE IF NOT EXISTS items (id INTEGER PRIMARY KEY, name TEXT, qty INTEGER)', allow_write: true });
  await call(page, 'data.query', { id, sql: "DELETE FROM items", allow_write: true });
  await call(page, 'data.query', { id, sql: "INSERT INTO items (name, qty) VALUES ('bolt', 5), ('nut', 12), ('washer', NULL)", allow_write: true });
  await call(page, 'data.readonly', { id, read_only: true });

  await page.goto('/#data');
  await expect(page.locator('#dConn')).toBeVisible();
  await page.locator('#dConn').selectOption(id); // waits for the connection to be listed
  await expect(page.locator('#dConn')).toHaveValue(id);
  await page.locator('.tlist [data-dtable="items"]').click();
  await expect(page.locator('table.grid tbody tr')).toHaveCount(3);
  await expect(page.locator('table.grid td.null')).toHaveCount(1);
  await expect(page.locator('table.grid tbody tr').first()).toContainText('bolt'); // by id
  await page.locator('[data-sortcol="qty"]').click();
  await expect(page.locator('table.grid tbody tr').first()).not.toContainText('bolt'); // ascending: the empty one first
  await page.locator('[data-sortcol="qty"]').click(); // descending
  await expect(page.locator('table.grid tbody tr').first()).toContainText('nut');
  // Rule Builder: name contains "was", then OR qty at least 10 in a group
  await page.locator('[data-rbtoggle]').click();
  const rb = page.locator('#rb');
  await rb.locator('[data-rbcol]').first().selectOption('name');
  await rb.locator('input[data-rbval]').first().fill('was');
  await expect(page.locator('table.grid tbody tr')).toHaveCount(1);
  await expect(page.locator('.dbar').first()).toContainText('of 1');
  await expect(rb.locator('.rb-code')).toContainText('"name" LIKE ?');
  await rb.locator('[data-rbaddg]').click();
  await rb.locator('[data-rbcomb]').click(); // and -> or
  const inner = rb.locator('.rb-group .rb-rule').first();
  await inner.locator('[data-rbcol]').selectOption('qty');
  await inner.locator('[data-rbop]').selectOption('>=');
  await inner.locator('input[data-rbval]').fill('10');
  await expect(page.locator('table.grid tbody tr')).toHaveCount(2); // washer, nut
  await rb.locator('[data-rbtab="text"]').click();
  await expect(rb.locator('.rb-text')).toContainText('qty at least 10');
  await page.locator('[data-rbundo="-1"]').click();
  await expect(page.locator('table.grid tbody tr')).toHaveCount(1);

  await page.locator('[data-dtab="structure"]').click();
  await expect(page.locator('#view table.t')).toContainText('qty');

  await page.locator('[data-dtab="sql"]').click();
  await expect(page.locator('#dSQL')).toBeVisible();
  await page.locator('#dSQL').fill('DELETE FROM items');
  await expect(page.locator('#dSQL')).toHaveValue('DELETE FROM items');
  await page.keyboard.press('ControlOrMeta+Enter');
  await expect(page.locator('[role="alert"]')).toContainText('read-only');
  expect((await call(page, 'data.query', { id, sql: 'SELECT count(*) AS n FROM items' })).rows[0][0]).toBe('3');
  await page.locator('#dSQL').fill('SELECT name FROM items ORDER BY id');
  await page.locator('[data-cmd="drun"]').click();
  await expect(page.locator('table.grid tbody tr')).toHaveCount(3);

  await page.locator('[data-cmd="dwrite"]').click();
  await page.locator('#keysDialog [data-dlg="ok"]').click();
  await expect(page.locator('[data-cmd="dreadonly"]')).toBeVisible();
  await page.locator('[data-cmd="dreadonly"]').click();
  await expect(page.locator('[data-cmd="dwrite"]')).toBeVisible();
  await call(page, 'data.connection.delete', { id });
});

test('multiple folders: Laravel in an account group, view tabs, group by git account', async ({ page }) => {
  const work = path.join(process.env.LS_HOME, 'work');
  const shop = path.join(work, 'acct-a', 'shop');
  const w = (rel, txt) => { const f = path.join(shop, rel); fs.mkdirSync(path.dirname(f), { recursive: true }); fs.writeFileSync(f, txt); };
  w('artisan', '#!/usr/bin/env php');
  w('composer.json', '{"require":{"php":"^8.2","laravel/framework":"^11.0"}}');
  w('vendor/autoload.php', '<?php');
  w('public/index.php', '<?php echo "laravel";');
  w('.git/HEAD', 'ref: refs/heads/develop\n');
  w('.git/config', '[remote "origin"]\n\turl = git@personal:itismowgli/shop.git\n');
  const before = (await call(page, 'settings.get')).roots;
  await call(page, 'settings.update', { roots: [...before, { path: work, label: 'work' }] });

  await page.goto('/#projects');
  await page.reload(); // pick up the new folder now instead of on the next refresh
  // Filter: Filter → Type → Laravel adds a chip "Type is Laravel"
  await page.locator('.vtabs [data-cmd="filtermenu"]').click();
  await page.locator('#menu [data-fprop="type"]').click();
  await page.locator('#menu [data-fval="laravel"]').click();
  await page.keyboard.press('Escape');
  await expect(page.locator('.fchip')).toContainText('Laravel');
  await expect(page.locator('.row')).toHaveCount(1);
  await expect(page.locator('.row')).toContainText('shop');
  await expect(page.locator('.row')).toContainText('develop');
  await page.locator('[data-cmd="displaymenu"]').click();
  await page.locator('#groupBy').selectOption('account');
  await page.keyboard.press('Escape');
  await expect(page.locator('.group').first()).toContainText('itismowgli');
  await page.locator('.row', { hasText: 'shop' }).click();
  await openPlace(page, 'git');
  await expect(page.locator('#detail')).toContainText('SSH alias personal');
  await page.locator('#detail .pback').click();
  await openPlace(page, 'settings');
  await expect(page.locator('#detail [data-edit="docroot"]')).toContainText('public');

  await page.locator('#filter').fill('zzz-nothing');
  await expect(page.locator('.empty-state')).toContainText('No matching projects');
  await page.locator('.empty-state [data-cmd="clearfilter"]').click();
  await call(page, 'settings.update', { roots: before });
  fs.rmSync(work, { recursive: true, force: true });
});

test('settings: add and remove a projects folder, errors next to the row', async ({ page }) => {
  await page.goto('/#settings');
  await page.locator('[data-setsec="folders"]').click();
  const rows = page.locator('.root-row');
  const n = await rows.count();
  await page.locator('[data-cmd="rootadd"]').click();
  await expect(rows).toHaveCount(n + 1);
  await rows.last().locator('[data-rootf="path"]').fill('/no/such/folder');
  await page.locator('[data-cmd="setsave"]').click();
  await expect(rows.last().locator('.field-error')).toContainText('existing folder');
  const dir = path.join(process.env.LS_HOME, 'more');
  fs.mkdirSync(dir, { recursive: true });
  await rows.last().locator('[data-rootf="path"]').fill(dir);
  await page.locator('[data-cmd="setsave"]').click();
  await expect(page.locator('.save-bar')).not.toContainText('Unsaved', { timeout: 30_000 });
  await expect.poll(async () => (await call(page, 'settings.get')).roots.length).toBe(n + 1);
  await rows.last().locator('[data-rootdel]').click();
  await page.locator('[data-cmd="setsave"]').click();
  await expect.poll(async () => (await call(page, 'settings.get')).roots.length).toBe(n);
});

test('overview has sections and a status side panel', async ({ page }) => {
  await call(page, 'sites.update', { folder: 'hello', enabled: true });
  await page.goto('/#overview');
  await expect(page.locator('.ov-head h1')).toHaveText(/^\d+ of \d+ projects? running$/); // a status, not a greeting
  await expect(page.locator('.ov-sec', { hasText: 'Running' })).toContainText('hello');
  for (const h of ['Services', 'Health', 'Projects', 'Folders']) await expect(page.locator('.ov-side')).toContainText(h);
  await expect(page.locator('.ov-chips')).toHaveCount(0); // the side panel already lists the services
});

test('overview: a service row opens a menu to restart, stop or see its logs', async ({ page }) => {
  await page.goto('/#overview');
  const row = page.locator('.ov-side [data-svc="apache"]');
  await expect(row).toBeVisible();
  await row.click();
  const menu = page.locator('#menu.open');
  await expect(menu).toContainText('Restart Apache'); // only that service, not all of them
  await expect(menu).toContainText(/Stop all services|Start Apache/);
  const asked = [];
  await page.route('**/__call/services.restart', r => { asked.push(JSON.parse(r.request().postData())); return r.fulfill({ json: { log: ['Restarted Apache'] } }); });
  await menu.locator('[data-menu="restartsvc-apache"]').click();
  await expect.poll(() => asked).toEqual([{ service: 'apache' }]);
  await page.unroute('**/__call/services.restart');
  await row.click();
  const stopped = [];
  await page.route('**/__call/services.stop', r => { stopped.push(JSON.parse(r.request().postData())); return r.fulfill({ json: { log: ['Stopped Apache'] } }); });
  await page.locator('#menu.open [data-menu="stopsvc-apache"]').click();
  await expect(page.locator('[data-dlg="ok"]')).toBeVisible(); // asks first
  await expect(page.locator('h3', { hasText: 'Stop Apache?' })).toBeVisible();
  await page.locator('[data-dlg="ok"]').click();
  await expect.poll(() => stopped).toEqual([{ service: 'apache' }]);
  await page.unroute('**/__call/services.stop');
  await row.click();
  await page.locator('#menu.open [data-menu="svclog-apache"]').click();
  await expect(page.locator('#ph .title')).toContainText('Logs');
});

test('terminal: row icon, T shortcut, shortcut sheet and the project Open menu use the chosen terminal', async ({ page }) => {
  const opened = [];
  await page.route('**/__call/apps.list', r => r.fulfill({ contentType: 'application/json', body: JSON.stringify({ apps: [{ id: 'fake-term', name: 'Fake Term', kind: 'terminal' }], defaults: { terminal: 'fake-term' } }) }));
  await page.route('**/__call/open', r => { opened.push(JSON.parse(r.request().postData())); return r.fulfill({ contentType: 'application/json', body: 'null' }); });
  await page.goto('/#projects');
  await page.reload();
  const row = page.locator('.row[data-row="hello"]');
  await row.hover();
  await expect(row.locator('[data-openwith="terminal"]')).toHaveAttribute('title', /Fake Term/);
  await row.locator('[data-openwith="terminal"]').click();
  await expect.poll(() => opened.length).toBe(1);
  expect(opened[0]).toMatchObject({ folder: 'hello', app: 'fake-term' });
  await row.click();
  await expect(page.locator('#detail.open')).toBeVisible();
  await page.locator('#view').click({ position: { x: 5, y: 5 } }).catch(() => {});
  await page.keyboard.press('t');
  await expect.poll(() => opened.length).toBe(2);
  expect(opened[1]).toMatchObject({ folder: 'hello', app: 'fake-term' });
  await page.locator('#detail [data-openmore]').click();
  await expect(page.locator('#menu [data-openuse="terminal"]')).toContainText('Fake Term');
  await page.keyboard.press('Escape');
  await page.keyboard.press('ControlOrMeta+/');
  await expect(page.locator('#keysDialog')).toContainText('Open it in a terminal');
});

test('command palette: one entry per project drills into its actions; settings and global commands are searchable', async ({ page }) => {
  await page.keyboard.press('ControlOrMeta+k');
  const list = page.locator('#pList');
  // no per-project command flood: one entry per project, no inline actions without a name typed
  await expect(list.locator('.item', { hasText: 'hello…' })).toHaveCount(1);
  await expect(list.locator('.item', { hasText: 'Switch on hello' })).toHaveCount(0);
  await expect(list).toContainText('Restart all services');
  await expect(list).not.toContainText('Restart PHP'); // that one belongs to a project
  // typing a project's name lists its actions right there
  await page.keyboard.type('hello');
  await expect(list.locator('.item', { hasText: 'Switch on hello' })).toHaveCount(1);
  await expect(list.locator('.item', { hasText: 'Open hello in a terminal' })).toHaveCount(1);
  // the project entry opens its own list, named without repeating the project
  await page.locator('#pInput').fill('');
  await list.locator('.item', { hasText: 'hello…' }).click();
  await expect(page.locator('#overlay.open')).toBeVisible();
  await expect(list).toContainText('Switch on');
  await expect(list).toContainText('Open in a terminal');
  await expect(list).toContainText('Switch PHP…');
  await list.locator('.item', { hasText: 'Switch PHP…' }).click();
  await expect(list).toContainText('PHP 8.3');
  await page.keyboard.press('Escape'); // one level back
  await expect(list).toContainText('Switch PHP…');
  await page.keyboard.press('Escape');
  await expect(list.locator('.item', { hasText: 'hello…' })).toHaveCount(1);
  await page.keyboard.press('Escape');
  await expect(page.locator('#overlay.open')).toHaveCount(0);
  // settings sections
  await page.keyboard.press('ControlOrMeta+k');
  await page.keyboard.type('settings php');
  await expect(page.locator('#pList .item.sel')).toContainText('Settings: PHP');
  await page.keyboard.press('Enter');
  await expect(page.locator('.settings nav a.on')).toContainText('PHP');
});

test('project pane: fixed header with ring, address, Open split and ⋯ menu, then a list of places', async ({ page }) => {
  await call(page, 'sites.update', { folder: 'hello', enabled: true });
  await page.route('**/__call/open', r => r.fulfill({ json: {} })); // nothing really opens
  await page.goto('/#projects/hello');
  const head = page.locator('#detail .ihead');
  await expect(head.locator('.rstate')).toHaveText('Running');
  await expect(head.locator('[data-ring]')).toHaveAttribute('aria-checked', 'true');
  await expect(head.locator('.addr')).toContainText('hello.test');
  await expect(head.locator('.addr [data-copy]')).toBeVisible();
  await expect(head.locator('.isum')).toHaveCount(0); // each fact once: PHP lives in the Settings row, health beside the status word
  // the ring switches the project off and on, and says so in words
  await head.locator('[data-ring]').click();
  await expect(head.locator('.rstate')).toHaveText('Off');
  await head.locator('[data-ring]').click();
  await expect(head.locator('.rstate')).toHaveText('Running');
  // places: only those that apply, each with a one-line summary
  for (const id of ['settings', 'database', 'logs', 'requests', 'share']) await expect(placeBtn(page, id)).toBeVisible();
  await expect(placeBtn(page, 'git')).toHaveCount(0); // not a git project
  await expect(placeBtn(page, 'settings').locator('.place-s')).toContainText('PHP');
  await expect(placeBtn(page, 'share').locator('.place-s')).toHaveText('Off');
  // the header stays put while a long page scrolls
  await openPlace(page, 'settings');
  await page.locator('#detail .db').evaluate(el => { el.scrollTop = 400; });
  await expect(page.locator('#detail .dh h2')).toBeInViewport();
  await page.locator('#detail .pback').click();
  // Open split: the way you last opened it becomes the big button
  await expect(head.locator('.split-main')).toHaveAttribute('title', /Browser/); // the header says Open; the tooltip names the app
  await head.locator('[data-openmore]').click();
  await page.locator('#menu [data-openuse="files"]').click();
  await expect(head.locator('.split-main')).not.toHaveAttribute('title', /Browser/);
  await page.reload();
  await expect(page.locator('#detail .ihead .split-main')).not.toHaveAttribute('title', /Browser/); // remembered
  await page.evaluate(() => localStorage.removeItem('ls.openPrimary'));
  await page.reload();
  // the ⋯ menu
  await page.locator('#detail [data-pmore]').click();
  const menu = page.locator('#menu.open');
  for (const t of ['Rename…', 'Hide', 'Move to Trash…', 'Health check', 'Copy path', 'Reveal in']) await expect(menu).toContainText(t);
  await page.keyboard.press('Escape');
});

test('drilling in: Esc and Back return to the same row and scroll; sub-pages stack', async ({ page }) => {
  await call(page, 'sites.update', { folder: 'hello', enabled: true });
  await page.goto('/#projects/hello');
  await expect(placeBtn(page, 'share')).toBeVisible();
  await placeBtn(page, 'logs').focus();
  await page.keyboard.press('ArrowUp'); // arrow keys move between places
  await expect(placeBtn(page, 'database')).toBeFocused();
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('Enter');
  await expect(page.locator('#detail .dh h2')).toContainText('hello · Logs');
  await page.keyboard.press('Escape');
  await expect(placeBtn(page, 'logs')).toBeFocused();
  await expect(page.locator('#detail.open')).toBeVisible(); // Esc left the page, not the project
  // Settings → php.ini → back → back
  await openPlace(page, 'settings');
  await page.locator('#detail [data-push="ini"]').click();
  await expect(page.locator('#detail .dh h2')).toContainText('php.ini');
  await page.locator('#detail .pback').click();
  await expect(page.locator('#detail .dh h2')).toContainText('hello · Settings');
  await expect(page.locator('#detail [data-push="ini"]')).toBeFocused();
  await page.locator('#detail .pback').click();
  await expect(placeBtn(page, 'settings')).toBeFocused();
  await expect(page.locator('#detail .places')).toBeVisible();
  // a project opens on its root again, unless you came back
  await openPlace(page, 'settings');
  await page.locator('.row[data-row="blog"]').click();
  await page.locator('.row[data-row="hello"]').click();
  await expect(page.locator('#detail .places')).toBeVisible();
});

test('read then edit: a row is quiet text until clicked; Enter saves, Esc cancels; managed rows are locked', async ({ page }) => {
  await call(page, 'sites.update', { folder: 'hello', enabled: true });
  await page.goto('/#projects/hello');
  await openPlace(page, 'settings');
  const row = page.locator('#detail [data-edit="docroot"]');
  await expect(row).toBeVisible();
  await expect(page.locator('#detail [data-field="docroot"]')).toHaveCount(0);
  await row.focus(); await page.keyboard.press('Enter'); // keyboard: Tab focuses, Enter edits
  const input = page.locator('#detail [data-field="docroot"]');
  await expect(input).toBeFocused();
  await input.fill('nowhere');
  await page.keyboard.press('Escape'); // cancels
  await expect(input).toHaveCount(0);
  await expect(page.locator('#detail .dh h2')).toContainText('Settings'); // Esc closed the field, not the page
  expect((await siteState(page, 'hello')).docroot).toBe('');
  for (const g of ['General', 'PHP', 'Server', 'Danger zone']) await expect(page.locator('#detail .sg h3', { hasText: g })).toBeVisible();
  await expect(page.locator('#detail [data-projtrash]')).toBeVisible();
});

test('Needs attention lists each problem with its fix, and is absent when there are none', async ({ page }) => {
  await call(page, 'sites.update', { folder: 'blog', enabled: false });
  await page.goto('/#projects/blog');
  await expect(placeBtn(page, 'settings')).toBeVisible();
  await expect(page.locator('#detail .attn')).toHaveCount(0);
  // a project that needs PHP packages that are not installed
  const dir = path.join(process.env.LS_HOME, 'sites', 'needsdeps');
  fs.mkdirSync(dir, { recursive: true });
  fs.writeFileSync(path.join(dir, 'composer.json'), '{"require":{"php":">=7.4"}}');
  fs.writeFileSync(path.join(dir, 'index.php'), '<?php echo 1;');
  await call(page, 'sites.update', { folder: 'needsdeps', enabled: true });
  await page.goto('/#projects/needsdeps');
  await page.reload();
  await expect(page.locator('#detail .attn h3')).toHaveText('Needs attention');
  await expect(page.locator('#detail .attn-i', { hasText: 'Composer packages' }).locator('[data-install="needsdeps"]')).toBeVisible();
  fs.rmSync(dir, { recursive: true, force: true });
});

test('health check runs by itself once and shows a chip beside the status word', async ({ page }) => {
  await call(page, 'sites.update', { folder: 'hello', enabled: true });
  let n = 0;
  // the sandbox's own check may carry a warning; the chip beside the status word shows only a clean one
  await page.route('**/__call/sites.check', r => { n++; return r.fulfill({ json: [{ area: 'Project', name: 'PHP', status: 'ok' }] }); });
  await page.goto('/#projects/hello');
  await expect(page.locator('#detail .ihead .irow').first().locator('.hcl')).toBeVisible({ timeout: 20000 });
  await expect(page.locator('#detail .isum')).toHaveCount(0);
  await expect(page.locator('.row[data-row="hello"] .chip.hc')).toHaveCount(0); // health shows once, in the project's header
  expect(n).toBe(1);
  await page.locator('.row[data-row="hello"]').click(); // close and reopen: cached for a minute
  await page.locator('.row[data-row="hello"]').click();
  await page.waitForTimeout(1200);
  expect(n).toBe(1);
});

test('a long operation shows one progress toast with the time, then the result', async ({ page }) => {
  await call(page, 'db.drop', { name: 'progdb' }).catch(() => {});
  await call(page, 'db.create', { name: 'progdb' });
  let release; const gate = new Promise(x => { release = x; });
  await page.route('**/__call/db.backup', async r => { await gate; await r.continue(); }); // finishes when the test says so
  await page.clock.install(); // the page's timers run at normal speed until the test moves them
  await page.goto('/#databases');
  await page.locator('[data-dbmore="mysql|progdb"]').click();
  await page.locator('#menu [data-dbact="backups|mysql|progdb"]').click();
  await page.locator('#keysDialog [data-r="now"]').click();
  const op = page.locator('#toasts .toast.op');
  await expect(op).toContainText('Backing up progdb');
  await expect(op.locator('.spinner')).toBeVisible();
  await expect(op.locator('[data-elapsed]')).toBeVisible();
  await page.clock.runFor(2000); // two seconds pass while it works
  await expect(op).toHaveCount(1);
  release();
  const done = page.locator('#toasts .toast', { hasText: 'Backup saved' });
  await expect(done).toBeVisible({ timeout: 15000 });
  await expect(op).toHaveCount(0);
  await done.hover(); // timers pause while the pointer is over the toasts
  await page.clock.runFor(8000);
  await expect(done).toBeVisible();
  await page.mouse.move(5, 5);
  await page.clock.runFor(8000);
  await expect(done).toHaveCount(0);
  await call(page, 'db.drop', { name: 'progdb' }).catch(() => {});
});

test('a failed long operation keeps its error until dismissed', async ({ page }) => {
  await call(page, 'db.drop', { name: 'progdb2' }).catch(() => {});
  await call(page, 'db.create', { name: 'progdb2' });
  await page.route('**/__call/db.backup', r => r.fulfill({ status: 400, contentType: 'application/json', body: '{"error":"disk is full"}' }));
  await page.goto('/#databases');
  await page.locator('[data-dbmore="mysql|progdb2"]').click();
  await page.locator('#menu [data-dbact="backups|mysql|progdb2"]').click();
  await page.locator('#keysDialog [data-r="now"]').click();
  const err = page.locator('#toasts .toast', { hasText: 'disk is full' });
  await expect(err).toBeVisible();
  await page.waitForTimeout(10000); // longer than any normal error toast
  await expect(err).toBeVisible();
  await err.locator('.toast-x').click();
  await expect(err).toHaveCount(0);
  expect(page.errors.some(e => /disk is full/.test(e))).toBe(true); // reported like every failed action
  page.errors.length = 0;
  await call(page, 'db.drop', { name: 'progdb2' }).catch(() => {});
});

test('setup checklist: only required steps count, extras are optional, it hides once a project runs and Help brings it back', async ({ page }) => {
  // the sandbox never sets up .test domains, which counts as required once a project is on: answer as a finished setup does
  await page.route('**/__call/setup.status', async (route) => { const res = await route.fetch(); await route.fulfill({ response: res, json: { ...await res.json(), items: [] } }); });
  await page.goto('/#overview');
  const launch = page.locator('.launch');
  await expect(launch).toBeVisible();
  await expect(launch.locator('.launch-h .note')).toHaveText(/^\d of 3 done$/);
  await expect(launch.locator('.launch-g', { hasText: 'Optional' })).toContainText('A database of your own');
  await call(page, 'sites.update', { folder: 'hello', enabled: true });
  await page.reload();
  await expect(page.locator('.ov-head h1')).toContainText('running');
  await expect(launch).toHaveCount(0);
  await page.locator('[data-cmd="helpmenu"]').click();
  await page.locator('#menu [data-menu="launchshow"]').click();
  await expect(launch).toBeVisible();
  await page.locator('[data-launchhide]').click();
  await expect(launch).toHaveCount(0);
});

test('accessibility: the project list is a listbox of options with a roving tabindex and hidden status text', async ({ page }) => {
  await call(page, 'sites.update', { folder: 'hello', enabled: true });
  await page.goto('/#projects');
  const box = page.getByRole('listbox', { name: 'Projects' });
  await expect(box).toBeVisible();
  const opts = box.getByRole('option');
  expect(await opts.count()).toBeGreaterThan(2);
  const stops = await page.locator('.row[role="option"][tabindex="0"]').count();
  expect(stops).toBe(1);
  await expect(page.locator('.row[data-row="hello"] .ring .sr-only')).toHaveText('Running');
  await expect(page.locator('.row[data-row="pubapp"] .ring .sr-only')).toHaveText('Off');
  await page.locator('.row[data-row="pubapp"]').focus();
  await page.keyboard.press('Enter');
  await expect(page.locator('.row[data-row="pubapp"]')).toHaveAttribute('aria-selected', 'true');
  await expect(page.locator('#detail.open')).toBeVisible();
  await expect(page.locator('.row[role="option"][tabindex="0"]')).toHaveAttribute('data-row', 'pubapp');
  await page.keyboard.press('k'); // selection and focus move together
  await expect(page.locator('.row[role="option"][aria-selected="true"]')).toHaveCount(1);
  const sel = await page.locator('.row[aria-selected="true"]').getAttribute('data-row');
  expect(sel).not.toBe('pubapp');
  expect(await page.evaluate(() => document.activeElement.dataset.row)).toBe(sel);
});

test('MAMP options only show where MAMP is found', async ({ page }) => {
  const found = ((await call(page, 'status')).import_sources || []).some(x => x.found && /^mamp/.test(x.id));
  await page.goto('/#projects/hello');
  await openPlace(page, 'settings');
  await expect(page.locator('#detail [data-edit="db_server"]')).toHaveCount(found ? 1 : 0);
});

test('sites.ready answers for a project', async ({ page }) => {
  const r = await call(page, 'sites.ready', { folder: 'hello', timeout_ms: 500 });
  expect(typeof r.ready).toBe('boolean');
});

test('data browser: the # and the row numbers stay on top when a wide table scrolls', async ({ page, browserName }) => {
  const id = 'uiwide-' + browserName, cols = Array.from({ length: 14 }, (_, i) => 'column_' + i);
  await call(page, 'data.connection.save', { connection: { id, name: 'Wide ' + browserName, driver: 'sqlite', file: path.join(process.env.LS_HOME, id + '.sqlite'), read_only: false } });
  for (const sql of ['DROP TABLE IF EXISTS wide', `CREATE TABLE wide (id INTEGER PRIMARY KEY, ${cols.map(c => c + ' TEXT')})`,
    `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 60) INSERT INTO wide SELECT i, ${cols.map(() => "'a fairly long value ' || i")} FROM n`]) await call(page, 'data.query', { id, sql, allow_write: true });
  await page.goto('/#data');
  await page.locator('#dConn').selectOption(id);
  await page.locator('.tlist [data-dtable="wide"]').click();
  await page.locator('[data-cmd="dedit"]').click();
  await page.locator('td[data-cell]').nth(1).click(); // an open cell must not cover its row number either
  await expect(page.locator('td.editing')).toHaveCount(1);
  // what is painted at the left edge of the header and of a row, after scrolling the grid
  const top = (x, y) => page.locator('.grid-wrap').evaluate((w, [x, y]) => {
    w.scrollLeft = x; w.scrollTop = y;
    const r = w.getBoundingClientRect(), h = w.querySelector('th.rn').getBoundingClientRect(), row = w.querySelector('tbody tr').getBoundingClientRect();
    const at = (py) => { const c = document.elementFromPoint(r.left + h.width - 6, py)?.closest('th, td'); return c && c.tagName + (c.classList.contains('rn') ? '.rn' : ' ' + c.textContent); };
    return [w.scrollLeft, at(h.top + h.height / 2), at(y ? h.bottom - 3 : row.top + row.height / 2)];
  }, [x, y]);
  for (const x of [60, 90, 300]) expect(await top(x, 0)).toEqual([x, 'TH.rn', 'TD.rn']);
  expect(await top(300, 200)).toEqual([300, 'TH.rn', 'TH.rn']);
  if (process.env.LS_SHOTS) for (const s of ['light', 'dark']) { await page.evaluate(t => { document.documentElement.dataset.theme = t; }, s); await page.waitForTimeout(200); await top(90, 0); await page.locator('.grid-wrap').screenshot({ path: path.join(process.env.LS_SHOTS, `grid-${browserName}-${s}.png`) }); }
});

test('data browser: only the rows and the table list scroll, and nothing moves', async ({ page, browserName }) => {
  const id = 'uifit-' + browserName;
  await call(page, 'data.connection.save', { connection: { id, name: 'Fit ' + browserName, driver: 'sqlite', file: path.join(process.env.LS_HOME, id + '.sqlite'), read_only: false } });
  const sql = (q) => call(page, 'data.query', { id, sql: q, allow_write: true });
  for (let i = 0; i < 14; i++) await sql(`CREATE TABLE IF NOT EXISTS t_${String(i).padStart(2, '0')} (id INTEGER PRIMARY KEY, cl INTEGER, images TEXT, last TEXT)`);
  await sql('DELETE FROM t_05');
  await sql("WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 58) INSERT INTO t_05 SELECT i, 5, 'a-long-file-name-' || i || '.jpg', 'Y' FROM n");
  const right = [];
  for (const height of [640, 761, 900]) { // the list of tables overflows in the first, and fits in the last
    await page.setViewportSize({ width: 1204, height });
    await page.goto('/#data');
    await page.locator('#dConn').selectOption(id);
    await page.locator('.tlist [data-dtable="t_05"]').click();
    await expect(page.locator('table.grid tbody tr')).toHaveCount(58);
    const scrolls = await page.evaluate(() => [...document.querySelectorAll('#view, #view *')].filter(e => e.scrollHeight > e.clientHeight + 1 && /auto|scroll/.test(getComputedStyle(e).overflowY)).map(e => e.classList[0]));
    expect(scrolls).toContain('grid-wrap');
    expect(scrolls.filter(c => !['grid-wrap', 'tlist'].includes(c)), 'the page itself must not scroll').toEqual([]);
    right.push((await page.locator('.tlist .count').first().boundingBox()).x);
  }
  expect(new Set(right).size, 'the counts stay put when the scrollbar comes and goes: ' + right).toBe(1);
  // the editor lies exactly on its cell, and no other cell moves; a narrow last cell still gets a usable editor
  await page.locator('[data-cmd="dedit"]').click();
  const boxes = () => page.locator('tbody tr').nth(5).locator('td').evaluateAll(l => l.map(e => { const r = e.getBoundingClientRect(); return [r.x, r.y, r.width, r.height].map(Math.round).join(); }));
  const before = await boxes();
  for (const col of [2, 1, 3]) {
    await page.locator(`tbody tr:nth-child(6) td[data-cell$=":${col}"]`).click();
    await expect(page.locator('.cell-in')).toBeFocused();
    expect(await boxes()).toEqual(before);
    const gap = await page.locator('.cell-in').evaluate(i => { const a = i.getBoundingClientRect(), t = i.closest('td'), b = t.getBoundingClientRect(); return { left: a.left - b.left, top: a.top - b.top, bottom: b.bottom - a.bottom, width: a.width - b.width, last: t === t.parentElement.lastElementChild, text: parseFloat(getComputedStyle(i).paddingLeft) - parseFloat(getComputedStyle(t).paddingLeft) }; });
    expect(gap.text, 'the text starts where it was').toBe(0);
    expect(Math.abs(gap.top)).toBeLessThanOrEqual(1); expect(Math.abs(gap.bottom)).toBeLessThanOrEqual(1);
    if (col === 2) { expect(Math.abs(gap.left)).toBeLessThanOrEqual(1); expect(Math.abs(gap.width)).toBeLessThanOrEqual(1); }
    await page.keyboard.press('Escape');
    await expect(page.locator('.cell-in')).toHaveCount(0);
  }
  const edge = (sel) => page.locator(sel).evaluateAll(l => new Set(l.map(e => Math.round(e.getBoundingClientRect().left))).size);
  expect(await edge('tbody .rn .rowx'), 'the bins line up').toBe(1);
});

test('sidebar: counts and chevrons share one right edge', async ({ page }) => {
  await page.goto('/#overview');
  await page.evaluate(() => { document.querySelector('#side .sect[data-sect="running"] + .sect-body .sb-in').innerHTML = ['a', 'a-much-longer-name'].map(n => `<div class="node"><a><span class="dot on"></span><span class="lbl">${n}</span><button class="twist" title="Shortcuts"><svg class="svg-i" viewBox="0 0 16 16"></svg></button></a></div>`).join(''); });
  const twists = await page.locator('#side .nav > .node > a > .twist').evaluateAll(l => l.map(e => Math.round(e.getBoundingClientRect().right)));
  expect(twists.length).toBeGreaterThan(3);
  expect(new Set(twists).size, 'chevrons: ' + twists).toBe(1);
  const counts = await page.locator('#side .nav .count').evaluateAll(l => l.filter(e => e.textContent && e.offsetWidth).map(e => Math.round(e.closest('a').getBoundingClientRect().right - e.getBoundingClientRect().right)));
  expect(new Set(counts).size, 'counts: ' + counts).toBe(1);
  const row = page.locator('#side .nav > .node > a').first(), was = await row.locator('.lbl').boundingBox();
  await row.hover();
  await expect(row.locator('.twist')).toHaveCSS('opacity', '1');
  await expect(row.locator('.count')).toHaveCSS('opacity', '0');
  await expect.poll(() => row.locator('.lbl').boundingBox()).toEqual(was); // none while the sidebar redraws
  if (process.env.LS_SHOTS) await page.locator('#side').screenshot({ path: path.join(process.env.LS_SHOTS, 'side.png') });
});

test('data browser: Edit mode stages changes, shows the SQL, saves in one go', async ({ page, browserName }) => {
  const id = 'uiedit-' + browserName;
  const file = path.join(process.env.LS_HOME, id + '.sqlite');
  await call(page, 'data.connection.save', { connection: { id, name: 'Edit ' + browserName, driver: 'sqlite', file, read_only: false } });
  await call(page, 'data.query', { id, sql: 'CREATE TABLE IF NOT EXISTS items (id INTEGER PRIMARY KEY, name TEXT)', allow_write: true });
  await call(page, 'data.query', { id, sql: 'DELETE FROM items', allow_write: true });
  await call(page, 'data.query', { id, sql: "INSERT INTO items VALUES (1, 'bolt'), (2, 'nut')", allow_write: true });
  await call(page, 'data.readonly', { id, read_only: true });
  await page.goto('/#data');
  await page.locator('#dConn').selectOption(id);
  await page.locator('.tlist [data-dtable="items"]').click();
  await expect(page.locator('table.grid tbody tr')).toHaveCount(2);
  // View mode: cells are not editable
  await expect(page.locator('td[data-cell]')).toHaveCount(0);
  // Edit on a read-only connection asks first
  await page.locator('[data-cmd="dedit"]').click();
  await page.locator('#keysDialog [data-dlg="ok"]').click();
  await expect(page.locator('.editbar')).toContainText('Editing');
  await page.locator('td[data-cell="r:0:1"]').click();
  await page.locator('td.editing input').fill('bolt M6');
  await page.keyboard.press('Enter');
  await expect(page.locator('td.changed')).toHaveCount(1);
  await page.locator('[data-rowdel="1"]').click();
  await expect(page.locator('.editbar')).toContainText('2 changes');
  expect((await call(page, 'data.query', { id, sql: 'SELECT count(*) FROM items' })).rows[0][0]).toBe('2'); // nothing written yet
  await page.locator('[data-cmd="dreview"]').click();
  await expect(page.locator('#keysDialog .sqlprev')).toContainText("UPDATE");
  await expect(page.locator('#keysDialog .sqlprev')).toContainText("DELETE");
  await expect(page.locator('#keysDialog')).toContainText('No backup is made for this server.');
  await page.locator('#keysDialog [data-dlg="ok"]').click();
  await expect.poll(async () => (await call(page, 'data.query', { id, sql: "SELECT group_concat(name) FROM items" })).rows[0][0]).toBe('bolt M6');
  await expect(page.locator('table.grid tbody tr')).toHaveCount(1);
  await call(page, 'data.connection.delete', { id });
});

test('data browser: a change is backed up first, and can be put back', async ({ page }) => {
  const shot = async (n) => { if (process.env.LS_SHOTS) for (const s of ['light', 'dark']) { await page.evaluate(t => { document.documentElement.dataset.theme = t; }, s); await page.waitForTimeout(250); await page.screenshot({ path: path.join(process.env.LS_SHOTS, `${n}-${s}.png`) }); } };
  await call(page, 'db.drop', { name: 'backdb' }).catch(() => {});
  await call(page, 'db.create', { name: 'backdb' });
  const id = 'localsites', q = (sql) => call(page, 'data.query', { id, schema: 'backdb', sql, allow_write: true });
  await call(page, 'data.readonly', { id, read_only: false });
  await q('CREATE TABLE items (id INT PRIMARY KEY, name VARCHAR(40))');
  await q("INSERT INTO items VALUES (1, 'bolt'), (2, 'nut')");
  await page.goto('/#databases'); await page.reload();
  await page.locator('tr[data-dbopen="backdb"]').click();
  await page.locator('.tlist [data-dtable="items"]').click();
  await expect(page.locator('table.grid tbody tr')).toHaveCount(2);
  await page.locator('[data-dtab="sql"]').click();
  await expect(page.locator('#dBackupNote')).toHaveText('A backup is made first.');
  await page.locator('#dAllowWrite').check();
  await page.locator('#dSQL').fill("UPDATE items SET name = 'oops'");
  await page.locator('[data-cmd="drun"]').click();
  const back = page.locator('#toasts [data-dbputback]');
  await expect(back).toHaveText('Put it back', { timeout: 30_000 });
  await shot('query');
  await back.click();
  await expect(page.locator('#keysDialog')).toContainText('Restore backdb?');
  await shot('restore');
  await page.locator('#keysDialog [data-dlg="ok"]').click();
  // the table is gone for a moment while the backup is being read in
  await expect.poll(() => q('SELECT name FROM items ORDER BY id').then(r => r.rows.map(x => x[0]).join(), () => ''), { timeout: 30_000 }).toBe('bolt,nut');
  // no backup: nothing changes until the person says so
  let tries = 0;
  await page.route('**/__call/data.query', (r) => {
    const b = JSON.parse(r.request().postData());
    if (b.no_backup || !/DELETE/.test(b.sql)) return r.continue();
    tries++; return r.fulfill({ status: 400, contentType: 'application/json', body: JSON.stringify({ error: 'Nothing was changed, because the backup before it failed: the disk is full' }) });
  });
  await page.locator('#dSQL').fill('DELETE FROM items WHERE id = 1');
  await page.locator('[data-cmd="drun"]').click();
  await expect(page.locator('#keysDialog')).toContainText('Go on without a backup?');
  await shot('without');
  await page.locator('#keysDialog [data-dlg="cancel"]').click();
  await expect(page.locator('[role="alert"]').first()).toContainText('the disk is full');
  expect((await q('SELECT count(*) FROM items')).rows[0][0]).toBe('2');
  await page.locator('[data-cmd="drun"]').click();
  await page.locator('#keysDialog [data-dlg="ok"]').click();
  await expect.poll(async () => (await q('SELECT count(*) FROM items')).rows[0][0]).toBe('1');
  expect(tries).toBe(2);
  await page.unroute('**/__call/data.query');
  await call(page, 'data.readonly', { id, read_only: true });
  await call(page, 'db.drop', { name: 'backdb' });
});

test('git panel shows branch, changes, branches and history', async ({ page }) => {
  const dir = path.join(process.env.LS_HOME, 'sites', 'hello');
  const { execFileSync } = require('child_process');
  const git = (...a) => execFileSync('git', ['-C', dir, ...a], { env: { ...process.env, GIT_AUTHOR_NAME: 't', GIT_AUTHOR_EMAIL: 't@x', GIT_COMMITTER_NAME: 't', GIT_COMMITTER_EMAIL: 't@x' } });
  fs.rmSync(path.join(dir, '.git'), { recursive: true, force: true });
  git('init', '-q', '-b', 'main'); git('add', '-A'); git('commit', '-qm', 'first commit'); git('branch', 'feature/login');
  fs.writeFileSync(path.join(dir, 'new.txt'), 'x');
  await page.goto('/#projects/hello');
  await expect(page.locator('#detail .ihead .gl-b')).toContainText('main'); // the branch is in the header only
  await expect(placeBtn(page, 'git').locator('.place-s')).toHaveText('1 change');
  await openPlace(page, 'git');
  await expect(page.locator('#detail .gtitle')).toContainText('main');
  await expect(page.locator('#detail .gfiles')).toContainText('new.txt');
  await expect(page.locator('#detail .gtree')).toContainText('feature');
  await expect(page.locator('#detail .bg')).toContainText('first commit');
  // Switching with uncommitted changes offers a choice and changes nothing until you pick
  await page.locator('#detail [data-gbranch="feature/login"]').click();
  await page.locator('#menu [data-gswitch]').click();
  await expect(page.locator('#keysDialog')).toContainText('You have uncommitted changes');
  await expect(page.locator('#keysDialog [data-dlg="stash"]')).toHaveText('Stash and switch');
  await expect(page.locator('#keysDialog [data-dlg="wt"]')).toContainText('as a worktree instead');
  await page.locator('#keysDialog [data-dlg="cancel"]').click();
  await expect(page.locator('#detail .gtitle')).toContainText('main');
  fs.rmSync(path.join(dir, 'new.txt'));
  await page.locator('#detail [data-gitreload="hello"]').click();
  await expect(page.locator('#detail .ghead')).toContainText('Clean');
  await page.locator('#detail [data-gbranch="feature/login"]').click();
  await page.locator('#menu [data-gswitch]').click();
  await expect(page.locator('#detail .gtitle')).toContainText('feature/login');
  fs.rmSync(path.join(dir, '.git'), { recursive: true, force: true });
});

test('sidebar: folders tree filters projects; narrow window keeps the layout intact', async ({ page }) => {
  await page.goto('/#projects');
  await page.locator('#side [data-scope="root"]').first().click();
  await expect(page.locator('#ph .crumb')).toBeVisible();
  await expect(page.locator('.fchip')).toContainText('Folder');
  await page.locator('[data-cmd="clearpf"]').click();
  await page.setViewportSize({ width: 640, height: 700 });
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth > innerWidth || document.querySelector('.vtabs').scrollWidth > document.querySelector('.vtabs').clientWidth + 1);
  expect(overflow).toBe(false);
  await page.locator('#tbSidebar').click();
  await expect(page.locator('#body.peek')).toHaveCount(1);
  await page.locator('#side a[data-view="doctor"]').click();
  await expect(page.locator('#body.peek')).toHaveCount(0);
  await page.locator('#tbSidebar').click();
  await expect(page.locator('#body.peek')).toHaveCount(1);
  await page.mouse.click(560, 400);                         // outside the sidebar, on the dimmed page
  await expect(page.locator('#body.peek')).toHaveCount(0);
  // The closing click must not also press what's underneath: the New tab button in the title bar
  const tabs = await page.locator('.tab').count();
  await page.locator('#tbSidebar').click();
  await page.locator('#tbNewTab').click();
  await expect(page.locator('#body.peek')).toHaveCount(0);
  await expect(page.locator('.tab')).toHaveCount(tabs);
  await page.locator('#tbNewTab').click();                  // the next click works normally
  await expect(page.locator('.tab')).toHaveCount(tabs + 1);
  await page.locator('#tbSidebar').click();
  await page.keyboard.press('Escape');
  await expect(page.locator('#body.peek')).toHaveCount(0);
});

test('services: add-on cards with status, licence and per-stack connect settings', async ({ page }) => {
  await page.goto('/#services');
  const card = page.locator('[data-addon="valkey"]');
  await expect(card).toContainText('Valkey');
  await expect(card.locator('.c-tag')).toContainText('BSD');
  await expect(card.locator('.c-status')).toBeVisible();
  const st = await call(page, 'addons.list');
  if (st.find(a => a.id === 'valkey').installed) {
    await card.locator('[data-addonconnect]').click();
    await page.locator('#keysDialog [data-stack="Node / Next.js"]').click();
    await expect(page.locator('#keysDialog .c-code')).toContainText('REDIS_URL=redis://127.0.0.1:');
    await page.locator('#keysDialog [data-stack="Django"]').click();
    await expect(page.locator('#keysDialog .c-code')).toContainText('RedisCache');
    await page.keyboard.press('Escape');
  } else {
    await expect(card.locator('[data-addoninstall]')).toBeVisible();
  }
});

test('narrow window: a project opens full width with property chips', async ({ page }) => {
  await call(page, 'sites.update', { folder: 'hello', enabled: true });
  await page.setViewportSize({ width: 820, height: 760 });
  await page.goto('/#projects/hello');
  await page.reload();
  await expect(page.locator('#detail.open .places')).toBeVisible();
  await expect(page.locator('#view')).toBeHidden();
  await openPlace(page, 'settings');
  await (await editRow(page, 'php')).selectOption('8.3');
  await expect.poll(async () => (await siteState(page, 'hello')).php).toBe('8.3');
  await page.locator('#detail .pback').click(); // the same drill-in model, one column
  await page.locator('#detail .back-btn').click();
  await expect(page.locator('#view')).toBeVisible();
  await page.setViewportSize({ width: 1400, height: 800 });
  await page.goto('/#projects');
  await page.locator('.row[data-row="hello"] .name').click();
  await expect(page.locator('#detail .places')).toBeVisible(); // wide: the list stays visible beside the pane
  await expect(page.locator('#view')).toBeVisible();
});

test('MySQL: connect settings per stack with port and login; ports table', async ({ page }) => {
  await call(page, 'db.create', { name: 'connectme' }).catch(() => {});
  const set = await call(page, 'settings.get');
  await page.goto('/#databases');
  await page.locator('[data-dbmore="mysql|connectme"]').click();
  await page.locator('#menu [data-dbact="connect|mysql|connectme"]').click();
  const code = page.locator('#keysDialog .c-code');
  await expect(code).toContainText(`DB_PORT=${set.mysql_port}`);
  await expect(code).toContainText('DB_USERNAME=ls_connectme');
  await expect(code).toContainText('••••');             // password masked on screen
  const copied = await page.locator('#keysDialog .c-code [data-copy]').getAttribute('data-copy');
  expect(copied).not.toContain('••••');                  // …but copied in full
  await page.locator('#keysDialog [data-stack="Node / Next.js"]').click();
  await expect(code).toContainText(`@127.0.0.1:${set.mysql_port}/connectme`);
  await page.keyboard.press('Escape');
  await page.goto('/#services');
  await expect(page.locator('.c-page table.t').last()).toContainText(`127.0.0.1:${set.mysql_port}`);
});

test('MySQL: Renew login… asks first, writes into a project when chosen, then shows the login', async ({ page }) => {
  await call(page, 'db.create', { name: 'renewme' }).catch(() => {});
  const asked = [];
  await page.route('**/__call/db.renew_login', r => { const b = JSON.parse(r.request().postData()); asked.push(b); return r.fulfill(b.folder === 'pubapp' ? { status: 400, json: { error: 'no .env here' } } : { json: { database: 'renewme', user: 'ls_renewme', changed: b.folder ? ['/x/.env'] : [], note: '' } }); });
  await page.goto('/#databases');
  const open = async () => { await page.locator('[data-dbmore="mysql|renewme"]').click(); await page.locator('#menu [data-dbact="renew|mysql|renewme"]').click(); };
  await open();
  const dlg = page.locator('#keysDialog');
  await expect(dlg).toContainText('Renew the login for renewme?');
  await expect(dlg).toContainText('the old one stops working');
  await expect(dlg.locator('#rnProj option').first()).toHaveText('No project');
  for (const scheme of ['light', 'dark']) if (process.env.LS_SHOTS) { await page.emulateMedia({ colorScheme: scheme }); await page.evaluate(t => { document.documentElement.dataset.theme = t; }, scheme); await page.waitForTimeout(200); await dlg.screenshot({ path: path.join(process.env.LS_SHOTS, `renew-${scheme}-${test.info().project.name}.png`) }); }
  const [a, b] = await Promise.all([dlg.locator('[data-dlg="cancel"]').boundingBox(), dlg.locator('[data-rn]').boundingBox()]);
  expect(Math.abs((a.y + a.height / 2) - (b.y + b.height / 2))).toBeLessThan(1.5);
  await dlg.locator('[data-rn]').click();
  await expect(page.locator('#toasts')).toContainText('New login for renewme saved');
  await expect(dlg).toContainText('Connect to LocalSites MySQL · renewme'); // Show login opens
  expect(asked[0]).toEqual({ name: 'renewme' });
  await page.keyboard.press('Escape');
  await open(); await dlg.locator('#rnProj').selectOption('blog'); await dlg.locator('[data-rn]').click();
  await expect(page.locator('#toasts')).toContainText('.env updated (a backup was made)');
  expect(asked[1]).toEqual({ name: 'renewme', folder: 'blog' });
  await page.keyboard.press('Escape');
  await open(); await dlg.locator('#rnProj').selectOption('pubapp'); await dlg.locator('[data-rn]').click();
  await expect(dlg.locator('[role="alert"]')).toContainText('no .env here');
});

test('MySQL: a lost password in Show login offers Renew login…', async ({ page }) => {
  await call(page, 'db.create', { name: 'renewme' }).catch(() => {});
  await page.route('**/__call/db.credentials', r => r.fulfill({ status: 400, json: { error: 'LocalSites no longer has the password for renewme’s login. Renew it in Databases, then update the project’s settings' } }));
  await page.goto('/#databases');
  await page.locator('[data-dbmore="mysql|renewme"]').click();
  await page.locator('#menu [data-dbact="connect|mysql|renewme"]').click();
  await page.locator('#toasts [data-dbrenew="renewme"]').click();
  await expect(page.locator('#keysDialog')).toContainText('Renew the login for renewme?');
});

test('responsive: no screen spills past its panel from 460 to 1440 px', async ({ page, browserName }) => {
  test.skip(browserName !== 'webkit', 'layout check runs once, in the macOS engine');
  test.setTimeout(420_000);
  await call(page, 'sites.update', { folder: 'hello', enabled: true });
  const problems = [];
  // the page must have finished rendering and applying its size classes before it is measured
  const settle = async () => { await page.waitForFunction(() => document.querySelector('#view')?.children.length > 0 && !document.querySelector('#view .skeleton')); await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r)))); };
  for (const v of ['overview', 'projects', 'projects/hello', 'databases', 'data', 'agent', 'services', 'logs', 'doctor', 'import', 'settings']) {
    for (const w of [1440, 1000, 800, 600, 460]) {
      await page.setViewportSize({ width: w, height: 820 });
      await page.goto('/#' + v); await page.reload(); await page.waitForTimeout(700); await settle();
      const measure = () => page.evaluate(() => {
        const panel = document.querySelector('.panel').getBoundingClientRect(), out = [];
        const scrollers = '.grid-wrap, .logbox, .c-tabs, .vt-tabs, .tabs, .tlist, pre, .mini, .settings nav, textarea, .menu-list';
        for (const el of document.querySelectorAll('#ph *, #view *, #detail *')) {
          if (el.closest(scrollers)) continue;
          const r = el.getBoundingClientRect();
          if (r.width && r.right > panel.right + 1) out.push(`${el.tagName}.${[...el.classList].join('.')} +${Math.round(r.right - panel.right)}px`);
        }
        const view = document.querySelector('#view');
        if (view.scrollWidth > view.clientWidth + 1) out.push(`view scrolls sideways ${view.scrollWidth - view.clientWidth}px`);
        return out.slice(0, 3);
      });
      let bad = await measure();
      if (bad.length) { await page.waitForTimeout(1500); await settle(); bad = await measure(); } // a busy machine can still be mid-layout; real problems stay
      if (bad.length) problems.push(`${v} @${w}px: ${bad.join(', ')}`);
    }
  }
  expect(problems).toEqual([]);
});

test('window dragging: empty header areas drag the window, controls stay clickable', async ({ page }) => {
  await page.goto('/#projects');
  await expect(page.locator('#ph .title')).toBeVisible();
  const drag = (sel) => page.evaluate((q) => getComputedStyle(document.querySelector(q)).getPropertyValue('--wails-draggable').trim(), sel);
  for (const sel of ['#topbar', '.switcher', '.ph', '.statusbar', '.side-scroll', '.ph .spacer']) expect(await drag(sel), sel).toBe('drag');
  for (const sel of ['#tbBack', '.switcher .ws', '.ph .title', '#filter', '.statusbar .item', '#side a[data-view="projects"]', '#side .sect']) expect(await drag(sel), sel).toBe('no-drag');
});

test('native drag regions: headers drag, controls and open dialogs never do', async ({ browser }) => {
  const ctx = await browser.newContext({ storageState: path.join(process.env.LS_RUN, 'lsui-auth.json') });
  const page = await ctx.newPage();
  page.on('pageerror', e => { throw e; });
  await page.addInitScript(() => {
    window.__regions = [];
    window.go = { main: { App: {
      Call: async (m, p) => { const r = await fetch('/__call/' + m, { method: 'POST', body: p }); const t = await r.text(); if (!r.ok) throw new Error(JSON.parse(t).error); return t; },
      SetDragRegions: (d, n) => { window.__regions.push([d, n]); },
      LogUI: () => {}, Executable: async () => '/x', CopyText: async () => {}, SetWindowColour: () => {},
    } } };
  });
  await page.goto('/#projects');
  await expect.poll(() => page.evaluate(() => window.__regions.length)).toBeGreaterThan(0);
  const inside = (list, x, y) => list.some(([l, t, w, h]) => x >= l && x < l + w && y >= t && y < t + h);
  const center = async (sel) => page.locator(sel).first().evaluate(el => { const r = el.getBoundingClientRect(); return [r.left + r.width / 2, r.top + r.height / 2]; });
  // The regions follow the page as it fills in (status bar, setup card): check the latest once it settles
  const wrong = async () => {
    const [drag, no] = await page.evaluate(() => window.__regions.at(-1));
    const out = [];
    const tb = await page.locator('#topbar').boundingBox();
    if (!inside(drag, tb.x + tb.width - 60, tb.y + 10)) out.push('empty title bar should drag');
    for (const sel of ['#tbBack', '.ph .title', '#filter', '.switcher .ws', '.statusbar .item']) {
      const [x, y] = await center(sel);
      if (inside(drag, x, y) && !inside(no, x, y)) out.push(sel + ' drags');  // controls stay clickable
    }
    return out;
  };
  await expect.poll(wrong).toEqual([]);
  await page.keyboard.press('ControlOrMeta+k');                                  // palette open: nothing drags
  await expect.poll(() => page.evaluate(() => window.__regions.at(-1)[0].length)).toBe(0);
  await ctx.close();
});

test('share: project panel offers sharing right away (tunnl.gg needs only ssh)', async ({ page }) => {
  await call(page, 'sites.update', { folder: 'hello', enabled: true });
  await page.goto('/#projects/hello');
  await openPlace(page, 'share');
  await expect(page.locator('#detail .st', { hasText: /Share/ })).toBeVisible();
  const st = await call(page, 'status');
  if (st.share_providers.some(p => p.installed)) {
    await expect(page.locator('#detail [data-sharestart="hello"]')).toBeVisible();
    await page.locator('#detail [data-cmd="sharegenpw"]').click();
    await expect(page.locator('#sharePw')).toHaveValue(/^[a-z]+-[a-z]+-[a-z]+-[a-z]+-\d{2}$/);
    await expect(page.locator('#detail [data-shareprov="tunnl"]')).toHaveCount(1);
    const missing = st.share_providers.filter(p => !p.installed && p.install_command);
    for (const p of missing) await expect(page.locator(`#detail [data-shareinstall="${p.id}"]`)).toBeVisible();
  } else {
    await expect(page.locator('#detail [data-shareinstall="cloudflared"]')).toBeVisible();
  }
});

test('share: a live share tells visitors to leave the username empty', async ({ page }) => {
  await call(page, 'sites.update', { folder: 'hello', enabled: true });
  await page.route('**/__call/status', async (route) => {
    let j;
    try { j = await (await route.fetch()).json(); } catch (_) { return route.abort().catch(() => {}); } // the page moved on mid-request
    j.shares = [{ id: 'hello-1', folder: 'hello', domain: 'hello.test', provider: 'tunnl', url: 'https://quick-cedar-0a82c761.tunnl.gg', password: true,
      started: new Date().toISOString(), expires: new Date(Date.now() + 3600e3).toISOString(), requests: 0, blocked: 0 }];
    await route.fulfill({ json: j }).catch(() => {});
  });
  await page.goto('/#projects/hello');
  await expect(placeBtn(page, 'share').locator('.place-s')).toContainText('tunnl.gg');
  await openPlace(page, 'share');
  const live = page.locator('#detail .share-live');
  await expect(live).toContainText('leave the username empty and type the password');
  // the link and the password are copied separately; after a restart the app no longer knows the password
  await expect(live.locator('[data-copy="https://quick-cedar-0a82c761.tunnl.gg"]')).toContainText('Copy link');
  await expect(live.getByText('Copy password')).toHaveCount(0);
  await page.unroute('**/__call/status');
});

test('open in: preferred editor in settings, more apps menu in the project panel', async ({ page }) => {
  const { apps } = await call(page, 'apps.list');
  await page.goto('/#projects/hello');
  await page.locator('#detail [data-openmore]').click();
  await expect(page.locator('#menu.open')).toBeVisible();
  if (apps.some(a => a.kind === 'editor')) await expect(page.locator('#menu')).toContainText('Editors');
  await page.keyboard.press('Escape');
  await page.goto('/#services');
  await expect(page.locator('[data-tool="adminer"]')).toContainText('Adminer');
});

test('AI agents: settings list agent apps with connect buttons', async ({ page }) => {
  await page.goto('/#settings');
  await page.locator('[data-setsec="agents"]').click();
  const agents = await call(page, 'agents.list');
  const found = agents.filter(a => a.found);
  if (found.length) await expect(page.locator('[data-agent]')).toHaveCount(found.length);
  else await expect(page.locator('.settings .page')).toContainText('No agent apps found');
  expect(agents.map(a => a.id)).toContain('claude-desktop');
});

test('settings: the addresses move from Valet to LocalSites and back', async ({ page }) => {
  let to = 'localsites', sent = [], refuse = true, blocked = 'macOS’s own web server (Apache) is using port 80', answer;
  await fulfil(page, 'domains.valet', () => ({ to, running: ['shop.test', 'blog.test'], served: 30, valet_down: true, valet_only: ['adminer.test'], blocked, fix: blocked && 'sudo /usr/sbin/apachectl stop' }));
  await page.route('**/__call/domains.switch', async r => {
    sent.push(r.request().postDataJSON());
    if (refuse) { refuse = false; return r.fulfill({ status: 400, contentType: 'application/json', body: JSON.stringify({ error: 'switched back to Laravel Valet, because shop.test didn\'t open with LocalSites\' certificate' }) }); }
    to = to === 'valet' ? 'localsites' : 'valet';
    if (to === 'valet') await new Promise(done => { answer = done; });
    return r.fulfill({ contentType: 'application/json', body: '{"log":[]}' });
  });
  await page.goto('/#settings');
  await page.locator('[data-setsec="domains"]').click();
  const btn = page.locator('[data-valetswitch]'), dlg = page.locator('#keysDialog');
  await expect(page.locator('[data-setting="front_door"]')).toHaveCount(0); // the plain setting can't free Valet's ports
  await expect(btn).toHaveText('Use LocalSites instead…');
  await snap(page, 'valet-settings');
  await btn.click(); // refused before anything changes, with the way out
  await expect(dlg).toContainText('macOS’s own web server (Apache) is using port 80');
  await expect(dlg).toContainText('sudo /usr/sbin/apachectl stop');
  await expect(dlg.locator('[data-dlg="yes"]')).toHaveCount(0);
  await snap(page, 'valet-blocked');
  await dlg.locator('[data-dlg="ok"]').click();
  blocked = '';
  await btn.click();
  await expect(dlg).toContainText('2 running projects keep their addresses');
  await expect(dlg).toContainText('30 projects that Valet serves stay off');
  await expect(dlg).toContainText('adminer.test');
  await snap(page, 'valet-dialog');
  await dlg.locator('[data-dlg="cancel"]').click();
  expect(sent).toEqual([]);
  await btn.click(); await dlg.locator('[data-dlg="yes"]').click();
  await expect(page.locator('.toast').filter({ hasText: 'switched back to Laravel Valet' })).toBeVisible();
  page.errors.length = 0; // that refusal was meant to happen
  await expect(btn).toHaveText('Use LocalSites instead…');
  await btn.click(); await dlg.locator('[data-dlg="yes"]').click();
  await expect(page.locator('.setting', { has: btn })).toContainText('up to a minute for the change');
  await snap(page, 'valet-switching');
  await expect.poll(() => !!answer).toBe(true);
  answer();
  await expect(btn).toHaveText('Go back to Valet…');
  await snap(page, 'valet-after');
  await btn.click();
  await snap(page, 'valet-back');
  await dlg.locator('[data-dlg="yes"]').click();
  await expect(btn).toHaveText('Use LocalSites instead…');
  expect(sent.map(x => x.to)).toEqual(['localsites', 'localsites', 'valet']);
  for (const m of ['domains.valet', 'domains.switch']) await page.unroute('**/__call/' + m);
});

test('PHP project panel offers web server and Xdebug; settings list extensions', async ({ page }) => {
  await page.setViewportSize({ width: 1400, height: 900 });
  await page.goto('/#projects/hello');
  await openPlace(page, 'settings');
  await expect(page.locator('#detail [data-edit="web_server"]')).toBeVisible();
  await expect(page.locator('#detail [data-field="xdebug"]')).toHaveCount(1);
  await page.goto('/#settings');
  await page.locator('[data-setsec="php"]').click();
  await expect(page.locator('.ext-list').first()).toContainText(/pdo_mysql|mysqli/i);
});

test('settings: storage page lists what uses space', async ({ page }) => {
  await page.goto('/#settings');
  await page.locator('[data-setsec="storage"]').click();
  await expect(page.locator('.settings .page')).toContainText('LocalSites MySQL');
  await expect(page.locator('.settings .page')).toContainText('Database backups');
  await expect(page.locator('.settings .page .lead')).toContainText('in total');
});

test('settings: updates are opt-in, with a choice of what happens and a way back', async ({ page }) => {
  await call(page, 'settings.update', { update_auto_check: false, update_asked: false, update_mode: 'notify', update_channel: 'stable' });
  await page.goto('/#settings');
  await page.locator('[data-setsec="updates"]').click();
  const pg = page.locator('.settings .page');
  await expect(pg.locator('h2')).toHaveText('Updates');
  // nothing is checked until the person says yes
  expect((await call(page, 'settings.get')).update_auto_check).toBeFalsy();
  await expect(pg.locator('.upd.ask')).toContainText('Check for updates automatically?');
  await expect(pg.locator('.upd [data-cmd="updcheck"]')).toBeVisible();
  await pg.locator('.upd.ask [data-cmd="updoptin"]').click();
  await expect(pg.locator('.upd.ask')).toHaveCount(0);
  await expect(pg.locator('[data-updset="update_auto_check"]')).toBeChecked();
  const s1 = await call(page, 'settings.get');
  expect(s1.update_auto_check && s1.update_asked).toBeTruthy();
  // what happens when there is an update
  await expect(pg.locator('.choice-row')).toHaveCount(3);
  await pg.locator('.choice-row', { hasText: 'Install automatically' }).click();
  await expect(pg.locator('.choice-row.on')).toContainText('Install automatically');
  expect((await call(page, 'settings.get')).update_mode).toBe('auto');
  await pg.locator('[data-updchan="beta"]').click();
  await expect(pg.locator('.lead')).toContainText('beta channel');
  await pg.locator('[data-updchan="stable"]').click();
  await expect(pg.locator('.lead')).not.toContainText('beta');
  // a manual check against the (empty, local) release list
  await pg.locator('[data-cmd="updcheck"]').click();
  await expect(pg.locator('.upd').first()).toContainText('You’re up to date');
  await expect(pg.locator('.upd .c-status')).toHaveText('Up to date');
  // switching back is offered only once a version is kept; the signature promise is stated
  await expect(pg.locator('[data-cmd="updrollback"]')).toBeDisabled();
  await expect(pg.locator('.upd-safety')).toContainText('signed');
  await expect(pg.locator('.release').first()).toContainText((await call(page, 'version')).version);
  await call(page, 'settings.update', { update_auto_check: false, update_mode: 'notify' });
});

test('updates: a ready update offers restart now or when I quit, and remembers the choice', async ({ page }) => {
  await call(page, 'settings.update', { update_mode: 'notify', update_later: '', update_skip: '' });
  // the sandbox has no real release, so answer update.status with a ready update
  let onQuit = false;
  await page.route('**/__call/update.status', (route) => route.fulfill({ contentType: 'application/json', body: JSON.stringify({
    phase: 'ready', current: '1.0.2', supported: true, signed: true, on_quit: onQuit,
    latest: { version: '9.9.9', title: 'Test release', notes: ['First change'] } }) }));
  await page.goto('/#settings');
  await page.reload(); // the page loaded its update status before the route existed
  await page.locator('[data-setsec="updates"]').click();
  const card = page.locator('.settings .page .upd.ready');
  await expect(card).toContainText('LocalSites 9.9.9 is ready to install');
  await expect(card.locator('[data-cmd="updinstall"]')).toHaveText(/Restart now/);
  await expect(card.locator('[data-cmd="updlater"]')).toHaveText(/Install when I quit/);
  onQuit = true;
  await card.locator('[data-cmd="updlater"]').click();
  await expect.poll(async () => (await call(page, 'settings.get')).update_later).toBe('9.9.9');
  // once chosen, the card says so instead of asking again
  await expect(card.locator('[data-cmd="updlater"]')).toHaveCount(0);
  await expect(card).toContainText('Installs when you quit');
  await page.unroute('**/__call/update.status');
  await call(page, 'settings.update', { update_later: '' });
});

test('updates: Check again is on every offer, and Restart now goes to a newer version when one is out', async ({ page }) => {
  const st = (phase, version) => ({ phase, current: '1.8.0', supported: true, signed: true, last_check: new Date().toISOString(), release_url: 'https://example.invalid/r', latest: { version, title: 'Test release', notes: ['First change'] } });
  let status = st('available', '9.9.8'), check = st('available', '9.9.9'), checks = 0;
  const json = (route, body) => route.fulfill({ contentType: 'application/json', body: JSON.stringify(body) });
  await page.route('**/__call/update.status', (route) => json(route, status));
  await page.route('**/__call/update.check', (route) => { checks++; status = check; return json(route, check); });
  await page.addInitScript(() => {
    window.__installs = 0;
    window.go = { main: { App: {
      Call: async (m, p) => { const r = await fetch('/__call/' + m, { method: 'POST', body: p }); const t = await r.text(); if (!r.ok) throw new Error(JSON.parse(t).error); return t; },
      SetDragRegions: () => {}, LogUI: () => {}, Executable: async () => '/x', CopyText: async () => {}, SetWindowColour: () => {}, TakeNotice: async () => [], VaultState: async () => '',
      InstallUpdate: async () => { window.__installs++; },
    } } };
  });
  await page.goto('/#settings');
  await page.reload();
  await page.locator('[data-setsec="updates"]').click();
  const card = page.locator('.settings .page .upd').filter({ has: page.locator('.upd-facts') });
  await expect(card).toContainText('LocalSites 9.9.8 is available');
  await expect(card).toContainText('Checked');
  for (const scheme of ['light', 'dark']) {
    await page.emulateMedia({ colorScheme: scheme });
    await page.waitForTimeout(400);
    await page.screenshot({ path: `${process.env.SHOTS || 'test-results'}/update-offer-${scheme}.png` });
  }
  await card.locator('[data-cmd="updcheck"]').click();
  await expect(card).toContainText('LocalSites 9.9.9 is available');
  expect(checks).toBe(1);
  // 9.9.9 is downloaded, then 9.9.10 comes out: Restart now offers it and installs nothing
  status = st('ready', '9.9.9'); check = st('available', '9.9.10');
  await page.reload();
  await page.locator('[data-dlg="cancel"]').click();
  await page.locator('[data-setsec="updates"]').click();
  await expect(card.locator('[data-cmd="updcheck"]')).toBeVisible();
  await page.screenshot({ path: `${process.env.SHOTS || 'test-results'}/update-ready.png` });
  await card.locator('[data-cmd="updinstall"]').click();
  await expect(card).toContainText('LocalSites 9.9.10 is available');
  expect(await page.evaluate(() => window.__installs)).toBe(0);
  // nothing newer, or no answer: what was downloaded is installed
  status = check = st('ready', '9.9.10');
  await page.reload();
  await page.locator('[data-dlg="ok"]').click();
  await expect.poll(() => page.evaluate(() => window.__installs)).toBe(1);
});

test('live: a change made outside the app (CLI, agent) shows at once, without polling', async ({ page }) => {
  await page.locator('#side a[data-view="projects"]').click();
  await expect(page.locator('.row[data-row="hello"]')).toBeVisible();
  await page.waitForTimeout(1500); // the page is now waiting on events.wait
  await call(page, 'sites.update', { folder: 'hello', enabled: true });
  await expect(page.locator('.row[data-row="hello"] .ring.on')).toBeVisible({ timeout: 2000 });
  await call(page, 'sites.update', { folder: 'hello', enabled: false });
  await expect(page.locator('.row[data-row="hello"] .ring.on')).toHaveCount(0, { timeout: 2000 });
});

test('contrast: active Filter label, its badge and tab counts are readable in both themes', async ({ page, browserName }) => {
  test.skip(browserName !== 'webkit', 'colours are the same in both engines');
  for (const theme of ['dark', 'light']) {
    await page.goto('/#projects');
    await page.evaluate(([t]) => { localStorage.setItem('ls.pf', JSON.stringify({ root: ['sites'] })); localStorage.setItem('ls.theme', JSON.stringify(t)); }, [theme]);
    await page.reload();
    await expect(page.locator('[data-cmd="filtermenu"] .badge')).toBeVisible();
    const ratios = await page.evaluate(() => {
      const rgb = (s) => s.match(/[\d.]+/g).slice(0, 4).map(Number);
      const lum = ([r, g, b]) => { const f = (c) => { c /= 255; return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4; }; return 0.2126 * f(r) + 0.7152 * f(g) + 0.0722 * f(b); };
      const bgOf = (el) => { while (el) { const c = rgb(getComputedStyle(el).backgroundColor); if (c[3] === undefined || c[3] > 0.9) return c; el = el.parentElement; } return [0, 0, 0]; };
      const ratio = (el) => { const a = lum(rgb(getComputedStyle(el).color)), b = lum(bgOf(el)); return (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05); };
      const b = document.querySelector('[data-cmd="filtermenu"]');
      return { label: ratio(b.querySelector('.lbl')), badge: ratio(b.querySelector('.badge')), count: ratio(document.querySelector('.vt-tabs button span')) };
    });
    for (const [k, v] of Object.entries(ratios)) expect(v, `${theme} ${k} contrast`).toBeGreaterThanOrEqual(4.5);
  }
  await page.evaluate(() => { localStorage.removeItem('ls.pf'); localStorage.removeItem('ls.theme'); });
});

test('problems: listed in settings, reviewed (cleaned) and sent only when asked', async ({ page }) => {
  await call(page, 'problems.dismiss', { id: '' });
  await call(page, 'settings.update', { report_mode: 'off' });
  await call(page, 'problems.ui', { message: '[ui] error: Cannot read properties of undefined (reading \'x\')\nat render (DB_PASSWORD=hunter2 /Users/someone/x.js)' });
  await page.goto('/#settings');
  await page.locator('[data-setsec="problems"]').click();
  const pg = page.locator('.settings .page');
  await expect(pg.locator('h2')).toHaveText('Problems');
  await expect(pg.locator('[data-repmode="off"]')).toHaveClass(/on/);
  await expect(pg.locator('.prob')).toHaveCount(1);
  await expect(pg.locator('.prob-title')).toContainText('Cannot read properties of undefined');
  const before = (await (await fetch(process.env.LS_SENTRY + '/__received')).json()).received;
  // review shows the cleaned text; nothing is sent until the button is pressed
  await pg.locator('[data-probreview]').click();
  const pre = page.locator('#keysDialog pre');
  await expect(pre).toContainText('App error');
  await expect(pre).not.toContainText('hunter2');
  await expect(pre).toContainText('DB_PASSWORD=[removed]');
  expect((await (await fetch(process.env.LS_SENTRY + '/__received')).json()).received).toBe(before);
  await page.locator('#keysDialog [data-r="send"]').click();
  await expect(pg.locator('.prob.sent')).toHaveCount(1);
  await expect(pg.locator('.prob .note')).toContainText('Report sent');
  const got = await (await fetch(process.env.LS_SENTRY + '/__received')).json();
  expect(got.received).toBe(before + 1);
  expect(got.last).not.toContain('hunter2');
  expect(got.last).toContain('localsites@');
  // consent switch
  await pg.locator('[data-repmode="ask"]').click();
  await expect(pg.locator('[data-repmode="ask"]')).toHaveClass(/on/);
  expect((await call(page, 'settings.get')).report_mode).toBe('ask');
  await pg.locator('[data-probdismiss=""]').click();
  await expect(pg.locator('.prob-empty')).toContainText('No problems');
  await call(page, 'settings.update', { report_mode: 'off' });
});

test('databases: each row has Open and a menu with export, import, backups, duplicate, empty and delete', async ({ page }) => {
  const os = require('os');
  for (const n of ['menudb', 'menudb_copy']) await call(page, 'db.drop', { name: n }).catch(() => {});
  await call(page, 'db.create', { name: 'menudb' });
  await call(page, 'data.query', { id: 'localsites', schema: 'menudb', sql: 'SELECT 1' }).catch(() => {});
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'lsdbui'));
  const dump = path.join(dir, 'in.sql');
  fs.writeFileSync(dump, 'CREATE DATABASE elsewhere;\nUSE `elsewhere`;\nCREATE TABLE fromfile (x INT);\nINSERT INTO fromfile VALUES (1),(2),(3);\n');
  await page.goto('/#databases');
  const row = page.locator('tr[data-dbopen="menudb"]');
  await expect(row.locator('[data-dbopen="menudb"].btn')).toBeVisible();
  // the row never spills: everything else is in the menu
  const fits = await page.evaluate(() => { const c = document.querySelector('table.dbt').closest('.flat'); return c.scrollWidth <= c.clientWidth + 1; });
  expect(fits).toBe(true);
  const menu = async (action) => { await page.locator('[data-dbmore="mysql|menudb"]').click(); await page.locator(`#menu [data-dbact="${action}|mysql|menudb"]`).click(); };
  await page.locator('[data-dbmore="mysql|menudb"]').click();
  for (const label of ['Export…', 'Import SQL file…', 'Backups and restore…', 'Duplicate…', 'Empty…', 'Delete…']) await expect(page.locator('#menu')).toContainText(label);
  await page.keyboard.press('Escape');

  // import (the browser preview asks for a path instead of a file dialog)
  await menu('import');
  await page.locator('#keysDialog input').fill(dump);
  await page.locator('#keysDialog [data-dlg="ok"]').click();
  await expect(page.locator('#keysDialog')).toContainText('Import in.sql into menudb?');
  await page.locator('#keysDialog [data-dlg="ok"]').click();
  await expect(page.locator('#toasts')).toContainText('Imported in.sql into menudb', { timeout: 30_000 });
  const rows = await call(page, 'data.query', { id: 'localsites', schema: 'menudb', sql: 'SELECT COUNT(*) AS n FROM fromfile' });
  expect(rows.rows[0][0]).toBe('3');
  expect((await call(page, 'db.list')).some(d => d.name === 'elsewhere')).toBe(false);

  // export: structure and data, compressed
  await menu('export');
  await expect(page.locator('#keysDialog')).toContainText('Structure and data');
  await page.locator('#keysDialog [data-r="ok"]').click();
  const out = path.join(dir, 'out.sql.gz');
  await page.locator('#keysDialog input').fill(out);
  await page.locator('#keysDialog [data-dlg="ok"]').click();
  await expect(page.locator('#toasts')).toContainText('menudb exported to out.sql.gz', { timeout: 30_000 });
  expect(fs.statSync(out).size).toBeGreaterThan(100);

  // backups: the import made one first
  await menu('backups');
  await expect(page.locator('#keysDialog .bk').first()).toContainText('before importing in.sql');
  await page.locator('#keysDialog [data-r="close"]').click();

  // duplicate, then delete the copy (the name must be typed)
  await menu('duplicate');
  await page.locator('#keysDialog input').fill('menudb_copy');
  await page.locator('#keysDialog [data-dlg="ok"]').click();
  await expect(page.locator('tr[data-dbopen="menudb_copy"]')).toBeVisible({ timeout: 30_000 });
  await page.locator('[data-dbmore="mysql|menudb_copy"]').click();
  await page.locator('#menu [data-dbact="drop|mysql|menudb_copy"]').click();
  await page.locator('#keysDialog input').fill('wrong');
  await page.locator('#keysDialog [data-dlg="ok"]').click();
  await expect(page.locator('#toasts')).toContainText('didn’t match');
  await expect(page.locator('tr[data-dbopen="menudb_copy"]')).toBeVisible();
  await page.locator('[data-dbmore="mysql|menudb_copy"]').click();
  await page.locator('#menu [data-dbact="drop|mysql|menudb_copy"]').click();
  await page.locator('#keysDialog input').fill('menudb_copy');
  await page.locator('#keysDialog [data-dlg="ok"]').click();
  await expect(page.locator('tr[data-dbopen="menudb_copy"]')).toHaveCount(0, { timeout: 30_000 });

  // empty keeps the database
  await menu('empty');
  await page.locator('#keysDialog [data-dlg="ok"]').click();
  await expect(page.locator('tr[data-dbopen="menudb"] .c-tables')).toHaveText('0', { timeout: 30_000 });
  await call(page, 'db.drop', { name: 'menudb' });
});

test('data browser: export and import buttons for the open connection', async ({ page }) => {
  await call(page, 'db.create', { name: 'browsex' }).catch(() => {});
  await page.goto('/#databases');
  await page.locator('tr[data-dbopen="browsex"]').click();
  await expect(page.locator('.dp-tools [data-cmd="dexport"]')).toBeVisible();
  await page.locator('.dp-tools [data-cmd="dimport"]').click();
  await expect(page.locator('#toasts')).toContainText('read-only');
  await call(page, 'db.drop', { name: 'browsex' });
});

test('recent activity menu: plain words, one-line times, repeats counted', async ({ page }) => {
  // Regression: the menu showed "app · tools.adminer" twice, with "09:50 AM" wrapped onto two lines
  await call(page, 'sites.update', { folder: 'hello', enabled: false });
  await call(page, 'sites.update', { folder: 'hello', enabled: false });
  await page.reload();
  await expect(page.locator('#statusbar')).toContainText('Apache');
  await page.locator('#tbActivity').click();
  const first = page.locator('#menu .act-row').first();
  await expect(first).toContainText(/Switched off hello ×2/);
  await expect(page.locator('#menu')).not.toContainText('sites.update');
  const time = first.locator('.act-time');
  const box = await time.boundingBox(), line = await time.evaluate(e => parseFloat(getComputedStyle(e).lineHeight) || 20);
  expect(box.height).toBeLessThan(line * 1.5);
});

test('buttons never show an icon name as text (a missing icon used to print "download")', async ({ page }) => {
  await page.locator('#side a[data-view="services"]').click();
  await expect(page.locator('#statusbar')).toContainText('Apache');
  await page.waitForTimeout(500);
  const texts = await page.locator('.btn').allTextContents();
  expect(texts.filter(t => /^(download|import|external|plus|copy)[A-Z]/.test(t.trim()))).toEqual([]);
});

test('dev UI server answers only the browser that opened its link', async () => {
  const r = await fetch(process.env.LS_UI_URL + '/__call/status', { method: 'POST', body: '{}' }); // another program on this Mac
  expect(r.status).toBe(403);
  const bad = await fetch(process.env.LS_UI_URL + '/__call/status', { method: 'POST', body: '{}', headers: { Cookie: 'lsdevui=guess' } });
  expect(bad.status).toBe(403);
});

test('setup card lists broken and missing software and fixes it with one click', async ({ page }) => {
  const items = [
    { id: 'php@7.4', title: 'PHP 7.4', why: "intl can't load (icu4c@77 is missing) · 15 projects use it", kind: 'repair', required: true, password: true, steps: ['give php@7.4’s files back to you (asks for your Mac password)', 'brew reinstall shivammathur/php/php@7.4'] },
    { id: 'php@5.6', title: 'PHP 5.6', why: 'not installed · 1 project uses it', kind: 'install', required: true, password: false, steps: ['brew install shivammathur/php/php@5.6'] }];
  let running = false, runBody = null;
  await page.route('**/__call/setup.status', r => r.fulfill({ contentType: 'application/json', body: JSON.stringify(running
    ? { homebrew: true, items, running: true, step: 'PHP 7.4: brew reinstall shivammathur/php/php@7.4', log: '' }
    : { homebrew: true, items, running: false, log: '' }) }));
  await page.route('**/__call/setup.run', r => { runBody = r.request().postData(); running = true;
    return r.fulfill({ contentType: 'application/json', body: JSON.stringify({ homebrew: true, items, running: true, step: 'PHP 7.4: brew reinstall shivammathur/php/php@7.4', log: '' }) }); });
  await page.locator('#side a[data-view="overview"]').click();
  const card = page.locator('.ov-sec.setup');
  await expect(card).toContainText('2 things need fixing');
  await expect(card).toContainText('PHP 7.4');
  await expect(card).toContainText('asks for your Mac password once');
  await card.locator('summary').click();
  await expect(card.locator('pre')).toContainText('brew install shivammathur/php/php@5.6');
  await card.locator('[data-cmd="setuprun"]').click();
  await expect(card).toContainText('Getting LocalSites ready');
  await expect(card).toContainText('brew reinstall shivammathur/php/php@7.4');
  expect(JSON.parse(runBody || '{}')).toEqual({});
  await page.unroute('**/__call/setup.status'); await page.unroute('**/__call/setup.run');
});

test('without Homebrew the setup card offers its installer', async ({ page }) => {
  await page.route('**/__call/setup.status', r => r.fulfill({ contentType: 'application/json', body: JSON.stringify({ homebrew: false, items: [], running: false, log: '' }) }));
  await page.locator('#side a[data-view="overview"]').click();
  await expect(page.locator('.ov-sec.setup [data-cmd="setuphomebrew"]')).toBeVisible();
  // the sandbox never installs anything on this Mac
  const r = await page.evaluate(async () => { const x = await fetch('/__call/setup.homebrew', { method: 'POST', body: '{}' }); return x.text(); });
  expect(r).toMatch(/already installed|turned off/);
  await page.unroute('**/__call/setup.status');
});

// The Open buttons never guess an editor: the first click asks, Remember saves it, Settings changes it.
test('first Open asks which editor to use and remembers the choice', async ({ page }) => {
  const list = [{ id: 'finder', name: 'Finder', kind: 'files' }, { id: 'cursor', name: 'Cursor', kind: 'editor' }, { id: 'zed', name: 'Zed', kind: 'editor' }, { id: 'iterm', name: 'iTerm2', kind: 'terminal' }];
  let defaults = {}; const opened = [], saved = [];
  await page.route('**/__call/apps.list', r => r.fulfill({ contentType: 'application/json', body: JSON.stringify({ apps: list, defaults }) }));
  await page.route('**/__call/apps.default', r => { const b = JSON.parse(r.request().postData()); saved.push(b);
    if (b.app) defaults = { ...defaults, [b.kind]: b.app }; else delete defaults[b.kind];
    return r.fulfill({ contentType: 'application/json', body: '{"log":["Saved"]}' }); });
  await page.route('**/__call/open', r => { const b = JSON.parse(r.request().postData()); opened.push(b);
    if (b.remember) defaults = { ...defaults, editor: b.app };
    return r.fulfill({ contentType: 'application/json', body: 'null' }); });
  await page.goto('/#projects/hello'); await page.reload();

  // hello is switched off, so the split button's main action is the editor
  const btn = page.locator('#detail .split-main[data-openwith="editor"]');
  await expect(btn).toHaveAttribute('title', 'Open in Code editor'); // nothing chosen yet
  await btn.click();
  const dlg = page.locator('#keysDialog');
  await expect(dlg).toContainText('Which code editor do you want to use?');
  await expect(dlg.locator('#appRemember')).toBeChecked();
  await dlg.locator('[data-dlg="zed"]').click();
  await expect.poll(() => opened.length).toBe(1);
  expect(opened[0]).toEqual({ folder: 'hello', app: 'zed', remember: true });
  await expect(btn).toHaveAttribute('title', 'Open in Zed');

  // Now it opens straight away, no question
  await btn.click();
  await expect.poll(() => opened.length).toBe(2);
  expect(opened[1]).toEqual({ folder: 'hello', app: 'zed' });
  await expect(page.locator('#keysOverlay')).not.toHaveClass(/open/);

  // Make default from More apps
  await page.locator('#detail [data-openmore]').click();
  await page.locator('#menu [data-mkdefault="editor:cursor"]').click({ force: true });
  await expect.poll(() => saved.at(-1)).toEqual({ kind: 'editor', app: 'cursor' });
  await expect(btn).toHaveAttribute('title', 'Open in Cursor');

  // Settings: Ask every time brings the chooser back, with Remember off
  await page.goto('/#settings');
  const sel = page.locator('select[data-prefapp="editor"]');
  await expect(sel).toHaveValue('cursor');
  await sel.selectOption('ask');
  await expect.poll(() => saved.at(-1)).toEqual({ kind: 'editor', app: 'ask' });
  await page.goto('/#projects/hello');
  await page.locator('#detail .split-main[data-openwith="editor"]').click();
  await expect(page.locator('#appRemember')).not.toBeChecked();
  await page.locator('#keysDialog [data-dlg="cancel"]').click();

  // The terminal is chosen separately and still unchosen; picking it from the menu makes it the main button
  await page.locator('#detail [data-openmore]').click();
  await expect(page.locator('#menu [data-openwith="terminal"]')).toHaveText('Terminal');
  await page.keyboard.press('Escape');
  for (const u of ['apps.list', 'apps.default', 'open']) await page.unroute('**/__call/' + u);
});

test('open without a chosen editor explains what to do (CLI and agents)', async ({ page }) => {
  // the real service: nothing chosen in the sandbox, so it lists what's installed instead of guessing
  const r = await page.evaluate(async () => { const x = await fetch('/__call/open', { method: 'POST', body: JSON.stringify({ folder: 'hello' }) }); return [x.status, (await x.json()).error]; });
  expect(r[0]).toBe(400);
  expect(r[1]).toMatch(/No code editor chosen yet|no code editor found/);
  const apps = await call(page, 'apps.list');
  expect(apps).toHaveProperty('defaults');
  expect(Array.isArray(apps.apps)).toBe(true);
});

test('a Mac without Valet gets a one-click .test domains step, even before Homebrew', async ({ page }) => {
  const item = { id: 'domains', title: '.test domains and HTTPS', why: '.test addresses don’t open yet; browsers would warn “Your connection is not private”', kind: 'system', required: true, password: true,
    steps: ['send .test addresses to LocalSites (writes /etc/resolver/test), then trust the LocalSites certificate (it can only be used for .test addresses)'] };
  let runBody = null;
  await page.route('**/__call/setup.status', r => r.fulfill({ contentType: 'application/json', body: JSON.stringify({ homebrew: false, items: [item], running: false, log: '' }) }));
  await page.route('**/__call/setup.run', r => { runBody = r.request().postData();
    return r.fulfill({ contentType: 'application/json', body: JSON.stringify({ homebrew: false, items: [item], running: true, step: '.test domains and HTTPS: …', log: '' }) }); });
  await page.locator('#side a[data-view="overview"]').click();
  const card = page.locator('.ov-sec.setup');
  await expect(card.locator('[data-cmd="setuphomebrew"]')).toBeVisible();
  await expect(card).toContainText('.test domains and HTTPS');
  await card.locator('[data-setupfix="domains"]').click();
  await expect.poll(() => runBody).not.toBeNull();
  expect(JSON.parse(runBody)).toEqual({ ids: ['domains'] });
  await page.unroute('**/__call/setup.status'); await page.unroute('**/__call/setup.run');
});

test('rename, hide and move a project to the Trash from its panel', async ({ page }, info) => {
  const a = 'ut' + info.project.name.slice(0, 3), b = a + '2'; // each browser has its own project (they share the sandbox)
  await call(page, 'sites.create', { folder: a });
  await page.goto('/#projects/' + a); await page.reload();
  const dlg = page.locator('#keysDialog');

  // Rename
  await openPlace(page, 'settings');
  await page.locator(`#detail [data-projrename="${a}"]`).click();
  await dlg.locator('input').fill(b);
  await dlg.locator('[data-dlg="ok"]').click();
  await expect(page.locator(`.row[data-row="${b}"]`)).toBeVisible();
  await expect(page.locator(`.row[data-row="${a}"]`)).toHaveCount(0);

  // Hide, then show it again from Settings
  await page.goto('/#projects/' + b);
  await openPlace(page, 'settings');
  await page.locator(`#detail [data-projhide="${b}"]`).click();
  await dlg.locator('[data-dlg="ok"]').click();
  await expect(page.locator(`.row[data-row="${b}"]`)).toHaveCount(0);
  await page.goto('/#settings');
  await page.locator('[data-setsec="folders"]').click();
  await page.locator(`[data-unhide="${b}"]`).click();
  await page.goto('/#projects');
  await expect(page.locator(`.row[data-row="${b}"]`)).toBeVisible();

  // Move to Trash: a wrong name moves nothing; the right one does
  await page.goto('/#projects/' + b);
  await openPlace(page, 'settings');
  await page.locator(`#detail [data-projtrash="${b}"]`).click();
  await dlg.locator('input').fill('nope');
  await dlg.locator('[data-dlg="ok"]').click();
  await expect(page.locator(`.row[data-row="${b}"]`)).toBeVisible();
  await page.locator(`#detail [data-projtrash="${b}"]`).click();
  await dlg.locator('input').fill(b);
  await dlg.locator('[data-dlg="ok"]').click();
  await expect(page.locator(`.row[data-row="${b}"]`)).toHaveCount(0);
  expect((await call(page, 'sites.list')).some(s => s.folder.startsWith(a))).toBe(false);
});

test('menus close when you press outside them, even on the window’s drag areas', async ({ page }) => {
  const menu = page.locator('#menu');
  // A press on a drag area moves the window in the app and never becomes a click: only pointerdown arrives
  await page.locator('#wsBtn').click();
  await expect(menu).toHaveClass(/open/);
  await page.locator('.statusbar').dispatchEvent('pointerdown');
  await expect(menu).not.toHaveClass(/open/);
  // Pressing the menu's own button closes it instead of reopening it
  await page.locator('#wsBtn').click();
  await expect(menu).toHaveClass(/open/);
  await page.locator('#wsBtn').click();
  await expect(menu).not.toHaveClass(/open/);
  await page.locator('#wsBtn').click(); // and it opens again on the next press
  await expect(menu).toHaveClass(/open/);
  // Clicking another app or outside the window
  await page.evaluate(() => window.dispatchEvent(new Event('blur')));
  await expect(menu).not.toHaveClass(/open/);
});

test('notification center: bell, panel, open a notice, Do Not Disturb and settings', async ({ page }) => {
  const now = Date.now();
  let view = { kinds: ['agent', 'crash', 'install', 'setup', 'share', 'update', 'problem'], off: [], unread: 2, notices: [
    { id: 'n1', time: new Date(now - 60000).toISOString(), kind: 'crash', title: 'Apache stopped unexpectedly', text: 'It was restarted. Logs has the details.', open: 'log:apache', ref: 'apache' },
    { id: 'n2', time: new Date(now - 120000).toISOString(), kind: 'install', title: 'Installing hello finished', open: 'proj:hello' },
    { id: 'n3', time: new Date(now - 86400000 * 2).toISOString(), kind: 'update', title: 'LocalSites 1.5.0 is ready', open: 'view:settings/updates', read: true }] };
  const calls = [];
  await page.route('**/__call/notices.list', r => r.fulfill({ contentType: 'application/json', body: JSON.stringify(view) }));
  for (const m of ['notices.read', 'notices.clear', 'notices.quiet', 'notices.off']) {
    await page.route('**/__call/' + m, r => { const b = JSON.parse(r.request().postData() || '{}'); calls.push([m, b]);
      if (m === 'notices.read') { view = { ...view, unread: b.id ? view.unread - 1 : 0, notices: view.notices.map(n => (!b.id || n.id === b.id) ? { ...n, read: true } : n) }; }
      if (m === 'notices.quiet') view = { ...view, quiet_until: b.minutes ? new Date(now + b.minutes * 60000).toISOString() : undefined };
      if (m === 'notices.off') view = { ...view, off: b.kinds };
      return r.fulfill({ contentType: 'application/json', body: JSON.stringify(m === 'notices.read' || m === 'notices.clear' ? { log: ['ok'] } : view) }); });
  }
  await page.goto('/#overview'); await page.reload();
  const bell = page.locator('#statusbar [data-cmd="noticemenu"]');
  await expect(bell.locator('.nbadge')).toHaveText('2');
  await bell.click();
  const menu = page.locator('#menu');
  await expect(menu).toContainText('Apache stopped unexpectedly');
  await expect(menu).toContainText('Today');
  await expect(menu.locator('.notice.unread')).toHaveCount(2);
  // Opening a notice marks it read and goes where it points
  await menu.locator('[data-notice="n2"]').click();
  await expect.poll(() => calls.find(c => c[0] === 'notices.read')?.[1]).toEqual({ id: 'n2' });
  await expect(page.locator(".row.sel[data-row=\"hello\"]")).toBeVisible();
  await expect(bell.locator('.nbadge')).toHaveText('1');
  // Do Not Disturb for an hour, from the panel
  await bell.click();
  await menu.locator('[data-quiet="60"]').click();
  await expect.poll(() => calls.find(c => c[0] === 'notices.quiet')?.[1]).toEqual({ minutes: 60 });
  await expect(menu).toContainText('Do Not Disturb until');
  await menu.locator('[data-noticeall="read"]').click();
  await expect(bell.locator('.nbadge')).toHaveCount(0);
  // Settings: switching a kind off; agent requests can't be switched off
  await page.goto('/#settings');
  await page.locator('[data-setsec="notifications"]').click();
  await expect(page.locator('[data-noticeoff="agent"]')).toBeDisabled();
  await page.locator('[data-noticeoff="install"]').evaluate(el => el.closest('label').click());
  await expect.poll(() => calls.filter(c => c[0] === 'notices.off').at(-1)?.[1]).toEqual({ kinds: ['install'] });
  for (const m of ['notices.list', 'notices.read', 'notices.clear', 'notices.quiet', 'notices.off']) await page.unroute('**/__call/' + m);
});

test('notices.list works against the real service', async ({ page }) => {
  const v = await call(page, 'notices.list');
  expect(v.kinds).toContain('agent');
  expect(Array.isArray(v.notices)).toBe(true);
});

test('worktrees live inside their project: pill, switcher, new and remove dialogs', async ({ page }) => {
  test.slow(); // real git work end to end (worktrees, dialogs with steps, removal): slower under a busy machine
  const dir = path.join(process.env.LS_HOME, 'sites', 'wtapp');
  const { execFileSync } = require('child_process');
  const git = (...a) => execFileSync('git', ['-C', dir, ...a], { env: { ...process.env, GIT_AUTHOR_NAME: 't', GIT_AUTHOR_EMAIL: 't@x', GIT_COMMITTER_NAME: 't', GIT_COMMITTER_EMAIL: 't@x' } });
  fs.rmSync(dir, { recursive: true, force: true }); fs.rmSync(path.join(process.env.LS_HOME, 'sites', '.worktrees'), { recursive: true, force: true });
  fs.mkdirSync(dir, { recursive: true });
  fs.writeFileSync(path.join(dir, 'index.php'), '<?php echo "wt";');
  git('init', '-q', '-b', 'main'); git('add', '-A'); git('commit', '-qm', 'first'); git('branch', 'hotfix');
  await page.goto('/#projects');
  await call(page, 'sites.update', { folder: 'wtapp', enabled: false });
  const made = await call(page, 'worktree.add', { folder: 'wtapp', branch: 'feature-x', base: 'main', install: false });
  await page.reload();
  // one row for the project, the worktree is hidden until the pill is opened
  await expect(page.locator('#view .row[data-row="wtapp"]')).toHaveCount(1);
  await expect(page.locator('#view .row[data-row="' + made.folder + '"]')).toHaveCount(0);
  const pill = page.locator('#view .row[data-row="wtapp"] .wtpill');
  await expect(pill).toContainText('main');
  await expect(pill).toContainText('+1');
  await pill.click();
  const child = page.locator('#view .row.wt[data-row="' + made.folder + '"]');
  await expect(child).toContainText('feature-x');
  // the header's branch button is the switcher: no separate bar, a +1 badge, worktrees first in its menu
  await page.locator('#view .row[data-row="wtapp"] .name').click();
  await expect(page.locator('#detail .wtbar, #detail .wtseg')).toHaveCount(0);
  await expect(page.locator('#detail .ihead .gl-b .gl-n')).toHaveText('+1');
  await page.locator('#detail .ihead .gl-b').click();
  await expect(page.locator('#menu [data-proj]')).toHaveCount(2);
  await expect(page.locator('#menu [data-proj][aria-current]')).toContainText('main');
  await expect(page.locator('#menu [data-gm="newwt"]')).toBeVisible();
  await page.locator('#menu [data-proj="' + made.folder + '"]').click();
  await expect(page.locator('#detail .dh h2')).toHaveText('wtapp');
  await expect(placeBtn(page, 'worktrees').locator('.place-s')).toContainText('1 worktree');
  await openPlace(page, 'worktrees');
  await expect(page.locator('#detail .wtline').first()).toContainText('Uses wtapp’s settings');
  await expect(page.locator('#detail .wtline.note')).toContainText('uncommitted');
  // B and Shift+G open the same menu
  await page.keyboard.press('b');
  await expect(page.locator('#menu [data-proj]')).toHaveCount(2);
  await page.keyboard.press('Escape');
  await expect(page.locator('#menu')).not.toHaveClass(/\bopen\b/);
  await page.keyboard.press('Shift+G');
  await expect(page.locator('#menu [data-gm="newwt"]')).toBeVisible();
  // New worktree dialog (from that menu): autocomplete, new-branch base, address preview, steps
  await page.locator('#menu [data-gm="newwt"]').click();
  await page.locator('#wtBranch').fill('hot');
  await expect(page.locator('#wtList [data-wtpick="hotfix"]')).toBeVisible();
  await page.locator('#wtBranch').fill('feature-x');
  await expect(page.locator('#wtList [data-wtpick="feature-x"]')).toBeDisabled();
  await page.locator('#wtBranch').fill('Fix/Thing');
  await expect(page.locator('#wtNewBox')).toBeVisible();
  await expect(page.locator('#wtAddr')).toContainText('https://fix-thing.wtapp.test');
  await page.locator('#wtCreate').click();
  await expect(page.locator('#keysDialog .wt-steps')).toContainText('Creating worktree');
  await expect(page.locator('#keysDialog h3')).toContainText('is ready', { timeout: 30000 });
  await page.locator('#keysDialog [data-dlg="cancel"]').click();
  expect((await call(page, 'sites.list')).filter(s => s.worktree_of === 'wtapp').map(s => s.branch).sort()).toEqual(['Fix/Thing', 'feature-x']);
  // Remove dialog: warns about uncommitted files, force needs the tick
  const wt = (await call(page, 'worktree.status', { folder: 'wtapp' })).find(w => w.branch === 'feature-x');
  fs.writeFileSync(path.join(wt.path, 'scratch.txt'), 'x');
  await page.evaluate(() => { location.hash = ''; });
  await page.goto('/#projects/' + wt.id);
  await page.reload();
  await openPlace(page, 'git');
  await page.locator('#detail [data-wtremove]').click();
  await expect(page.locator('#keysDialog')).toContainText('scratch.txt');
  await expect(page.locator('#keysDialog [data-dlg="remove"]')).toHaveCount(0);
  await expect(page.locator('#wtGo')).toBeDisabled();
  await page.locator('#wtForce').check();
  await page.locator('#wtGo').click();
  await expect.poll(async () => (await call(page, 'sites.list')).some(s => s.folder === wt.id)).toBe(false);
  // clean up
  for (const w of await call(page, 'worktree.status', { folder: 'wtapp' })) await call(page, 'worktree.remove', { folder: 'wtapp@' + path.basename(w.path), force: true, delete_branch: true });
  fs.rmSync(dir, { recursive: true, force: true });
  fs.rmSync(path.join(process.env.LS_HOME, 'sites', '.worktrees'), { recursive: true, force: true });
});

/* --- git, first-class --- */
// A project folder with a bare origin and one pushed commit. `theirs` pushes as a colleague would.
function gitRepo(name) {
  const { execFileSync } = require('child_process');
  const home = process.env.LS_HOME, dir = path.join(home, 'sites', name), remote = path.join(home, name + '-origin.git'), other = path.join(home, name + '-other');
  const id = { GIT_AUTHOR_NAME: 't', GIT_AUTHOR_EMAIL: 't@x', GIT_COMMITTER_NAME: 't', GIT_COMMITTER_EMAIL: 't@x' };
  const git = (cwd, ...a) => execFileSync('git', ['-C', cwd, ...a], { env: { ...process.env, ...id } }).toString();
  for (const p of [dir, remote, other]) fs.rmSync(p, { recursive: true, force: true });
  fs.mkdirSync(dir, { recursive: true });
  fs.writeFileSync(path.join(dir, 'index.php'), '<?php echo "git";');
  git(home, 'init', '-q', '--bare', '-b', 'main', remote);
  git(dir, 'init', '-q', '-b', 'main'); git(dir, 'remote', 'add', 'origin', remote);
  git(dir, 'add', '-A'); git(dir, 'commit', '-qm', 'first'); git(dir, 'push', '-q', '-u', 'origin', 'main');
  return {
    dir, remote, git: (...a) => git(dir, ...a),
    theirs: (file) => { if (fs.existsSync(other)) git(other, 'pull', '-q'); else git(home, 'clone', '-q', remote, other); fs.writeFileSync(path.join(other, file), 'theirs'); git(other, 'add', '-A'); git(other, 'commit', '-qm', 'from a colleague'); git(other, 'push', '-q'); },
    clean: () => { for (const p of [dir, remote, other]) fs.rmSync(p, { recursive: true, force: true }); },
  };
}
const smart = (page) => page.locator('#detail .gsmart');

test('git line and one smart button: Commit, then Push, then nothing, then Pull', async ({ page }) => {
  const r = gitRepo('gitsmart' );
  await page.goto('/#projects'); await page.reload();
  await page.goto('/#projects/gitsmart');
  await expect(page.locator('#detail .gline .gl-b')).toContainText('main');
  await expect(smart(page)).toHaveCount(0); // clean and in sync: nothing to do
  fs.writeFileSync(path.join(r.dir, 'new.txt'), 'x');
  await page.reload();
  await expect(smart(page)).toHaveText('Commit…');
  await expect(page.locator('#detail .gline .gl-c.dirty')).toContainText('1');
  await smart(page).click(); // goes to the Git page with the message box ready
  await expect(page.locator('#gitMsg')).toBeFocused();
  await page.locator('#gitMsg').fill('add new.txt');
  await page.locator('[data-gcommit="commit"]').click();
  await expect(page.locator('#detail .ghead')).toContainText('Clean');
  await page.locator('#detail .pback').click();
  await expect(smart(page)).toHaveText('Push');
  await expect(page.locator('#detail .gline .gl-c').first()).toContainText('1');
  await smart(page).click();
  await expect(smart(page)).toHaveCount(0);
  expect(r.git('log', '--oneline', '-1')).toContain('add new.txt');
  expect(execGit(r.remote, 'log', '--oneline', '-1')).toContain('add new.txt');
  r.theirs('c.txt');
  await call(page, 'git.fetch', { folder: 'gitsmart' });
  await page.reload();
  await expect(smart(page)).toHaveText('Pull');
  await smart(page).click();
  await expect(smart(page)).toHaveCount(0);
  expect(fs.existsSync(path.join(r.dir, 'c.txt'))).toBe(true);
  r.clean();
});
const execGit = (cwd, ...a) => require('child_process').execFileSync('git', ['-C', cwd, ...a]).toString();

test('git page: pick files, commit & push, view a diff, discard with a confirm', async ({ page }) => {
  const r = gitRepo('gitcommit');
  fs.writeFileSync(path.join(r.dir, 'a.txt'), 'a'); fs.writeFileSync(path.join(r.dir, 'b.txt'), 'b');
  fs.writeFileSync(path.join(r.dir, 'index.php'), '<?php echo "changed";');
  await page.goto('/#projects'); await page.reload();
  await page.goto('/#projects/gitcommit');
  await openPlace(page, 'git');
  await expect(page.locator('#detail .gfile')).toHaveCount(3);
  await expect(page.locator('#detail .gfile', { hasText: 'index.php' }).locator('.gs')).toHaveText('M');
  await expect(page.locator('#detail .gfile', { hasText: 'a.txt' }).locator('.gs')).toHaveText('??');
  // a diff opens as its own page; back returns to the same file row
  await page.locator('#detail .gfile', { hasText: 'index.php' }).locator('[data-push="diff"]').click();
  await expect(page.locator('#detail .diff')).toContainText('+<?php echo "changed";');
  await page.keyboard.press('Escape');
  await expect(page.locator('#detail [data-gcommit="commit"]')).toBeVisible();
  // discard asks first
  await page.locator('#detail .gfile', { hasText: 'b.txt' }).locator('[data-gdiscard]').click();
  await expect(page.locator('#keysDialog')).toContainText('can’t be undone');
  await page.locator('#keysDialog [data-dlg="cancel"]').click();
  expect(fs.existsSync(path.join(r.dir, 'b.txt'))).toBe(true);
  await page.locator('#detail .gfile', { hasText: 'b.txt' }).locator('[data-gdiscard]').click();
  await page.locator('#keysDialog [data-dlg="ok"]').click();
  await expect(page.locator('#detail .gfile')).toHaveCount(2);
  expect(fs.existsSync(path.join(r.dir, 'b.txt'))).toBe(false);
  // commit only a.txt and index.php? uncheck index.php, then Commit & Push
  await page.locator('#detail .gfile', { hasText: 'index.php' }).locator('input[type="checkbox"]').uncheck();
  await page.locator('#gitMsg').fill('only a');
  await page.locator('[data-gcommit="push"]').click();
  await expect(page.locator('#detail .gfile')).toHaveCount(1);
  await expect.poll(() => execGit(r.remote, 'log', '--oneline', '-1')).toContain('only a'); // pushed right after the commit
  expect(execGit(r.remote, 'show', '--stat', '--format=', 'HEAD')).toContain('a.txt');
  expect(execGit(r.remote, 'show', '--stat', '--format=', 'HEAD')).not.toContain('index.php');
  r.clean();
});

test('git: pulling with changes asks to stash first; a refused push offers to pull', async ({ page }) => {
  const r = gitRepo('gitsafe');
  r.theirs('c.txt');
  fs.writeFileSync(path.join(r.dir, 'mine.txt'), 'mine');
  await call(page, 'git.fetch', { folder: 'gitsafe' }).catch(() => {});
  await page.goto('/#projects'); await page.reload();
  await call(page, 'git.fetch', { folder: 'gitsafe' });
  await page.goto('/#projects/gitsafe'); await page.reload();
  await expect(smart(page)).toHaveText('Pull');
  await smart(page).click();
  const dlg = page.locator('#keysDialog');
  await expect(dlg).toContainText('Stash, pull, then restore?');
  await dlg.locator('[data-dlg="cancel"]').click();
  expect(fs.existsSync(path.join(r.dir, 'c.txt'))).toBe(false); // nothing happened
  await smart(page).click();
  await dlg.locator('[data-dlg="ok"]').click();
  await expect.poll(() => fs.existsSync(path.join(r.dir, 'c.txt'))).toBe(true);
  // stash, pull, then restore: c.txt appears before the restore, so wait for my change to come back
  await expect.poll(() => fs.existsSync(path.join(r.dir, 'mine.txt')) && fs.readFileSync(path.join(r.dir, 'mine.txt'), 'utf8')).toBe('mine');
  // diverge: a local commit while they push again, without fetching
  r.git('add', '-A'); r.git('commit', '-qm', 'mine');
  fs.rmSync(path.join(r.dir, '..', 'gitsafe-other'), { recursive: true, force: true });
  r.theirs('d.txt');
  await page.reload();
  await expect(smart(page)).toHaveText('Push');
  await smart(page).click();
  await expect(dlg).toContainText('The remote has newer commits. Pull first?');
  await dlg.locator('[data-dlg="cancel"]').click();
  r.clean();
});

test('git menu: from the branch name or Shift+G; switching branch with changes offers a choice', async ({ page }) => {
  const r = gitRepo('gitmenu');
  r.git('branch', 'feature/login');
  fs.writeFileSync(path.join(r.dir, 'wip.txt'), 'wip');
  await page.goto('/#projects'); await page.reload();
  await page.goto('/#projects/gitmenu');
  await expect(page.locator('#detail .gline .gl-b')).toContainText('main');
  await page.locator('#detail .gline .gl-b').click();
  const menu = page.locator('#menu.open');
  for (const t of ['Pull', 'Push', 'Fetch', 'Switch branch…', 'New branch…', 'New worktree…', 'Stash changes', 'Copy branch name']) await expect(menu).toContainText(t);
  await page.keyboard.press('Escape');
  await page.locator('#detail .place[data-push="logs"]').focus();
  await page.keyboard.press('Shift+G');
  await expect(menu).toBeVisible();
  await menu.locator('[data-gm="switch"]').click();
  const dlg = page.locator('#keysDialog');
  await dlg.locator('#gbq').fill('login');
  await expect(dlg.locator('[data-gpick="feature/login"]')).toBeVisible();
  await dlg.locator('[data-gpick="feature/login"]').click();
  await expect(dlg).toContainText('You have uncommitted changes');
  await dlg.locator('[data-dlg="stash"]').click(); // Stash and switch
  await expect(page.locator('#detail .gline .gl-b')).toContainText('feature/login');
  expect(r.git('stash', 'list')).toContain('before switching');
  r.clean();
});

test('Back to where you came from: a pill returns to the exact origin, and goes away on your own move', async ({ page }) => {
  await call(page, 'sites.update', { folder: 'hello', enabled: true });
  await page.goto('/#overview');
  await page.keyboard.press('ControlOrMeta+k');
  await page.locator('#pInput').fill('logs for hello');
  await page.locator('#pList .item', { hasText: 'Show logs for hello' }).click();
  await expect(page.locator('#ph .title')).toContainText('Logs');
  await expect(page.locator('#backpill .bp')).toContainText('Back to Overview');
  await page.locator('#backpill .bp').click();
  await expect(page.locator('#ph .title')).toContainText('Overview');
  await expect(page.locator('#backpill .bp')).toHaveCount(0);
  // from the project's Logs page to the global Logs, and back to the same page
  await page.goto('/#projects/hello');
  await openPlace(page, 'logs');
  await page.locator('#detail [data-projlog]').click();
  await expect(page.locator('#ph .title')).toContainText('Logs');
  const pill = page.locator('#backpill .bp');
  await expect(pill).toContainText('Back to hello · Logs');
  await pill.click();
  await expect(page.locator('#detail .dh h2')).toContainText('hello · Logs');
  await expect(page.locator('#backpill .bp')).toHaveCount(0);
  // your own navigation (the sidebar) leaves no pill
  await page.locator('#side a[data-view="doctor"]').click();
  await expect(page.locator('#backpill .bp')).toHaveCount(0);
});

test('Restart PHP from a project restarts only that PHP version', async ({ page }) => {
  await call(page, 'sites.update', { folder: 'hello', enabled: true });
  const asked = [];
  await page.route('**/__call/services.restart', r => { asked.push(JSON.parse(r.request().postData())); return r.fulfill({ json: { log: ['Restarted PHP'] } }); });
  await page.route('**/__call/restart', r => { asked.push('everything'); return r.fulfill({ json: { log: [] } }); });
  await page.goto('/#projects/hello');
  await expect(page.locator('#detail .ihead .rstate')).toHaveText('Running'); // the palette lists what the page knows when it opens
  await page.keyboard.press('ControlOrMeta+k');
  await page.locator('#pInput').fill('Restart PHP for hello');
  await page.locator('#pList .item', { hasText: 'Restart PHP' }).first().click();
  const php = (await siteState(page, 'hello')).php;
  await expect.poll(() => asked).toEqual([{ service: 'php-' + php }]);
});

test('settings: fetching git remotes is on by default and can be turned off', async ({ page }) => {
  expect((await call(page, 'settings.get')).git_auto_fetch).toBe(true);
  await page.goto('/#settings');
  const box = page.locator('[data-setting="git_auto_fetch"]');
  await expect(box).toBeChecked();
  await page.locator('label.switch', { has: box }).click();
  await page.locator('.save-bar [data-cmd="setsave"], .save-bar .btn.primary').first().click();
  await expect.poll(async () => (await call(page, 'settings.get')).git_auto_fetch).toBe(false);
  await call(page, 'settings.update', { git_auto_fetch: true });
});

// A pull request is often a stranger's code: a fork starts with every box empty, and nothing runs by itself
test('new worktree from a pull request: the list, forks stay off, and the number alone works', async ({ page }) => {
  test.slow();
  const dir = path.join(process.env.LS_HOME, 'sites', 'wtpr'), origin = path.join(process.env.LS_HOME, 'wtpr-origin.git');
  const { execFileSync } = require('child_process');
  const git = (...a) => execFileSync('git', ['-C', dir, ...a], { env: { ...process.env, GIT_AUTHOR_NAME: 't', GIT_AUTHOR_EMAIL: 't@x', GIT_COMMITTER_NAME: 't', GIT_COMMITTER_EMAIL: 't@x' } });
  for (const d of [dir, origin, path.join(process.env.LS_HOME, 'sites', '.worktrees', 'wtpr')]) fs.rmSync(d, { recursive: true, force: true });
  fs.mkdirSync(dir, { recursive: true });
  fs.writeFileSync(path.join(dir, 'index.php'), '<?php echo "pr";'); fs.writeFileSync(path.join(dir, '.gitignore'), '.env\n');
  execFileSync('git', ['init', '-q', '--bare', origin]);
  git('init', '-q', '-b', 'main'); git('add', '-A'); git('commit', '-qm', 'first');
  git('remote', 'add', 'origin', 'https://github.com/acme/wtpr.git'); git('config', `url.${origin}.insteadOf`, 'https://github.com/acme/wtpr.git');
  for (const n of [12, 13, 14]) git('push', '-q', 'origin', `HEAD:refs/pull/${n}/head`);
  fs.writeFileSync(path.join(dir, '.env'), 'APP_URL=https://wtpr.test\nDB_CONNECTION=mysql\nDB_DATABASE=wtpr\n');
  let asked = 0;
  await page.route('**/__call/git.pull_requests', r => { asked++; return r.fulfill({ json: { provider: 'github', repo: 'acme/wtpr', pull_requests: [
    { number: 13, title: 'Faster checkout with fewer steps and a title that is far too long for one line', url: 'https://github.com/acme/wtpr/pull/13', author: { login: 'stranger' }, isCrossRepository: true },
    { number: 12, title: 'Add search', url: 'https://github.com/acme/wtpr/pull/12', author: { login: 'me' }, isCrossRepository: false }] } }); });
  await page.goto('/#projects');
  await call(page, 'sites.update', { folder: 'wtpr', enabled: true });
  await page.goto('/#projects/wtpr'); await page.reload();
  const open = async () => { await page.locator('#detail .ihead .gl-b').click(); await page.locator('#menu [data-gm="newwt"]').click(); await expect(page.locator('#wtBranch')).toBeVisible(); };
  await open();
  await expect(page.locator('#wtEnv')).toBeChecked();
  await expect(page.locator('#wtOnBox')).toBeHidden();
  expect(asked).toBe(0); // GitHub is asked only when the person wants the list
  await page.locator('#wtInstall').uncheck(); // the person's own choice for a branch is kept, see below
  await page.locator('#wtPRs').click();
  await expect(page.locator('#wtList .wt-opt')).toHaveCount(2);
  await expect(page.locator('#wtList [data-wtpick="#13"]')).toContainText('fork');
  expect(await page.locator('#wtList [data-wtpick="#13"] span').first().evaluate(e => e.offsetHeight)).toBeLessThan(28); // a long title stays on one line
  if (process.env.LS_SHOTS) await page.locator('#keysDialog').screenshot({ path: path.join(process.env.LS_SHOTS, 'list.png') });
  // the same repository: the usual boxes
  await page.locator('#wtList [data-wtpick="#12"]').click();
  for (const b of ['#wtOn', '#wtEnv', '#wtInstall']) await expect(page.locator(b)).toBeChecked();
  await expect(page.locator('#wtWhose')).toBeHidden();
  await expect(page.locator('#wtAddr')).toHaveText('https://pr-12.wtpr.test');
  // a fork: none of them, and a word about whose code it is
  await page.locator('#wtBranch').fill('#13');
  for (const b of ['#wtOn', '#wtEnv', '#wtInstall']) await expect(page.locator(b)).not.toBeChecked();
  await expect(page.locator('#wtWhose')).toContainText('fork by stranger');
  for (const scheme of ['light', 'dark']) if (process.env.LS_SHOTS) { await page.emulateMedia({ colorScheme: scheme }); await page.evaluate(t => { document.documentElement.dataset.theme = t; }, scheme); await page.waitForTimeout(200); await page.locator('#keysDialog').screenshot({ path: path.join(process.env.LS_SHOTS, `fork-${scheme}.png`) }); }
  // with the list open, 13 means #13
  await page.locator('#wtBranch').fill('13');
  await expect(page.locator('#wtAddr')).toHaveText('https://pr-13.wtpr.test');
  // back to a branch: as before
  await page.locator('#wtBranch').fill('topic');
  await expect(page.locator('#wtEnv')).toBeChecked();
  await expect(page.locator('#wtInstall')).not.toBeChecked();
  await expect(page.locator('#wtOnBox')).toBeHidden();
  await page.locator('#wtBranch').fill('#13');
  await page.locator('#wtCreate').click();
  await expect(page.locator('#keysDialog h3')).toContainText('Pull request #13 is ready', { timeout: 30000 });
  await expect(page.locator('#keysDialog .wt-steps')).toContainText('off until you switch it on');
  if (process.env.LS_SHOTS) await page.locator('#keysDialog').screenshot({ path: path.join(process.env.LS_SHOTS, 'done.png') });
  await page.locator('#keysDialog [data-dlg="cancel"]').click();
  const s = (await call(page, 'sites.list')).find(x => x.folder === 'wtpr@pr-13');
  expect(s.enabled).toBe(false); expect(fs.existsSync(path.join(s.path, '.env'))).toBe(false);
  // the number alone works, and without the list nobody is vouched for
  await page.reload();
  await page.goto('/#projects/wtpr');
  await open();
  await page.locator('#wtBranch').fill('#14');
  await expect(page.locator('#wtWhose')).toContainText('doesn’t know who wrote this');
  await expect(page.locator('#wtOn')).not.toBeChecked();
  await page.locator('#keysDialog [data-dlg="cancel"]').click();
  // a caller that names only the number gets the careful version too
  await call(page, 'worktree.add', { folder: 'wtpr', pr: 14 });
  const c = (await call(page, 'sites.list')).find(x => x.folder === 'wtpr@pr-14');
  expect(c.enabled).toBe(false); expect(fs.existsSync(path.join(c.path, '.env'))).toBe(false);
  for (const id of ['wtpr@pr-13', 'wtpr@pr-14']) await call(page, 'worktree.remove', { folder: id, force: true, delete_branch: true });
  for (const d of [dir, origin, path.join(process.env.LS_HOME, 'sites', '.worktrees', 'wtpr')]) fs.rmSync(d, { recursive: true, force: true });
});

test('a worktree overrides one setting at a time and can follow the project again', async ({ page }) => {
  const dir = path.join(process.env.LS_HOME, 'sites', 'wtfield');
  const { execFileSync } = require('child_process');
  const git = (...a) => execFileSync('git', ['-C', dir, ...a], { env: { ...process.env, GIT_AUTHOR_NAME: 't', GIT_AUTHOR_EMAIL: 't@x', GIT_COMMITTER_NAME: 't', GIT_COMMITTER_EMAIL: 't@x' } });
  fs.rmSync(dir, { recursive: true, force: true }); fs.rmSync(path.join(process.env.LS_HOME, 'sites', '.worktrees', 'wtfield'), { recursive: true, force: true });
  fs.mkdirSync(dir, { recursive: true });
  fs.writeFileSync(path.join(dir, 'index.php'), '<?php echo "wt";');
  git('init', '-q', '-b', 'main'); git('add', '-A'); git('commit', '-qm', 'first');
  await page.goto('/#projects'); await page.reload();
  const made = await call(page, 'worktree.add', { folder: 'wtfield', branch: 'topic', base: 'main', install: false });
  await page.reload();
  await page.goto('/#projects/' + made.folder); await page.reload();
  await openPlace(page, 'settings');
  const row = page.locator('#detail .srow', { hasText: 'Version' });
  await expect(row).toContainText('from wtfield');
  await row.locator('[data-wtact="override"]').click();
  await expect(row).toContainText('Overridden');
  await expect.poll(async () => (await siteState(page, made.folder)).overrides).toEqual(['php']);
  await expect(page.locator('#detail .srow', { hasText: 'Address' })).toContainText('from wtfield'); // the others still follow
  await row.locator('[data-wtact="reset"]').click();
  await expect.poll(async () => (await siteState(page, made.folder)).overridden).toBeFalsy();
  await page.goto('/#overview'); // stop the page asking git about it while it is removed
  await expect.poll(async () => { try { await call(page, 'worktree.remove', { folder: made.folder, force: true, delete_branch: true }); return true; } catch (_) { return false; } }).toBe(true);
  fs.rmSync(dir, { recursive: true, force: true });
});

test('project pane: places are flat rows edge to edge; icons and chevrons line up with the header', async ({ page }) => {
  await call(page, 'sites.update', { folder: 'hello', enabled: true });
  await page.goto('/#projects/hello');
  await expect(placeBtn(page, 'settings')).toBeVisible();
  await page.evaluate(() => Promise.all(document.getAnimations().filter(a => a.effect.getTiming().iterations !== Infinity).map(a => a.finished.catch(() => {})))); // measure after the pane slides in
  const box = (sel) => page.locator(sel).first().boundingBox();
  const badge = await box('#detail .dh .tbadge');
  const icon = await box('#detail .place[data-push="settings"] .place-i svg');
  const chev = await box('#detail .place[data-push="settings"] .place-c svg');
  const close = await box('#detail .dh .icon-btn:last-child svg');
  const pane = await page.locator('#detail').evaluate(el => { const r = el.getBoundingClientRect(); return { x: r.x + el.clientLeft, right: r.x + el.clientLeft + el.clientWidth }; });
  const near = (a, b, what) => expect(Math.abs(a - b), `${what}: ${a} vs ${b}`).toBeLessThanOrEqual(2);
  near(icon.x, badge.x, 'a place icon starts where the title badge starts');
  near(chev.x + chev.width, close.x + close.width, 'a chevron ends where the close button icon ends');
  // flat rows, not cards: each spans the whole pane
  const rows = page.locator('#detail .igroup.places > .prow');
  expect(await rows.count()).toBeGreaterThan(3);
  for (let i = 0; i < await rows.count(); i++) {
    const r = await rows.nth(i).boundingBox();
    near(r.x, pane.x, `row ${i} starts at the pane's left edge`);
    near(r.x + r.width, pane.right, `row ${i} ends at the pane's right edge`);
    expect(r.height, `row ${i} is 42px`).toBeCloseTo(43, -1);
  }
  // hover paints the row across the full width
  const place = page.locator('#detail .place[data-push="settings"]');
  await place.hover();
  await page.evaluate(() => Promise.all(document.getAnimations().filter(a => a.effect.getTiming().iterations !== Infinity).map(a => a.finished.catch(() => {}))));
  const paint = await place.evaluate(el => { const r = el.getBoundingClientRect(); return { bg: getComputedStyle(el).backgroundColor, x: r.x, right: r.right }; });
  expect(paint.bg).not.toMatch(/rgba\(0, 0, 0, 0\)|transparent/);
  near(paint.x, pane.x, 'the hover starts at the pane edge');
  near(paint.right, pane.right, 'the hover ends at the pane edge');
});

// LS-323: screenshots of the screens below, in light and dark, when LS_SHOTS names a folder
const snap = async (page, n, loc) => { if (!process.env.LS_SHOTS) return; for (const s of ['light', 'dark']) { await page.evaluate(t => { document.documentElement.dataset.theme = t; }, s); await page.waitForTimeout(250); await (loc || page).screenshot({ path: path.join(process.env.LS_SHOTS, `${n}-${s}.png`) }); } };
const fulfil = (page, m, body) => page.route('**/__call/' + m, r => r.fulfill({ contentType: 'application/json', body: JSON.stringify(typeof body === 'function' ? body(r) : body) }));

test('setup can be stopped; what is done stays done and Fix these continues with the rest', async ({ page }) => {
  const items = [{ id: 'php@5.6', title: 'PHP 5.6', why: 'not installed · 1 project uses it', kind: 'install', required: true, password: false, steps: ['brew install shivammathur/php/php@5.6'] },
    { id: 'httpd', title: 'Apache', why: 'not installed', kind: 'install', required: true, password: false, steps: ['brew install httpd'] }];
  let state = 'running', stopCalls = 0;
  await fulfil(page, 'setup.status', () => state === 'running' ? { homebrew: true, items, running: true, step: 'PHP 5.6: brew install shivammathur/php/php@5.6', log: '' }
    : { homebrew: true, items: [items[1]], running: false, stopped: true, done: ['PHP 5.6'], not_done: ['Apache'], results: { 'php@5.6': 'ok' }, log: '' });
  await fulfil(page, 'setup.stop', () => { stopCalls++; state = 'stopped'; return { homebrew: true, items: [items[1]], running: false, stopped: true, done: ['PHP 5.6'], not_done: ['Apache'], log: '' }; });
  await page.locator('#side a[data-view="overview"]').click();
  await page.reload();
  const card = page.locator('.ov-sec.setup');
  await expect(card).toContainText('Getting LocalSites ready');
  await snap(page, 'setup-running', card);
  await card.locator('[data-cmd="setupstop"]').click();
  await expect(card).toContainText('Stopped. Installed: PHP 5.6.');
  expect(stopCalls).toBe(1);
  await expect(card.locator('[data-cmd="setuprun"]')).toBeVisible(); // "Fix these" continues with what's left
  await expect(card.locator('[data-cmd="setupstop"]')).toHaveCount(0);
  await snap(page, 'setup-stopped', card);
  for (const m of ['setup.status', 'setup.stop']) await page.unroute('**/__call/' + m);
});

test('a closed new-project window leaves a progress toast that reopens it on the same job, and ends with Retry or Show project', async ({ page }) => {
  let state = 'running';
  const job = () => ({ id: 'fake', folder: 'comeback', url: 'https://comeback.test', state, log_tail: 'cloning…',
    steps: [{ id: 'files', label: 'Create the files', state: 'done' }, { id: 'database', label: 'Create the database', state: state === 'failed' ? 'failed' : state === 'done' ? 'done' : 'running', detail: state === 'failed' ? 'MySQL is not running' : '' }] });
  await page.route('**/__call/projects.new', (r) => r.fulfill({ json: { id: 'fake' } }));
  await page.route('**/__call/projects.new_status', (r) => r.fulfill({ json: job() }));
  await page.route('**/__call/projects.new_retry', (r) => { state = 'done'; return r.fulfill({ json: { ok: true } }); });
  await openWizard(page);
  await pickChoice(page, 'new');
  await wiz(page).locator('[data-npkind="static"]').click();
  await wiz(page).locator('#npName').fill('comeback');
  await wiz(page).locator('#npGo').click();
  await expect(wiz(page)).toContainText('Create the database');
  await page.keyboard.press('Escape');
  await expect(wiz(page)).not.toBeVisible();
  const op = page.locator('.toast.op');
  await expect(op).toContainText('Creating comeback');
  await snap(page, 'newproject-progress-entry', op);
  await op.locator('[data-npreopen]').click();
  await expect(wiz(page)).toContainText('Create the files'); // the same job, with its steps
  await expect(wiz(page).locator('[data-np="viewlog"]')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(wiz(page)).not.toBeVisible();
  state = 'failed';
  const bad = page.locator('#toasts .toast', { hasText: 'stopped at "Create the database"' });
  await expect(bad).toContainText('MySQL is not running', { timeout: 10000 });
  await snap(page, 'newproject-failed-entry', bad);
  state = 'running';
  await bad.locator('[data-npretrybg]').click();
  state = 'done';
  const ok = page.locator('#toasts .toast', { hasText: 'comeback is ready' });
  await expect(ok.locator('[data-npshowbg="comeback"]')).toContainText('Show project', { timeout: 10000 });
});

test('Notifications keeps an approval nobody answered in time', async ({ page }) => {
  const t = new Date().toISOString();
  await fulfil(page, 'notices.list', { unread: 1, off: [], kinds: ['agent', 'crash', 'install', 'setup', 'share', 'update', 'problem'], notices: [
    { id: 'm1', time: t, kind: 'agent', title: 'Missed request from An AI agent: sites trash', text: 'Nobody answered in time, so nothing was done.' }] });
  await page.reload();
  const bell = page.locator('#statusbar [data-cmd="noticemenu"]');
  await bell.click();
  const menu = page.locator('#menu');
  await expect(menu).toContainText('Missed request from An AI agent: sites trash');
  await expect(menu).toContainText('Nobody answered in time');
  await snap(page, 'notifications-missed-approval', menu);
  await page.unroute('**/__call/notices.list');
});

test('Stop sharing asks first; Cancel does nothing', async ({ page }) => {
  const stops = [];
  await page.route('**/__call/status', async r => { const j = await (await r.fetch()).json().catch(() => null); if (!j) return; // the page moved on mid-request
    j.shares = [{ id: 'sh1', folder: 'hello', url: 'https://abc.example.dev', provider: 'cloudflared', expires: new Date(Date.now() + 3600000).toISOString(), requests: 0 }];
    return r.fulfill({ json: j }); });
  await page.route('**/__call/share.stop', r => { stops.push(1); return r.fulfill({ json: { log: ['Stopped sharing'] } }); });
  await page.goto('/#projects/hello'); await page.reload();
  await openPlace(page, 'share');
  await page.locator('#detail [data-sharestop]').click();
  const dlg = page.locator('#keysDialog');
  await expect(dlg).toContainText('Stop sharing hello?');
  await expect(dlg).toContainText('The link stops working now. Sharing again gives a new link.');
  await snap(page, 'stop-sharing-confirm', dlg);
  await dlg.locator('[data-dlg="cancel"]').click();
  await expect(dlg).not.toBeVisible();
  expect(stops.length).toBe(0);
  await page.locator('#detail [data-sharestop]').click();
  await dlg.locator('[data-dlg="ok"]').click();
  await expect.poll(() => stops.length).toBe(1);
  await page.unrouteAll({ behavior: 'ignoreErrors' }); // a status call may still be on its way
});

test('Disconnect for Zed shows the lines to remove, where they are, and a Copy button', async ({ page }) => {
  const manual = '{\n  "context_servers": {\n    "localsites": {\n      "command": { "path": "/Applications/LocalSites.app/Contents/MacOS/LocalSites", "args": ["mcp"] }\n    }\n  }\n}';
  await fulfil(page, 'agents.list', [{ id: 'zed', name: 'Zed', found: true, connected: false, config: '/Users/me/.config/zed/settings.json', manual }]);
  await page.goto('/#settings'); await page.reload();
  await page.evaluate(() => { window.__copied = ''; navigator.clipboard.writeText = async (t) => { window.__copied = t; }; });
  await page.locator('[data-setsec="agents"]').click();
  await page.locator('[data-agentoffmanual="zed"]').click();
  const dlg = page.locator('#keysDialog');
  await expect(dlg).toContainText('Disconnect Zed');
  await expect(dlg).toContainText('settings.json');
  await expect(dlg.locator('pre')).toContainText('"context_servers"');
  await expect(page.locator('.toast.err, .toast [role=alert]')).toHaveCount(0);
  await snap(page, 'zed-disconnect-dialog', dlg);
  await dlg.locator('[data-copy]').click();
  await expect.poll(() => page.evaluate(() => window.__copied)).toContain('"localsites"');
  await dlg.locator('[data-dlg="ok"]').click();
  await expect(dlg).not.toBeVisible();
  await page.unroute('**/__call/agents.list');
});

test('a cancelled password prompt says what was not set up and offers Try again', async ({ page }) => {
  const item = { id: 'domains', title: '.test domains and HTTPS', why: 'not set up yet', kind: 'system', required: true, password: true, steps: ['send .test to LocalSites'] };
  let runs = 0;
  await fulfil(page, 'setup.status', { homebrew: true, items: [item], running: false, results: { domains: ".test domains and HTTPS weren't set up, because the password prompt was cancelled" }, log: '' });
  await fulfil(page, 'setup.run', () => { runs++; return { homebrew: true, items: [item], running: true, step: 'x', log: '' }; });
  await page.locator('#side a[data-view="overview"]').click();
  await page.reload();
  const card = page.locator('.ov-sec.setup');
  await expect(card).toContainText('Not set up: the password prompt was cancelled');
  await expect(card).not.toContainText('not set up yet'); // said once, not twice
  await expect(card).not.toContainText('failed last time');
  await snap(page, 'setup-password-cancelled', card);
  await expect(card.locator('[data-setupfix="domains"]')).toContainText('Try again');
  await card.locator('[data-setupfix="domains"]').click();
  await expect.poll(() => runs).toBe(1);
  for (const m of ['setup.status', 'setup.run']) await page.unroute('**/__call/' + m);
});

test('problems: a dismissed report is kept, shown on request, and can be restored', async ({ page }) => {
  const tag = 'T' + Date.now();
  await call(page, 'problems.dismiss', { id: '' });
  await call(page, 'problems.ui', { message: `[ui] error: Dismissed on purpose ${tag}` });
  await call(page, 'problems.ui', { message: '[ui] error: Still here ' + Date.now() });
  await page.goto('/#settings'); await page.reload();
  await page.locator('[data-setsec="problems"]').click();
  const pg = page.locator('.settings .page');
  await expect(pg.locator('.prob')).toHaveCount(2);
  await pg.locator('.prob', { hasText: tag }).locator('[data-probdismiss]').click();
  await expect(pg.locator('.prob')).toHaveCount(1);
  const show = pg.locator('[data-probgone]');
  await expect(show).toContainText(/Show dismissed \(\d+\)/);
  await show.click();
  const gone = pg.locator('.prob', { hasText: tag });
  await expect(gone).toBeVisible();
  await expect(gone.locator('[data-probrestore]')).toContainText('Restore');
  await snap(page, 'problems-dismissed-shown', pg);
  await gone.locator('[data-probrestore]').click();
  await expect(pg.locator('.prob', { hasText: tag }).locator('[data-probdismiss]')).toHaveCount(1); // back among the live ones
  await call(page, 'problems.dismiss', { id: '' });
});

test('Overview checks again, quietly, once the services are up (not more than every 10 s)', async ({ page }) => {
  let up = false, doctors = 0;
  await page.route('**/__call/status', async r => { const j = await (await r.fetch()).json().catch(() => null); if (!j) return; j.apache.running = up; j.mysql.running = up; return r.fulfill({ json: j }); });
  await page.route('**/__call/doctor', r => { doctors++; return r.fulfill({ json: [{ name: 'Apache', area: 'Services', status: up ? 'ok' : 'fail', detail: up ? 'running' : 'still starting' }] }); });
  await page.goto('/#overview'); await page.reload();
  await expect.poll(() => doctors).toBe(1);
  await page.waitForTimeout(1500);
  up = true;
  await call(page, 'notices.read', { id: '' }); // a change event makes the page refresh its status
  await expect.poll(() => doctors, { timeout: 20000 }).toBe(2);
  await expect(page.locator('.toast')).toHaveCount(0); // quietly
  await page.waitForTimeout(1500);
  expect(doctors).toBe(2); // the same state doesn't trigger another run
  await snap(page, 'overview-after-services-start');
  await page.unroute('**/__call/status'); await page.unroute('**/__call/doctor');
});

test('Settings → Connections: rows, Allow/Deny, Passwords, Forget, Reset; the request card links here', async ({ page }) => {
  const day = new Date(Date.now() - 86400000).toISOString(), never = '0001-01-01T00:00:00Z';
  let list = [
    { id: 'mac:T1:com.cursor', name: 'Cursor', path: '/Applications/Cursor.app', team: 'T1', verified: true, allowed: true, secrets: true, added: day, last_used: new Date().toISOString() },
    { id: 'path:/opt/tool', name: 'tool', path: '/opt/tool', verified: false, allowed: true, secrets: false, added: day, last_used: day },
    { id: 'path:/opt/bad', name: 'bad', path: '/opt/bad', verified: false, allowed: false, secrets: false, added: day, last_used: never }];
  const calls = [];
  await page.route('**/__call/connectors.list', r => r.fulfill({ json: list }));
  for (const m of ['update', 'remove', 'reset']) await page.route('**/__call/connectors.' + m, r => { const b = JSON.parse(r.request().postData() || '{}'); calls.push([m, b]);
    if (m === 'update') list = list.map(c => c.id === b.id ? { ...c, ...(b.allowed !== undefined ? { allowed: b.allowed, secrets: b.allowed ? c.secrets : false } : {}), ...(b.secrets !== undefined ? { secrets: b.secrets } : {}) } : c);
    if (m === 'remove') list = list.filter(c => c.id !== b.id);
    if (m === 'reset') list = [];
    return r.fulfill({ json: { ok: true } }); });
  await page.goto('/#settings'); await page.reload();
  await page.locator('[data-setsec="connections"]').click();
  const pg = page.locator('.settings .page');
  const rows = pg.locator('.cn-row');
  await expect(rows).toHaveCount(3);
  await expect(rows.nth(0)).toContainText('Cursor');
  await expect(rows.nth(0)).toContainText('verified');
  await expect(rows.nth(0).locator('[data-cnlook]')).toHaveValue('');
  await expect(rows.nth(0)).not.toContainText('with passwords');
  await expect(rows.nth(1)).toContainText('not verified');
  await expect(rows.nth(1)).not.toContainText('with passwords');
  await expect(rows.nth(2)).toContainText('Denied');
  await expect(rows.nth(2).locator('[data-cnsecrets]')).toHaveCount(0); // passwords only for allowed ones
  // 42 px rows on the page's own edges
  const h2 = await pg.locator('h2').boundingBox(), page_ = await pg.boundingBox();
  for (let i = 0; i < 3; i++) {
    const b = await rows.nth(i).boundingBox();
    expect(Math.abs(b.height - 43), `row ${i} is 42px (+1 divider)`).toBeLessThanOrEqual(1);
    expect(Math.abs(b.x - h2.x), `row ${i} starts at the title's edge`).toBeLessThanOrEqual(2);
    expect(Math.abs(b.x + b.width - (page_.x + page_.width - 32)), `row ${i} ends at the page's right edge`).toBeLessThanOrEqual(2);
  }
  await snap(page, 'settings-connections', pg);
  await rows.nth(1).locator('[data-cnlook]').selectOption({ label: 'Can only look' });
  await expect.poll(() => calls.at(-1)).toEqual(['update', { id: 'path:/opt/tool', look: true }]);
  await rows.nth(1).locator('[data-cnallow]').click(); // Deny
  await expect.poll(() => calls.at(-1)).toEqual(['update', { id: 'path:/opt/tool', allowed: false }]);
  await expect(rows.nth(1)).toContainText('Denied');
  await rows.nth(2).locator('[data-cnallow]').click(); // Allow
  await expect(rows.nth(2).locator('[data-cnlook]')).toHaveCount(1);
  await rows.nth(0).locator('[data-cnsecrets]').evaluate(el => el.closest('label').click());
  await expect.poll(() => calls.at(-1)).toEqual(['update', { id: 'mac:T1:com.cursor', secrets: false }]);
  await rows.nth(0).locator('[data-cnforget]').click();
  await expect(rows).toHaveCount(2);
  expect(calls.at(-1)).toEqual(['remove', { id: 'mac:T1:com.cursor' }]);
  await pg.locator('[data-cnreset]').click();
  await expect(page.locator('#keysDialog')).toContainText('Each one asks again the next time it connects.');
  await page.locator('#keysDialog [data-dlg="cancel"]').click();
  expect(calls.at(-1)[0]).toBe('remove'); // cancelling forgets nothing
  await pg.locator('[data-cnreset]').click();
  await page.locator('#keysDialog [data-dlg="ok"]').click();
  await expect(pg).toContainText('No program has asked to use LocalSites yet.');
  expect(calls.at(-1)[0]).toBe('reset');
  // a list something else changed: said once, in place of the empty text
  await page.route('**/__call/connectors.changed', r => r.fulfill({ json: { at: new Date().toISOString() } }));
  await page.reload(); await page.locator('[data-setsec="connections"]').click();
  await expect(pg.locator('[data-cnchanged]')).toContainText('it was changed outside LocalSites, or came from an older version');
  await expect(pg).not.toContainText('No program has asked');
  await snap(page, 'settings-connections-changed', pg);
  await page.unroute('**/__call/connectors.changed');
  // the request card: after Allow, a toast links to this page
  const ap = { id: 'a1', method: 'connections.allow', client: 'connector', agent: 'Cursor', named: true, grantable: false, destructive: false, summary: JSON.stringify({ program: 'Cursor', path: '/Applications/Cursor.app', signed_by: 'T1' }), created: new Date().toISOString(), expires: new Date(Date.now() + 90000).toISOString() };
  await page.route('**/__call/approvals.list', r => r.fulfill({ json: [ap] }));
  let decided = 0;
  await page.route('**/__call/approvals.decide', r => { decided++; return r.fulfill({ json: { ok: true } }); });
  await page.goto('/#overview'); await page.reload();
  await expect(async () => { // a new card is drawn twice at once: a click in between is lost
    if (!decided) await page.locator('[data-approve="a1|1"]').first().click({ timeout: 1000 });
    await expect.poll(() => decided, { timeout: 500 }).toBe(1);
  }).toPass({ timeout: 10000 });
  await page.unroute('**/__call/approvals.list'); await page.route('**/__call/approvals.list', r => r.fulfill({ json: [] }));
  const toast = page.locator('.toast', { hasText: 'Allowed' });
  await expect(toast.locator('[data-cnsettings]')).toContainText('Change in Settings');
  await toast.locator('[data-cnsettings]').click();
  await expect(page.locator('.settings .page h2')).toHaveText('Connections');
  for (const m of ['connectors.list', 'connectors.update', 'connectors.remove', 'connectors.reset', 'approvals.list', 'approvals.decide']) await page.unroute('**/__call/' + m);
});

// Request cards: one plain sentence, each fact once, no code names for a program that wants to connect.
test('request cards: a clear sentence, one left edge, nothing said twice', async ({ page }) => {
  const at = { created: new Date().toISOString(), expires: new Date(Date.now() + 80000).toISOString() };
  const conn = (id, p) => ({ id, method: 'connections.allow', client: 'connector', agent: p.program, named: true, grantable: false, destructive: false, summary: JSON.stringify(p), description: 'x', ...at });
  const cards = {
    unknown: conn('r1', { program: 'An unknown program', signed_by: 'not verified' }),
    known: conn('r2', { program: 'Cursor', path: '/Applications/Cursor.app', signed_by: 'T1' }),
    risky: { id: 'r3', method: 'db.drop', client: 'mcp', agent: 'Claude Code', named: true, grantable: false, destructive: true, summary: '{"name":"shop"}', description: 'Delete a database', ...at },
    plain: { id: 'r4', method: 'sites.update', client: 'mcp', agent: 'Claude Code', named: true, grantable: true, destructive: false, scope: 'folder:shop', summary: '{"folder":"shop","enabled":false}', description: 'Change a project', ...at } };
  const title = { unknown: 'An unknown program wants to use LocalSites', known: 'Cursor wants to use LocalSites', risky: 'Claude Code wants to delete database shop', plain: 'Claude Code wants to switch off shop' };
  let list = [];
  await page.route('**/__call/approvals.list', r => r.fulfill({ json: list }));
  for (const [k, a] of Object.entries(cards)) {
    list = [a];
    await page.goto('/#overview'); await page.reload();
    const card = page.locator(`.approval[data-ap="${a.id}"]`);
    await expect(card.locator('.ap-what')).toHaveText(title[k]);
    await card.evaluate(el => Promise.all(el.getAnimations().map(x => x.finished))); // it slides in: measure it at rest
    const text = await card.innerText();
    expect(text).not.toMatch(/connections_allow|signed_by|exact request|Needs your OK/);
    if (k === 'unknown') expect(text.match(/unknown program/g)).toHaveLength(1);
    if (k === 'known') { expect(text.match(/Cursor(?!\.app)/g)).toHaveLength(1); await expect(card.getByRole('button', { name: 'Allow' })).toBeVisible(); }
    if (k === 'risky') { await expect(card).toContainText('Can’t be undone'); await expect(card).toContainText('db_drop'); await expect(card.locator('[data-hold]')).toBeVisible(); }
    if (k === 'plain') await expect(card.locator('.ap-kv')).toHaveCount(2); // the exact request stays readable
    const h = await card.locator('.ap-what').boundingBox();
    for (const el of await card.locator('.ap-body > *').all()) expect(Math.abs((await el.boundingBox()).x - h.x), 'one left edge').toBeLessThanOrEqual(1);
    const c = await card.boundingBox(), t = await card.locator('.ap-left').boundingBox(), b = await card.locator('.ap-acts .btn').last().boundingBox();
    expect(Math.abs(t.x + t.width - (b.x + b.width)), 'one right edge').toBeLessThanOrEqual(1);
    expect(b.x + b.width).toBeLessThan(c.x + c.width);
    expect(Math.abs(t.y + t.height / 2 - h.y - 10), 'the time sits on the first line (20 px high)').toBeLessThanOrEqual(2);
    const heights = await card.locator('.ap-acts .btn').evaluateAll(l => l.map(x => x.offsetHeight));
    expect(new Set(heights).size, 'buttons of one height').toBe(1);
    if (process.env.LS_SHOTS) for (const s of ['light', 'dark']) { await page.evaluate(t => { document.documentElement.dataset.theme = t; }, s); await page.waitForTimeout(250); await card.screenshot({ path: path.join(process.env.LS_SHOTS, `card-${k}-${s}.png`) }); }
  }
  await page.unroute('**/__call/approvals.list');
});

// Saved passwords the app can't read (desktop/vault.go): one note above the page, with a button that asks macOS.
async function vaultPage(browser, state, unlock) {
  const ctx = await browser.newContext({ storageState: path.join(process.env.LS_RUN, 'lsui-auth.json') });
  const page = await ctx.newPage();
  page.on('pageerror', e => { throw e; });
  await page.addInitScript(([st, un]) => {
    window.__ev = {};
    window.runtime = { EventsOn: (n, f) => { window.__ev[n] = f; } };
    window.go = { main: { App: {
      Call: async (m, p) => { const r = await fetch('/__call/' + m, { method: 'POST', body: p }); const t = await r.text(); if (!r.ok) throw new Error(JSON.parse(t).error); return t; },
      SetDragRegions: () => {}, LogUI: () => {}, Executable: async () => '/x', CopyText: async () => {}, SetWindowColour: () => {},
      TakeNotice: async () => [], VaultState: async () => st,
      UnlockVault: () => new Promise((ok, no) => { window.__unlock = { ok, no }; }),
    } } };
  }, [state]);
  await page.goto('/#projects');
  return { ctx, page };
}

test('vault note: locked shows Unlock…, and unlocking hides it with a toast', async ({ browser }) => {
  const { ctx, page } = await vaultPage(browser, 'locked');
  const note = page.locator('#view .callout');
  await expect(note).toContainText('Your saved passwords are locked');
  await expect(note).toContainText('LocalSites never sees what you type.');
  const dir = process.env.LS_SHOTS;
  if (dir) for (const scheme of ['light', 'dark']) {
    await page.emulateMedia({ colorScheme: scheme });
    await page.screenshot({ path: path.join(dir, `vault-locked-${scheme}.png`) });
  }
  await note.getByRole('button', { name: 'Unlock…' }).click();
  await expect(note.getByRole('button', { name: 'Waiting for macOS…' })).toBeDisabled();
  await page.evaluate(() => { window.__unlock.ok(); window.__ev.vault(''); });
  await expect(note).toHaveCount(0);
  await expect(page.locator('#toasts')).toContainText('Saved passwords unlocked');
  await ctx.close();
});

test('vault note: a refusal shows its message and the button works again', async ({ browser }) => {
  const { ctx, page } = await vaultPage(browser, 'locked');
  await page.getByRole('button', { name: 'Unlock…' }).click();
  await page.evaluate(() => window.__unlock.no(new Error('macOS said no')));
  await expect(page.locator('#view [role=alert]')).toHaveText('macOS said no');
  await expect(page.getByRole('button', { name: 'Unlock…' })).toBeEnabled();
  await ctx.close();
});

test('vault note: denied offers Try again; nothing shows when unlocked or in the browser', async ({ browser, page }) => {
  const d = await vaultPage(browser, 'denied');
  await expect(d.page.locator('#view .callout')).toContainText('Your saved passwords are still locked');
  await expect(d.page.getByRole('button', { name: 'Try again' })).toBeVisible();
  await d.page.evaluate(() => window.__ev.vault(''));
  await expect(d.page.locator('#view .callout')).toHaveCount(0);
  await d.ctx.close();
  const u = await vaultPage(browser, '');
  await expect(u.page.locator('#statusbar')).toContainText('Apache');
  await expect(u.page.getByText('saved passwords')).toHaveCount(0);
  await u.ctx.close();
  await page.goto('/#projects');
  await expect(page.locator('#statusbar')).toContainText('Apache');
  await expect(page.getByText('saved passwords')).toHaveCount(0);
});

test('pages share one left edge, and lists have no box', async ({ page }) => {
  await page.setViewportSize({ width: 1204, height: 761 });
  const starts = {};
  for (const [v, sel] of [['overview', '.ov-head h1'], ['services', '.c-section h2'], ['doctor', '.c-section h2'], ['import', '.c-section h2']]) {
    await page.goto('/#' + v); await page.reload();
    if (v === 'import') { await expect(page.locator('#view').locator('.c-section, .empty').first()).toBeVisible(); if (!await page.locator('#view .c-section').count()) continue; } // nothing to import on this computer
    // read in one step: the page redraws while services start
    await expect.poll(() => page.evaluate((q) => { const e = document.querySelector('#view ' + q); return e ? Math.round(e.getBoundingClientRect().x) : 0; }, sel), { timeout: 20000 }).toBeGreaterThan(0);
    starts[v] = await page.evaluate((q) => Math.round((document.querySelector('#view ' + q) || document.querySelector('#view h1, #view h2')).getBoundingClientRect().x), sel);
    await expect(page.locator('#view .card table')).toHaveCount(0);
  }
  expect(Math.max(...Object.values(starts)) - Math.min(...Object.values(starts)), JSON.stringify(starts)).toBeLessThanOrEqual(1);
});

test('narrow window: the project pane keeps one left edge', async ({ page }) => {
  await page.setViewportSize({ width: 720, height: 761 });
  await page.goto('/#projects/hello'); await page.reload();
  await expect(page.locator('#place-settings')).toBeVisible();
  const xs = await page.evaluate(() => [...document.querySelectorAll('#detail .dh > :first-child svg, #detail .ihead .ring, #detail .addr, #detail .place-i svg')].map(e => Math.round(e.getBoundingClientRect().x)));
  expect(xs.length).toBeGreaterThan(4);
  expect(Math.max(...xs) - Math.min(...xs), xs.join()).toBeLessThanOrEqual(2);
});

test('requests: the project\'s own log as a list, with values in addresses hidden', async ({ page }) => {
  const now = new Date(), p = (n) => String(n).padStart(2, '0');
  const stamp = `${p(now.getUTCDate())}/${now.toLocaleString('en', { month: 'short', timeZone: 'UTC' })}/${now.getUTCFullYear()}:${p(now.getUTCHours())}:${p(now.getUTCMinutes())}:${p(now.getUTCSeconds())} +0000`;
  const text = [`127.0.0.1 - - [${stamp}] "GET /reset?token=abc123&x=9 HTTP/1.1" 200 12 "-" "UA" 14539`,
    `127.0.0.1 - - [${stamp}] "POST /cart HTTP/1.1" 500 12 "-" "UA" rt=1.250`, 'not a request'].join('\n');
  await page.route('**/__call/logs', async (r) => r.request().postDataJSON().kind === 'site-access' ? r.fulfill({ contentType: 'application/json', body: JSON.stringify({ text }) }) : r.continue());
  await page.goto('/#projects/hello'); await page.reload();
  await expect(page.locator('#place-requests .place-s')).toHaveText('1 failure in the last hour');
  await page.locator('#place-requests').click();
  const rows = page.locator('#detail .rq');
  await expect(rows).toHaveCount(2);
  await expect(rows.nth(0)).toContainText('500'); await expect(rows.nth(0)).toContainText('1.3 s');
  await expect(rows.nth(1)).toContainText('/reset?token=…&x=…'); await expect(rows.nth(1)).toContainText('15 ms');
  await expect(rows.nth(1)).toHaveAttribute('title', /^(?!.*abc123)/s);
  const box = await rows.nth(0).boundingBox(); expect(Math.round(box.height)).toBe(42);
  await page.setViewportSize({ width: 1204, height: 761 });
  if (process.env.SHOT) for (const t of ['dark', 'light']) { await page.evaluate(t => { document.documentElement.dataset.theme = t; }, t); await page.screenshot({ path: `${process.env.SHOT}-${t}.png` }); }
});

test('keys: protect one from .env, replace it, put it back', async ({ page }) => {
  const dir = path.join(process.env.LS_HOME, 'sites', 'hello'), env = path.join(dir, '.env'), had = fs.existsSync(env) ? fs.readFileSync(env) : null;
  const text = 'APP_NAME=shop\nSTRIPE_SECRET_KEY=sk_FAKE_ui_123456\nMAIL_TOKEN=tok_FAKE_ui_1234\nWITH_NOTE=abc # why\n';
  fs.writeFileSync(env, text);
  try {
    await page.setViewportSize({ width: 1204, height: 761 });
    await page.goto('/#projects/hello'); await page.reload();
    await page.locator('#place-settings').click(); await page.locator('#row-keys').click();
    const rows = page.locator('#detail .kr');
    await expect(rows).toHaveCount(4);
    await expect(rows.filter({ hasText: 'WITH_NOTE' }).locator('input')).toBeDisabled();
    await expect(page.locator('#detail .env-keys input:checked')).toHaveCount(2); // the two that look like keys
    await rows.filter({ hasText: 'MAIL_TOKEN' }).locator('input').click();
    if (process.env.SHOT) await page.screenshot({ path: `${process.env.SHOT}-before.png` });
    await page.locator('[data-keyprotect]').click();
    await expect(page.locator('[data-keyback="STRIPE_SECRET_KEY"]')).toBeVisible({ timeout: 20000 });
    expect(fs.readFileSync(env, 'utf8')).toBe(text.replace('sk_FAKE_ui_123456', ''));
    if (process.env.SHOT) for (const t of ['dark', 'light']) { await page.evaluate(t => { document.documentElement.dataset.theme = t; }, t); await page.waitForTimeout(400); await page.screenshot({ path: `${process.env.SHOT}-${t}.png` }); }
    const xs = await page.evaluate(() => [...document.querySelectorAll('#detail .kr')].map(e => { const r = e.getBoundingClientRect(); return [Math.round(r.x), Math.round(r.right)].join(); }));
    expect(new Set(xs).size).toBe(1);
    await page.locator('[data-keynew="STRIPE_SECRET_KEY"]').click();
    await page.locator('#newKey').fill('sk_FAKE_ui_new_9');
    await page.locator('#keysDialog [data-dlg="ok"]').click();
    await expect(page.locator('.toast').filter({ hasText: 'has a new value' })).toBeVisible({ timeout: 20000 });
    expect(await page.content()).not.toContain('sk_FAKE');
    await page.locator('[data-keyback="STRIPE_SECRET_KEY"]').click();
    await expect(page.locator('[data-keyback]')).toHaveCount(0, { timeout: 20000 });
    expect(fs.readFileSync(env, 'utf8')).toBe(text.replace('sk_FAKE_ui_123456', 'sk_FAKE_ui_new_9'));
  } finally { if (had) fs.writeFileSync(env, had); else fs.rmSync(env, { force: true }); }
});

test('data browser: a table saved as SQL can be read back exactly', async ({ page, browserName }) => {
  const id = 'uisql-' + browserName, q = (sql) => call(page, 'data.query', { id, sql, allow_write: true });
  await call(page, 'data.connection.save', { connection: { id, name: 'SQL ' + browserName, driver: 'sqlite', file: path.join(process.env.LS_HOME, id + '.sqlite'), read_only: false } });
  const make = 'CREATE TABLE notes (id INTEGER PRIMARY KEY, "odd ""name" TEXT)';
  for (const sql of ['DROP TABLE IF EXISTS notes', make, String.raw`INSERT INTO notes VALUES (1, 'O''Brien \ x'), (2, NULL), (3, 'two
lines; -- not a comment')`]) await q(sql);
  const all = 'SELECT * FROM notes ORDER BY id', was = (await q(all)).rows;
  await page.goto('/#data');
  await page.locator('#dConn').selectOption(id);
  await page.locator('.tlist [data-dtable="notes"]').click();
  await expect(page.locator('.grid tbody tr')).toHaveCount(3);
  await page.locator('[data-cmd="dexport"]').first().click();
  const file = page.waitForEvent('download');
  await page.locator('[data-export="sql"]').click();
  const d = await file; expect(d.suggestedFilename()).toBe('notes.sql');
  const sql = fs.readFileSync(await d.path(), 'utf8');
  await q('DELETE FROM notes'); await q(sql);
  expect((await q(all)).rows).toEqual(was);
});

test('SQL export: MySQL quoting, and no file when a value is not shown in full', () => {
  const src = fs.readFileSync(path.join(__dirname, '../../desktop/frontend/dist/app.js'), 'utf8').match(/function toSQL\([\s\S]*?\n}\n/)[0];
  const toSQL = new Function('MAXCELL', src + 'return toSQL')(4000), res = (v) => ({ columns: ['no`te'], rows: [[v]] });
  expect(toSQL(res(String.raw`O'Brien \ x`), 'my`t', true).sql).toBe("INSERT INTO `my``t` (`no``te`) VALUES\n('O''Brien \\\\ x');\n");
  for (const v of ['0xdeadbeef', '0xab… (900 bytes)', 'x'.repeat(4000) + '…']) expect(toSQL(res(v), 't', true).why).toContain('binary or too long');
});

test('a logged PHP error opens the editor at its line', async ({ page }) => {
  const dir = (await call(page, 'sites.list')).find(s => s.folder === 'hello').path;
  await page.route('**/__call/logs', (r) => r.fulfill({ json: { text: `[25-Dec-2026 00:01:02 UTC] PHP Fatal error:  Uncaught Exception: boom in ${dir}/app/a.php:12\n[25-Dec-2026 00:01:03 UTC] Warning in /etc/x.php:3` } }));
  await page.route('**/__call/apps.list', async (r) => r.fulfill({ json: { apps: [{ id: 'vscode', name: 'VS Code', kind: 'editor' }], defaults: { editor: 'vscode' } } }));
  let sent; await page.route('**/__call/open', (r) => { sent = JSON.parse(r.request().postData()); return r.fulfill({ json: {} }); });
  await page.goto('/#projects/hello'); await page.reload();
  await page.locator('#place-logs').click();
  await expect(page.locator('.ml-row')).toHaveCount(2);
  const line = page.locator('button.ml-m');
  await expect(line).toHaveCount(1); // the file outside the project isn't offered
  const fit = await page.locator('.ml-t').first().evaluate(e => e.scrollWidth <= e.clientWidth);
  expect(fit).toBe(true); // the time must not run into the level
  if (process.env.SHOT) for (const s of ['light', 'dark']) { await page.evaluate(x => { document.documentElement.dataset.theme = x; }, s); await page.waitForTimeout(500); await page.screenshot({ path: `${process.env.SHOT}-line-${s}.png`, clip: { x: 950, y: 90, width: 410, height: 340 } }); }
  await line.click();
  await expect.poll(() => sent).toMatchObject({ folder: 'hello', app: 'vscode', file: 'app/a.php', line: 12 });
});

test('long names: each row keeps the name, ends in … and stays inside; the pane says which page it is', async ({ page }) => {
  await page.setViewportSize({ width: 1204, height: 761 });
  await page.goto('/');
  const base = (await call(page, 'sites.list')).find(s => s.folder === 'hello'), long = 'a-really-long-client-project-name-that-someone-typed-2026-redesign-final-v2';
  await page.route('**/__call/sites.list', r => r.fulfill({ json: [{ ...base, folder: long, name: long, domain: long + '.test', database: 'database_with_a_long_name', enabled: true }, { ...base, folder: 'p4', name: 'project-4', domain: 'p4.test', enabled: true, problems: ['PHP 7.0 is not installed, and this sentence is long enough to need more than one line in the pane and in a row'] }] }));
  await page.goto('/#projects/' + long); await page.reload();
  const db = await page.locator('.row .dbc span').first().evaluate(e => [e.getBoundingClientRect().right, e.closest('.right').getBoundingClientRect().right]);
  expect(db[0]).toBeLessThanOrEqual(db[1] + 1); // cut with …, not by the row's edge
  await page.locator('#place-settings').click();
  expect(await page.locator('.pgt > span').last().evaluate(e => e.textContent.trim() === '· Settings' && e.scrollWidth <= e.clientWidth)).toBe(true);
  await page.goto('/#overview');
  const rows = page.locator('.ov-main .ov-row').filter({ hasText: /project-4|a-really/ });
  await expect.poll(() => rows.count()).toBeGreaterThan(2);
  await expect.poll(() => rows.first().evaluate(e => e.clientWidth)).toBeGreaterThan(600); // the project pane has slid shut
  for (const [name, over] of await rows.evaluateAll(l => l.map(r => { const n = r.querySelector('.ov-title'), end = Math.max(...[...r.children].map(c => c.getBoundingClientRect().right)); return [n.textContent === 'project-4' ? n.scrollWidth <= n.clientWidth + 1 : n.clientWidth > 150, end > r.getBoundingClientRect().right + 1]; }))) { expect(name).toBe(true); expect(over).toBe(false); }
});
