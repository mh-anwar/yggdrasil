'use strict';
const fs = require('fs');
const os = require('os');
const path = require('path');

const env = process.env;
const ROOT = path.resolve(__dirname, '..');
const RUNTIME = env.AGENT_KEYS_RUNTIME || path.join(env.XDG_RUNTIME_DIR || `/run/user/${process.getuid()}`, 'agent-keys');
const STATE = env.AGENT_KEYS_STATE || path.join(env.XDG_STATE_HOME || path.join(os.homedir(), '.local/state'), 'agent-keys');

module.exports = {
  ROOT, RUNTIME, STATE,
  VULPINE: path.join(ROOT, 'third_party/vulpine'),
  ADDON_ID: '{b856c6db-0943-4813-b2c0-b8f6f853b8d9}',
  NATIVE_HOST: 'firefox_claude_bridge', // the name the Vulpine add-on asks Firefox for
  CONTROL: path.join(RUNTIME, 'control.sock'),
  ASSOCIATION: path.join(STATE, 'association.json'),
  AUDIT: path.join(STATE, 'audit.jsonl'),
  // Everything Vulpine needs to run on Linux without being changed.
  vulpineEnv: {
    FIREFOX_BRIDGE_PIPE: path.join(RUNTIME, 'vulpine.sock'),
    FIREFOX_BRIDGE_TOKEN_FILE: path.join(STATE, 'vulpine-token'),
    FIREFOX_BRIDGE_ACTIVITY_LOG: path.join(STATE, 'activity.jsonl'),
  },
  ensureDirs() {
    for (const d of [RUNTIME, STATE]) { fs.mkdirSync(d, { recursive: true, mode: 0o700 }); fs.chmodSync(d, 0o700); }
  },
};
