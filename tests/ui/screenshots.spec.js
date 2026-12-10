// Takes docs/screenshots/*.jpg (see screenshots.config.js). Demo projects and data only: nothing from
// the computer it runs on is shown.
const { test, expect } = require('@playwright/test');
const fs = require('fs'), os = require('os'), path = require('path');
const { execFileSync } = require('child_process');

const state = () => JSON.parse(fs.readFileSync(path.join(process.env.LS_RUN, 'lsui-state.json'), 'utf8'));
// Fixture git ignores the developer's own config (commit.gpgSign would break it)
const gitIso = () => ({ GIT_CONFIG_GLOBAL: path.join(state().home, 'gitconfig'), GIT_CONFIG_NOSYSTEM: '1' });
const out = (name) => path.join(state().root, 'docs', 'screenshots', name);
const call = (page, method, params = {}) => page.evaluate(async ([m, p]) => {
  const r = await fetch('/__call/' + m, { method: 'POST', body: JSON.stringify(p) });
  const j = await r.json(); if (!r.ok) throw new Error(j.error); return j;
}, [method, params]);
// Each picture in dark, then the same view in light (name-light.jpg) for visitors whose system is light.
async function shot(page, name) {
  await page.mouse.move(1, 1); // no stray hover state
  await page.waitForTimeout(150);
  await page.screenshot({ path: out(name), type: 'jpeg', quality: 86 });
  await page.evaluate(() => { document.documentElement.dataset.theme = 'light'; });
  await page.waitForTimeout(250);
  await page.screenshot({ path: out(name.replace(/\.jpg$/, '-light.jpg')), type: 'jpeg', quality: 86 });
  await page.evaluate(() => { delete document.documentElement.dataset.theme; });
  await page.waitForTimeout(100);
}

// The same editors on every machine, so the pictures don't depend on what's installed here
const APPS = { apps: [
  { id: 'finder', name: 'Finder', kind: 'files' }, { id: 'vscode', name: 'VS Code', kind: 'editor' }, { id: 'cursor', name: 'Cursor', kind: 'editor' },
  { id: 'zed', name: 'Zed', kind: 'editor' }, { id: 'phpstorm', name: 'PhpStorm', kind: 'editor' }, { id: 'sublime', name: 'Sublime Text', kind: 'editor' },
  { id: 'iterm', name: 'iTerm2', kind: 'terminal' }, { id: 'ghostty', name: 'Ghostty', kind: 'terminal' }, { id: 'github', name: 'GitHub Desktop', kind: 'git' },
  { id: 'safari', name: 'Safari', kind: 'browser' }, { id: 'chrome', name: 'Google Chrome', kind: 'browser' }], defaults: { editor: 'cursor', terminal: 'ghostty' } };

