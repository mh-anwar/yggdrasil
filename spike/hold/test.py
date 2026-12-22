"""Can Firefox freeze an action and send it later? Headless, throwaway profile.
   python3 spike/hold/test.py"""
import http.server, json, os, shutil, socket, subprocess, tempfile, threading, time, urllib.parse
HERE = os.path.dirname(os.path.abspath(__file__))
got, held, todo = [], [], []
PAGE = b'''<!doctype html><title>ready</title><form method=post action=/order><input name=item value=shoes><button>Buy</button></form><script>
window.log = [];
window.post = (n, u, b) => fetch(u, {method:'POST', body:b}).then(r => r.text()).then(t => log.push(n + ':' + t)).catch(() => log.push(n + ':failed'));
</script>'''
class H(http.server.BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def reply(self, b):
        self.send_response(200); self.send_header('content-type', 'text/html'); self.send_header('content-length', str(len(b))); self.end_headers(); self.wfile.write(b)
    def do_GET(self):
        global held
        u = urllib.parse.urlparse(self.path)
        if u.path == '/__poll':
            held = json.loads(urllib.parse.parse_qs(u.query)['held'][0]); out, todo[:] = json.dumps(todo).encode(), []
            return self.reply(out)
        self.reply(PAGE)
    def do_POST(self):
        b = self.rfile.read(int(self.headers.get('content-length') or 0)).decode(); got.append((self.path, b)); self.reply(b'done')
srv = http.server.ThreadingHTTPServer(('127.0.0.1', 8765), H); threading.Thread(target=srv.serve_forever, daemon=True).start()
prof = tempfile.mkdtemp(prefix='ygg-'); open(prof + '/user.js', 'w').write('user_pref("marionette.port", 28765);')
ff = subprocess.Popen(['firefox', '--headless', '--no-remote', '--profile', prof, '--marionette'], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
ok = True
def check(name, v, info=''):
    global ok; ok &= bool(v); print('ok  ' if v else 'FAIL', name, '' if v else info)
def until(f, s=15):
    end = time.time() + s
    while time.time() < end:
        if f(): return True
        time.sleep(.1)
    return False
try:
    for _ in range(150):
        try: s = socket.create_connection(('127.0.0.1', 28765)); break
        except OSError: time.sleep(.2)
    def read():
        n = b''
        while (c := s.recv(1)) != b':': n += c
        d = b''
        while len(d) < int(n): d += s.recv(int(n) - len(d))
        return json.loads(d)
    read(); i = 0
    def cmd(name, **p):
        global i; i += 1; m = json.dumps([0, i, name, p]).encode(); s.sendall(str(len(m)).encode() + b':' + m); r = read()
        if r[2]: raise RuntimeError(r[2])
        return r[3]
    js = lambda c: cmd('WebDriver:ExecuteScript', script=c, args=[], sandbox=None)['value']
    cmd('WebDriver:NewSession'); cmd('Addon:Install', path=HERE, temporary=True)
    cmd('WebDriver:Navigate', url='http://127.0.0.1:8765/a'); check('reading a page is not held', js('return document.title') == 'ready')
    js("post('query','/graphql',JSON.stringify({query:'{ me { name } }'})); post('mutation','/graphql',JSON.stringify({query:'mutation { deleteAll }'})); post('mail','/send','to=boss'); post('del','/delete','all=1')")
    check('a GraphQL read goes through', until(lambda: any('me { name }' in b for _, b in got)))
    check('three changes are held, with their contents', until(lambda: len(held) == 3), held)
    time.sleep(20); check('20 s later the site has received none of them', len(got) == 1 and len(held) == 3, got)
    ids = {h['url'].rsplit('/', 1)[1]: h['id'] for h in held}
    todo.extend([{'id': ids['send'], 'action': 'merge'}, {'id': ids['delete'], 'action': 'drop'}])
    check('merged: the site receives it, exactly as written', until(lambda: ('/send', 'to=boss') in got), got)
    check('the page carries on as if nothing had happened', until(lambda: 'mail:done' in js('return log')), js('return log'))
    check('dropped: never sent', until(lambda: 'del:failed' in js('return log')) and not any(p == '/delete' for p, _ in got), got)
    cmd('WebDriver:SetTimeouts', pageLoad=500)
    js("setTimeout(() => document.querySelector('button').click(), 0)")
    check('a normal form is held too', until(lambda: any(h['url'].endswith('/order') and h['body'] == 'item=shoes' for h in held)), held)
    todo.append({'id': next(h['id'] for h in held if h['url'].endswith('/order')), 'action': 'merge'})
    check('and arrives once merged', until(lambda: ('/order', 'item=shoes') in got), got)
finally:
    ff.terminate(); ff.wait(15); shutil.rmtree(prof, ignore_errors=True)
print('all passed' if ok else 'FAILED'); raise SystemExit(not ok)
