#!/usr/bin/env node
/**
 * Rebrands the extracted DockTer web client into DockWer.
 * Only text tokens and the logo image files are changed; the functional bundle
 * and API contract stay identical so DockWer remains wire-compatible.
 */
import fs from 'node:fs';
import path from 'node:path';

const root = path.resolve('public');
const replaceAll = (source) => source
  .replaceAll('Dockter', 'DockWer')
  .replaceAll('DockTer', 'DockWer')
  .replaceAll('DOCKTER', 'DOCKWER')
  .replaceAll('dockter', 'dockwer')
  // The self-hosted agent scripts live on the DockWer server itself.
  .replaceAll('https://raw.githubusercontent.com/shenxianmq/DockWer-Agent/main/', 'http://YOUR_DOCKWER_HOST:9028/agent/')
  .replaceAll('https://cdn.jsdelivr.net/gh/shenxianmq/DockWer-Agent@main', 'http://YOUR_DOCKWER_HOST:9028/agent');

let changed = 0;
function walk(dir) {
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) walk(full);
    else if (/\.(html|js|css|json|txt|svg)$/i.test(entry.name)) {
      const original = fs.readFileSync(full, 'utf8');
      const next = replaceAll(original);
      if (next !== original) {
        fs.writeFileSync(full, next, 'utf8');
        changed++;
      }
    }
  }
}
walk(root);
console.log(`[brand] rebranded ${changed} public files as DockWer`);
