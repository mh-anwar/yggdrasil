// Writes extension/dist/firefox and extension/dist/chromium: the same source files, each with its own manifest.
import fs from 'node:fs';
import path from 'node:path';

const here = import.meta.dirname;
const read = name => JSON.parse(fs.readFileSync(path.join(here, 'manifests', name + '.json'), 'utf8'));

for (const browser of ['firefox', 'chromium']) {
  const out = path.join(here, 'dist', browser);
  fs.rmSync(out, { recursive: true, force: true });
  fs.mkdirSync(out, { recursive: true });
  for (const f of fs.readdirSync(path.join(here, 'src')).sort()) fs.copyFileSync(path.join(here, 'src', f), path.join(out, f));
  fs.writeFileSync(path.join(out, 'manifest.json'), JSON.stringify({ ...read('shared'), ...read(browser) }, null, 2) + '\n');
}
