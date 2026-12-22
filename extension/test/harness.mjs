// Starts a browser, headless and with a throwaway profile and home, with the built extension and a small helper
// extension, and plays the daemon: the native host is a pipe to a unix socket of this process.
import { spawn, execFileSync } from 'node:child_process';
import crypto from 'node:crypto';
import fs from 'node:fs';
import http from 'node:http';
import https from 'node:https';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';

import { DIST } from './built.mjs';

const HERE = import.meta.dirname;
export const FIXTURES = path.join(HERE, '../../testdata/protocol');
export const fixture = name => JSON.parse(fs.readFileSync(path.join(FIXTURES, name), 'utf8'));
export const sleep = ms => new Promise(r => setTimeout(r, ms));
const atMost = (ms, p) => { let t; return Promise.race([p, new Promise(r => { t = setTimeout(r, ms); })]).finally(() => clearTimeout(t)); };
export async function until(what, fn, ms = 20000) {
  const end = Date.now() + ms;
  for (let last; ;) {
    try { const v = await fn(); if (v) return v; last = null; } catch (e) { last = e; }
    if (Date.now() > end) throw new Error('timed out: ' + what + (last ? ` (${last.message})` : ''));
    await sleep(40);
  }
}

const RELAY = (node, socket) => `#!${node}
const s = require('net').connect(${JSON.stringify(socket)});
s.write(JSON.stringify({ relay: process.pid, args: process.argv.slice(2) }) + '\\n');
let a = Buffer.alloc(0), b = '';
process.stdin.on('data', d => { a = Buffer.concat([a, d]); while (a.length >= 4 && a.length >= 4 + a.readUInt32LE(0)) { const n = a.readUInt32LE(0); s.write(JSON.stringify(JSON.parse(a.subarray(4, 4 + n))) + '\\n'); a = a.subarray(4 + n); } });
process.stdin.on('end', () => process.exit()); s.on('close', () => process.exit()); s.on('error', () => process.exit());
s.setEncoding('utf8'); s.on('data', d => { b += d; for (let i; (i = b.indexOf('\\n')) >= 0; b = b.slice(i + 1)) { const m = Buffer.from(b.slice(0, i)), h = Buffer.alloc(4); h.writeUInt32LE(m.length); process.stdout.write(Buffer.concat([h, m])); } });
`;

const HELPER = `
const api = globalThis.browser ?? globalThis.chrome, port = api.runtime.connectNative('yggdrasil_test_helper'), events = [];
api.tabs.onActivated.addListener(e => events.push('activated ' + e.tabId));
api.tabs.onCreated.addListener(t => events.push('created ' + t.id));
api.windows.onFocusChanged.addListener(w => events.push('focus ' + w));
api.windows.onCreated.addListener(w => events.push('window ' + w.id));
const run = {
  tabs: (method, ...a) => api.tabs[method](...a),
  events: () => events.splice(0),
  eval: async (tabId, code) => (await api.scripting.executeScript({ target: { tabId }, world: 'MAIN', injectImmediately: true, args: [code], func: c => JSON.stringify((0, eval)(c)) ?? 'null' }))[0].result,
};
port.onMessage.addListener(async ({ n, cmd, args }) => { try { port.postMessage({ n, ok: await run[cmd](...args) ?? null }); } catch (e) { port.postMessage({ n, bad: String(e) }); } });
`;

