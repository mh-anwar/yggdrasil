#!/usr/bin/env node
'use strict';
const fs = require('fs');
const os = require('os');
const path = require('path');
const { execFileSync, spawnSync } = require('child_process');
const P = require('../src/paths');
const kp = require('../src/keepassxc');

// The system's Node when it is new enough: an nvm path disappears with the next nvm upgrade.
const NODE = ['/usr/bin/node', process.execPath].find(n => { try { return Number(/v(\d+)/.exec(execFileSync(n, ['--version'], { encoding: 'utf8' }))[1]) >= 22; } catch (e) { return false; } });
const say = m => console.log(m);
const git = (...a) => execFileSync('git', ['-C', P.VULPINE, ...a], { encoding: 'utf8' }).trim();

function writeLauncher(name, script, env = {}) {
  const q = s => `'${String(s).replace(/'/g, `'\\''`)}'`;
  const sets = Object.entries(env).map(([k, v]) => `export ${k}=${q(v)}\n`).join('');
  const file = path.join(P.STATE, name);
  fs.writeFileSync(file, `#!/bin/sh\n${sets}exec ${q(NODE)} ${q(script)} "$@"\n`, { mode: 0o755 });
  fs.chmodSync(file, 0o755);
  return file;
}

const commands = {
  async install() {
    P.ensureDirs();
    const hosts = path.join(os.homedir(), '.mozilla/native-messaging-hosts');
    fs.mkdirSync(hosts, { recursive: true });
    fs.writeFileSync(path.join(hosts, P.NATIVE_HOST + '.json'), JSON.stringify({
      name: P.NATIVE_HOST, description: 'agent-keys: agents in Firefox', path: writeLauncher('host', path.join(P.ROOT, 'src/host.js')), type: 'stdio', allowed_extensions: [P.ADDON_ID],
    }, null, 2) + '\n');
    say('Firefox helper registered.');
    say('MCP servers for agents:');
    say('  my_firefox: ' + writeLauncher('mcp-firefox', path.join(P.VULPINE, 'mcp/server.js'), P.vulpineEnv));
    say('  keepass:    ' + writeLauncher('mcp-keepass', path.join(P.ROOT, 'src/mcp.js')));
  },

  async pair() {
    say('Approve the request in the KeePassXC window and give it a name, for example "agents".');
    say(`Paired as "${await kp.pair()}".`);
  },

  async status() {
    const check = async (name, fn) => { try { say(`ok    ${name}: ${await fn()}`); } catch (e) { say(`FAIL  ${name}: ${e.message}`); process.exitCode = 1; } };
    await check('KeePassXC', () => kp.withVault(async c => { let n; try { n = `${(await kp.list(c)).length} entries`; } catch (e) { n = 'lookup by name is off, logins by site work'; } return `unlocked, paired (${n})`; }));
    await check('Firefox', async () => {
      const s = await require('../src/control')({ op: 'status' });
      const want = JSON.parse(fs.readFileSync(path.join(P.VULPINE, 'extension/manifest.json'))).version;
      if (s.addon !== want) throw new Error(`the add-on is ${s.addon}, this copy expects ${want}: run "agent-keys update"`);
      return `connected, add-on ${s.addon}`;
    });
  },

  // Shows what changed upstream and moves to the newest version only when told to.
  async update(flag) {
    git('fetch', '-q', 'origin');
    const from = git('rev-parse', '--short', 'HEAD'), to = git('rev-parse', '--short', 'origin/HEAD');
    if (from === to) return say(`Vulpine is up to date (${from}).`);
    say(git('log', '--oneline', `${from}..${to}`));
    say(git('diff', '--stat', from, to, '--', 'extension', 'host/bridge.js', 'mcp'));
    if (flag !== '--apply') return say(`\nReview: git -C ${P.VULPINE} diff ${from} ${to} -- extension host mcp\nThen:   agent-keys update --apply`);
    git('checkout', '-q', to);
    try {
      await commands.addon();
      for (const args of [['--test', 'test/unit.test.js'], ['test/e2e.js']]) {
        if (spawnSync(NODE, args, { stdio: 'inherit', cwd: P.ROOT }).status !== 0) throw new Error('a test failed');
      }
    } catch (e) {
      git('checkout', '-q', from);
      await commands.addon();
      throw new Error(`Went back to ${from}: ${e.message}`);
    }
    say(`Now on ${to}. Open the add-on file above in Firefox to install it, then commit this change.`);
  },

  // Downloads the Mozilla-signed add-on and checks it against the reviewed source.
  async addon() {
    const dir = path.join(P.STATE, 'addon');
    const want = JSON.parse(fs.readFileSync(path.join(P.VULPINE, 'extension/manifest.json'))).version;
    const res = await fetch('https://addons.mozilla.org/api/v5/addons/addon/vulpine/versions/?page_size=50');
    const v = (await res.json()).results.find(x => x.version === want);
    if (!v) throw new Error(`addons.mozilla.org has no version ${want}.`);
    const data = Buffer.from(await (await fetch(v.file.url)).arrayBuffer());
    if ('sha256:' + require('crypto').createHash('sha256').update(data).digest('hex') !== v.file.hash) throw new Error('The download does not match its checksum.');
    fs.rmSync(dir, { recursive: true, force: true });
    fs.mkdirSync(dir, { recursive: true });
    const xpi = path.join(dir, `vulpine-${want}.xpi`), un = path.join(dir, 'unpacked');
    fs.writeFileSync(xpi, data);
    execFileSync('unzip', ['-qo', xpi, '-d', un]);
    const files = d => fs.readdirSync(d, { recursive: true }).filter(f => fs.statSync(path.join(d, f)).isFile() && !f.startsWith('META-INF')).sort();
    const src = path.join(P.VULPINE, 'extension');
    const norm = (d, f) => f === 'manifest.json' ? JSON.stringify(JSON.parse(fs.readFileSync(path.join(d, f)))) : fs.readFileSync(path.join(d, f), 'latin1').replace(/\r\n/g, '\n');
    const a = files(un), b = files(src);
    const odd = [...new Set([...a, ...b])].filter(f => !a.includes(f) || !b.includes(f) || norm(un, f) !== norm(src, f));
    if (odd.length) { fs.rmSync(xpi); throw new Error(`The published add-on differs from the reviewed source in: ${odd.join(', ')}. Not installing it.`); }
    say(`Signed add-on ${want} matches the source: ${xpi}`);
    return xpi;
  },

  // The two approvals only the user can give, one after the other.
  async setup() {
    await commands.install();
    const connected = () => require('../src/control')({ op: 'status' }).then(() => true, () => false);
    if (!await connected()) {
      const xpi = await commands.addon();
      say('\n1. Firefox asks to add Vulpine: click Add. (Waiting...)');
      require('child_process').spawn('firefox', [xpi], { detached: true, stdio: 'ignore' }).unref();
      for (const end = Date.now() + 600000; !await connected();) {
        if (Date.now() > end) throw new Error('The add-on did not connect. Run "agent-keys setup" again.');
        await new Promise(r => setTimeout(r, 1000));
      }
    }
    say('Firefox is connected.');
    if (!kp.loadAssociation()) { say('\n2.'); await commands.pair(); }
    say('');
    await commands.status();
    say('\nLast, in Firefox: about:addons > Vulpine > Allow automatic updates: Off.\nNew versions then come only through "agent-keys update", which shows you the changes first.');
  },

  async run(...args) {
    const secrets = {};
    while (args.length && args[0] !== '--') {
      const m = /^([A-Za-z_]\w*)=(.+?)(?:#(.+))?$/.exec(args.shift());
      if (!m) throw new Error('usage: agent-keys run NAME=<url or entry title>[#field] ... -- command');
      secrets[m[1]] = { [/^https?:\/\/|^[\w-]+(\.[\w-]+)+(\/|$)/.test(m[2]) ? 'url' : 'entry']: m[2], field: m[3] };
    }
    const r = await require('../src/run').runWithSecrets({ argv: args.slice(1), secrets, timeout: 1800 });
    process.stdout.write(r.stdout); process.stderr.write(r.stderr);
    process.exitCode = r.exitCode ?? 1;
  },
};

const [cmd, ...rest] = process.argv.slice(2);
if (!Object.hasOwn(commands, cmd || '')) {
  say('agent-keys setup | status | pair | update [--apply] | addon | install | run NAME=<url or title>[#field] ... -- command');
  process.exit(cmd ? 1 : 0);
}
commands[cmd](...rest).catch(e => { console.error('Error: ' + e.message); process.exit(1); });
