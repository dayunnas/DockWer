import { chromium } from 'playwright-core';
import fs from 'node:fs';

const base = process.env.DOCKWER_URL || 'http://127.0.0.1:9028';
fs.mkdirSync('screens', { recursive: true });
const browser = await chromium.launch({
  executablePath: 'C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe',
  headless: true,
});
const context = await browser.newContext({ viewport: { width: 1600, height: 1000 }, deviceScaleFactor: 1 });
const page = await context.newPage();
const errors = [];
const badResponses = [];
page.on('console', (msg) => { if (msg.type() === 'error') errors.push(msg.text()); });
page.on('pageerror', (err) => errors.push('PAGEERROR ' + err.message));
page.on('response', (res) => { if (res.status() >= 400) badResponses.push(`${res.status()} ${res.request().method()} ${res.url()}`); });

await page.goto(base + '/login', { waitUntil: 'networkidle' });
await page.waitForTimeout(1200);
await page.screenshot({ path: 'screens/01-login.png', fullPage: false });
await page.locator('input[name="username"]').fill('admin');
await page.locator('input[name="password"]').fill('password');
await page.locator('button[type="submit"]').click();
await page.waitForTimeout(4500);
console.log('after login url:', page.url());
await page.screenshot({ path: 'screens/02-dashboard.png', fullPage: false });
console.log('title:', await page.title());
const text = await page.locator('body').innerText();
console.log('body snippet:', text.slice(0, 600).replace(/\n+/g, ' | '));
console.log('console errors:', errors.length, errors.slice(0, 15));
console.log('bad responses:', [...new Set(badResponses)].slice(0, 40));
await browser.close();