/** Pages for the tests, over http and https, on 127.0.0.1. */
async function site(dir) {
  const mounts = new Map(), log = [];
  const handler = (q, r) => {
    let body = '';
    q.on('data', d => { body += d; });
    q.on('end', async () => {
      const u = new URL(q.url, 'http://x'), [, mount, ...rest] = u.pathname.split('/');
      const params = Object.fromEntries(new URLSearchParams(body));
      log.push({ method: q.method, mount, path: '/' + rest.join('/'), url: q.url, body, params, all: [...new URLSearchParams(body)], host: q.headers.host });
      const pages = mounts.get(mount) ?? {};
      let page = pages[`${q.method} /${rest.join('/')}`] ?? (q.method === 'GET' ? pages['/' + rest.join('/')] : undefined);
      if (typeof page === 'function') page = await page({ mount, params, query: u.searchParams, body, headers: q.headers });
      r.setHeader('content-type', 'text/html; charset=utf-8');
      if (page === undefined) { r.statusCode = 404; return r.end('<!doctype html><title>none</title><p>nothing here'); }
      if (page.redirect) { r.statusCode = 303; r.setHeader('location', page.redirect); return r.end(); }
      for (const [k, v] of Object.entries(page.headers ?? {})) r.setHeader(k, v);
      r.end('<!doctype html><meta charset=utf-8>' + (page.html ?? page));
    });
  };
  const listen = s => new Promise(ok => s.listen(0, '127.0.0.1', () => ok(s.address().port)));
  execFileSync('openssl', ['req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-keyout', `${dir}/key.pem`, '-out', `${dir}/cert.pem`, '-days', '2', '-subj', '/CN=example.test', '-addext', 'subjectAltName=DNS:example.test,DNS:*.example.test,DNS:other.test'], { stdio: 'ignore' });
  const plain = http.createServer(handler), tls = https.createServer({ key: fs.readFileSync(`${dir}/key.pem`), cert: fs.readFileSync(`${dir}/cert.pem`) }, handler);
  return { mounts, log, port: await listen(plain), tlsPort: await listen(tls), close: () => { for (const s of [plain, tls]) { s.closeAllConnections(); s.close(); } } };
}

/** A line of the socket: what one native host relays. */
class Link {
  constructor(socket) { this.socket = socket; this.seen = []; this.waiting = []; this.closed = false; }
  push(m) { this.seen.push(m); this.waiting = this.waiting.filter(w => { if (!w.test(m)) return true; w.ok(m); return false; }); }
  send(m) { this.socket.write(JSON.stringify(m) + '\n'); }
  next(test, ms = 40000, what = '') { return new Promise((ok, bad) => { const t = setTimeout(() => bad(new Error('no message ' + (what || test))), ms); this.waiting.push({ test, ok: m => { clearTimeout(t); ok(m); } }); }); }
}

export class Browser {
  constructor(kind, dist = DIST) { this.kind = kind; this.dist = dist; this.count = 0; this.links = []; this.everything = []; this.requests = []; }

  async start() {
    const T = this.dir = fs.mkdtempSync(path.join(os.tmpdir(), 'yx-'));
    for (const d of ['home', 'run', 'tmp', 'profile', 'helper']) fs.mkdirSync(`${T}/${d}`, { mode: 0o700 });
    this.site = await site(T);
    this.http = `http://localhost:${this.site.port}`;
    this.otherHttp = `http://127.0.0.1:${this.site.port}`;
    this.https = host => `https://${host}:${this.site.tlsPort}`;
    this.server = net.createServer(s => {
      const link = new Link(s); let b = '';
      s.setEncoding('utf8');
      s.on('error', () => {});
      s.on('close', () => { link.closed = true; });
      s.on('data', d => { b += d; for (let i; (i = b.indexOf('\n')) >= 0; b = b.slice(i + 1)) this.arrived(link, JSON.parse(b.slice(0, i)), b.slice(0, i)); });
    });
    await new Promise(r => this.server.listen(`${T}/s`, r));
    fs.writeFileSync(`${T}/relay`, RELAY(process.execPath, `${T}/s`), { mode: 0o755 });
    fs.writeFileSync(`${T}/helper/b.js`, HELPER);
    const ff = this.kind === 'firefox';
    fs.writeFileSync(`${T}/helper/manifest.json`, JSON.stringify({
      manifest_version: 3, name: 'helper', version: '1', permissions: ['nativeMessaging', 'scripting', 'tabs'], host_permissions: ['<all_urls>'],
      background: ff ? { scripts: ['b.js'] } : { service_worker: 'b.js' }, ...(ff ? { browser_specific_settings: { gecko: { id: 'helper@yggdrasil.invalid' } } } : {}),
    }));
    const unpacked = p => [...crypto.createHash('sha256').update(p).digest('hex').slice(0, 32)].map(c => String.fromCharCode(97 + parseInt(c, 16))).join('');
    const ids = fixture('extension-ids.json');
    const hosts = ff ? `${T}/home/.mozilla/native-messaging-hosts` : `${T}/profile/NativeMessagingHosts`;
    fs.mkdirSync(hosts, { recursive: true });
    for (const [name, id] of [['yggdrasil_host', ff ? ids.firefox[0] : ids.chromium[0]], ['yggdrasil_test_helper', ff ? 'helper@yggdrasil.invalid' : unpacked(fs.realpathSync(`${T}/helper`))]]) {
      fs.writeFileSync(`${hosts}/${name}.json`, JSON.stringify({ name, description: name, path: `${T}/relay`, type: 'stdio', ...(ff ? { allowed_extensions: [id] } : { allowed_origins: [`chrome-extension://${id}/`] }) }));
    }
    this.log = fs.openSync(`${T}/browser.log`, 'a');
    await (ff ? this.startFirefox() : this.startChromium());
    await until('the extension', () => this.daemon?.seen.some(m => m.type === 'hello'), 40000);
    await until('the helper', () => this.helper, 40000);
    return this;
  }
  spawn(cmd, args, extra) {
    const T = this.dir, env = { PATH: process.env.PATH, LANG: 'C.UTF-8', HOME: `${T}/home`, TMPDIR: `${T}/tmp`, XDG_RUNTIME_DIR: `${T}/run`, NO_AT_BRIDGE: '1', DBUS_SESSION_BUS_ADDRESS: 'disabled:', ...extra };
    this.proc = spawn('nice', ['-n', '19', cmd, ...args], { env, stdio: ['ignore', this.log, this.log], detached: true });
    process.on('exit', () => { if (!this.stopped) try { process.kill(-this.proc.pid, 'SIGKILL'); } catch { /* gone */ } });
  }
  arrived(link, m, raw) {
    if (m.relay) {
      const ours = m.args.some(a => a.includes('yggdrasil_host') || a.includes(fixture('extension-ids.json').chromium[0]));
      link.pid = m.relay;
      if (ours) { this.daemon = link; this.links.push(link); } else this.helper = link;
      return;
    }
    if (link === this.helper) return link.push(m);
    this.everything.push(raw);
    if (m.type === 'hello' && !this.silent) link.send({ type: 'welcome', protocol: 1, version: '0.1.0' });
    link.push(m);
  }

