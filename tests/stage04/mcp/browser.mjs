import assert from 'node:assert/strict';
import { chromium } from 'playwright-core';
import { readFileSync, writeFileSync } from 'node:fs';
import { resolve } from 'node:path';

const [mode, base, hostOrWindow, input, out] = process.argv.slice(2);
const password = process.env.HASHCRAB_BROWSER_PASSWORD;
const browser = await chromium.launch({
  executablePath: process.env.HASHCRAB_CHROMIUM || undefined,
  args: mode === 'pair' ? [`--host-resolver-rules=MAP * 127.0.0.1, EXCLUDE localhost`, '--no-proxy-server'] : []
});
try {
  if (mode === 'pair') {
    const manifest = JSON.parse(readFileSync(input, 'utf8'));
    const roles = Object.fromEntries(manifest.hosts.filter(role => role.variant).map(role => [role.variant, role.host]));
    const port = new URL(base).port;
    const context = await browser.newContext({ ignoreHTTPSErrors: true, javaScriptEnabled: false, viewport: { width: 1440, height: 1000 } });
    const pages = {};
    for (const variant of ['v1', 'v0']) {
      const page = await context.newPage();
      const response = await page.goto(`https://${roles[variant]}:${port}${manifest.pairs[0].path}`);
      assert.equal(response.status(), 200);
      assert.ok(await page.locator('article').isVisible());
      await page.screenshot({ path: resolve(out, `pair-${variant}.png`) });
      pages[variant] = await page.locator('body').innerText();
    }
    assert.equal(pages.v1, pages.v0);
    const perfContext = await browser.newContext({ ignoreHTTPSErrors: true, viewport: { width: 1440, height: 1000 } });
    await perfContext.addInitScript(() => {
      const render = globalThis.hashcrabLabRender = { lcp: null, cls: 0 };
      new PerformanceObserver(list => {
        for (const item of list.getEntries()) render.lcp = item.startTime;
      }).observe({ type: 'largest-contentful-paint', buffered: true });
      new PerformanceObserver(list => {
        for (const item of list.getEntries()) if (!item.hadRecentInput) render.cls += item.value;
      }).observe({ type: 'layout-shift', buffered: true });
    });
    const page = await perfContext.newPage();
    await page.bringToFront();
    const cdp = await perfContext.newCDPSession(page);
    await cdp.send('Network.enable');
    await cdp.send('Network.setCacheDisabled', { cacheDisabled: true });
    await cdp.send('Network.emulateNetworkConditions', {
      offline: false, latency: 35, downloadThroughput: 1_000_000, uploadThroughput: 256_000
    });
    await cdp.send('Emulation.setCPUThrottlingRate', { rate: 4 });
    const measurements = [];
    const heads = [];
    const requests = new Set();
    const allowed = new Set(Object.values(roles));
    page.on('request', request => requests.add(new URL(request.url()).hostname));
    for (const [index, pair] of manifest.pairs.entries()) {
      for (let n = 0; n < 5; n++) {
        const order = (index + n) % 2 ? ['v0', 'v1'] : ['v1', 'v0'];
        for (const variant of order) {
          const response = await page.goto(`https://${roles[variant]}:${port}${pair.path}`);
          assert.equal(response.status(), 200);
          await page.waitForFunction(() => globalThis.hashcrabLabRender?.lcp != null, null,
            { polling: 25, timeout: 1200 }).catch(error => {
            if (error.name !== 'TimeoutError') throw error;
          });
          const timing = await page.evaluate(async () => {
            await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
            const entry = performance.getEntriesByType('navigation')[0];
            return {
              firstByte: entry.responseStart - entry.requestStart,
              html: entry.decodedBodySize,
              wire: entry.encodedBodySize,
              load: entry.domContentLoadedEventEnd - entry.startTime,
              lcp: globalThis.hashcrabLabRender.lcp,
              cls: globalThis.hashcrabLabRender.cls
            };
          });
          measurements.push({ id: pair.pairId, variant, repetition: n + 1, ...timing });
          if (n === 0) {
            const head = (await response.text()).match(/<head>[\s\S]*?<\/head>/)?.[0];
            assert.ok(head, 'published HTML must contain a head');
            heads.push({ id: pair.pairId, variant, head });
          }
        }
      }
      if (index % 12 === 11) writeFileSync(resolve(out, 'browser-loads.json'), JSON.stringify(measurements, null, 2) + '\n');
    }
    assert.deepEqual([...requests].filter(host => !allowed.has(host)), []);
    assert.equal(heads.length, manifest.pairs.length * 2);
    for (const { id, variant, head } of heads) {
      const parseMs = await page.evaluate(fragment => {
        const parser = new DOMParser();
        const iterations = 24;
        const start = performance.now();
        for (let i = 0; i < iterations; i++) parser.parseFromString(fragment, 'text/html');
        return (performance.now() - start) / iterations;
      }, head);
      const sample = measurements.find(item => item.id === id && item.variant === variant && item.repetition === 1);
      sample.headBytes = Buffer.byteLength(head);
      sample.headParseMS = parseMs;
    }
    const percentile = (items, key) => {
      const observed = items.map(item => item[key]).filter(Number.isFinite).sort((a, b) => a - b);
      return observed[Math.ceil(observed.length * 0.75) - 1] ?? null;
    };
    const result = { screenshots: 2, visibleTextIdentical: true, javascriptEnabled: false, viewports: [1440],
      conditions: { latencyMs: 35, downloadBytesPerSecond: 1_000_000, cpuSlowdown: 4 },
      coldLoads: measurements.length, p75: {} };
    for (const variant of ['v0', 'v1']) {
      const group = measurements.filter(item => item.variant === variant);
      result.p75[variant] = Object.fromEntries(['firstByte', 'html', 'wire', 'load', 'lcp', 'cls', 'headBytes', 'headParseMS'].map(field => [field, percentile(group, field)]));
      result.p75[variant].lcpSamples = group.filter(item => item.lcp !== null).length;
      result.p75[variant].headSamples = group.filter(item => Number.isFinite(item.headParseMS)).length;
    }
    const first = result.p75.v0.firstByte;
    const second = result.p75.v1.firstByte;
    result.latencyBudgetPassed = Math.abs(first - second) <= 50 || Math.max(first, second) <= 1.2 * Math.min(first, second);
    result.lcpComplete = ['v0','v1'].every(variant => result.p75[variant].lcpSamples === 360);
    writeFileSync(resolve(out, 'browser-loads.json'), JSON.stringify(measurements, null, 2) + '\n');
    console.log(JSON.stringify(result));
  } else {
    const context = await browser.newContext({ viewport: { width: 1440, height: 1000 } });
    const window = hostOrWindow;
    const path = `/twins?window=${encodeURIComponent(window)}`;
    const anonymous = await context.request.get(base + '/api/control/v1/twins?window=' + encodeURIComponent(window), { maxRedirects: 0 });
    assert.equal(anonymous.status(), 401);
    const page = await context.newPage();
    await page.goto(base + path);
    assert.ok(page.url().endsWith('/login'));
    const signIn = async (username) => {
      await page.goto(base + '/login');
      await page.locator('[name=username]').fill(username);
      await page.locator('[name=password]').fill(password);
      await page.locator('button[type=submit]').click();
      await page.goto(base + path);
      await page.getByRole('heading', { name: 'SEO/GEO · two editions' }).waitFor();
    };
    await signIn('owner');
    const source = page.getByText('No reconciled observations for this window.');
    await source.waitFor();
    const rows = page.locator('tbody tr');
    assert.equal(await rows.count(), 72);
    await page.getByRole('link', { name: 'Download CSV' }).waitFor();
    const csv = await context.request.get(base + '/api/control/v1/twins?format=csv&window=' + encodeURIComponent(window));
    assert.equal(csv.status(), 200);
    assert.equal((await csv.text()).trim().split('\n').length, 73);
    await page.screenshot({ path: resolve(out, 'panel-1440.png') });
    const first = rows.first().getByRole('link').first();
    await first.click();
    await page.waitForURL(/pair=/);
    assert.equal(await rows.count(), 1);
    await context.clearCookies();
    await page.setViewportSize({ width: 390, height: 844 });
    await signIn('readonly');
    assert.ok(await page.getByText('ReadOnly', { exact: true }).isVisible());
    assert.equal(await page.locator('body').evaluate(body => body.scrollWidth <= 390), true);
    await page.screenshot({ path: resolve(out, 'panel-390.png') });
    const skip = page.getByRole('link', { name: 'Skip to content' });
    await skip.focus();
    await page.keyboard.press('Enter');
    await page.waitForURL(/#main-content$/);
    assert.equal(await page.evaluate(() => document.activeElement.id), 'main-content');
    await page.getByRole('textbox', { name: 'Article', exact: true }).fill('no-such-pair-local-fixture');
    await page.getByRole('button', { name: 'Apply filters' }).press('Enter');
    await page.getByText('No pairs match these filters.').waitFor();
    assert.equal(await rows.count(),0);
    const closed = process.env.HASHCRAB_BROWSER_CLOSED;
    await page.goto(base + '/twins?window=' + encodeURIComponent(closed) + '&sort=requests');
    await page.getByText('CLOSED', { exact: true }).waitFor();
    const current = await context.request.get(base + '/api/control/v1/twins?window=' + encodeURIComponent(closed));
    assert.equal(current.status(),200);
    assert.equal((await current.json()).preliminary,false);
    await page.getByText('External observations', { exact: true }).click();
    await page.getByText(/google-inspection · partial.*quota.*Stale/).waitFor();
    await page.getByText('Both URLs inspected in 0 of 72 pairs.').waitFor();
    await page.getByText('Article formats and traffic costs', { exact: true }).waitFor();
    await page.getByText('IndexNow notification queue', { exact: true }).waitFor();
    await page.screenshot({ path: resolve(out, 'panel-closed.png') });
    console.log(JSON.stringify({ anonymousApi: 401, authenticatedRoles: ['Owner', 'ReadOnly'], rows: 72,
      csvRows: 72, pairNavigation: true, emptyTraffic: true, widths: [390, 1440],
      keyboardSkip: true, filteredEmpty: true, closedWindow: true, stalePartialSource: true }));
  }
} finally {
  await browser.close();
}

