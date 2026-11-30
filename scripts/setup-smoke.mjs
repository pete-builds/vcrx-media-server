#!/usr/bin/env node
// Drives first-run setup in headless Chrome against a server with no account,
// as scripts/setup-smoke.sh starts one: a new browser lands on Set up, a
// mismatched password is caught before anything is sent, a good form makes the
// admin and lands on Settings > Libraries signed in, and once set up a fresh
// browser gets the ordinary sign-in form, never Set up again.
//
//   scripts/setup-smoke.sh                 (builds and starts the server too)
//   node scripts/setup-smoke.mjs <base-url>
//
// CHROME may name the browser binary; VCRX_SMOKE_SHOT=<file.png> saves the setup screen,
// VCRX_SMOKE_LIBSHOT=<file.png> the add-library form with a folder chosen. Talks to Chrome over --remote-debugging-pipe.

import { spawn } from "node:child_process";
import { existsSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

const base = (process.argv[2] || "http://127.0.0.1:3753").replace(/\/$/, "");
const chrome = process.env.CHROME || [
  "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
  "/usr/bin/google-chrome", "/usr/bin/google-chrome-stable", "/usr/bin/chromium", "/usr/bin/chromium-browser",
  "/run/current-system/sw/bin/google-chrome",
].find((p) => existsSync(p));
if (!chrome) {
  console.error("setup-smoke: no Chrome found; set CHROME");
  process.exit(2);
}

const profile = mkdtempSync(join(tmpdir(), "vcrx-setup-smoke-"));
const args = ["--headless=new", "--remote-debugging-pipe", `--user-data-dir=${profile}`, "--no-first-run", "--window-size=1280,800", "about:blank"];
if (process.env.CI) args.unshift("--no-sandbox");
const proc = spawn(chrome, args, { stdio: ["ignore", "ignore", "pipe", "pipe", "pipe"] });
proc.stderr.on("data", () => {});

let nextId = 0;
const pending = new Map();
const listeners = [];
let buf = "";
proc.stdio[4].on("data", (chunk) => {
  buf += chunk.toString("utf8");
  let i;
  while ((i = buf.indexOf("\0")) >= 0) {
    const msg = JSON.parse(buf.slice(0, i));
    buf = buf.slice(i + 1);
    if (msg.id && pending.has(msg.id)) {
      pending.get(msg.id)(msg);
      pending.delete(msg.id);
    } else if (msg.method) {
      for (const l of listeners) l(msg);
    }
  }
});
function send(method, params = {}, sessionId) {
  const id = ++nextId;
  return new Promise((resolve, reject) => {
    pending.set(id, (m) => (m.error ? reject(new Error(`${method}: ${m.error.message}`)) : resolve(m.result)));
    proc.stdio[3].write(JSON.stringify({ id, method, params, sessionId }) + "\0");
  });
}

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const failures = [];
const fail = (what) => {
  failures.push(what);
  console.log(`  FAIL ${what}`);
};

async function main() {
  const { targetId } = await send("Target.createTarget", { url: "about:blank" });
  const { sessionId } = await send("Target.attachToTarget", { targetId, flatten: true });
  const s = (m, p) => send(m, p, sessionId);
  const exceptions = [];
  listeners.push((m) => {
    if (m.sessionId === sessionId && m.method === "Runtime.exceptionThrown") {
      const d = m.params.exceptionDetails;
      exceptions.push((d.exception && d.exception.description) || d.text);
    }
  });
  await s("Runtime.enable");
  await s("Page.enable");
  await s("Network.enable");
  const evaluate = async (expr) => {
    const r = await s("Runtime.evaluate", { expression: `(async () => { ${expr} })()`, awaitPromise: true, returnByValue: true });
    if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception?.description || r.exceptionDetails.text);
    return r.result.value;
  };
  const waitHash = async (prefix, ms = 8000) => {
    for (let t = 0; t < ms; t += 150) {
      const h = await evaluate("return location.hash;");
      if (h.startsWith(prefix)) return h;
      await sleep(150);
    }
    return evaluate("return location.hash;");
  };
  const fill = (fields) => evaluate(`
    const f = document.querySelector(".login form");
    for (const [k, v] of Object.entries(${JSON.stringify(fields)})) f.elements[k].value = v;
    f.requestSubmit();
    return true;`);

  console.log("setup: a new server opens on Set up");
  await s("Page.navigate", { url: `${base}/#/` });
  let hash = await waitHash("#/setup");
  if (!hash.startsWith("#/setup")) fail(`a new browser landed on ${hash}, not #/setup`);
  if (process.env.VCRX_SMOKE_SHOT) {
    await sleep(500);
    const { data } = await s("Page.captureScreenshot", { format: "png" });
    writeFileSync(process.env.VCRX_SMOKE_SHOT, Buffer.from(data, "base64"));
  }
  const fields = await evaluate(`return [...document.querySelectorAll(".login form input")].map((i) => i.name);`);
  if (fields.join(",") !== "display_name,username,password,confirm") fail(`setup form fields: ${fields}`);

  console.log("setup: mismatched passwords are caught in the page");
  await fill({ display_name: "Owner", username: "owner", password: "ownerpass1", confirm: "ownerpass2" });
  await sleep(300);
  const msg = await evaluate(`return document.querySelector(".login .form-error").textContent;`);
  if (!/do not match/.test(msg)) fail(`mismatch message: ${JSON.stringify(msg)}`);
  const stillOpen = await evaluate(`return (await (await fetch("/api/v1/server")).json()).setup_needed;`);
  if (stillOpen !== true) fail("a mismatched form reached the server and closed setup");

  console.log("setup: a good form makes the admin and lands on Libraries");
  await fill({ display_name: "Owner", username: "owner", password: "ownerpass1", confirm: "ownerpass1" });
  hash = await waitHash("#/settings/libraries");
  if (!hash.startsWith("#/settings/libraries")) fail(`after setup the browser is on ${hash}`);
  const me = await evaluate(`const r = await fetch("/api/v1/me"); return r.ok ? r.json() : { status: r.status };`);
  if (!me || me.username !== "owner" || !me.is_admin) fail(`after setup /me is ${JSON.stringify(me)}`);

  console.log("libraries: add one by walking the folder picker, and its first scan runs");
  const rows = (ms = 8000) => evaluate(`
    for (let t = 0; t < ${ms}; t += 150) {
      const r = [...document.querySelectorAll(".add-library .folder-picker-row")].map((b) => b.textContent);
      if (r.length) return r;
      await new Promise((ok) => setTimeout(ok, 150));
    }
    return [];`);
  const pick = (text) => evaluate(`
    const before = document.querySelector(".add-library .folder-picker-where").textContent;
    const b = [...document.querySelectorAll(".add-library .folder-picker-row")].find((x) => x.textContent.startsWith(${JSON.stringify(text)}));
    if (!b) return false;
    b.click();
    for (let t = 0; t < 8000 && document.querySelector(".add-library .folder-picker-where").textContent === before; t += 100)
      await new Promise((ok) => setTimeout(ok, 100));
    return true;`);
  const top = await rows();
  if (top.length !== 1 || !top[0].endsWith("/media")) fail(`picker top level: ${JSON.stringify(top)}`);
  else if (!(await pick(top[0]))) fail("could not open the media folder");
  const inMedia = await rows();
  // Only folders: the loose file and the dot folder the script made stay out.
  if (inMedia.join(",") !== "Films") fail(`media folder lists ${JSON.stringify(inMedia)}, want only Films`);
  if (!(await pick("Films"))) fail("no Films folder in the picker");
  const form = await evaluate(`const f = document.querySelector(".add-library");
    return { name: f.elements.name.value, kind: f.elements.kind.value, where: f.querySelector(".folder-picker-where").textContent,
      disabled: f.querySelector("button[type=submit]").disabled };`);
  if (form.name !== "Films" || form.kind !== "movie" || !form.where.endsWith("/media/Films") || form.disabled)
    fail(`form after choosing Films: ${JSON.stringify(form)}`);
  if (process.env.VCRX_SMOKE_LIBSHOT) {
    const { data } = await s("Page.captureScreenshot", { format: "png", captureBeyondViewport: true });
    writeFileSync(process.env.VCRX_SMOKE_LIBSHOT, Buffer.from(data, "base64"));
  }
  await evaluate(`document.querySelector(".add-library").requestSubmit(); return true;`);
  let lib = null;
  for (let t = 0; t < 30000; t += 500) {
    const libs = await evaluate(`return (await (await fetch("/api/v1/admin/libraries", { headers: { "X-VCRX-Client": "smoke" } })).json()).libraries;`);
    lib = libs.find((l) => l.name === "Films");
    if (lib && lib.last_scan && lib.last_scan.status !== "running") break;
    await sleep(500);
  }
  if (!lib) fail("no Films library after submitting the form");
  else if (!lib.last_scan || lib.last_scan.status !== "ok" || lib.last_scan.trigger !== "manual" || lib.item_count !== 1)
    fail(`Films after its first scan: ${JSON.stringify(lib)}`);
  const table = await evaluate(`
    for (let t = 0; t < 8000; t += 150) {
      const row = [...document.querySelectorAll("table.list tbody tr")].find((r) => r.textContent.startsWith("Films"));
      if (row && !/Scanning/.test(row.textContent)) return row.textContent;
      await new Promise((ok) => setTimeout(ok, 150));
    }
    return "";`);
  if (!/Films\s*Movies\s*1/.test(table)) fail(`Libraries table row for Films: ${JSON.stringify(table)}`);
  const reset = await rows();
  if (!(await pick(reset[0] || "/"))) fail("picker did not reset to the media folders after adding");
  const marked = await rows();
  if (!marked.some((r) => r.startsWith("Films") && r.includes("the Films library"))) fail(`Films not marked as in use: ${JSON.stringify(marked)}`);

  console.log("libraries: the form keeps focus through a redraw, and waits for a folder to open");
  // Scan now redraws the tab, as the 3 second poll during a scan does. A
  // script click leaves focus where it was, in the name box being typed in.
  const kept = await evaluate(`
    const f = document.querySelector(".add-library");
    f.elements.name.focus();
    f.elements.name.value = "typing";
    const scan = [...document.querySelectorAll("table.list tbody tr")].find((r) => r.textContent.startsWith("Films")).querySelector("button");
    scan.click();
    await new Promise((ok) => setTimeout(ok, 1500));
    return { focused: document.activeElement === f.elements.name, value: f.elements.name.value, attached: f.isConnected };`);
  if (!kept.focused || kept.value !== "typing" || !kept.attached) fail(`form after a redraw: ${JSON.stringify(kept)}`);
  const pending = await evaluate(`
    const f = document.querySelector(".add-library");
    const row = [...f.querySelectorAll(".folder-picker-row")].find((b) => b.textContent.startsWith("Films"));
    row.click();
    return f.querySelector("button[type=submit]").disabled;`);
  if (pending !== true) fail("Add library stayed on while a folder was opening");

  console.log("libraries: opening a folder while Add library is sending does not allow a second send");
  // The create request is held until this script lets it go. Meanwhile a folder
  // is opened, and only once it has finished opening (which used to turn the
  // button back on) is the button read and the form submitted again.
  const posts = await evaluate(`
    const f = document.querySelector(".add-library");
    const where = () => f.querySelector(".folder-picker-where").textContent;
    const until = async (ok) => {
      for (let t = 0; t < 8000 && !ok(); t += 50) await new Promise((r) => setTimeout(r, 50));
      return ok();
    };
    if (!(await until(() => where().endsWith("/Films")))) return { error: "picker never reached Films" };
    const realFetch = window.fetch;
    let n = 0;
    let release;
    const held = new Promise((r) => { release = r; });
    window.fetch = async (url, opts) => {
      if (String(url).endsWith("/api/v1/admin/libraries") && opts && opts.method === "POST") {
        n++;
        await held;
      }
      return realFetch(url, opts);
    };
    try {
      f.elements.name.value = "Films again";
      f.requestSubmit();
      if (!(await until(() => n === 1))) return { error: "the first create was never sent", n };
      [...f.querySelectorAll(".folder-picker-row")].find((b) => b.textContent.startsWith("Test Film")).click();
      if (!(await until(() => where().endsWith("Test Film (2001)")))) return { error: "the folder never opened", n };
      const offMidway = f.querySelector("button[type=submit]").disabled;
      f.requestSubmit();
      await new Promise((r) => setTimeout(r, 300));
      const sent = n;
      release();
      await until(() => !f.elements.name.value);
      return { n: sent, offMidway };
    } finally {
      release();
      window.fetch = realFetch;
    }`);
  if (posts.n !== 1 || posts.offMidway !== true) fail(`create sends while one was out: ${JSON.stringify(posts)}`);

  console.log("setup: once set up, a new browser gets sign-in, not Set up");
  await s("Network.clearBrowserCookies");
  await s("Page.navigate", { url: `${base}/#/setup` });
  hash = await waitHash("#/login");
  if (!hash.startsWith("#/login")) fail(`a signed-out browser after setup landed on ${hash}`);
  const after = await evaluate(`return (await (await fetch("/api/v1/server")).json()).setup_needed;`);
  if (after !== false) fail(`setup_needed after setup is ${after}`);

  if (exceptions.length) fail(`page exceptions: ${exceptions.join(" | ")}`);
}

try {
  await main();
} catch (err) {
  fail(String(err && err.stack || err));
} finally {
  // Chrome keeps writing its profile for a moment after the signal, so wait
  // for it to exit before removing the folder.
  const exited = new Promise((r) => proc.once("exit", r));
  await Promise.race([send("Browser.close").catch(() => {}), sleep(2000)]);
  proc.kill();
  await Promise.race([exited, sleep(5000)]);
  try {
    rmSync(profile, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 });
  } catch (err) {
    console.log(`setup-smoke: could not remove ${profile}: ${err.code || err}`);
  }
}
if (failures.length) {
  console.log(`setup-smoke: ${failures.length} failure(s)`);
  process.exit(1);
}
console.log("setup-smoke: PASS");
