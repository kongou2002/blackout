// Captures the README screenshots and the share card from a running build (npm run preview).
//   npm run screenshots -- [baseUrl] [outDir]
// The page defaults to Live data; the README shots pin the frozen snapshot unless baseUrl names one.
// Uses the locally installed Google Chrome (CHROME env var overrides the path).
import { chromium } from 'playwright-core';
import { writeFileSync } from 'node:fs';

const baseURL = new URL(process.argv[2] || 'http://127.0.0.1:4391/');
if (!baseURL.searchParams.has('snapshot')) baseURL.searchParams.set('snapshot', '2026-12-12-19h-071cc0aa');
const base = baseURL.href;
const out = process.argv[3] || process.cwd() + '/docs/';
const browser = await chromium.launch({
  executablePath: process.env.CHROME || '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome', headless: true,
});
const page = await browser.newPage({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 1 });
const errors: string[] = [];
page.on('console', m => { if (m.type() === 'error') errors.push(m.text()); });
page.on('pageerror', e => errors.push(String(e)));
await page.goto(base, { waitUntil: 'networkidle' });
await page.waitForSelector('#tiles i');
await page.evaluate(() => document.getElementById('switch')?.scrollIntoView());
await page.waitForTimeout(700);
await page.screenshot({ path: out + 'shot-1-switch.png' });
await page.evaluate(() => document.getElementById('findings')?.scrollIntoView());
await page.waitForTimeout(300);
await page.screenshot({ path: out + 'shot-2-findings.png' });
await page.evaluate(() => document.getElementById('matrix')?.scrollIntoView());
await page.locator('#table .badge.lost').first().locator('xpath=ancestor::tr').locator('[data-mint]').click();
await page.waitForTimeout(400);
await page.screenshot({ path: out + 'shot-3-evidence.png' });
await page.keyboard.press('Escape');
await page.evaluate(() => window.scrollTo(0, 0));
await page.waitForTimeout(200);
await page.screenshot({ path: out + 'shot-0-hero.png' });
await page.click('#share');
await page.waitForTimeout(500);
const card = await page.locator('.card-preview').getAttribute('src');
writeFileSync(out + 'share-card.png', Buffer.from((card ?? '').split(',')[1] ?? '', 'base64'));
await page.screenshot({ path: out + 'shot-4-share.png' });
console.log('url', page.url());
console.log('console errors', errors.length ? errors : 'none');
await browser.close();
