import { chromium } from 'playwright-core';
import fs from 'node:fs';

const base = process.env.DOCKWER_URL || 'http://127.0.0.1:9028';
fs.mkdirSync('screens/pages', { recursive: true });
const browser = await chromium.launch({
  executablePath: 'C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe',
  headless: true,
});
const context = await browser.newContext({ viewport: { width: 1600, height: 1000 }, deviceScaleFactor: 1 });
const page = await context.newPage();
let routeErrors = [], badResponses = [];
page.on('console', (msg) => { if (msg.type() === 'error') routeErrors.push(msg.text().slice(0, 500)); });
page.on('pageerror', (err) => routeErrors.push('PAGEERROR ' + err.message));
page.on('response', (res) => { if (res.status() >= 400) badResponses.push(`${res.status()} ${res.request().method()} ${res.url().replace(base, '')}`); });

await page.goto(base + '/login', { waitUntil: 'networkidle' });
await page.locator('input[name="username"]').fill('admin');
await page.locator('input[name="password"]').fill('password');
await page.locator('button[type="submit"]').click();
await page.waitForTimeout(3500);
console.log('logged in at', page.url());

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
for (const [name, route] of routes) {
  routeErrors = []; badResponses = [];
  await page.goto(`${base}/#${route}`, { waitUntil: 'domcontentloaded' });
  await page.waitForTimeout(2600);
  const info = await page.evaluate(() => {
    const text = document.body.innerText.replace(/\n+/g, ' | ');
    return { url: location.href, title: document.title, len: text.length, snippet: text.slice(0, 220) };
  });
  await page.screenshot({ path: `screens/pages/${name}.png`, fullPage: false });
  console.log(`\n### ${name} -> ${info.url}\n  text(${info.len}): ${info.snippet}`);
  if (routeErrors.length) console.log('  console:', [...new Set(routeErrors)].slice(0, 6));
  if (badResponses.length) console.log('  bad:', [...new Set(badResponses)].slice(0, 15));
}
await browser.close();