  async startFirefox() {
    const T = this.dir, uuid = this.uuid = crypto.randomUUID();
    const prefs = {
      'marionette.port': 0, 'network.dns.localDomains': 'login.example.test,www.example.test,example.test,other.test,plain.test', 'extensions.webextensions.uuids': JSON.stringify({ 'agent-sign-in@yggdrasil': uuid }),
      'datareporting.policy.dataSubmissionEnabled': false, 'toolkit.telemetry.enabled': false, 'app.update.enabled': false, 'extensions.update.enabled': false, 'browser.shell.checkDefaultBrowser': false,
      'browser.aboutwelcome.enabled': false, 'browser.dom.window.dump.enabled': true, 'devtools.console.stdout.content': true, 'devtools.console.stdout.chrome': true, 'network.captive-portal-service.enabled': false, 'network.connectivity-service.enabled': false,
      'services.settings.server': 'data:,', 'browser.newtabpage.enabled': false, 'dom.disable_open_during_load': true, 'browser.startup.page': 0, 'dom.ipc.processCount': 2, 'dom.ipc.processPrelaunch.enabled': false,
    };
    fs.writeFileSync(`${T}/profile/user.js`, Object.entries(prefs).map(([k, v]) => `user_pref(${JSON.stringify(k)}, ${JSON.stringify(v)});`).join('\n'));
    this.spawn('firefox', ['--headless', '--no-remote', '--profile', `${T}/profile`, '--marionette'], { MOZ_REMOTE_ALLOW_SYSTEM_ACCESS: '1' });
    const port = await until('marionette', () => Number(fs.readFileSync(`${T}/profile/MarionetteActivePort`, 'utf8')), 60000);
    const s = this.control = net.connect(port, '127.0.0.1');
    s.on('error', () => {});
    let b = Buffer.alloc(0), n = 0, hello;
    const open = new Map(), ready = new Promise(r => { hello = r; });
    s.on('data', d => {
      b = Buffer.concat([b, d]);
      for (let i; (i = b.indexOf(58)) > 0 && b.length >= i + 1 + Number(b.subarray(0, i));) {
        const end = i + 1 + Number(b.subarray(0, i)), m = JSON.parse(b.subarray(i + 1, end)); b = b.subarray(end);
        if (!Array.isArray(m)) hello(); else { const p = open.get(m[1]); open.delete(m[1]); m[2] ? p.bad(new Error(m[2].error + ': ' + m[2].message)) : p.ok(m[3]); }
      }
    });
    await ready;
    this.marionette = (name, params = {}) => new Promise((ok, bad) => { open.set(++n, { ok, bad }); const m = Buffer.from(JSON.stringify([0, n, name, params])); s.write(m.length + ':'); s.write(m); });
    await this.marionette('WebDriver:NewSession', { acceptInsecureCerts: true });
    await this.marionette('Addon:Install', { path: `${T}/helper`, temporary: true });
    await this.marionette('Addon:Install', { path: path.join(this.dist, 'firefox'), temporary: true });
  }

