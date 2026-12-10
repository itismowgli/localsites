// UI end-to-end tests: the real desktop UI against a real, isolated LocalSites service.
// WebKit = the macOS app's engine; Chromium = Windows (WebView2) and close to Linux.
const { defineConfig } = require('@playwright/test');
const fs = require('fs'), os = require('os'), path = require('path');
// Auth and state files live in a private folder of this run (mkdtemp makes it 0700), so concurrent runs
// don't share them and other users can't read the login cookie.
process.env.LS_RUN ||= fs.mkdtempSync(path.join(os.tmpdir(), 'lsrun'));
module.exports = defineConfig({
  testDir: '.',
  testIgnore: 'screenshots.spec.js', // run with -c screenshots.config.js
  timeout: 60_000,
  workers: 1, // one shared sandbox service
  retries: 0,
  globalSetup: require.resolve('./sandbox-setup.js'),
  globalTeardown: require.resolve('./sandbox-teardown.js'),
  use: { baseURL: process.env.LS_UI_URL, storageState: path.join(process.env.LS_RUN, 'lsui-auth.json'), viewport: { width: 1360, height: 860 }, trace: 'retain-on-failure', screenshot: 'only-on-failure' },
  projects: [
    { name: 'webkit', use: { browserName: 'webkit' } },
    { name: 'chromium', use: { browserName: 'chromium' } },
  ],
});
