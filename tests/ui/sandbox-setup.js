// Starts an isolated LocalSites: temp data dir, file secrets, built-in front door on random
// ports (never Valet), fixture projects. Then serves the desktop UI over HTTP for the browser.
const { spawn, execFileSync } = require('child_process');
const httpMod = require('http');
const fs = require('fs'), os = require('os'), path = require('path'), net = require('net');

const root = path.resolve(__dirname, '..', '..');
const freePort = () => new Promise(res => { const s = net.createServer(); s.listen(0, '127.0.0.1', () => { const p = s.address().port; s.close(() => res(p)); }); });

// macOS allows 65536 graphics buffers for the whole Mac. The test WebKit has used them all up (seen with the
// display off), which ends the person's login session. So: keep the display on, and stop the run long before that.
function guardMac(max = Number(process.env.LS_MAX_BUFFERS || 8000)) {
  if (process.platform !== 'darwin') return;
  spawn('caffeinate', ['-d', '-w', String(process.pid)], { stdio: 'ignore' }).unref();
  const count = () => Number(/IOSurface = (\d+)/.exec(execFileSync('ioclasscount', ['IOSurface'], { encoding: 'utf8' }))?.[1]);
  const before = count();
  if (!Number.isFinite(before)) throw new Error("can't read how many graphics buffers the Mac uses, so the run could harm it");
  const timer = setInterval(() => {
    const now = count();
    if (now - before <= max) return;
    clearInterval(timer);
    console.error(`\nSTOPPED: the tests took ${now - before} graphics buffers (${max} allowed); more would crash the Mac's screen\n`);
    const ps = execFileSync('ps', ['-axo', 'pid=,ppid=,command='], { encoding: 'utf8' }).split('\n').map(l => /^\s*(\d+)\s+(\d+)\s+(.*)$/.exec(l)).filter(Boolean);
    const mine = new Set([String(process.pid)]);
    for (let n = 0; n !== mine.size;) { n = mine.size; for (const [, pid, ppid] of ps) if (mine.has(ppid)) mine.add(pid); }
    for (const [, pid, , cmd] of ps) if (mine.has(pid) && cmd.includes('ms-playwright')) { try { process.kill(Number(pid), 'SIGKILL'); } catch (_) { /* gone */ } }
    process.kill(process.pid, 'SIGINT'); // Playwright then stops the sandbox as usual
  }, 500);
  timer.unref();
}

// A failed setup must not leave the sandbox home or the detached devui behind.
module.exports = async () => {
  guardMac();
  const home = fs.mkdtempSync(path.join(os.tmpdir(), 'lsui'));
  let devui;
  try {
    await setup(home, d => { devui = d; });
  } catch (e) {
    // the service runs in its own session (detached), so killing devui's group doesn't stop it: ask it to quit
    const sock = path.join(home, 'run', 'api.sock');
    await require('./sandbox-teardown').quit(home);
    for (let i = 0; i < 150 && fs.existsSync(sock); i++) await new Promise(r => setTimeout(r, 100));
    if (devui?.pid) { try { process.kill(-devui.pid); } catch (_) { /* gone */ } }
    if (!fs.existsSync(sock)) fs.rmSync(home, { recursive: true, force: true }); // never orphan a running service
    throw e;
  }
};

