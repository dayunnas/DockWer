import { chromium } from 'playwright-core';
import fs from 'node:fs';

const base = process.env.DOCKWER_URL || 'http://127.0.0.1:9028';
const screens = process.env.DOCKWER_SCREENS || 'screens-real';
fs.mkdirSync(screens, { recursive: true });
const launchOpts = { headless: true };
if (process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE) launchOpts.executablePath = process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE;
const browser = await chromium.launch(launchOpts);
const context = await browser.newContext({ viewport: { width: 1600, height: 1000 }, deviceScaleFactor: 1 });
const page = await context.newPage();
let pageErrors = [], consoleErrors = [], badResponses = [];
page.on('console', (msg) => { if (msg.type() === 'error') consoleErrors.push(msg.text().slice(0, 500)); });
page.on('pageerror', (err) => pageErrors.push('PAGEERROR ' + err.message));
page.on('response', (res) => { if (res.status() >= 400) badResponses.push(`${res.status()} ${res.request().method()} ${res.url().replace(base, '')}`); });

await page.goto(base + '/login', { waitUntil: 'networkidle' });
await page.locator('input[name="username"]').fill('admin');
await page.locator('input[name="password"]').fill('password');
await page.locator('button[type="submit"]').click();
await page.waitForTimeout(3500);
if (await page.locator('input[name="password"]').count()) throw new Error('Login failed in browser: ' + page.url());
console.log('Logged in:', page.url());

const routes = [
  ['dashboard', '/dashboard'],
  ['containers', '/containers'],
  ['compose', '/compose'],
  ['agents', '/agents'],
  ['file-manager', '/file-manager'],
  ['icons', '/icons'],
  ['images', '/images'],
  ['networks', '/networks'],
  ['volumes', '/volumes'],
  ['ports', '/ports'],
  ['logs', '/logs'],
  ['tasks', '/tasks'],
  ['settings', '/settings'],
  ['groups', '/groups'],
  ['backgrounds', '/backgrounds'],
  ['notification', '/notification'],
  ['docker-settings', '/docker-settings'],
];

const report = [];
for (const [name, route] of routes) {
  pageErrors = []; consoleErrors = []; badResponses = [];
  await page.goto(`${base}/#${route}`, { waitUntil: 'domcontentloaded' });
  await page.waitForTimeout(2200);
  const info = await page.evaluate(() => {
    const text = document.body.innerText.replace(/\n+/g, ' | ');
    return { url: location.href, title: document.title, len: text.length, snippet: text.slice(0, 200) };
  });
  await page.screenshot({ path: `${screens}/${name}.png`, fullPage: false });
  const rec = { name, route, ...info, pageErrors: [...new Set(pageErrors)], consoleErrors: [...new Set(consoleErrors)].slice(0, 8), badResponses: [...new Set(badResponses)].slice(0, 20) };
  report.push(rec);
  console.log(`\n### ${name} -> ${info.url}\n  text(${info.len}): ${info.snippet}`);
  if (rec.pageErrors.length) console.log('  page errors:', rec.pageErrors);
  if (rec.consoleErrors.length) console.log('  console:', rec.consoleErrors);
  if (rec.badResponses.length) console.log('  bad:', rec.badResponses);
}
fs.writeFileSync(`${screens}/report.json`, JSON.stringify(report, null, 2));
await browser.close();

const fatal = report.filter((r) => r.pageErrors.length || r.badResponses.some((b) => /^5\d\d /.test(b)));
if (fatal.length) {
  console.error(`\nUI verification found ${fatal.length} routes with page errors or 5xx responses: ${fatal.map((r) => r.name).join(', ')}`);
  process.exit(1);
}
console.log(`\nUI verification passed for ${routes.length} routes (no page errors / 5xx responses).`);
