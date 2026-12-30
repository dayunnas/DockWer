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
function patchAgentInstallCommands(source) {
  const start = source.indexOf('const ze=h(!1),Ue=');
  const end = source.indexOf('async function ae(o){', start);
  if (start < 0 || end < 0) return source;
  const cmd = (name, baseVar, body) => name + ":'export GITHUB_BASE_URL=\"'+" + baseVar + "+'\" && " + body + "',";
  const fullCmd = (name, url) => name + ":'bash <(curl -fsSL \"" + url + "\")',";
  let replacement = 'const ze=h(!1),Ue=(()=>{const t="https://raw.githubusercontent.com/dayunnas/DockWer/main/agent",c="https://cdn.jsdelivr.net/gh/dayunnas/DockWer@main/agent";return{';
  replacement += fullCmd('fullNodeNormal', 'https://raw.githubusercontent.com/dayunnas/DockWer/main/agent/install-dockwer-node-docker.sh');
  replacement += fullCmd('fullNodeCdn', 'https://cdn.jsdelivr.net/gh/dayunnas/DockWer@main/agent/install-dockwer-node-docker.sh');
  replacement += cmd('normal', 't', 'bash <(curl -fsSL "$GITHUB_BASE_URL/install-dockwer-agent.sh")');
  replacement += cmd('cdn', 'c', 'bash <(curl -fsSL "$GITHUB_BASE_URL/install-dockwer-agent.sh")');
  replacement += cmd('dockerNormal', 't', 'bash <(curl -fsSL "$GITHUB_BASE_URL/install-dockwer-agent-docker.sh")');
  replacement += cmd('dockerCdn', 'c', 'bash <(curl -fsSL "$GITHUB_BASE_URL/install-dockwer-agent-docker.sh")');
  replacement += cmd('normalMac', 't', 'curl -fsSL "$GITHUB_BASE_URL/install-dockwer-agent-macos.sh" -o /tmp/install-dockwer-agent-macos.sh && bash /tmp/install-dockwer-agent-macos.sh');
  replacement += cmd('cdnMac', 'c', 'curl -fsSL "$GITHUB_BASE_URL/install-dockwer-agent-macos.sh" -o /tmp/install-dockwer-agent-macos.sh && bash /tmp/install-dockwer-agent-macos.sh');
  replacement += cmd('dockerMacNormal', 't', 'curl -fsSL "$GITHUB_BASE_URL/install-dockwer-agent-docker.sh" -o /tmp/install-dockwer-agent-docker.sh && bash /tmp/install-dockwer-agent-docker.sh');
  replacement += cmd('dockerMacCdn', 'c', 'curl -fsSL "$GITHUB_BASE_URL/install-dockwer-agent-docker.sh" -o /tmp/install-dockwer-agent-docker.sh && bash /tmp/install-dockwer-agent-docker.sh');
  replacement += '}})();';
  return source.slice(0, start) + replacement + ';' + source.slice(end);
}
const assetDir = path.join(root, 'assets');
for (const name of fs.readdirSync(assetDir)) {
  const file = path.join(assetDir, name);
  if (!name.endsWith('.js')) continue;
  let source = fs.readFileSync(file, 'utf8');
  let next = source;
  if (name.startsWith('default-')) {
    next = next.replace('C=w("https://github.com")', 'C=w("https://github.com/dayunnas/DockWer")');
  }
  if (name.startsWith('agents-') && (next.includes('const ze=h(!1),Ue={') || next.includes('const ze=h(!1),Ue=(()=>{'))) {
    next = patchAgentInstallCommands(next);
    next = next.replaceAll('ae("dockerNormal")', 'ae("fullNodeNormal")').replaceAll('ae("dockerCdn")', 'ae("fullNodeCdn")');
    for (const [a, b] of [
      ['Docker 安装 (常规源)', '完整节点 (常规源)'],
      ['Docker 安装 (国内源)', '完整节点 (国内源)'],
      ['"Docker 安装"', '"完整节点安装 (Docker)"'],
      ['二进制安装', '轻量 Agent (二进制)'],
      ['一键安装 (常规源)', '轻量 Agent (常规源)'],
      ['一键安装 (国内源)', '轻量 Agent (国内源)'],
    ]) next = next.replaceAll(a, b);
  }
  if (name.startsWith('pinned-BkkQ4RGZ')) {
    // The log viewer's execCommand fallback must place and focus its temporary
    // textarea inside the active Vuetify dialog on HTTP LAN origins.
    const oldCopy = 'catch{const e=document.createElement("textarea");e.value=t,e.style.position="fixed",e.style.opacity="0",document.body.appendChild(e),e.select(),document.execCommand("copy"),document.body.removeChild(e)}';
    const newCopy = 'catch{const e=document.createElement("textarea"),c=document.querySelector(".v-overlay--active .v-overlay__content")||document.querySelector("[role=dialog]")||document.body;e.value=t,e.style.position="fixed",e.style.opacity="1",e.style.left="0",e.style.top="0",c.appendChild(e),e.focus({preventScroll:!0}),e.select(),e.setSelectionRange(0,e.value.length),document.execCommand("copy"),c.removeChild(e)}';
    next = next.replace(oldCopy, newCopy);
  }
  if (name.startsWith('icons-') && next.includes('Ve(Be.value,s=>')) {
    // The app scrolls BODY, while the bundled virtualizer listens on window.
    // Virtualization therefore only ever renders the first 17 rows. Icons are
    // a small local collection; render the full filtered list directly.
    const startMarker = 'g("div",{ref_key:"listContainerRef",ref:w,class:"virtual-icon-list"';
    const endMarker = ']),_:1})]),_:1})]),_:1})]),_:1})):(_(),D(re,{key:1}';
    const s = next.indexOf(startMarker);
    const e = s >= 0 ? next.indexOf(endMarker, s) : -1;
    if (s >= 0 && e >= 0) {
      let block = next.slice(s, e);
      block = block.replace('style:xe({height:`${Re.value}px`,position:"relative"})', 'style:{width:"100%",contain:"none"}');
      block = block.replace('Ve(Be.value,s=>', 'Ve(j.value,s=>');
      block = block.replace('key:s.icon.name,class:"virtual-icon-row",style:xe({position:"absolute",top:0,left:0,width:"100%",height:`${s.virtualRow.size}px`,transform:`translateY(${s.offsetY}px)`})', 'key:s.name,class:"virtual-icon-row",style:{position:"relative",height:"56px"}');
      block = block.replaceAll('s.icon', 's');
      next = next.slice(0, s) + block + next.slice(e);
    }
  }
  if (next !== source) fs.writeFileSync(file, next, 'utf8');
}
console.log(`[brand] rebranded ${changed} public files as DockWer`);