// Fixed answers for what depends on this computer (installed apps, agent apps, GitHub account), and the
// sandbox's temporary folder shown as ~/Sites
const json = (body) => (r) => r.fulfill({ contentType: 'application/json', body: JSON.stringify(body) });
async function stubApps(page, defaults = APPS.defaults) {
  await page.route('**/__call/apps.list', json({ ...APPS, defaults }));
  await page.route('**/__call/agents.list', json([
    { id: 'claude-desktop', name: 'Claude Desktop', found: true, connected: true, config: '~/Library/Application Support/Claude/claude_desktop_config.json' },
    { id: 'claude-code', name: 'Claude Code', found: true, connected: true },
    { id: 'cursor', name: 'Cursor', found: true, connected: false, config: '~/.cursor/mcp.json' },
    { id: 'vscode', name: 'VS Code', found: true, connected: false },
    { id: 'windsurf', name: 'Devin Desktop (Windsurf)', found: false, connected: false },
    { id: 'zed', name: 'Zed', found: true, connected: false, manual: '{"context_servers":{}}' }]));
  // the test server's client id isn't "app", which would add an "agent" chip to the worktrees; the app never shows it
  for (const m of ['worktree.status', 'sites.list']) await page.route('**/__call/' + m, async (r) => { const res = await r.fetch(); const list = await res.json(); await r.fulfill({ contentType: 'application/json', body: JSON.stringify(Array.isArray(list) ? list.map(w => ({ ...w, created_by: '' })) : list) }); });
  // The sandbox's .test addresses aren't in this computer's DNS, so its health check would fail on DNS; on a
  // real Mac it passes. Show what a user sees: every test passed.
  await page.route('**/__call/sites.check', json([
    { area: 'Project', name: 'DNS', status: 'ok', detail: 'resolves to this computer' },
    { area: 'Project', name: 'PHP pool', status: 'ok', detail: 'accepting connections' },
    { area: 'Project', name: 'MySQL 8.4 (localhost)', status: 'ok', detail: 'accepting connections' },
    { area: 'Project', name: 'HTTPS', status: 'ok', detail: 'HTTP 200 in 12 ms' }]));
  await page.route('**/__call/git.hosting', json({ provider: 'github', repo: 'acme/storefront',
    pull_requests: [{ number: 42, title: 'Stripe payment intents', url: 'https://github.com/acme/storefront/pull/42', isDraft: false, reviewDecision: 'APPROVED' }],
    runs: [{ workflowName: 'Tests', status: 'completed', conclusion: 'success', url: 'https://github.com/acme/storefront/actions', createdAt: '2026-11-12T16:35:00Z' }] }));
  const { home } = state();
  await page.addInitScript(([tmp, real]) => {
    const fix = () => { const w = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT); for (let n; (n = w.nextNode());) if (n.nodeValue.includes(tmp)) n.nodeValue = n.nodeValue.split(tmp).join(real); };
    addEventListener('DOMContentLoaded', () => { fix(); new MutationObserver(fix).observe(document.body, { subtree: true, childList: true, characterData: true }); });
  }, [path.join(fs.realpathSync(home), 'sites'), '~/Sites']);
  await page.addInitScript(([tmp, real]) => {
    const fix = () => { const w = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT); for (let n; (n = w.nextNode());) if (n.nodeValue.includes(tmp)) n.nodeValue = n.nodeValue.split(tmp).join(real); };
    addEventListener('DOMContentLoaded', () => { fix(); new MutationObserver(fix).observe(document.body, { subtree: true, childList: true, characterData: true }); });
  }, [path.join(home, 'sites'), '~/Sites']);
  for (const h of [fs.realpathSync(home), home]) await page.addInitScript(([tmp, real]) => {
    const fix = () => { const w = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT); for (let n; (n = w.nextNode());) if (n.nodeValue.includes(tmp)) n.nodeValue = n.nodeValue.split(tmp).join(real); };
    addEventListener('DOMContentLoaded', () => { fix(); new MutationObserver(fix).observe(document.body, { subtree: true, childList: true, characterData: true }); });
  }, [h, '~/Library/Application Support/LocalSites']);
}