  async startChromium() {
    const T = this.dir, root = `${os.homedir()}/.cache/ms-playwright`;
    const exe = process.env.YGG_CHROMIUM || fs.readdirSync(root).filter(d => /^chromium-\d+$/.test(d)).sort().map(d => `${root}/${d}/chrome-linux64/chrome`).filter(f => fs.existsSync(f)).pop();
    const ours = path.join(this.dist, 'chromium');
    this.spawn(exe, ['--headless=new', '--no-sandbox', '--no-first-run', '--disable-background-networking', '--disable-component-update', '--disable-sync', '--ignore-certificate-errors', '--disable-gpu', '--password-store=basic', '--enable-logging=stderr',
      '--host-resolver-rules=MAP *.test 127.0.0.1, MAP localhost 127.0.0.1, EXCLUDE 127.0.0.1', `--user-data-dir=${T}/profile`, '--remote-debugging-port=0', `--disable-extensions-except=${ours},${T}/helper`, `--load-extension=${ours},${T}/helper`, 'about:blank']);
    const [port, id] = await until('devtools', () => { const l = fs.readFileSync(`${T}/profile/DevToolsActivePort`, 'utf8').split('\n'); return l[1] && l; }, 60000);
    const ws = this.control = new WebSocket(`ws://127.0.0.1:${port}${id}`);
    await new Promise((ok, bad) => { ws.onopen = ok; ws.onerror = bad; });
    let n = 0; const open = new Map();
    ws.onmessage = e => {
      const m = JSON.parse(e.data);
      if (m.id) { const p = open.get(m.id); open.delete(m.id); m.error ? p.bad(new Error(m.error.message)) : p.ok(m.result); }
      else if (m.method === 'Network.requestWillBeSent') this.requests.push(m.params.request.url);
    };
    this.cdp = (method, params = {}, sessionId) => new Promise((ok, bad) => { open.set(++n, { ok, bad }); ws.send(JSON.stringify({ id: n, method, params, sessionId })); });
    this.worker = await until('the worker', async () => (await this.cdp('Target.getTargets')).targetInfos.find(t => t.type === 'service_worker' && t.url.includes(fixture('extension-ids.json').chromium[0])), 40000);
    this.workerSession = (await this.cdp('Target.attachToTarget', { targetId: this.worker.targetId, flatten: true })).sessionId;
    await this.cdp('Network.enable', {}, this.workerSession);
  }

  // --- the helper extension
  async help(cmd, ...args) {
    const n = ++this.count, answer = this.helper.next(m => m.n === n, 15000, `helper ${cmd} ${JSON.stringify(args).slice(0, 200)}`);
    this.helper.send({ n, cmd, args });
    const m = await answer;
    if ('bad' in m) throw new Error(m.bad);
    return m.ok;
  }
  eval = async (tab, code) => JSON.parse(await this.help('eval', tab, code) ?? 'null');
  events = () => this.help('events');

  mount(pages) { const name = 't' + ++this.count; this.site.mounts.set(name, pages); return name; }
  posts(mount) { return this.site.log.filter(l => l.mount === mount && l.method === 'POST'); }
  /** A tab in the background, as an agent's tool would open it. */
  async open(url) {
    const t = await this.help('tabs', 'create', { url, active: false });
    await this.loaded(t.id, url);
    return t.id;
  }
  loaded = (id, url) => until('page ' + url, async () => { const t = await this.help('tabs', 'get', id); return t.status === 'complete' && (!url || t.url === url || t.url.startsWith(url)); });

