// Builds the extension once per test run. DIST is what gets tested.
import path from 'node:path';
export const DIST = process.env.YGG_DIST || path.join(import.meta.dirname, '../dist');
if (!process.env.YGG_DIST) await import('../build.mjs');