function demoWorkspace() {
  const { home } = state(), sites = path.join(home, 'sites');
  for (const old of ['hello', 'pubapp', 'blog']) fs.rmSync(path.join(sites, old), { recursive: true, force: true });
  const put = (rel, body) => { const f = path.join(sites, rel); fs.mkdirSync(path.dirname(f), { recursive: true }); fs.writeFileSync(f, body); };
  put('storefront/composer.json', JSON.stringify({ name: 'acme/storefront', require: { php: '^8.3', 'laravel/framework': '^12.0' } }, null, 2));
  put('storefront/artisan', '#!/usr/bin/env php\n');
  put('storefront/public/index.php', '<?php echo "storefront";');
  put('storefront/vendor/autoload.php', '<?php');
  put('storefront/app/Http/Controllers/CheckoutController.php', '<?php\n\nnamespace App\\Http\\Controllers;\n\nclass CheckoutController {}\n');
  put('api/composer.json', JSON.stringify({ name: 'acme/api', require: { php: '^8.2' } }, null, 2));
  put('api/vendor/autoload.php', '<?php');
  put('api/index.php', '<?php echo json_encode(["ok" => true]);');
  put('journal/wp-config.php', '<?php');
  put('journal/index.php', '<?php');
  put('landing/index.html', '<h1>Landing</h1>');
  put('dashboard/package.json', JSON.stringify({ name: 'dashboard', scripts: { dev: 'next dev' }, dependencies: { next: '15.0.0', react: '19.0.0' } }, null, 2));
  fs.mkdirSync(path.join(sites, 'dashboard', 'node_modules'), { recursive: true });
  put('docs-site/index.html', '<h1>Docs</h1>');
  // git history (fixed names and dates, so the pictures stay the same)
  const env = { ...process.env, ...gitIso(), GIT_AUTHOR_NAME: 'Maya Chen', GIT_AUTHOR_EMAIL: 'maya@example.com', GIT_COMMITTER_NAME: 'Maya Chen', GIT_COMMITTER_EMAIL: 'maya@example.com' };
  const git = (dir, ...args) => execFileSync('git', ['-C', path.join(sites, dir), ...args], { env, stdio: 'pipe' });
  for (const dir of ['storefront', 'api', 'journal', 'dashboard']) {
    git(dir, 'init', '-q', '-b', 'main');
    git(dir, 'remote', 'add', 'origin', `git@github.com:acme/${dir}.git`);
  }
  const commits = [['Set up Laravel 12', '2026-10-02T10:00:00'], ['Product catalogue and search', '2026-10-09T15:20:00'], ['Cart and checkout pages', '2026-10-21T11:45:00']];
  for (const dir of ['storefront', 'api', 'journal', 'dashboard']) {
    for (const [msg, date] of dir === 'storefront' ? commits : [['First version', '2026-10-01T09:00:00']]) {
      put(path.join(dir, 'CHANGES.md'), msg + '\n');
      git(dir, 'add', '-A');
      execFileSync('git', ['-C', path.join(sites, dir), 'commit', '-q', '-m', msg], { env: { ...env, GIT_AUTHOR_DATE: date, GIT_COMMITTER_DATE: date }, stdio: 'pipe' });
    }
  }
  git('storefront', 'checkout', '-q', '-b', 'feature/payments');
  put('storefront/app/Http/Controllers/PaymentController.php', '<?php\n\nnamespace App\\Http\\Controllers;\n\nclass PaymentController {}\n');
  git('storefront', 'add', '-A');
  execFileSync('git', ['-C', path.join(sites, 'storefront'), 'commit', '-q', '-m', 'Stripe payment intents'], { env: { ...env, GIT_AUTHOR_DATE: '2026-11-12T16:30:00', GIT_COMMITTER_DATE: '2026-11-12T16:30:00' }, stdio: 'pipe' });
  put('storefront/app/Http/Controllers/CheckoutController.php', '<?php\n\nnamespace App\\Http\\Controllers;\n\nclass CheckoutController\n{\n    // pay with the saved card\n}\n');
  put('storefront/resources/views/checkout.blade.php', '<form></form>\n');
  put('storefront/routes/web.php', '<?php\n');
  // the demo shop database
  const rows = ['Linen Overshirt', 'Merino Crew Sweater', 'Canvas Tote', 'Selvedge Denim', 'Leather Card Wallet', 'Wool Beanie', 'Oxford Shirt', 'Chore Jacket', 'Cotton Tee 3-Pack', 'Suede Desert Boots', 'Weekender Bag', 'Cashmere Scarf'];
  const prices = [89, 129, 39, 149, 59, 29, 79, 189, 49, 169, 219, 99], stock = [24, 12, 80, 9, 41, 63, 30, 7, 120, 15, 5, 18];
  const sql = `CREATE TABLE products (id INT PRIMARY KEY AUTO_INCREMENT, name VARCHAR(80) NOT NULL, sku VARCHAR(20) NOT NULL, price DECIMAL(8,2) NOT NULL, stock INT NOT NULL, created_at DATETIME NOT NULL);
INSERT INTO products (name, sku, price, stock, created_at) VALUES ${rows.map((n, i) => `('${n}', 'LS-${1001 + i}', ${prices[i]}.00, ${stock[i]}, '2026-10-${String(2 + i * 2 > 28 ? 28 : 2 + i * 2).padStart(2, '0')} ${String(8 + (i % 9)).padStart(2, '0')}:${String((i * 17) % 60).padStart(2, '0')}:00')`).join(',\n')};
CREATE TABLE customers (id INT PRIMARY KEY AUTO_INCREMENT, name VARCHAR(80), email VARCHAR(120));
INSERT INTO customers (name, email) VALUES ('Maya Chen', 'maya@example.com'), ('Leo Martin', 'leo@example.com'), ('Ava Patel', 'ava@example.com');
CREATE TABLE orders (id INT PRIMARY KEY AUTO_INCREMENT, customer_id INT, total DECIMAL(8,2), placed_at DATETIME);
INSERT INTO orders (customer_id, total, placed_at) VALUES (1, 218.00, '2026-11-02 10:12:00'), (2, 59.00, '2026-11-05 18:40:00'), (3, 338.00, '2026-11-11 09:05:00');
`;
  const file = path.join(home, 'storefront-demo.sql');
  fs.writeFileSync(file, sql);
  return file;
}

