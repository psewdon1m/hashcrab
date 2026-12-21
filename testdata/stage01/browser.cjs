const assert = require("node:assert/strict");
const { spawn } = require("node:child_process");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const { chromium } = require(process.env.HASHCRAB_PLAYWRIGHT || "playwright-core");

const [binary, evidence] = process.argv.slice(2);
if (!binary || !evidence) throw new Error("Usage: node browser.cjs <stage01-check binary> <evidence directory>");
const work = fs.mkdtempSync(path.join(os.tmpdir(), "hashcrab-browser-"));
const demo = spawn(binary, ["--config", "config/lab.yaml", "--out", path.join(work, "demo"), "--serve"], { stdio: ["ignore", "pipe", "pipe"] });

function readDemo() {
  return new Promise((resolve, reject) => {
    let stdout = "";
    const timer = setTimeout(() => reject(new Error("HTTPS demo setup timed out")), 45000);
    demo.once("error", reject);
    demo.once("exit", code => { clearTimeout(timer); reject(new Error("Demo process exited: " + code)); });
    demo.stdout.on("data", chunk => {
      stdout += chunk;
      const origin = stdout.match(/Test HTTPS: (https:\/\/127\.0\.0\.1:\d+)/);
      const password = stdout.match(/Temporary password: ([\w-]+)/);
      if (!origin || !password) return;
      clearTimeout(timer);
      resolve({ origin: origin[1], password: password[1] });
    });
  });
}

async function save(page, name) {
  await page.screenshot({ path: path.join(evidence, name + ".png"), fullPage: true, animations: "disabled" });
}

async function checkWidths(page, label) {
  const width = await page.evaluate(() => ({ document: document.documentElement.scrollWidth, screen: innerWidth }));
  assert.equal(width.document, width.screen, label + " must fit viewport");
}