async function setup(home, started) {
  const sites = path.join(home, 'sites');
  // The developer's own git settings (signing, hooks, templates) must not reach the app's git calls
  const gitconfig = path.join(home, 'gitconfig');
  fs.writeFileSync(gitconfig, '[user]\n\tname = LocalSites Test\n\temail = test@example.com\n[commit]\n\tgpgsign = false\n');
  const fixture = (rel, content) => { const f = path.join(sites, rel); fs.mkdirSync(path.dirname(f), { recursive: true }); fs.writeFileSync(f, content); };
  fixture('hello/index.php', '<?php echo "php=" . PHP_MAJOR_VERSION . "." . PHP_MINOR_VERSION;');
  fixture('pubapp/public/index.php', '<?php echo "public-ok";');
  fixture('blog/index.html', '<h1>blog</h1>');

  const [apache, mysql, http, https, dns, ui] = await Promise.all([freePort(), freePort(), freePort(), freePort(), freePort(), freePort()]);
  const cfgDir = path.join(home, 'config');
  fs.mkdirSync(cfgDir, { recursive: true });
  fs.writeFileSync(path.join(cfgDir, 'localsites.json'), JSON.stringify({
    version: 1, sites: {},
    settings: { sites_root: sites, front_door: 'builtin', tld: 'test', apache_port: apache, mysql_port: mysql, http_port: http, https_port: https, dns_port: dns },
  }, null, 2));

  execFileSync('go', ['build', '-o', path.join(root, 'bin', 'localsites'), './cmd/localsites'], { cwd: root, stdio: 'inherit' });
  execFileSync('go', ['build', '-o', path.join(root, 'bin', 'devui'), './cmd/devui'], { cwd: root, stdio: 'inherit' });

  // A local, empty release list: Settings → Updates says "up to date" without contacting GitHub
  const feed = httpMod.createServer((req, res) => { res.setHeader('Content-Type', 'application/json'); res.end('[]'); });
  await new Promise(r => feed.listen(0, '127.0.0.1', r));
  feed.unref();
  // A stand-in for Sentry: counts the reports it gets and keeps the last one (to check what was sent)
  let received = 0, last = '';
  const sentry = httpMod.createServer((req, res) => {
    if (req.url === '/__received') { res.setHeader('Content-Type', 'application/json'); return res.end(JSON.stringify({ received, last })); }
    let body = ''; req.on('data', d => { body += d; }); req.on('end', () => { received++; last = body; res.end('{"id":"ok"}'); });
  });
  await new Promise(r => sentry.listen(0, '127.0.0.1', r));
  sentry.unref();
  process.env.LS_SENTRY = `http://127.0.0.1:${sentry.address().port}`;
  const token = require('crypto').randomBytes(24).toString('hex'); // devui answers only this browser cookie
  const env = { ...process.env, LOCALSITES_REPORT_DSN: `http://testkey@127.0.0.1:${sentry.address().port}/1`, LOCALSITES_UPDATE_FEED: `http://127.0.0.1:${feed.address().port}/releases`, LOCALSITES_HOME: home, GIT_CONFIG_GLOBAL: gitconfig, GIT_CONFIG_NOSYSTEM: '1', LOCALSITES_SECRETS: 'file', LOCALSITES_NO_BREW: '1', LOCALSITES_TRASH_DIR: path.join(home, 'trash'), LOCALSITES_DEVUI_ADDR: `127.0.0.1:${ui}`, LOCALSITES_DEVUI_TOKEN: token,
    LOCALSITES_LAUNCHAGENTS_DIR: path.join(home, 'launchagents'),
    LOCALSITES_DEVUI_DIR: path.join(root, 'desktop', 'frontend', 'dist') };
  // Programs that aren't the app wait for the person at the gate: the sandbox allows the two it uses (devui, and node for the teardown)
  const allow = (p) => { const rp = fs.realpathSync(p); return { id: 'path:' + rp, name: path.basename(rp), path: rp, verified: false, allowed: true, secrets: true, added: new Date().toISOString(), last_used: new Date().toISOString() }; };
  fs.writeFileSync(path.join(home, 'connectors.json'), JSON.stringify([allow(path.join(root, 'bin', 'devui')), allow(process.execPath)]), { mode: 0o600 });
  const devui = spawn(path.join(root, 'bin', 'devui'), [path.join(root, 'bin', 'localsites')], { env, stdio: ['ignore', 'pipe', 'pipe'], detached: true });
  started(devui);
  devui.stderr.on('data', d => process.env.LS_DEBUG && process.stderr.write(d));

  const url = `http://127.0.0.1:${ui}`;
  let ready = false;
  for (let i = 0; i < 300 && !ready; i++) {
    try { ready = (await fetch(url + '/__call/status', { method: 'POST', body: '{}', headers: { Cookie: 'lsdevui=' + token }, signal: AbortSignal.timeout(2000) })).ok; } catch (_) { /* not up yet */ }
    if (!ready) await new Promise(r => setTimeout(r, 200));
  }
  if (!ready) throw new Error('devui never became ready (run with LS_DEBUG=1 to see its output)');
  process.env.LS_UI_URL = url;
  fs.writeFileSync(path.join(process.env.LS_RUN, 'lsui-auth.json'), JSON.stringify({ cookies: [{ name: 'lsdevui', value: token, domain: '127.0.0.1', path: '/', expires: -1, httpOnly: true, secure: false, sameSite: 'Strict' }], origins: [] }));
  process.env.LS_HOME = home;
  process.env.LS_HTTPS_PORT = String(https);
  fs.writeFileSync(path.join(process.env.LS_RUN, 'lsui-state.json'), JSON.stringify({ home, devuiPid: devui.pid, root }));
  devui.unref();
}
