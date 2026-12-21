const assert = require("node:assert/strict");
const { spawn, execFileSync } = require("node:child_process");
const fs = require("node:fs");
const https = require("node:https");
const os = require("node:os");
const path = require("node:path");

const [binary, go] = process.argv.slice(2);
if (!binary || !go) throw new Error("Usage: node verify-cli.cjs <stage01-check> <go executable>");
const scratch = fs.mkdtempSync(path.join(os.tmpdir(), "hashcrab-cli-comparison-"));
const evidence = path.join(scratch, "demo");
const demo = spawn(binary, ["--config", "config/lab.yaml", "--out", evidence, "--serve"], { stdio: ["ignore", "pipe", "pipe"] });

function ready() {
  return new Promise((resolve, reject) => {
    let output = "";
    const timeout = setTimeout(() => reject(new Error("Demo not ready")), 30000);
    demo.once("error", reject);
    demo.once("exit", code => { clearTimeout(timeout); reject(new Error("Demo stopped (" + code + ")")); });
    demo.stdout.on("data", data => {
      output += data;
      const origin = output.match(/Test HTTPS: (https:\/\/127\.0\.0\.1:\d+)/);
      const password = output.match(/Temporary password: ([\w-]+)/);
      const release = output.match(/Release: ([^\r\n]+)[\r\n]/);
      if (!origin || !password || !release) return;
      clearTimeout(timeout);
      resolve({ origin: origin[1], password: password[1], release: release[1] });
    });
  });
}

function request(origin, endpoint, options, body) {
  return new Promise((resolve, reject) => {
    const opts = { ca: fs.readFileSync(path.join(evidence, "demo-certificate.pem")), ...options };
    const req = https.request(origin + endpoint, opts, res => {
      res.setEncoding("utf8");
      let data = "";
      res.on("data", chunk => { data += chunk; });
      res.on("end", () => resolve({ code: res.statusCode, headers: res.headers, data }));
    });
    req.on("error", reject);
    req.setTimeout(6000, () => req.destroy(new Error("Local HTTPS timeout")));
    req.end(body);
  });
}

(async () => {
  try {
    const { origin, password, release } = await ready();
    const form = new URLSearchParams({ username: "owner", password }).toString();
    const login = await request(origin, "/login", { method: "POST", headers: { "Content-Type": "application/x-www-form-urlencoded", "Content-Length": Buffer.byteLength(form) } }, form);
    assert.equal(login.code, 303);
    const cookie = login.headers["set-cookie"][0].split(";")[0];
    const response = await request(origin, "/api/control/v1/reports/baseline?window=A", { headers: { Cookie: cookie } });
    assert.equal(response.code, 200);
    const dir = path.dirname(release);
    const db = fs.readdirSync(dir).filter(name => name.startsWith("scenario-A-"))
      .map(name => path.join(dir, name, "stage01.sqlite"))
      .sort((a, b) => fs.statSync(b).mtimeMs - fs.statSync(a).mtimeMs)[0];
    assert.ok(db);
    const config = path.join(scratch, "lab.yaml");
    const source = fs.readFileSync("config/lab.yaml", "utf8");
    const isolated = source.replace("path: runtime/hashcrab.db", "path: '" + db.replaceAll("\\", "/") + "'");
    assert.notEqual(isolated, source);
    fs.writeFileSync(config, isolated);
    const stdout = execFileSync(go, ["run", "./cmd/hashcrab", "report", "--config", config, "--window", "A", "--persist"], { encoding: "utf8" });
    const cli = JSON.parse(stdout);
    assert.deepEqual(cli, JSON.parse(response.data));
    console.log("CLI and HTTPS API agree for window A, run " + cli.observation.runId + ", SHA-256 " + cli.payloadHash);
  } finally {
    demo.kill();
  }
})().catch(error => { console.error(error.message); process.exitCode = 1; });
