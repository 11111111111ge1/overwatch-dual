import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import vm from 'node:vm';
import { execFileSync, spawn } from 'node:child_process';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(__dirname, '..');

const appJsPath = path.join(repoRoot, 'frontend', 'dist', 'app.js');
const indexHtmlPath = path.join(repoRoot, 'frontend', 'dist', 'index.html');
const devMockPath = path.join(repoRoot, 'frontend', 'dev-mock.js');
const previewServerPath = path.join(repoRoot, 'frontend', 'preview-server.mjs');
const appGoPath = path.join(repoRoot, 'app.go');

const appJs = fs.readFileSync(appJsPath, 'utf8');
const indexHtml = fs.readFileSync(indexHtmlPath, 'utf8');
const devMockJs = fs.readFileSync(devMockPath, 'utf8');
const appGo = fs.readFileSync(appGoPath, 'utf8');
const mainGo = fs.readFileSync(path.join(repoRoot, 'main.go'), 'utf8');

test('Frontend JS files pass Node syntax check', () => {
  for (const file of [appJsPath, devMockPath, previewServerPath]) {
    execFileSync(process.execPath, ['--check', file], { stdio: 'pipe' });
  }
});

test('Every static getElementById in app.js exists in index.html', () => {
  const htmlIds = new Set();
  for (const m of indexHtml.matchAll(/\bid="([^"]+)"/g)) {
    htmlIds.add(m[1]);
  }
  // Also collect IDs dynamically injected via innerHTML/id= in app.js
  for (const m of appJs.matchAll(/\bid="([^"$]+)"/g)) {
    htmlIds.add(m[1]);
  }

  const missing = new Set();
  for (const m of appJs.matchAll(/document\.getElementById\(\s*["']([^"']+)["']\s*\)/g)) {
    const id = m[1];
    if (!htmlIds.has(id)) {
      missing.add(id);
    }
  }
  assert.deepEqual(
    [...missing].sort(),
    [],
    `app.js references DOM IDs missing from index.html: ${[...missing].join(', ')}`
  );
});

