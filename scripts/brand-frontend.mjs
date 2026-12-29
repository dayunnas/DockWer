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
// The original log viewer's execCommand fallback relies on select() focusing
// the temporary textarea. On HTTP LAN origins some Edge builds keep focus on
// the toolbar button, so force focus and selection explicitly.
const pinnedLogBundle = path.join(root, 'assets', 'pinned-BkkQ4RGZ.v150.js');
if (fs.existsSync(pinnedLogBundle)) {
  const original = fs.readFileSync(pinnedLogBundle, 'utf8');
  const oldCopy = 'catch{const e=document.createElement("textarea");e.value=t,e.style.position="fixed",e.style.opacity="0",document.body.appendChild(e),e.select(),document.execCommand("copy"),document.body.removeChild(e)}';
  const newCopy = 'catch{const e=document.createElement("textarea"),c=document.querySelector(".v-overlay--active .v-overlay__content")||document.querySelector("[role=dialog]")||document.body;e.value=t,e.style.position="fixed",e.style.opacity="1",e.style.left="0",e.style.top="0",c.appendChild(e),e.focus({preventScroll:!0}),e.select(),e.setSelectionRange(0,e.value.length),document.execCommand("copy"),c.removeChild(e)}';
  if (original.includes(oldCopy)) fs.writeFileSync(pinnedLogBundle, original.replace(oldCopy, newCopy), 'utf8');
}
console.log(`[brand] rebranded ${changed} public files as DockWer`);