  /**
   * Plays the daemon for one sign-in. values: {username, password}; codes: used one after the other.
   * onForm(form, n) may return a complete fill, null to send nothing, or undefined for the usual answer.
   */
  async signIn(tab, { values = {}, codes = [], origin = this.http, onForm, id = 'op' + ++this.count } = {}) {
    const d = this.daemon, forms = [], left = [...codes];
    d.send({ type: 'start', id, tab_id: tab, origin });
    for (;;) {
      const m = await d.next(x => x.id === id && ['form', 'done'].includes(x.type), 45000, 'form or done');
      if (m.type === 'done') return { done: m, forms };
      forms.push(m);
      const own = await onForm?.(m, forms.length, id);
      if (own === null) continue;
      if (own) { d.send(own); continue; }
      const v = Object.fromEntries(m.needs.filter(n => n !== 'code' && values[n] !== undefined).map(n => [n, values[n]]));
      if (m.needs.includes('code')) { if (left.length) v.code = left.shift(); else { d.send({ type: 'end', id }); continue; } }
      d.send({ type: 'fill', id, step: m.step, origin: m.origin, values: v, ...(v.code ? { expires_at: Date.now() + 25000 } : {}) });
    }
  }

  // --- the popup, with real mouse and keyboard events
  /** The page of the popup, where the shipped extension refuses it: in a tab, or with CDP in a page nobody sees. */
  async popup(query = '', where = {}) {
    if (this.kind === 'firefox') {
      const before = await this.marionette('WebDriver:GetWindowHandle');
      const old = await this.marionette('WebDriver:GetWindowHandles'), url = `moz-extension://${this.uuid}/popup.html${query}`;
      await this.inChrome(`gBrowser.selectedTab = gBrowser.addTab(${JSON.stringify(url)}, { triggeringPrincipal: Services.scriptSecurityManager.getSystemPrincipal() }); done(1)`);
      const handle = await until('the popup tab', async () => (await this.marionette('WebDriver:GetWindowHandles')).find(h => !old.includes(h)));
      await this.marionette('WebDriver:SwitchToWindow', { handle, focus: true });
      return { ...this.firefoxPage(), close: async () => { await this.marionette('WebDriver:CloseWindow'); await this.marionette('WebDriver:SwitchToWindow', { handle: before.value }); } };
    }
    const { targetId } = await this.cdp('Target.createTarget', { url: 'about:blank', ...where });
    const { sessionId } = await this.cdp('Target.attachToTarget', { targetId, flatten: true });
    const c = (m, p) => this.cdp(m, p, sessionId);
    await c('Network.enable'); await c('Page.enable'); await c('Runtime.enable');
    await c('Emulation.setDeviceMetricsOverride', { width: 420, height: 640, deviceScaleFactor: 1, mobile: false });
    await c('Page.navigate', { url: `chrome-extension://${fixture('extension-ids.json').chromium[0]}/popup.html${query}` });
    return this.chromiumPage(c, targetId);
  }

  /** Runs a script in Firefox's own window. */
  async inChrome(script) {
    await this.marionette('Marionette:SetContext', { value: 'chrome' });
    try { return (await this.marionette('WebDriver:ExecuteAsyncScript', { script: 'const done = arguments[arguments.length - 1]; ' + script, args: [] })).value; } finally { await this.marionette('Marionette:SetContext', { value: 'content' }); }
  }
  /** Stops the background of the extension, as a browser that wants the memory back would. */
  async kill() {
    if (this.kind === 'firefox') {
      return this.inChrome(`WebExtensionPolicy.getByID('agent-sign-in@yggdrasil').extension.terminateBackground({ ignoreDevtoolsAttached: true, disableResetIdleForTest: true }).then(() => done(1), e => done(String(e)))`);
    }
    const { targetInfos } = await this.cdp('Target.getTargets');
    await this.cdp('Target.closeTarget', { targetId: targetInfos.find(t => t.type === 'service_worker' && t.url === this.worker.url).targetId });
  }