test.describe.configure({ mode: 'serial' });

test('set up the demo workspace', async ({ page }) => {
  const file = demoWorkspace();
  await page.goto('/');
  for (const f of ['api', 'journal', 'landing', 'storefront']) await call(page, 'sites.update', { folder: f, enabled: true, php: '8.5' });
  await call(page, 'db.create', { name: 'storefront' });
  await call(page, 'db.import', { name: 'storefront', file });
  await call(page, 'sites.update', { folder: 'storefront', database: 'storefront' });
  // the other projects get a database named after them too
  for (const f of ['api', 'journal']) { await call(page, 'db.create', { name: f }); await call(page, 'sites.update', { folder: f, database: f }); }
  // two worktrees on the shop each with a commit
  const env = { ...process.env, ...gitIso(), GIT_AUTHOR_NAME: 'Maya Chen', GIT_AUTHOR_EMAIL: 'maya@example.com', GIT_COMMITTER_NAME: 'Maya Chen', GIT_COMMITTER_EMAIL: 'maya@example.com' };
  for (const branch of ['feature/search', 'hotfix/cart-total']) await call(page, 'worktree.add', { folder: 'storefront', branch, base: 'main', install: false });
  for (const w of await call(page, 'worktree.status', { folder: 'storefront' })) {
    const hot = w.branch.startsWith('hotfix');
    fs.writeFileSync(path.join(w.path, hot ? 'CartTotal.php' : 'SearchController.php'), '<?php\n');
    execFileSync('git', ['-C', w.path, 'add', '-A'], { env });
    execFileSync('git', ['-C', w.path, 'commit', '-q', '-m', hot ? 'Fix cart total rounding' : 'Search suggestions'], { env: { ...env, GIT_AUTHOR_DATE: '2026-11-18T10:00:00', GIT_COMMITTER_DATE: '2026-11-18T10:00:00' } });
  }
});

// The list with the shop open on the right: ring status, one facts line, the branch pill, and the pane
test('projects (dark and light)', async ({ page }) => {
  await stubApps(page);
  await page.goto('/#projects/storefront'); await page.reload();
  await expect(page.locator('.row[data-row="storefront"]')).toBeVisible();
  await expect(page.locator('#detail')).toContainText('storefront');
  await expect(page.locator('#detail .place[data-push="git"] .place-s')).toContainText('change');
  await page.waitForTimeout(1200);
  await shot(page, 'projects.jpg'); // and projects-light.jpg
});

// One thing to fix: composer.json asks for a newer PHP than the project runs
test('project page', async ({ page }) => {
  await stubApps(page);
  const composer = path.join(state().home, 'sites', 'storefront', 'composer.json'), orig = fs.readFileSync(composer, 'utf8');
  fs.writeFileSync(composer, orig.replace('^8.3', '8.3.*'));
  await page.goto('/#projects/storefront'); await page.reload();
  await expect(page.locator('#detail .attn')).toContainText('composer.json needs PHP');
  await expect(page.locator('#detail .attn [data-phpswitch]')).toContainText('Switch to PHP');
  await page.waitForTimeout(1200);
  await shot(page, 'project-page.jpg');
  fs.writeFileSync(composer, orig);
});

