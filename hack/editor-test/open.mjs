// Opens code-server in a browser, which starts its extensions: node open.mjs <port>
import { createRequire } from 'node:module';

const { chromium } = createRequire(new URL('../../web/package.json', import.meta.url))('@playwright/test');
const browser = await chromium.launch();
const page = await browser.newPage();
await page.goto(`http://127.0.0.1:${process.argv[2]}/?folder=/home/coder/project`);
await page.waitForTimeout(12_000);
await browser.close();