test('Every Wails App binding called in app.js exists in app.go/main.go and dev-mock.js', () => {
  // Exported methods on *App in app.go: func (a *App) MethodName(
  const goMethods = new Set();
  for (const m of (appGo + '\n' + mainGo).matchAll(/^func\s*\(\s*\w+\s+\*App\s*\)\s+([A-Z][A-Za-z0-9_]*)\s*\(/gm)) {
    goMethods.add(m[1]);
  }
  assert.ok(goMethods.size > 20, `expected >20 exported App methods in app.go, found ${goMethods.size}`);

  // Methods invoked via App().MethodName(...) or window.go.main.App.MethodName(...)
  const calledMethods = new Set();
  for (const m of appJs.matchAll(/\bApp\(\)\.([A-Z][A-Za-z0-9_]*)\s*\(/g)) {
    calledMethods.add(m[1]);
  }
  for (const m of appJs.matchAll(/window\.go\.main\.App\.([A-Z][A-Za-z0-9_]*)\s*\(/g)) {
    calledMethods.add(m[1]);
  }
  assert.ok(calledMethods.size > 15, `expected >15 App method calls in app.js, found ${calledMethods.size}`);

  const missingInGo = [...calledMethods].filter((name) => !goMethods.has(name)).sort();
  assert.deepEqual(
    missingInGo,
    [],
    `app.js calls App methods not exported in app.go: ${missingInGo.join(', ')}`
  );

  // Verify dev-mock.js implements stubs for all methods called by app.js
  const missingInMock = [...calledMethods]
    .filter((name) => !new RegExp(`\\b${name}\\s*\\(`).test(devMockJs) && !new RegExp(`\\b${name}\\s*:`).test(devMockJs))
    .sort();
  assert.deepEqual(
    missingInMock,
    [],
    `dev-mock.js is missing mock stubs for App methods called by app.js: ${missingInMock.join(', ')}`
  );
});

test('Wails events emitted in app.go are handled consistently', () => {
  const emittedEvents = new Set();
  for (const m of appGo.matchAll(/eventsEmitFn\([^,]+,\s*"(app:[^"]+)"/g)) {
    emittedEvents.add(m[1]);
  }
  assert.ok(emittedEvents.size >= 4, `expected >=4 app:* events in app.go, got ${[...emittedEvents].join(', ')}`);

  const missingListeners = [...emittedEvents].filter((ev) => !appJs.includes(`"${ev}"`) && !appJs.includes(`'${ev}'`));
  assert.deepEqual(
    missingListeners,
    [],
    `app.go emits events with no listener in app.js: ${missingListeners.join(', ')}`
  );
});

test('index.html has no duplicate element IDs', () => {
  const counts = new Map();
  for (const m of indexHtml.matchAll(/\bid="([^"]+)"/g)) {
    const id = m[1];
    counts.set(id, (counts.get(id) || 0) + 1);
  }
  const dups = [...counts.entries()].filter(([, c]) => c > 1).map(([id]) => id).sort();
  assert.deepEqual(dups, [], `Duplicate IDs in index.html: ${dups.join(', ')}`);
});

test('dev-mock.js executes cleanly and serves core UI workflow methods', async () => {
  const listeners = new Map();
  const storage = new Map();
  const fakeWindow = {
    location: { search: '', href: 'http://127.0.0.1:4173/' },
    localStorage: {
      getItem: (k) => (storage.has(k) ? storage.get(k) : null),
      setItem: (k, v) => storage.set(k, String(v)),
      removeItem: (k) => storage.delete(k),
    },
    addEventListener: () => {},
    dispatchEvent: () => {},
  };
  fakeWindow.window = fakeWindow;
  fakeWindow.globalThis = fakeWindow;

  const sandbox = {
    window: fakeWindow,
    globalThis: fakeWindow,
    document: {
      readyState: 'complete',
      addEventListener: () => {},
      createElement: () => ({ style: {}, classList: { add() {}, remove() {}, toggle() {} }, appendChild() {}, addEventListener() {} }),
      getElementById: () => null,
      body: { appendChild() {} },
    },
    URLSearchParams,
    console,
    setTimeout,
    clearTimeout,
    setInterval,
    clearInterval,
    Promise,
  };

  vm.runInNewContext(devMockJs, sandbox, { filename: 'dev-mock.js' });

  const mockApp = fakeWindow.go?.main?.App;
  assert.ok(mockApp, 'dev-mock.js should attach window.go.main.App');
  assert.ok(fakeWindow.runtime?.EventsOn, 'dev-mock.js should attach window.runtime.EventsOn');

  fakeWindow.runtime.EventsOn('app:log', (ev) => listeners.set('lastLog', ev));

  const cfg = await mockApp.GetConfig();
  assert.ok(cfg && typeof cfg.runtimeDir === 'string', 'GetConfig should return config object');

  const st = await mockApp.GetStatus();
  assert.ok(st && Array.isArray(st.accounts), 'GetStatus should return accounts array');

  const ws = await mockApp.GetInstallWizardState();
  assert.ok(ws && Array.isArray(ws.stepsDone) && ws.stepsDone.length === 5, 'GetInstallWizardState should return 5 steps');

  const preview = await mockApp.GetUninstallPreview();
  assert.ok(preview && typeof preview.mountDir === 'string', 'GetUninstallPreview should return preview');

  const addRes = await mockApp.AddAccount('smoke@example.com', 'TW', '测试备注');
  assert.equal(addRes.success, true, 'AddAccount should succeed');

  const swRes = await mockApp.SwitchAccount('smoke@example.com', 'TW', true);
  assert.equal(swRes.success, true, 'SwitchAccount should succeed');
  assert.equal((await mockApp.GetConfig()).globalAccount, 'smoke@example.com');

  const rmRes = await mockApp.RemoveAccount('smoke@example.com', 'TW', false);
  assert.equal(rmRes.success, true, 'RemoveAccount should succeed');
  assert.notEqual((await mockApp.GetConfig()).globalAccount, 'smoke@example.com', 'RemoveAccount should fallback globalAccount');

  const updRes = await mockApp.CheckForUpdate();
  assert.equal(updRes.success, true, 'CheckForUpdate should succeed');

  const killRes = await mockApp.ForceKillGame();
  assert.equal(killRes.success, true, 'ForceKillGame should succeed');
});

test('UI preview-server.mjs serves index.html (with mock injection) and static assets', async () => {
  const port = 4300 + Math.floor(Math.random() * 500);
  const child = spawn(process.execPath, [previewServerPath, `--port=${port}`], {
    cwd: repoRoot,
    stdio: ['ignore', 'pipe', 'pipe'],
  });

  try {
    await new Promise((resolve, reject) => {
      const timer = setTimeout(() => reject(new Error('preview-server startup timeout')), 5000);
      child.stdout.on('data', (chunk) => {
        if (chunk.toString().includes(`http://127.0.0.1:${port}/`)) {
          clearTimeout(timer);
          resolve();
        }
      });
      child.on('exit', (code) => {
        clearTimeout(timer);
        reject(new Error(`preview-server exited early with code ${code}`));
      });
    });

    const base = `http://127.0.0.1:${port}`;
    const resIndex = await fetch(`${base}/`);
    assert.equal(resIndex.status, 200);
    const html = await resIndex.text();
    assert.ok(html.includes('/__dev_mock.js'), 'index.html should inject /__dev_mock.js');
    assert.ok(html.includes('./app.js'), 'index.html should include ./app.js');

    for (const asset of ['/__dev_mock.js', '/app.js', '/style.css']) {
      const r = await fetch(`${base}${asset}`);
      assert.equal(r.status, 200, `expected HTTP 200 for ${asset}`);
      const text = await r.text();
      assert.ok(text.length > 100, `expected non-empty body for ${asset}`);
    }

    // Path traversal guard should return 403 or 404
    const bad = await fetch(`${base}/../preview-server.mjs`);
    assert.ok(bad.status === 403 || bad.status === 404, `expected 403/404 for traversal, got ${bad.status}`);
  } finally {
    child.kill('SIGTERM');
  }
});

function createAppHarness({ config = {}, status = {}, api = {} } = {}) {
  const elements = new Map();
  const events = new Map();
  const calls = [];
  function makeElement(id = "") {
    const classes = new Set();
    const listeners = new Map();
    const selectors = new Map();
    return {
      id, children: [], dataset: {}, style: {}, checked: false, disabled: false,
      value: "", textContent: "", innerHTML: "", className: "",
      classList: {
        add: (...names) => names.forEach(name => classes.add(name)),
        remove: (...names) => names.forEach(name => classes.delete(name)),
        contains: name => classes.has(name),
        toggle(name, force) {
          const on = force === undefined ? !classes.has(name) : force;
          if (on) classes.add(name); else classes.delete(name);
          return on;
        },
      },
      appendChild(child) { this.children.push(child); return child; },
      addEventListener(name, cb) { listeners.set(name, cb); },
      querySelectorAll: () => [],
      querySelector(selector) {
        if (!selectors.has(selector)) selectors.set(selector, makeElement(selector));
        return selectors.get(selector);
      },
      hasAttribute: () => false,
      setAttribute() {}, focus() {}, select() {},
      fire(name = "click", event = {}) { return listeners.get(name)?.({ target: this, preventDefault() {}, ...event }); },
    };
  }
  function element(id) {
    if (!elements.has(id)) elements.set(id, makeElement(id));
    return elements.get(id);
  }
  const cfg = { runtimeDir: "C:\\Private\\Games", storageMode: "auto", autoCheckUpdate: false, autoDedupOnSeasonUpdate: false, ...config };
  const st = {
    configPath: "C:\\Private\\config.json", storageMode: "refs",
    vhdxExists: true, dualMigrated: true, activeMode: "CN",
    volume: { ready: true }, runningProcesses: [], accounts: [], snapshots: [],
    seasonDedup: { ready: true, needsDedup: false }, ...status,
  };
  const app = {
    GetConfig: async () => ({ ...cfg }),
    GetStatus: async () => { calls.push("status"); return { ...st }; },
    GetBuildInfo: async () => { calls.push("build"); return { version: "test" }; },
    GetStartupMode: async () => { calls.push("mode"); return { region: "CN", noLaunch: true }; },
    ConfirmUpdateReady: async () => { calls.push("ready"); },
    SwitchRegion: async () => { calls.push("switch"); return { success: true }; },
    DeduplicateSeasonFilesAuto: async () => { calls.push("auto"); return { success: true }; },
    DeduplicateSeasonFiles: async () => { calls.push("manual"); return { success: true }; },
    SaveAccountSnapshot: async () => { calls.push("snapshot"); return { success: true }; },
    UpdateAccountNote: async () => { calls.push("note"); return { success: true }; },
    ...api,
  };
  const window = {
    go: { main: { App: app } },
    runtime: { EventsOn: (name, cb) => events.set(name, cb) },
    addEventListener() {},
  };
  const sandbox = vm.createContext({
    window, document: {
      getElementById: element, createElement: () => makeElement(),
      querySelectorAll: selector => selector.includes("[data-busy-lock]") ? ["btn-dedup-deploy", "btn-dedup-banner", "btn-run-uninstall"].map(element) : [], querySelector: selector => element(selector),
    },
    console, setTimeout: () => 0, clearTimeout() {}, setInterval: () => 0, clearInterval() {},
    confirm: () => true,
  });
  vm.runInContext(appJs, sandbox, { filename: "app.js" });
  return { app, cfg, st, calls, elements, element, events, window, eval: code => vm.runInContext(code, sandbox) };
}

test("Startup acknowledges readiness only after successful status/build reads and before shortcut launch", async () => {
  const h = createAppHarness();
  await h.eval("init()");
  const startupOrder = h.calls.slice(0, 5);
  assert.deepEqual(startupOrder, ["status", "build", "mode", "ready", "switch"]);
  assert.equal(h.calls.filter(x => x === "ready").length, 1);
});

test("Failed status, build, or damaged configuration/account book never acknowledge update or launch", async () => {
  const options = [
    { api: { GetStatus: async () => { throw new Error("status failed"); } } },
    { api: { GetBuildInfo: async () => { throw new Error("build failed"); } } },
    { status: { configError: "invalid config", volume: undefined } },
    { status: { accountBookError: "invalid accounts" } },
  ];
  for (const option of options) {
    const h = createAppHarness(option);
    await h.eval("init()");
    assert.ok(!h.calls.includes("ready"), JSON.stringify(option));
    assert.ok(!h.calls.includes("switch"), JSON.stringify(option));
    assert.ok(!h.calls.includes("auto"));
    if (option.status || option.api.GetStatus) {
      assert.equal(h.element("safety-banner").classList.contains("hidden"), false);
      assert.equal(h.element("btn-switch-cn").disabled, true);
      assert.equal(h.element("btn-wiz-welcome-start").disabled, true);
      assert.equal(h.element("btn-dedup-deploy").disabled, true);
      const res = await h.eval("runOp(() => App().SwitchRegion('CN', true))");
      assert.equal(res.success, false);
      assert.ok(!h.calls.includes("switch"));
    }
  }
});

test("A failed update-ready acknowledgement prevents startup mutation", async () => {
  const h = createAppHarness({ api: { ConfirmUpdateReady: async () => { throw new Error("event failed"); } } });
  await h.eval("init()");
  assert.ok(!h.calls.includes("switch"));
  assert.ok(!h.calls.includes("auto"));
});

test("Both startup and wizard auto-dedup logic requires enabled setting, confirmed idle processes and automatic API", async () => {
  const status = { seasonDedup: { ready: true, needsDedup: true, cnSeason: "2.26" } };
  const config = { autoDedupOnSeasonUpdate: true };
  const invalid = [
    { config: { autoDedupOnSeasonUpdate: false }, status },
    { config, status: { ...status, runningProcesses: [{ name: "Agent.exe" }] } },
    { config, status: { ...status, runningProcesses: [{ name: "Battle.net.exe" }] } },
    { config, status: { ...status, runningProcesses: [{ name: "Overwatch.exe" }] } },
    { config, status: { ...status, processError: "unknown" } },
    { config, status: { ...status, runningProcesses: undefined } },
    { config, status: { ...status, storageMode: "diff" } },
    { config, status: { ...status, busy: true } },
    { config, status: { ...status, dualMigrated: false } },
    { config, status, api: { DeduplicateSeasonFilesAuto: undefined } },
  ];
  for (const options of invalid) {
    const h = createAppHarness(options);
    await h.eval("refreshAll()");
    assert.equal(await h.eval("maybeAutoDedup()"), false);
    assert.ok(!h.calls.includes("auto"));
    assert.ok(!h.calls.includes("manual"));
  }
  const h = createAppHarness({ config, status });
  await h.eval("refreshAll()");
  assert.equal(await h.eval("maybeAutoDedup()"), true);
  assert.equal(await h.eval("maybeAutoDedup()"), false);
  assert.equal(h.calls.filter(x => x === "auto").length, 1);
  assert.ok(!h.calls.includes("manual"));
});

test("Account snapshot buttons only update the selected current account/region", async () => {
  const h = createAppHarness({ status: {
    accounts: [
      { account: "notcurrent@example.com", region: "CN", gameVersion: "CN", isCurrent: false },
      { account: "current@example.com", region: "TW", gameVersion: "Global", isCurrent: true },
    ],
  } });
  await h.eval("refreshAll()");
  const rows = h.element("accounts-table").children;
  assert.match(rows[0].innerHTML, /data-requires-current="false" disabled/);
  assert.match(rows[1].innerHTML, /data-requires-current="true"/);
  await rows[0].querySelector("[data-act-snap]").fire();
  assert.ok(!h.calls.includes("snapshot"));
  rows[1].querySelector("[data-act-snap]").fire();
  assert.ok(h.calls.includes("snapshot"));
});

test("Login listener reports an account-book write error and never treats it as successful login", async () => {
  const h = createAppHarness();
  await h.eval("init()");
  await h.window.__onAddLoginWaitDone({ found: true, account: "bad@example.com", region: "CN", error: "write failed" });
  assert.match(h.element("add-wait-status").textContent, /write failed/);
  assert.equal(h.element("add-wait-status").classList.contains("hidden"), false);
  assert.ok(!h.calls.includes("note"));
});

test("Uninstall requires a fresh valid snapshot plan and transmits the exact preview fingerprint", async () => {
  const preview = {
    storageMode: "refs", mountDir: "C:\\Private\\Mount", snapshotRoot: "C:\\Private\\Snapshots",
    snapshotCount: 2, snapshotPlan: "plan-v1", executablePath: "C:\\Private\\Tool.exe",
  };
  let supplied;
  let invalid = false;
  const h = createAppHarness({ api: {
    GetUninstallPreview: async () => invalid ? { ...preview, snapshotPlan: "", snapshotWarning: "invalid" } : preview,
    RunUninstall: async opts => { supplied = opts; return { success: true, message: "done" }; },
  } });
  await h.eval("init()");
  await h.eval("refreshUninstallPreview()");
  assert.match(h.element("uninst-preview-grid").innerHTML, /Private\\Snapshots/);
  h.element("uninst-snapshots").checked = true;
  await h.element("uninst-snapshots").fire("change");
  assert.equal(h.element("btn-run-uninstall").disabled, false);
  await h.element("btn-run-uninstall").fire();
  assert.equal(supplied.removeSnapshots, true);
  assert.equal(supplied.snapshotPlan, "plan-v1");
  invalid = true;
  supplied = undefined;
  await h.eval("refreshUninstallPreview()");
  assert.equal(h.element("uninst-snapshots").checked, false);
  assert.equal(h.element("uninst-snapshots").disabled, true);
  h.element("uninst-snapshots").checked = true;
  await h.element("uninst-snapshots").fire("change");
  await h.element("btn-run-uninstall").fire();
  assert.equal(supplied, undefined);
});

test("Streamer mode hides notes, paths, uninstall details and raw errors", async () => {
  const h = createAppHarness({
    config: { streamerMode: true },
    status: { accounts: [{ account: "person@example.com", region: "CN", gameVersion: "CN", note: "private note", isCurrent: true }] },
  });
  await h.eval("refreshAll()");
  const row = h.element("accounts-table").children[0];
  assert.ok(!row.innerHTML.includes("private note"));
  assert.ok(!row.innerHTML.includes("person@example.com"));
  assert.equal(h.eval("maskPath('C:/Secret/Games')"), "[路径已隐藏]");
  assert.ok(!h.eval("displayMessage('err', 'secret raw error')").includes("secret raw error"));
  h.eval("renderUninstallResult({success:false, message:'raw result', removedItems:['secret path'], errors:['raw error']}, 'C:/Secret/Tool.exe')");
  const body = h.element("uninst-result-body").textContent;
  assert.ok(!body.includes("raw result") && !body.includes("raw error") && !body.includes("secret path"));
  assert.match(body, /卸载详情已隐藏/);
});

test("Fresh auto ReFS creation skips duplicate clone probe; explicitly selected or existing disks still probe", async () => {
  for (const [pref, existing, storage, expected] of [
    ["auto", false, "refs", 0],
    ["refs", false, "refs", 1],
    ["auto", true, "refs", 1],
    ["auto", false, "diff", 1],
  ]) {
    let probes = 0;
    let wizardReads = 0;
    const h = createAppHarness({
      config: { storageMode: pref }, status: { storageMode: storage },
      api: {
        GetInstallWizardState: async () => (++wizardReads === 1)
          ? { vhdxReady: false, preflight: { vhdxExists: existing } }
          : { dualMigrated: true },
        CreateVHDX: async () => ({ success: true }),
        MountVHDX: async () => ({ success: true }),
        TestBlockClone: async () => { probes++; return { success: true }; },
      },
    });
    await h.eval("refreshAll()");
    await h.eval("runWiz4Migration()");
    assert.equal(probes, expected, pref + '/' + existing + '/' + storage);
    assert.equal(h.element("wiz4-title").textContent, "迁移完成");
  }
});

test("Force kill is not attempted after a failed process query, including modal recheck", async () => {
  let killCalls = 0;
  const h = createAppHarness({ api: {
    GetGameProcessStatus: async () => ({ error: "enumeration failed" }),
    ForceKillGame: async () => { killCalls++; return { success: true }; },
  } });
  await h.eval("init()");
  await h.element("btn-force-kill-game").fire();
  await h.eval("executeForceKillGame()");
  assert.equal(killCalls, 0);
});

test("Explicit streamer privacy remains enabled after config reload or deletion", async () => {
  const h = createAppHarness({ api: { SetStreamerMode: async () => ({ success: false }) } });
  await h.eval("refreshAll()");
  h.eval("setStreamerMode(true)");
  await h.eval("refreshAll()");
  assert.equal(h.eval("streamerMode"), true);
  assert.equal(h.eval("maskPath('C:/Secret/Games')"), "[路径已隐藏]");
});