// Two worktrees under the shop: the list row opened, and the branch menu in the pane header
test('worktrees', async ({ page }) => {
  await stubApps(page);
  await page.goto('/#projects/storefront'); await page.reload();
  const pill = page.locator('.row[data-row="storefront"] .wtpill');
  await expect(pill).toContainText('+2');
  await pill.click();
  await expect(page.locator('#view .row.wt')).toHaveCount(2);
  await page.locator('#detail .ihead .gl-b').click();
  await expect(page.locator('#menu [data-proj]')).toHaveCount(3);
  await expect(page.locator('#menu [data-gm="newwt"]')).toBeVisible();
  await page.waitForTimeout(800);
  await shot(page, 'worktrees.jpg');
  await page.keyboard.press('Escape');
});

test('choose your editor', async ({ page }) => {
  await stubApps(page, {});
  await page.goto('/#projects/storefront'); await page.reload();
  // the Open split button: its menu lists the editor
  await expect(page.locator('#detail .place[data-push="git"] .place-s')).toContainText('change');
  await page.waitForTimeout(1200);
  await page.locator('#detail [data-openmore]').click();
  await page.locator('#menu [data-openwith="editor"]').click();
  await expect(page.locator('#keysDialog')).toContainText('Which code editor');
  await page.waitForTimeout(400);
  await shot(page, 'editor-chooser.jpg');
});

test('setup card', async ({ page }) => {
  const items = [
    { id: 'domains', title: '.test domains and HTTPS', why: '.test addresses don’t open yet; browsers would warn “Your connection is not private”', kind: 'system', required: true, password: true, steps: ['send .test addresses to LocalSites, then trust the LocalSites certificate (it can only be used for .test addresses)'] },
    { id: 'php@7.4', title: 'PHP 7.4', why: 'intl can’t load (icu4c@77 is missing) · 3 projects use it', kind: 'repair', required: true, password: false, steps: ['brew trust shivammathur/php', 'brew reinstall shivammathur/php/php@7.4'] },
    { id: 'php@8.2', title: 'PHP 8.2', why: 'not installed · 1 project uses it', kind: 'install', required: true, password: false, steps: ['brew install shivammathur/php/php@8.2'] }];
  await stubApps(page);
  await page.route('**/__call/setup.status', r => r.fulfill({ contentType: 'application/json', body: JSON.stringify({ homebrew: true, items, running: false, log: '' }) }));
  await page.goto('/#overview'); await page.reload();
  await expect(page.locator('.ov-sec.setup')).toContainText('Fix everything');
  await page.waitForTimeout(600);
  await shot(page, 'setup.jpg');
});

test('data browser', async ({ page }) => {
  await stubApps(page);
  await page.goto('/#data'); await page.reload();
  await expect(page.locator('#dSchema')).toBeVisible();
  await page.locator('#dSchema').selectOption('storefront');
  await page.locator('.tlist [data-dtable="products"]').click();
  await expect(page.locator('#view')).toContainText('Linen Overshirt');
  await page.waitForTimeout(500);
  await shot(page, 'data-browser.jpg');
});

test('git', async ({ page }) => {
  await stubApps(page);
  await page.goto('/#projects/storefront'); await page.reload();
  await expect(page.locator('#detail .place[data-push="git"] .place-s')).toContainText('3 changes');
  await page.locator('#detail .place[data-push="git"]').click();
  await expect(page.locator('#detail')).toContainText('Stripe payment intents');
  await page.waitForTimeout(800);
  await page.evaluate(() => { document.querySelectorAll('#detail details.gdir').forEach(d => { d.open = false; }); const db = document.querySelector('#detail .db'); if (db) db.scrollTop = 0; }); // from the top: nothing cut off
  await page.waitForTimeout(400);
  await shot(page, 'git.jpg');
});

test('palette, services and agents', async ({ page }) => {
  await stubApps(page);
  await page.goto('/#projects'); await page.reload();
  await expect(page.locator('.row[data-row="storefront"]')).toBeVisible();
  await page.keyboard.press('Meta+k');
  await page.locator('#pInput').fill('storefront'); // a project's name lists its actions right there
  await expect(page.locator('#pList')).toContainText('storefront');
  await page.waitForTimeout(500);
  await shot(page, 'palette.jpg');
  for (let i = 0; i < 3; i++) await page.keyboard.press('Escape'); // one level back, then closed
  await expect(page.locator('#overlay.open')).toHaveCount(0);
  await page.goto('/#services');
  const addons = page.locator('.c-section', { hasText: 'Add-ons' });
  await addons.waitFor();
  await addons.evaluate(el => el.scrollIntoView({ block: 'start' }));
  await page.waitForTimeout(800);
  await shot(page, 'services.jpg');
  await page.goto('/#settings');
  await page.locator('[data-setsec="agents"]').click();
  await expect(page.locator('#view')).toContainText('Claude Desktop');
  await page.waitForTimeout(500);
  await shot(page, 'agents.jpg');
});

