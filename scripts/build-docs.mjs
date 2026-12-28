#!/usr/bin/env node
import fs from 'node:fs';
import path from 'node:path';
import { marked } from 'marked';

const root = path.resolve('.');
const srcDir = path.join(root, 'docs-src');
const outFile = path.join(root, 'site', 'docs.html');
const order = ['0.index.md', '1.deploy.md', '2.dashboard.md', '3.containers.md', '4.compose.md', '5.agents.md', '6.icons.md', '7.frp-lucky.md'];
const displayTitles = {
  '0-index': 'DockWer 使用文档', '1-deploy': 'DockWer 部署指南', '2-dashboard': '导航页 使用教程',
  '3-containers': '容器管理使用教程', '4-compose': 'Compose 使用教程', '5-agents': 'Agent 使用教程',
  '6-icons': '图标管理使用教程', '7-frp-lucky': 'frp + Lucky 透传 IP 教程',
};
const linkMap = {
  'dockter部署.md': '1.deploy.md', '1.dockter部署.md': '1.deploy.md',
  '导航页.md': '2.dashboard.md', '2.导航页.md': '2.dashboard.md',
  '容器管理.md': '3.containers.md', '3.容器管理.md': '3.containers.md',
  'Compose.md': '4.compose.md', '4.Compose.md': '4.compose.md',
  'Agents.md': '5.agents.md', '5.Agents.md': '5.agents.md',
  '图标管理.md': '6.icons.md', '6.图标管理.md': '6.icons.md',
  'frp+lucky透传IP教程.md': '7.frp-lucky.md',
};

marked.setOptions({ gfm: true, breaks: false });
const slugOf = (file) => file.replace(/\.md$/, '').replace(/[^\w-]/g, '-');
const docs = [];
for (const file of order) {
  const full = path.join(srcDir, file);
  if (!fs.existsSync(full)) continue;
  let md = fs.readFileSync(full, 'utf8').replace(/^\uFEFF/, '');
  md = md.replace(/\((?:\.\/)?([^)]+\.md)(#[^)]*)?\)/g, (all, name, hash) => {
    const target = linkMap[name] || linkMap[path.basename(name)] || name;
    const slug = slugOf(target);
    return `(#doc-${slug}${hash || ''})`;
  });
  const slug = slugOf(file);
  const title = displayTitles[slug] || (md.match(/^#\s+(.+)$/m) || [, file])[1].trim();
  const html = marked.parse(md);
  docs.push({ file, slug, title, html });
}

const sidebar = docs.map((d, i) => `<a class="doc-link${i === 0 ? ' active' : ''}" href="#doc-${d.slug}" data-target="doc-${d.slug}"><span class="doc-index">${String(i).padStart(2, '0')}</span><span>${d.title}</span></a>`).join('\n');
const content = docs.map((d) => `<article class="doc-section" id="doc-${d.slug}">${d.html}</article>`).join('\n');

const html = `<!DOCTYPE html>
<html lang="zh-CN">
<head>
  <meta charset="UTF-8">
  <meta name="viewport" content="width=device-width, initial-scale=1.0">
  <title>DockWer Wiki · 使用文档</title>
  <link rel="icon" type="image/png" href="/site/assets/favicon.png">
  <link rel="stylesheet" href="/site/site.css">
  <link rel="stylesheet" href="/site/docs.css">
</head>
<body class="docs-body">
  <header class="site-header docs-header">
    <div class="wrap nav">
      <a class="brand" href="/home" aria-label="DockWer 首页"><img src="/site/assets/logo-dark.png" alt="DockWer"></a>
      <div class="docs-top-links">
        <a href="/home">官网首页</a>
        <a href="/home#features">核心功能</a>
        <a class="btn btn-primary btn-sm" href="/">进入控制台 <span aria-hidden="true">→</span></a>
        <button class="nav-toggle docs-toggle" aria-label="打开文档目录">☰</button>
      </div>
    </div>
  </header>
  <div class="docs-shell wrap">
    <aside class="docs-sidebar" aria-label="文档目录">
      <div class="docs-side-title">Wiki 文档</div>
      <p class="docs-side-desc">DockWer 容器管理平台完整使用指南</p>
      <label class="docs-search"><span>⌕</span><input id="doc-search" type="search" placeholder="搜索文档标题或内容…" autocomplete="off"></label>
      <nav class="docs-nav" id="docs-nav">
        ${sidebar}
      </nav>
      <div class="docs-side-foot">
        <span class="side-dot"></span> DockWer 1.0 · 与 DockTer 客户端协议兼容
      </div>
    </aside>
    <main class="docs-main" id="docs-main">
      <div class="docs-hero">
        <div class="section-kicker">Documentation</div>
        <h1>DockWer 使用文档</h1>
        <p>从首次部署到容器、Compose、Agent、文件与图标管理，再到 frp + Lucky 真实 IP 透传，这里是 DockWer 的完整手册。</p>
        <div class="docs-hero-meta"><span>最后更新：2026-12-28</span><span>适用于 DockWer 1.0</span><span>共 ${docs.length} 篇</span></div>
      </div>
      <div id="doc-content">${content}</div>
      <div class="docs-empty" id="docs-empty" hidden>没有找到匹配的文档章节，试试更短的关键词。</div>
    </main>
  </div>
  <script src="/site/docs.js"></script>
</body>
</html>
`;
fs.mkdirSync(path.dirname(outFile), { recursive: true });
fs.writeFileSync(outFile, html, 'utf8');
console.log(`[docs] generated ${outFile} with ${docs.length} sections`);