  /** Drives the page Marionette is switched to. */
  firefoxPage() {
    const js = async code => JSON.parse((await this.marionette('WebDriver:ExecuteScript', { script: `return JSON.stringify(${code}) ?? "null"`, args: [] })).value);
    const find = async selector => (await this.marionette('WebDriver:FindElement', { using: 'css selector', value: selector })).value;
    return {
      js,
      ask: async code => JSON.parse((await this.marionette('WebDriver:ExecuteAsyncScript', { script: `const done = arguments[arguments.length - 1], api = window.wrappedJSObject?.browser ?? browser; (${code}).then(x => done(JSON.stringify(x)), e => done(JSON.stringify(String(e))))`, args: [], sandbox: null })).value),
      click: async selector => this.marionette('WebDriver:ElementClick', { id: Object.values(await find(selector))[0] }),
      key: value => this.marionette('WebDriver:PerformActions', { actions: [{ type: 'key', id: 'k', actions: [{ type: 'keyDown', value }, { type: 'keyUp', value }] }] }),
      shot: async file => fs.writeFileSync(file, Buffer.from((await this.marionette('WebDriver:TakeScreenshot', { full: false })).value, 'base64')),
      hold: async ms => { // a key that is pressed again without having been let go repeats
        const down = { type: 'keyDown', value: '\uE007' }, actions = [];
        for (let t = 0; t < ms; t += 60) actions.push(down, { type: 'pause', duration: 60 });
        await this.marionette('WebDriver:PerformActions', { actions: [{ type: 'key', id: 'k', actions: [...actions, { type: 'keyUp', value: '\uE007' }] }] });
      },
    };
  }
  /** Drives a page through the DevTools protocol. */
  chromiumPage(c, targetId) {
    const js = async code => { const r = await c('Runtime.evaluate', { expression: `JSON.stringify(${code}) ?? "null"` }); if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception?.description); return JSON.parse(r.result.value); };
    return {
      js, cdp: c,
      ask: async code => { const r = await c('Runtime.evaluate', { expression: `(api => ${code})(chrome).then(x => JSON.stringify(x))`, awaitPromise: true }); return JSON.parse(r.result.value); },
      click: async selector => {
        const [x, y] = await js(`(e => { e.scrollIntoView({ block: 'center' }); const r = e.getBoundingClientRect(); return [r.x + r.width / 2, r.y + r.height / 2]; })(document.querySelector(${JSON.stringify(selector)}))`);
        for (const type of ['mousePressed', 'mouseReleased']) await c('Input.dispatchMouseEvent', { type, x, y, button: 'left', clickCount: 1 });
      },
      key: async key => { const code = { Tab: 9, Enter: 13 }[key]; for (const type of ['keyDown', 'keyUp']) await c('Input.dispatchKeyEvent', { type, key, code: key, windowsVirtualKeyCode: code, ...(key === 'Enter' && type === 'keyDown' ? { text: '\r' } : {}) }); },
      hold: async ms => {
        const enter = { key: 'Enter', code: 'Enter', windowsVirtualKeyCode: 13 };
        for (let t = 0; t < ms; t += 60) { await c('Input.dispatchKeyEvent', { type: 'keyDown', ...enter, text: '\r', autoRepeat: t > 0 }); await sleep(60); }
        await c('Input.dispatchKeyEvent', { type: 'keyUp', ...enter });
      },
      shot: async file => fs.writeFileSync(file, Buffer.from((await c('Page.captureScreenshot')).data, 'base64')),
      close: () => this.cdp('Target.closeTarget', { targetId }).catch(() => {}),
    };
  }
  inWorker = async code => { const r = await this.cdp('Runtime.evaluate', { expression: code, awaitPromise: true }, this.workerSession); if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception?.description); return r.result.value; };
  /** Tells the extension of a click on its notification, as the browser would. */
  clickNotification(id) {
    if (this.kind === 'chromium') return this.inWorker(`chrome.notifications.onClicked.dispatch(${JSON.stringify(id)})`);
    return this.inChrome(`(async () => { const { ExtensionParent } = ChromeUtils.importESModule('resource://gre/modules/ExtensionParent.sys.mjs');
      const api = await ExtensionParent.apiManager.asyncGetAPI('notifications', WebExtensionPolicy.getByID('agent-sign-in@yggdrasil').extension, 'addon_parent');
      api.notificationsMap.emit('clicked', ${JSON.stringify(id)}); })().then(() => done(1), e => done(String(e)))`);
  }
  /** The real popup, opened with the button in the toolbar. */
  async toolbarPopup() {
    if (this.kind === 'firefox') return this.firefoxPanel();
    await this.inWorker('chrome.action.openPopup()');
    const { targetId } = await until('the popup', async () => (await this.cdp('Target.getTargets')).targetInfos.find(t => t.type === 'page' && t.url.endsWith('/popup.html')));
    const { sessionId } = await this.cdp('Target.attachToTarget', { targetId, flatten: true });
    const page = this.chromiumPage((m, p) => this.cdp(m, p, sessionId), targetId);
    return { ...page, close: async () => { await page.close(); await until('the popup to close', async () => !(await this.cdp('Target.getTargets')).targetInfos.some(t => t.targetId === targetId)); } };
  }
  /** The popup's panel belongs to Firefox's own window, so it is driven from there, with a script in the panel. */
  async firefoxPanel() {
    const find = `const panel = [...document.querySelectorAll('browser.webextension-popup-browser')].find(x => x.currentURI?.spec.endsWith('/popup.html'));`;
    const inPanel = async code => JSON.parse(await this.inChrome(`${find} const mm = panel.messageManager, heard = m => { mm.removeMessageListener('ygg:done', heard); done(m.data); }; mm.addMessageListener('ygg:done', heard);
      mm.loadFrameScript('data:,' + encodeURIComponent(${JSON.stringify(`(() => { let r; try { r = JSON.stringify((() => { ${code} })()) ?? 'null'; } catch (e) { r = JSON.stringify({ bad: String(e) }); } sendAsyncMessage('ygg:done', r); })()`)}), false);`));
    const js = async code => {
      const r = await inPanel(`const u = Components.utils; return u.evalInSandbox(${JSON.stringify(`JSON.stringify(${code}) ?? 'null'`)}, u.Sandbox(content, { sandboxPrototype: content, wantXrays: false }));`);
      if (r?.bad) throw new Error(r.bad);
      return JSON.parse(r);
    };
    await this.inChrome(`(async () => { const { ExtensionParent } = ChromeUtils.importESModule('resource://gre/modules/ExtensionParent.sys.mjs');
      await ExtensionParent.apiManager.global.browserActionFor(WebExtensionPolicy.getByID('agent-sign-in@yggdrasil').extension).triggerAction(window); })().then(() => done(1), e => done(String(e)))`);
    await until('the popup', async () => await this.inChrome(`${find} done(panel ? 1 : 0)`) && await js(`document.readyState === 'complete' && !!document.getElementById('trouble')`));
    return {
      js,
      click: async selector => {
        const r = await inPanel(`const r = content.document.querySelector(${JSON.stringify(selector)}).getBoundingClientRect(), x = r.x + r.width / 2, y = r.y + r.height / 2;
          for (const [type, buttons] of [['mousemove', 0], ['mousedown', 1], ['mouseup', 0]]) content.synthesizeMouseEvent(type, x, y, { button: 0, buttons, clickCount: type === 'mousemove' ? 0 : 1 }, {}); return 1;`);
        if (r?.bad) throw new Error(r.bad);
      },
      close: async () => { await this.inChrome(`${find} panel?.closest('panel')?.hidePopup(); done(1)`); await until('the popup to close', async () => !await this.inChrome(`${find} done(panel ? 1 : 0)`)); },
    };
  }

  /** Every file the browser left behind, and its console output. */
  leftovers() {
    const files = [];
    const walk = d => { for (const e of fs.readdirSync(d, { withFileTypes: true })) { const p = path.join(d, e.name); if (e.isDirectory()) walk(p); else if (e.isFile()) files.push([p.slice(this.dir.length), fs.readFileSync(p)]); } };
    walk(`${this.dir}/profile`); files.push(['log', fs.readFileSync(`${this.dir}/browser.log`)]);
    return files;
  }
  async quit() {
    const gone = new Promise(r => { if (!this.proc || this.proc.exitCode !== null) r(); else this.proc.on('exit', r); });
    try { if (this.kind === 'firefox') await atMost(5000, this.marionette('Marionette:Quit', { flags: ['eAttemptQuit'] })); else await atMost(5000, this.cdp('Browser.close')); } catch { /* killed below */ }
    await atMost(8000, gone);
    try { process.kill(-this.proc.pid, 'SIGKILL'); } catch { /* gone */ }
  }
  async stop() {
    if (!this.stopped) await this.quit();
    this.stopped = true;
    try { this.control?.destroy?.() ?? this.control?.close?.(); } catch { /* closed */ }
    this.site?.close();
    this.server?.close();
    for (const l of [...this.links, this.helper]) l?.socket.destroy();
    if (process.env.YGG_KEEP) console.log('kept', this.dir); else fs.rmSync(this.dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 });
  }
}
