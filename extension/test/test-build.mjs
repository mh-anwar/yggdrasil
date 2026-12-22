// A copy of the built extension in which the popup also works in an ordinary tab, for tests that have to click in it.
// Never packaged: extension/dist has no such switch.   node extension/test/test-build.mjs FROM TO
import fs from 'node:fs';
import path from 'node:path';

export const REFUSAL = 'if (port.sender.tab || !await isToolbarPopup()) return refusePopup(port);';

export function testBuild(from, to) {
  fs.rmSync(to, { recursive: true, force: true });
  fs.cpSync(from, to, { recursive: true });
  for (const browser of ['firefox', 'chromium']) {
    const file = path.join(to, browser, 'background.js'), text = fs.readFileSync(file, 'utf8');
    if (text.split(REFUSAL).length !== 2 && !process.env.YGG_DIST) throw new Error('the line that refuses the popup in a tab is not there');
    fs.writeFileSync(file, text.replace(REFUSAL, ''));
  }
  return to;
}
if (process.argv[1] === import.meta.filename) testBuild(process.argv[2], process.argv[3]);