// Settings → Advanced → Terminal, set up (the answer depends on this computer's shell, so it is fixed)
test('terminal', async ({ page }) => {
  await stubApps(page);
  await page.route('**/__call/terminal.status', json({ installed: ['php', 'composer', 'localsites'], on_path: true, dir: '~/Library/Application Support/LocalSites/bin', path_line: 'export PATH="$HOME/Library/Application Support/LocalSites/bin:$PATH"' }));
  await page.goto('/#settings'); await page.reload();
  await page.locator('[data-setsec="advanced"]').click();
  await expect(page.locator('#view')).toContainText('follow each project’s PHP version');
  await page.locator('#view .setting', { hasText: 'Terminal' }).first().scrollIntoViewIfNeeded();
  await page.waitForTimeout(600);
  await shot(page, 'terminal.jpg');
});

// The New project wizard on its last step: a clone of a local repository, every step done
test('new project', async ({ page }) => {
  await stubApps(page);
  const { home } = state(), sites = path.join(home, 'sites');
  const env = { ...process.env, ...gitIso(), GIT_AUTHOR_NAME: 'Maya Chen', GIT_AUTHOR_EMAIL: 'maya@example.com', GIT_COMMITTER_NAME: 'Maya Chen', GIT_COMMITTER_EMAIL: 'maya@example.com' };
  const bare = path.join(home, 'acme', 'marketing-site.git'), work = path.join(home, 'marketing-work');
  fs.mkdirSync(work, { recursive: true }); fs.mkdirSync(path.dirname(bare), { recursive: true });
  const git = (cwd, ...a) => execFileSync('git', a, { cwd, env, stdio: 'ignore' });
  git(work, 'init', '-q', '-b', 'main');
  fs.writeFileSync(path.join(work, 'index.php'), '<?php echo "Marketing site";');
  git(work, 'add', '-A'); git(work, 'commit', '-qm', 'Launch page');
  git(home, 'init', '-q', '--bare', '-b', 'main', bare); git(work, 'push', '-q', bare, 'main');
  // The clone and the dialog are real; the sandbox repo is a plain PHP page, so its steps would mostly read
  // "nothing to do". Show the steps of a Laravel project from Git, as a real run gives them (the Laravel e2e
  // test, LOCALSITES_NET_TESTS=1, runs exactly these).
  const LARAVEL = [['clone', 'Download the code', 'Cloned acme/shop, branch main'], ['deps', 'Install dependencies', 'composer install: 112 packages'],
    ['db', 'Create the database', 'shop, with its own login'], ['env', 'Fill in .env', 'From .env.example: database, mail, APP_URL'],
    ['key', 'Generate the app key', 'APP_KEY is set'], ['migrate', 'Set up the database tables', '14 migrations ran'],
    ['save', 'Save the site settings', 'Saved shop.test, PHP 8.4, web root public'], ['start', 'Switch the site on', 'Running at https://shop.test']];
  await page.route('**/__call/projects.new_status', async (r) => {
    const res = await r.fetch(), job = await res.json();
    if (job.state !== 'done') return r.fulfill({ response: res });
    await r.fulfill({ contentType: 'application/json', body: JSON.stringify({ ...job, url: 'https://shop.test', steps: LARAVEL.map(([id, label, detail]) => ({ id, label, state: 'done', detail })) }) });
  });
  await page.goto('/#projects'); await page.reload();
  await page.locator('.switcher [data-cmd="newproject"]').click();
  const dlg = page.locator('#keysDialog');
  await expect(dlg).toContainText('What are you starting from?');
  await dlg.locator('[data-npchoice="git"]').click();
  await dlg.locator('#npUrl').fill(bare);
  await expect(dlg.locator('#npProbe')).toContainText('Found:', { timeout: 20000 });
  await dlg.locator('#npName').fill('shop');
  await dlg.locator('#npGo').click();
  await expect(dlg).toContainText('shop is ready', { timeout: 50000 });
  await expect(dlg.locator('.wt-steps li.done').first()).toBeVisible();
  await page.waitForTimeout(800);
  await shot(page, 'new-project.jpg');
  await dlg.locator('[data-dlg="cancel"], [data-np="close"], [data-np="show"]').first().click().catch(() => {});
  await page.keyboard.press('Escape');
  await call(page, 'sites.update', { folder: 'shop', enabled: false });
  for (const d of [bare, work, path.join(sites, 'shop')]) fs.rmSync(d, { recursive: true, force: true });
});