async function check(browser, origin, password, viewport, states) {
  const context = await browser.newContext({ viewport, ignoreHTTPSErrors: true, reducedMotion: "reduce" });
  const page = await context.newPage();
  const issues = [];
  page.on("pageerror", error => issues.push(error.message));
  await page.goto(origin + "/overview?window=A");
  assert.equal(new URL(page.url()).pathname, "/login");
  await page.locator('input[name="username"]').fill("owner");
  await page.locator('input[name="password"]').fill(password);
  await Promise.all([page.waitForURL("**/overview"), page.locator('input[name="password"]').press("Enter")]);
  await page.goto(origin + "/overview?window=A");
  await page.getByRole("heading", { name: "Nginx connections" }).waitFor();
  assert.deepEqual(await page.locator(".panel").first().locator("dd").allTextContents(), ["12","2","3","7"]);
  await checkWidths(page, "overview");
  await save(page, "overview-" + viewport.width);
  if (viewport.width === 390) {
    await page.getByRole("button", { name: "Menu" }).focus();
    await page.keyboard.press("Enter");
    assert.equal(await page.getByRole("button", { name: "Menu" }).getAttribute("aria-expanded"), "true");
    await page.keyboard.press("Escape");
    assert.equal(await page.getByRole("button", { name: "Menu" }).getAttribute("aria-expanded"), "false");
  }
  await Promise.all([page.waitForURL("**/traffic?**"),page.getByRole("link", { name: "Open traffic for this period" }).click()]);
  await page.getByRole("heading", { name: "HTTP traffic", exact: true }).waitFor();
  assert.equal(new URL(page.url()).searchParams.get("window"), "A");
  await checkWidths(page, "traffic");
  await save(page, "traffic-" + viewport.width);
  await page.locator('select[name="site"]').selectOption("site-b");
  await page.locator('select[name="status"]').selectOption("2xx");
  await page.getByRole("button", { name: "Apply filters" }).focus();
  await Promise.all([page.waitForURL(url => url.searchParams.get("site") === "site-b"),page.keyboard.press("Enter")]);
  assert.equal(new URL(page.url()).searchParams.get("site"), "site-b");
  assert.equal(new URL(page.url()).searchParams.get("status"), "2xx");
  await page.goBack();
  assert.equal(new URL(page.url()).searchParams.get("site"), null);
  await page.goForward();
  assert.equal(await page.locator('select[name="site"]').inputValue(), "site-b");
  await page.reload();
  assert.equal(await page.locator('select[name="status"]').inputValue(), "2xx");

  if (states) {
    await page.clock.install();
    await page.reload();
    await page.mouse.click(600, 220);
    const refresh = page.waitForResponse(response => response.url() === page.url() && response.request().resourceType() === "fetch");
    await page.clock.fastForward(31000);
    assert.equal((await refresh).status(), 200);
    await page.waitForFunction(() => document.querySelector("[data-refresh-status]").textContent === "Updated");
    await page.getByLabel("Auto-refresh every 30 seconds").uncheck();
    let background = 0;
    const countFetch = request => { if (request.resourceType() === "fetch") background++; };
    page.on("request", countFetch);
    await page.clock.fastForward(31000);
    assert.equal(background, 0);
    page.off("request", countFetch);
    await page.getByLabel("Auto-refresh every 30 seconds").check();
    await page.evaluate(() => Object.defineProperty(document, "hidden", {configurable: true, get: () => true}));
    page.on("request", countFetch);
    await page.clock.fastForward(31000);
    assert.equal(background, 0);
    page.off("request", countFetch);
    await page.evaluate(() => delete document.hidden);
    const failFetch = route => route.request().resourceType() === "fetch" ? route.abort("failed") : route.continue();
    await page.route("**/traffic?**", failFetch);
    await page.getByRole("button", { name: "Refresh", exact: true }).click();
    await page.waitForFunction(() => document.querySelector("[data-refresh-status]").textContent.startsWith("Stale"));
    assert.equal(await page.getByRole("heading", { name: "HTTP requests" }).count(), 1);
    await save(page, "stale");
    await page.unroute("**/traffic?**", failFetch);
    await page.getByRole("button", { name: "Refresh", exact: true }).click();
    await page.waitForFunction(() => document.querySelector("[data-refresh-status]").textContent === "Updated");
  }

  await page.goto(origin + "/experiments?window=A");
  await page.getByRole("heading", { name: "Site × package" }).waitFor();
  const gate = page.getByRole("region", {name:"Window sufficiency · 3 content sites on 1 domain"});
  assert.equal(await gate.getByText("reached_sites", {exact:true}).count(), 1);
  assert.equal(await page.getByText("reached_domains", {exact:true}).count(), 0);
  assert.equal(await page.getByRole("region", { name: "Site × package" }).locator("tbody tr").count(), 9);
  await checkWidths(page, "experiment");
  await save(page, "experiment-" + viewport.width);
  if (states) {
    await page.goto(origin + "/experiments?window=empty");
    await page.getByText("No completed calculation for the selected window.").waitFor();
    await save(page, "empty");
    await page.goto(origin + "/traffic?window=A&range=1h");
    await page.getByText("No traffic observations in this period.", {exact:true}).waitFor();
    assert.equal(await page.getByRole("heading", {name:"Requests over time"}).count(),0);
    assert.equal(await page.locator("meter").count(),0);
    await save(page, "traffic-unobserved");
  }
  await page.goto(origin + "/reports?window=A");
  await page.getByRole("link", { name: /^A ·/ }).click();
  await page.getByRole("heading", { name: "Frozen report · A" }).waitFor();
  assert.equal(await page.getByRole("link", { name: "Open authorized JSON" }).count(), 1);
  if (states) {
    await page.goto(origin + "/traffic?window=A");
    const cookies = await context.cookies();
    await context.clearCookies();
    await page.getByRole("button", { name: "Refresh", exact: true }).click();
    await page.waitForFunction(() => document.querySelector("[data-refresh-status]").textContent.startsWith("Session expired"));
    await context.addCookies(cookies);
    await page.goto(origin + "/reports?window=A");
  }
  if (viewport.width === 390) await page.getByRole("button", { name: "Menu" }).click();
  await page.getByRole("button", { name: "Sign out" }).click();
  assert.equal(new URL(page.url()).pathname, "/login");
  assert.deepEqual(issues, []);
  await context.close();
}

(async () => {
  let browser;
  try {
    const { origin, password } = await readDemo();
    fs.mkdirSync(evidence, { recursive: true });
    browser = await chromium.launch({ executablePath: process.env.HASHCRAB_CHROMIUM || undefined });
    await check(browser, origin, password, { width: 1440, height: 1000 }, true);
    await check(browser, origin, password, { width: 390, height: 844 }, false);
    const result = { result: "PASS", browser: browser.version(), widths: [390, 1440], states: ["empty", "unobserved traffic", "normal", "stale", "recovered", "frozen report"], interactions: ["HTTPS login", "keyboard", "mobile menu", "filters", "back", "forward", "reload", "30-second refresh", "disable refresh", "pause hidden tab", "session expiry notice", "logout"] };
    fs.writeFileSync(path.join(evidence, "browser.json"), JSON.stringify(result, null, 2) + "\n");
    console.log(JSON.stringify(result));
  } finally {
    if (browser) await browser.close();
    demo.kill();
  }
})().catch(error => { console.error(error.message); process.exitCode = 1; });