// The link preview for social sites (docs/brand/social-preview.png, 1280×640): the app icon, what LocalSites is
// in one line, and a large flat crop of the projects screenshot taken above (the list and the open project
// pane, without the sidebar), running off the bottom edge so the text in it stays big enough to read.
test('social preview', async ({ browser }) => {
  const { root } = state();
  // embedded: a page built from a string can't load local files
  const file = (rel) => `data:${rel.endsWith('.png') ? 'image/png' : rel.endsWith('.jpg') ? 'image/jpeg' : 'font/woff2'};base64,` + fs.readFileSync(path.join(root, rel)).toString('base64');
  const ctx = await browser.newContext({ viewport: { width: 1280, height: 640 }, deviceScaleFactor: 1 });
  const page = await ctx.newPage();
  const scale = 0.7, cropX = 388, cropY = 70, cropW = 1600; // from the 2000×1264 screenshot
  await page.setContent(`<!doctype html><html><head><style>
    @font-face { font-family: Inter; src: url('${file('desktop/frontend/dist/fonts/inter-latin.woff2')}') format('woff2'); font-weight: 100 900; }
    html, body { margin: 0; width: 1280px; height: 640px; overflow: hidden; background: #08090a; color: #f7f8f8; font-family: Inter, -apple-system, sans-serif; }
    body::before { content: ''; position: absolute; inset: -260px 0 auto 0; height: 560px; background: radial-gradient(50% 60% at 50% 45%, rgba(120,120,255,.18), transparent 70%); }
    .brand { position: absolute; left: 80px; top: 44px; z-index: 2; display: flex; align-items: center; gap: 12px; font-size: 24px; font-weight: 600; letter-spacing: -.3px; }
    .brand img { width: 40px; height: 40px; border-radius: 10px; }
    h1 { position: absolute; left: 80px; top: 100px; margin: 0; font-size: 52px; line-height: 1.08; font-weight: 600; letter-spacing: -2px; white-space: nowrap;
      background: linear-gradient(180deg, #ffffff 30%, rgba(255,255,255,.62)); -webkit-background-clip: text; background-clip: text; color: transparent; }
    .meta { position: absolute; right: 80px; top: 54px; font-size: 18px; color: #8a8f98; z-index: 2; }
    .shot { position: absolute; left: ${(1280 - cropW * scale) / 2}px; top: 192px; width: ${cropW * scale}px; height: 520px; border-radius: 14px 14px 0 0; border: 1px solid rgba(255,255,255,.12); border-bottom: 0; box-sizing: border-box;
      background: url('${file('docs/screenshots/projects.jpg')}') -${cropX * scale}px -${cropY * scale}px / ${2000 * scale}px ${1264 * scale}px no-repeat;
      box-shadow: 0 0 0 1px rgba(255,255,255,.04), 0 30px 100px rgba(0,0,0,.7), 0 0 120px rgba(120,120,255,.14); }
    .fade { position: absolute; inset: auto 0 0 0; height: 90px; background: linear-gradient(transparent, #08090a 95%); }
  </style></head><body>
    <div class="brand"><img src="${file('docs/brand/app-icon-1024.png')}">LocalSites</div>
    <div class="meta">Free and open source · macOS and Linux</div>
    <h1>Local web development, without the fiddling</h1>
    <div class="shot"></div>
    <div class="fade"></div>
  </body></html>`, { waitUntil: 'load' });
  await page.evaluate(() => document.fonts.ready);
  await page.screenshot({ path: path.join(root, 'docs', 'brand', 'social-preview.png') });
  await ctx.close();
});
