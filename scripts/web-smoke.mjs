#!/usr/bin/env node
// Drives the web app in headless Chrome and fails on anything a person would
// notice: a page that throws, a page showing "null" or "undefined", a page
// missing its main content, a details panel without its writers, release date
// or votes, a video that does not play, search as you type that
// lists nothing, a C key or CC button that does not toggle captions, a
// picture subtitle missing from the subtitle menu or choosable there, a
// pre-roll that does not play before a movie or whose Skip does not start it, a
// loading cursor left showing once a page has loaded or not shown, a
// Continue Watching Remove control that does not remove, a
// keyboard shortcuts list that does not open, a Home feature whose Play does
// not play, season tabs that do not switch, a phone menu that does not open,
// Home rows missing (the Halloween row, with the dev server's fixed date),
// a Customize Home editor that does not hide or move a row, or an invited
// device that is not signed in by its invite, sees past its scope, reaches
// the profile picker, or survives being revoked, or a lent tape whose card does
// not print or decode to its invite, whose borrower sees more than the one
// title or cannot play it, whose owner can still play it, or whose borrower
// is not told "Be kind, rewind." when it comes back, or music that stops when
// the page changes, or a podcast or audiobook dashboard missing a row, a
// Popular subscribe that does not stick, or a search sent twice; and, given a second dev server, a friend's server that
// does not link, badge its titles on Home, play through this one, or leave
// Home when unlinked.
//
//   node scripts/web-smoke.mjs [base-url]      (default http://127.0.0.1:3751)
//   VCRX_SMOKE_PEER=http://127.0.0.1:3752 node scripts/web-smoke.mjs ...
//
// VCRX_SMOKE_PEER names a second ./scripts/dev-server.sh (its own VCRX_DEV_DIR
// and VCRX_PORT) to link to as a friend's server.
//
// Run it against ./scripts/dev-server.sh, which signs the local browser in and
// has the sample clips this expects (one plays directly, one has its audio
// converted, one has its video transcoded).
//
// Safari gets converted files as HLS. Chrome plays HLS natively too, so the
// player's HLS path runs here with Chrome telling the app it is Safari. In a
// Chrome without native HLS (or with VCRX_SMOKE_HLS=mse) the HLS stream is
// played through Media Source Extensions instead: the same segments, decoded
// by the same browser, without the player.
// CHROME may name the browser binary. Talks to Chrome over --remote-debugging-pipe,
// so it needs nothing beyond Node 20 and Chrome.

import { spawn } from "node:child_process";
import { existsSync, mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

const base = (process.argv[2] || "http://127.0.0.1:3751").replace(/\/$/, "");
const peer = (process.env.VCRX_SMOKE_PEER || "").replace(/\/$/, "");
const chrome = process.env.CHROME || [
  "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
  "/usr/bin/google-chrome", "/usr/bin/google-chrome-stable", "/usr/bin/chromium", "/usr/bin/chromium-browser",
].find((p) => existsSync(p));
if (!chrome) {
  console.error("web-smoke: no Chrome found; set CHROME");
  process.exit(2);
}

const profile = mkdtempSync(join(tmpdir(), "vcrx-smoke-"));
const args = ["--headless=new", "--remote-debugging-pipe", `--user-data-dir=${profile}`, "--no-first-run",
  "--autoplay-policy=no-user-gesture-required", "--window-size=1440,900", "--mute-audio", "about:blank"];
if (process.env.CI) args.unshift("--no-sandbox");
const proc = spawn(chrome, args, { stdio: ["ignore", "ignore", "pipe", "pipe", "pipe"] });
proc.stderr.on("data", () => {});

// The pipe protocol: JSON messages separated by NUL, written to fd 3, read from fd 4.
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
const fail = (where, what) => {
  failures.push(`${where}: ${what}`);
  console.log(`  FAIL ${what}`);
};

async function main() {
  const { targetId } = await send("Target.createTarget", { url: "about:blank" });
  const { sessionId } = await send("Target.attachToTarget", { targetId, flatten: true });
  const s = (m, p) => send(m, p, sessionId);
  let exceptions = [];
  listeners.push((m) => {
    if (m.sessionId !== sessionId) return;
    if (m.method === "Runtime.exceptionThrown") {
      const d = m.params.exceptionDetails;
      exceptions.push((d.exception && d.exception.description) || d.text);
    }
  });
  await s("Runtime.enable");
  await s("Page.enable");
  const evaluate = async (expr) => {
    const r = await s("Runtime.evaluate", { expression: `(async () => { ${expr} })()`, awaitPromise: true, returnByValue: true });
    if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception?.description || r.exceptionDetails.text);
    return r.result.value;
  };

  await s("Page.navigate", { url: `${base}/#/` });
  await sleep(2500);
  // Discover ids through the app's own session.
  const ids = await evaluate(`
    const j = (p) => fetch("/api/v1" + p).then((r) => r.json());
    const libs = (await j("/libraries")).libraries;
    const out = { libs: libs.filter((l) => l.kind !== "music" && l.kind !== "audiobook").map((l) => l.id), movie: null, show: null, direct: null,
      converted: null, transcoded: null, music: null, liveAlbum: null, alacAlbum: null, artist: null, books: null, m4b: null, mp3Book: null };
    const me = await j("/me");
    out.podcasts = !!me.podcasts;
    out.lma = !!me.live_music_archive;
    for (const l of libs) {
      if (l.kind === "audiobook") {
        out.books = l.id;
        const books = (await j("/audiobooks/libraries/" + l.id + "/books")).books;
        const by = (t) => books.find((b) => b.title === t);
        out.m4b = by("The Sample Book") ? by("The Sample Book").id : null;
        out.mp3Book = by("First Steps") ? by("First Steps").id : null;
        continue;
      }
      if (l.kind === "music") {
        out.music = l.id;
        const albums = (await j("/music/libraries/" + l.id + "/albums?limit=50")).albums;
        const live = albums.find((a) => a.live);
        out.liveAlbum = live ? live.id : null;
        out.artist = live ? live.artist_id : null;
        const alac = albums.find((a) => a.title === "Low Orbit");
        out.alacAlbum = alac ? alac.id : null;
        continue;
      }
      const items = (await j("/libraries/" + l.id + "/items?limit=50")).items;
      if (l.kind === "movie") {
        out.movie = items[0] && items[0].id;
        const by = (t) => items.find((i) => i.title === t);
        out.direct = by("Copper Valley") ? by("Copper Valley").id : null;
        out.converted = by("River Line") ? by("River Line").id : null;
        out.transcoded = by("Tin Kettle Road") ? by("Tin Kettle Road").id : null;
        out.cast = by("Harbor Lights") ? by("Harbor Lights").id : null;
      } else {
        // Quiet Street by name: it has the two seasons and the theme music the
        // checks below need, and Lantern Bay (Skip Intro) sorts before it.
        const qs = items.find((i) => i.title === "Quiet Street") || items[0];
        out.show = qs && qs.id;
      }
    }
    return out;`);

  // Put a movie in Continue Watching (a session stopped partway through), so
  // Home draws that row with its Remove controls on every pass below.
  const seeded = await evaluate(`
    const { api } = await import("/js/api.js");
    const { capabilities } = await import("/js/caps.js");
    const id = ${JSON.stringify(ids.direct || ids.movie)};
    const item = await api("/items/" + id);
    const dur = (item.versions[0] && item.versions[0].duration_ms) || 60000;
    const sess = await api("/playback/sessions", { method: "POST", body: { item_id: id, capabilities: capabilities() } });
    const ev = (type, position_ms) => api("/playback/sessions/" + sess.session_id + "/events",
      { method: "POST", body: { type, position_ms, duration_ms: dur } });
    await ev("start", 0);
    await ev("stop", Math.round(dur * 0.4));
    const row = ((await api("/home")).rows || []).find((r) => r.id === "continue_watching");
    return { id, inRow: !!(row && row.items.some((i) => i.id === id)) };`);
  const wait = (cond) => `for (let i = 0; i < 40 && !(${cond}); i++) await new Promise((r) => setTimeout(r, 150));`;
  const press = async (key, code, vk, text, modifiers = 0) => {
    await s("Input.dispatchKeyEvent", { type: text ? "keyDown" : "rawKeyDown", key, code, windowsVirtualKeyCode: vk, text, modifiers });
    await s("Input.dispatchKeyEvent", { type: "keyUp", key, code, windowsVirtualKeyCode: vk, modifiers });
  };
  // Types into the top bar search one character at a time, as a person would,
  // then waits for the suggestions to show.
  const typeSearch = async (text) => {
    await s("Page.navigate", { url: `${base}/#/` });
    await evaluate(`${wait(`document.querySelector("#view .row")`)}
      const i = document.querySelector("#search input");
      i.value = "";
      // A phone keeps the box behind the tab bar's Search, which focuses it.
      const tab = document.querySelector('#tabbar a[href="#/search"]');
      if (tab && tab.getClientRects().length) tab.click();
      else i.focus();
      ${wait(`document.activeElement === i && !document.querySelector("#view .row")`)}`);
    for (const ch of text) {
      await s("Input.insertText", { text: ch });
      await sleep(60);
    }
    return evaluate(`${wait(`document.querySelector("#search-suggest [role=option], #search-suggest .suggest-empty")`)}
      const list = document.getElementById("search-suggest");
      if (!list) return { n: 0, text: "(no list under the search box)", hidden: true, expanded: null, right: 0, scroll: 0, width: screen.width };
      const r = list.getBoundingClientRect();
      return { n: list.querySelectorAll("[role=option]").length, text: list.innerText, hidden: list.hidden,
        expanded: document.querySelector("#search input").getAttribute("aria-expanded"),
        right: r.right, scroll: document.documentElement.scrollWidth, width: screen.width };`);
  };

  // Each page: what it must show.
  const pages = [
    ["/", ".row .card"],
    ...ids.libs.map((id) => [`/library/${id}`, ".grid .card"]),
    ...ids.libs.map((id) => [`/library/${id}/collections`, ".toolbar h1"]),
    [`/item/${ids.movie}`, ".versions-admin"], // the admin version tools render too
    // Its NFO names an invented cast.
    [`/item/${ids.cast}`, ".cast-list .cast-member .cast-role"],
    [`/item/${ids.show}`, ".hero h1"],
    ["/search?q=a", ".toolbar h1"],
    ["/activity/now", ".tiles"],
    ["/activity/history", ".tabs"],
    ["/activity/stats?days=7", ".chart-box svg"],
    ["/activity/users", "table.list"],
    ["/settings/users", ".household .profile-row"],
    ["/profiles", ".picker .profile"],
    ["/settings", ".settings h1"],
    ["/settings/libraries", "table.list"],
    // The disc image, the unpacking job and the RAR set dev-server.sh leaves.
    ["/settings/libraries", "section.unplayable td"],
    ["/settings/users", ".user-summary"],
    ["/settings/home", ".layout-list li"],
    ["/row/trending", ".grid .card"],
    ["/settings/newsletter", ".newsletter-form"],
    // DLNA: off on the dev server; the form lists every library to tick.
    ["/settings/dlna", ".dlna-form .dlna-libraries input[type=checkbox]"],
    // Discovery: off on the dev server (mdns.enabled: false), following that default.
    ["/settings/discovery", ".discovery-form input[name=enabled]"],
    // IPTV providers: none on the dev server, so the list says so above the add form.
    ["/settings/iptv", ".iptv-add input[name=playlist]"],
    // Music: artists, albums, live shows, an album's tracklist, an artist, and
    // music in search results.
    ...(ids.music ? [
      [`/music/${ids.music}`, ".music-grid .artist-card"],
      [`/music/${ids.music}?view=albums`, ".music-grid .music-card"],
      [`/music/${ids.music}?view=live`, ".music-grid .live-badge"],
      [`/music/album/${ids.liveAlbum}`, ".tracklist .track .track-btn"],
      [`/music/artist/${ids.artist}`, ".music-head h1"],
      ["/search?q=tide", ".music-results .tracklist .track"],
    ] : []),
    // Audiobooks: the library's dashboard, all its covers and filters, and a book's chapters.
    ...(ids.books ? [
      [`/audiobooks/${ids.books}`, ".books-dashboard .row .book-card"],
      [`/audiobooks/${ids.books}/all`, ".book-grid .book-card"],
      [`/audiobooks/${ids.books}/all?sort=author&state=unplayed`, ".book-filters select"],
      // An address from before the dashboard, with filters, still opens the grid.
      [`/audiobooks/${ids.books}?series=Sample%20Series`, ".book-grid .book-card"],
      [`/audiobooks/book/${ids.m4b}`, ".chapters .track .track-btn"],
      [`/audiobooks/book/${ids.mp3Book}`, ".music-facts dd a"],
    ] : []),
    // Podcasts: the page with its add form (the show itself comes below).
    ...(ids.podcasts ? [["/podcasts", ".podcast-add input"]] : []),
    ["/settings/devices", ".scope-form"],
    ["/settings/friends", ".link-form"],
    ["/settings/markers", "table.list"],
    // IPTV: the dev server lists no playlists, so the page says how to add one.
    ["/live", ".empty"],
  ];
  for (const [path, selector] of pages) {
    console.log(`page #${path}`);
    exceptions = [];
    await s("Page.navigate", { url: `${base}/#${path}` });
    const res = await evaluate(`
      for (let i = 0; i < 40; i++) {
        if (document.querySelector(${JSON.stringify(selector)})) break;
        await new Promise((r) => setTimeout(r, 150));
      }
      const view = document.getElementById("view");
      const text = view ? view.innerText : "";
      const bar = document.querySelector(".load-cursor");
      return { found: !!document.querySelector(${JSON.stringify(selector)}), text,
        error: !!document.querySelector("#view .error-box"), barStuck: !!bar && !bar.hidden };`);
    if (!res.found) fail(`#${path}`, `no ${selector}`);
    if (res.error) fail(`#${path}`, `shows an error box: ${res.text.slice(0, 160).replace(/\n/g, " ")}`);
    if (res.barStuck) fail(`#${path}`, "the loading cursor is still showing after the page loaded");
    const junk = res.text.match(/\b(null|undefined|NaN)\b|\[object \w+\]/);
    if (junk) {
      const at = res.text.slice(Math.max(0, junk.index - 60), junk.index + 20).replace(/\s+/g, " ");
      fail(`#${path}`, `shows "${junk[0]}" in "...${at}..."`);
    }
    if (exceptions.length) fail(`#${path}`, `threw: ${exceptions[0]}`);
  }

  // The details panel: writers, country, release date and the votes behind
  // the rating, from Harbor Lights' NFO.
  if (ids.cast) {
    console.log("details panel facts");
    await s("Page.navigate", { url: `${base}/#/item/${ids.cast}` });
    const facts = await evaluate(`${wait(`document.querySelector(".facts")`)}
      const f = document.querySelector(".facts");
      return f ? f.innerText : "";`);
    for (const want of ["Written by", "Rafe Lindqvist", "Country", "Canada", "Released", "2001", "IMDb 8.4", "310K votes"]) {
      if (!facts.includes(want)) fail("details panel", `no "${want}" in: ${facts.slice(0, 300).replace(/\n/g, " | ")}`);
    }

    // The Google TV look: no poster in the hero, "Directed by" under the plot,
    // the director last in Cast & Crew, and the page washed in the backdrop's
    // colours once it loads (a solid navy fanart: blue must lead the base).
    console.log("details page look");
    const look = await evaluate(`${wait(`document.querySelector(".page-wash.washed")`)}
      const wash = document.querySelector(".page-wash");
      const base = wash ? getComputedStyle(wash).getPropertyValue("--wash-base").trim() : "";
      const members = [...document.querySelectorAll(".cast .cast-member")];
      const last = members[members.length - 1];
      return { poster: !!document.querySelector(".hero .poster"), directed: (document.querySelector(".hero .directed") || {}).textContent || "",
        title: (document.querySelector(".cast h2") || {}).textContent || "", washed: !!(wash && wash.classList.contains("washed")), base,
        lastName: last ? last.querySelector(".cast-name").textContent : "", lastRole: last ? (last.querySelector(".cast-role") || {}).textContent || "" : "",
        round: members[0] ? getComputedStyle(members[0].querySelector(".cast-photo")).borderRadius : "" };`);
    if (look.poster) fail("details look", "the hero still shows a poster");
    if (look.directed !== "Directed by Ines Calloway") fail("details look", `directed line is "${look.directed}"`);
    if (look.title !== "Cast & Crew") fail("details look", `cast heading is "${look.title}"`);
    if (look.lastName !== "Ines Calloway" || look.lastRole !== "Director") fail("details look", `last in Cast & Crew is ${look.lastName} / ${look.lastRole}`);
    if (look.round !== "50%") fail("details look", `cast photos are not circles (border-radius ${look.round})`);
    const rgb = (look.base.match(/\d+/g) || []).map(Number);
    if (!look.washed || rgb.length < 3 || !(rgb[2] > rgb[0] && rgb[2] > rgb[1])) fail("details look", `no blue wash from the navy fanart: washed=${look.washed} base="${look.base}"`);
  }

  // Installable: the page names a manifest whose start page is in its scope,
  // which opens standalone, with a 192 and a 512 icon and a maskable one, every
  // icon a PNG of the size it claims; and an iPhone gets its touch icon.
  console.log("manifest");
  const man = await evaluate(`
    const link = document.querySelector('link[rel="manifest"]');
    if (!link) return { why: "no manifest link in the page" };
    const r = await fetch(link.href);
    let m;
    try { m = await r.json(); } catch { return { why: "manifest is not JSON (" + r.headers.get("content-type") + ")" }; }
    const icons = [];
    for (const i of m.icons || []) {
      const res = await fetch(new URL(i.src, link.href));
      const blob = await res.blob();
      let size = "";
      try { const b = await createImageBitmap(blob); size = b.width + "x" + b.height; } catch { size = "unreadable"; }
      icons.push({ src: i.src, status: res.status, type: res.headers.get("content-type"), claimed: i.sizes, size, purpose: i.purpose || "any" });
    }
    const touch = document.querySelector('link[rel="apple-touch-icon"]');
    const t = touch ? await fetch(touch.href) : null;
    const start = new URL(m.start_url, link.href).href, scope = new URL(m.scope || ".", link.href).href;
    return { m: { display: m.display, name: m.name, short: m.short_name, bg: m.background_color, theme: m.theme_color }, inScope: start.startsWith(scope), icons,
      touch: t ? t.status + " " + t.headers.get("content-type") : "none", fit: (document.querySelector('meta[name="viewport"]') || {}).content || "",
      capable: !!document.querySelector('meta[name="apple-mobile-web-app-capable"][content="yes"]') };`);
  if (man.why) fail("manifest", man.why);
  else {
    if (man.m.display !== "standalone") fail("manifest", `display is ${man.m.display}`);
    if (!man.m.name || !man.m.short || !man.m.bg || !man.m.theme) fail("manifest", `missing a name or colour: ${JSON.stringify(man.m)}`);
    if (!man.inScope) fail("manifest", "start_url is outside scope");
    for (const i of man.icons) {
      if (i.status !== 200 || i.type !== "image/png" || i.size !== i.claimed) fail("manifest", `icon ${i.src}: ${i.status} ${i.type} ${i.size}, claims ${i.claimed}`);
    }
    for (const want of ["192x192", "512x512"]) if (!man.icons.some((i) => i.claimed === want && i.purpose.includes("any"))) fail("manifest", `no ${want} icon`);
    if (!man.icons.some((i) => i.purpose.includes("maskable"))) fail("manifest", "no maskable icon");
    if (!/^200 image\/png/.test(man.touch)) fail("manifest", `apple-touch-icon: ${man.touch}`);
    if (!/viewport-fit=cover/.test(man.fit)) fail("manifest", "viewport lacks viewport-fit=cover, so safe areas read 0");
    if (!man.capable) fail("manifest", "no apple-mobile-web-app-capable, so an iPhone opens it in Safari");
  }

  // The loading sign: a blinking green block cursor in the top left corner,
  // shown once a load passes 150 ms and gone when it ends.
  console.log("loading cursor");
  const cur = await evaluate(`
    const { loadBar } = await import("/js/dom.js");
    loadBar.show();
    await new Promise((r) => setTimeout(r, 400));
    const el = document.querySelector(".load-cursor");
    const cs = el && getComputedStyle(el);
    const r = el && el.getBoundingClientRect();
    const out = el ? { shown: !el.hidden && cs.opacity === "1", left: r.left, top: r.top, w: r.width, h: r.height,
      bg: cs.backgroundColor, anim: cs.animationName } : { shown: false };
    loadBar.hide();
    out.gone = !el || el.hidden;
    return out;`);
  if (!cur.shown) fail("loading cursor", "no cursor showed during a load");
  else {
    if (cur.left > 16 || cur.top > 16) fail("loading cursor", `cursor at ${cur.left},${cur.top}, not the top left corner`);
    if (cur.h <= cur.w) fail("loading cursor", `cursor is ${cur.w}x${cur.h}, not a block taller than wide`);
    if (cur.bg !== "rgb(0, 143, 17)") fail("loading cursor", `cursor colour ${cur.bg}, not VCRX Green`);
    if (!/cursor-blink/.test(cur.anim)) fail("loading cursor", `cursor does not blink (animation ${cur.anim})`);
  }
  if (!cur.gone) fail("loading cursor", "the cursor stayed after the load ended");

  // Fonts: the page's faces load from WOFF2. A TrueType download means a WOFF2
  // file failed and the browser fell back to three times the bytes.
  console.log("fonts");
  await s("Page.navigate", { url: "about:blank" });
  await s("Page.navigate", { url: `${base}/#/` });
  const fonts = await evaluate(`${wait(`document.querySelector("#view .row")`)}
    await document.fonts.ready;
    const names = performance.getEntriesByType("resource").map((e) => e.name).filter((n) => /\\/fonts\\//.test(n));
    return { woff2: names.filter((n) => n.endsWith(".woff2")).length, ttf: names.filter((n) => n.endsWith(".ttf")),
      faces: [...document.fonts].filter((f) => f.status === "loaded").map((f) => f.family + " " + f.weight) };`);
  if (!fonts.woff2) fail("fonts", "no WOFF2 font was loaded");
  if (fonts.ttf.length) fail("fonts", `fell back to TrueType: ${fonts.ttf.join(", ")}`);
  if (!fonts.faces.some((f) => /Inter/.test(f)) || !fonts.faces.some((f) => /Rajdhani/.test(f))) fail("fonts", `loaded faces: ${fonts.faces.join(", ") || "none"}`);

  // The same pages on a phone: nothing may be wider than the screen.
  await s("Emulation.setDeviceMetricsOverride", { width: 390, height: 844, deviceScaleFactor: 2, mobile: true });
  for (const [path, selector] of pages) {
    await s("Page.navigate", { url: `${base}/#${path}` });
    const res = await evaluate(`
      for (let i = 0; i < 40 && !document.querySelector(${JSON.stringify(selector)}); i++) await new Promise((r) => setTimeout(r, 150));
      await new Promise((r) => setTimeout(r, 200));
      // Compare with the device, not innerWidth: a phone widens its layout
      // viewport to fit overflowing content, so innerWidth always "fits".
      return { scroll: document.documentElement.scrollWidth, width: screen.width };`);
    if (res.scroll > res.width + 1) fail(`#${path} on a phone`, `page is ${res.scroll}px wide on a ${res.width}px screen`);
  }
  console.log(`phone width: ${pages.length} pages checked`);
  // The phone top bar folds the library links into a menu: they must be out
  // of the way until the menu button opens them, and reachable once it does.
  console.log("phone menu");
  exceptions = [];
  await s("Page.navigate", { url: `${base}/#/` });
  // The phone's tab bar: Home, libraries, Search and More along the bottom,
  // within the screen; More opens a sheet with Settings; the top bar's Back
  // returns from a page opened inside the app.
  const menu = await evaluate(`${wait(`document.querySelector("#view .row")`)}
    const shown = (el) => !!el && el.getClientRects().length > 0;
    const bar = document.getElementById("tabbar");
    const tabs = [...bar.querySelectorAll(".tab")].filter(shown);
    const r = bar.getBoundingClientRect();
    const btn = document.getElementById("more-btn");
    const link = () => document.querySelector('#more-sheet a[href="#/settings"]');
    const before = { bar: shown(bar), tabs: tabs.map((t) => t.textContent), bottom: Math.round(r.bottom), height: innerHeight,
      small: tabs.filter((t) => t.getBoundingClientRect().height < 44 || t.getBoundingClientRect().width < 44).length,
      topNav: shown(document.querySelector('#nav a[href="#/settings"]')), sheet: shown(link()), home: !!document.querySelector('#tabbar a.active[href="#/"]') };
    if (!btn) return { before, after: {}, noMore: true };
    btn.click();
    await new Promise((r) => setTimeout(r, 100));
    const after = { sheet: shown(link()), expanded: btn.getAttribute("aria-expanded") };
    if (link()) link().click();
    ${wait(`location.hash === "#/settings" && !shown(link()) && document.querySelector("#view .settings")`)}
    const moreLit = btn.classList.contains("active");
    const back = document.getElementById("back-btn");
    const backShown = shown(back);
    if (back) back.click();
    ${wait(`location.hash === "#/" && document.querySelector("#view .row")`)}
    return { before, after, moreLit, backShown, hash: location.hash, closed: !shown(link()), backHome: location.hash === "#/" };`);
  if (!menu.before.bar) fail("phone tab bar", "no tab bar along the bottom");
  if (!menu.before.tabs.some((t) => t === "Search") || !menu.before.tabs.some((t) => t === "More") || menu.before.tabs[0] !== "Home") {
    fail("phone tab bar", `tabs are ${JSON.stringify(menu.before.tabs)}, expected Home first, then Search and More`);
  }
  if (menu.before.tabs.length > 5) fail("phone tab bar", `${menu.before.tabs.length} tabs, more than five`);
  if (menu.noMore) fail("phone tab bar", "no More button, so Settings and the other pages are out of reach");
  else {
  if (menu.before.bottom > menu.before.height + 1) fail("phone tab bar", `the bar ends at ${menu.before.bottom}px on a ${menu.before.height}px screen`);
  if (menu.before.small) fail("phone tab bar", `${menu.before.small} tabs smaller than 44px`);
  if (!menu.before.home) fail("phone tab bar", "Home is not marked as the current tab on Home");
  if (menu.before.topNav) fail("phone tab bar", "the top bar's links still show on a phone");
  if (menu.before.sheet) fail("phone tab bar", "the More sheet shows before More is pressed");
  if (!menu.after.sheet || menu.after.expanded !== "true") fail("phone tab bar", "More did not open its sheet");
  if (!menu.closed) fail("phone tab bar", "the More sheet stayed open after choosing a page");
  if (!menu.moreLit) fail("phone tab bar", "More is not lit on Settings, a page it holds");
  if (!menu.backShown) fail("phone back", "no Back button in the top bar on Settings");
  if (!menu.backHome) fail("phone back", `Back from Settings went to ${menu.hash}, not Home`);
  }
  if (exceptions.length) fail("phone tab bar", `threw: ${exceptions[0]}`);
  const phoneSuggest = await typeSearch("riv");
  if (!phoneSuggest.n) fail("search as you type on a phone", "no suggestions");
  if (phoneSuggest.right > phoneSuggest.width + 1 || phoneSuggest.scroll > phoneSuggest.width + 1) {
    fail("search as you type on a phone", `suggestions reach ${Math.round(phoneSuggest.right)}px on a ${phoneSuggest.width}px screen`);
  }
  await press("Escape", "Escape", 27);
  await s("Emulation.clearDeviceMetricsOverride");

  // Continue Watching: the details page offers removal, and Home's Remove
  // control, pressed with a real mouse click, takes the card out without
  // opening the title or marking it watched.
  console.log(`continue watching: remove #/item/${seeded.id}`);
  exceptions = [];
  if (!seeded.inRow) {
    fail("continue watching", "a stopped session did not put the movie in Continue Watching");
  } else {
    await s("Page.navigate", { url: `${base}/#/item/${seeded.id}` });
    const offered = await evaluate(`${wait(`document.querySelector(".hero .actions")`)}
      return [...document.querySelectorAll(".hero .actions button")].some((b) => b.textContent.includes("Remove from Continue Watching"));`);
    if (!offered) fail("continue watching", "the details page has no Remove from Continue Watching button");
    await s("Page.navigate", { url: `${base}/#/` });
    const cardSel = `[data-row="continue_watching"] a.card[href="#/item/${seeded.id}"]`;
    const at = await evaluate(`${wait(`document.querySelector(${JSON.stringify(cardSel)})`)}
      const c = document.querySelector(${JSON.stringify(cardSel)});
      const b = c && c.closest(".cw-card").querySelector("button.cw-remove");
      if (!b) return null;
      b.scrollIntoView({ block: "center" });
      const r = b.getBoundingClientRect();
      const x = r.left + r.width / 2, y = r.top + r.height / 2;
      return { x, y, hit: document.elementFromPoint(x, y)?.closest("button") === b };`);
    if (!at) fail("continue watching", "no Remove control on the card");
    else {
      if (!at.hit) fail("continue watching", "the Remove control is covered by something else");
      await s("Input.dispatchMouseEvent", { type: "mouseMoved", x: at.x, y: at.y });
      await s("Input.dispatchMouseEvent", { type: "mousePressed", x: at.x, y: at.y, button: "left", clickCount: 1 });
      await s("Input.dispatchMouseEvent", { type: "mouseReleased", x: at.x, y: at.y, button: "left", clickCount: 1 });
      const res = await evaluate(`${wait(`!document.querySelector(${JSON.stringify(cardSel)})`)}
        const { api } = await import("/js/api.js");
        const item = await api("/items/${seeded.id}");
        const row = ((await api("/home")).rows || []).find((r) => r.id === "continue_watching");
        return { gone: !document.querySelector(${JSON.stringify(cardSel)}), hash: location.hash, played: item.watch.played,
          pos: item.watch.position_ms, inRow: !!(row && row.items.some((i) => i.id === ${seeded.id})) };`);
      if (!res.gone) fail("continue watching", "the card is still on Home after Remove");
      if (res.hash !== "#/") fail("continue watching", `Remove navigated to ${res.hash}`);
      if (res.inRow) fail("continue watching", "the server still lists it in Continue Watching");
      if (res.played || res.pos !== 0) fail("continue watching", `after Remove: played ${res.played}, position ${res.pos}`);
    }
  }
  if (exceptions.length) fail("continue watching", `threw: ${exceptions[0]}`);

  // Home's rows: the dev server pins Home's date to Oct 31 and seeds plays,
  // so Halloween, Trending and the others must all be there, each with at
  // least four titles, and See all must open a row's grid.
  console.log("home rows");
  exceptions = [];
  const homeRows = async () => {
    await s("Page.navigate", { url: `${base}/#/` });
    return evaluate(`${wait(`document.querySelectorAll("#view .row").length > 3`)}
      return [...document.querySelectorAll("#view .row")].map((r) => ({ id: r.dataset.row, title: r.querySelector("h2").innerText,
        cards: r.querySelectorAll("a.card").length, notes: [...r.querySelectorAll(".sub.note")].map((n) => n.innerText),
        titles: [...r.querySelectorAll("a.card .title")].map((t) => t.innerText),
        more: r.querySelector(".row-head a") ? r.querySelector(".row-head a").getAttribute("href") : null }));`);
  };
  const rowsBefore = await homeRows();
  const ids0 = rowsBefore.map((r) => r.id);
  for (const want of ["seasonal:halloween", "trending", "top_rated_movies", "most_watched", "recently_released", "unwatched_gems"]) {
    if (!ids0.includes(want)) fail("home rows", `no ${want} row; rows: ${ids0.join(" ")}`);
  }
  if (!ids0.some((id) => id.startsWith("because_you_watched:"))) fail("home rows", `no Because You Watched row; rows: ${ids0.join(" ")}`);
  for (const r of rowsBefore) {
    // Rows of the viewer's own progress show whatever is in progress.
    if (r.id !== "continue_watching" && r.id !== "continue_listening" && r.cards < 4) fail("home rows", `${r.id} shows ${r.cards} titles, fewer than four`);
  }
  const halloween = rowsBefore.find((r) => r.id === "seasonal:halloween");
  if (halloween && !halloween.titles.some((t) => /Hollow Pines|Lantern Hour|Grave Weather/.test(t))) {
    fail("home rows", `the Halloween row has no horror: ${halloween.titles.join(", ")}`);
  }
  const tvRow = rowsBefore.find((r) => r.id.startsWith("recently_added_tv:"));
  if (!tvRow || !tvRow.notes.some((n) => /new episode/.test(n))) fail("home rows", `Recently Added TV has no "new episodes" note: ${JSON.stringify(tvRow)}`);
  const trendingRow = rowsBefore.find((r) => r.id === "trending");
  if (trendingRow) {
    if (trendingRow.more !== "#/row/trending") fail("home rows", `Trending's See all goes to ${trendingRow.more}`);
    await s("Page.navigate", { url: `${base}/${trendingRow.more}` });
    const grid = await evaluate(`${wait(`document.querySelectorAll(".grid .card").length`)}
      return { n: document.querySelectorAll(".grid .card").length, h1: document.querySelector(".toolbar h1")?.innerText };`);
    if (grid.n < trendingRow.cards || grid.h1 !== trendingRow.title) fail("home rows", `See all for Trending: ${JSON.stringify(grid)}`);
  }
  if (exceptions.length) fail("home rows", `threw: ${exceptions[0]}`);

  // Customize Home, by keyboard: Space on a row's checkbox hides it, Enter on
  // Move up moves it and keeps the focus on it, and Reset brings Home back.
  console.log("customize home");
  exceptions = [];
  const editor = async () => {
    await s("Page.navigate", { url: `${base}/#/settings/home` });
    return evaluate(`${wait(`document.querySelectorAll(".layout-list li").length > 5`)}
      return [...document.querySelectorAll(".layout-list li")].map((li) => ({ key: li.dataset.key, on: li.querySelector("input").checked }));`);
  };
  await editor();
  await evaluate(`document.querySelector('.layout-list li[data-key="seasonal"] input').focus();`);
  await press(" ", "Space", 32, " ");
  const hidden = await evaluate(`${wait(`document.querySelector(".layout-source").innerText.includes("your own")`)}
    return document.querySelector('.layout-list li[data-key="seasonal"] input').checked;`);
  if (hidden) fail("customize home", "Space did not turn the seasonal row off");
  const afterHide = (await homeRows()).map((r) => r.id);
  if (afterHide.some((id) => id.startsWith("seasonal:"))) fail("customize home", `a hidden row still shows: ${afterHide.join(" ")}`);
  const order0 = await editor();
  const at = order0.findIndex((r) => r.key === "trending");
  const above = order0[at - 1].key;
  await evaluate(`document.querySelector('.layout-list li[data-key="trending"] [data-move="up"]').focus();`);
  await press("Enter", "Enter", 13, "\r");
  const moved = await evaluate(`${wait(`[...document.querySelectorAll(".layout-list li")].findIndex((li) => li.dataset.key === "trending") === ${at - 1}`)}
    const keys = [...document.querySelectorAll(".layout-list li")].map((li) => li.dataset.key);
    const f = document.activeElement;
    return { at: keys.indexOf("trending"), focus: f && f.closest("li") ? f.closest("li").dataset.key + ":" + f.dataset.move : String(f && f.tagName) };`);
  if (moved.at !== at - 1) fail("customize home", `Move up left Trending at ${moved.at}, from ${at}`);
  if (moved.focus !== "trending:up") fail("customize home", `focus went to ${moved.focus} after moving`);
  const kindOf = (id) => id.split(":")[0].replace(/^(genre|collection|best_of_decade)$/, "x");
  const order1 = (await homeRows()).map((r) => kindOf(r.id));
  const ti = order1.indexOf("trending");
  const ai = order1.indexOf(kindOf(above));
  if (ti < 0 || (ai >= 0 && ti > ai)) fail("customize home", `Home did not follow the new order: ${order1.join(" ")}`);
  await editor();
  await evaluate(`[...document.querySelectorAll(".layout-actions button")].find((b) => b.innerText.includes("Reset")).click();`);
  await evaluate(`${wait(`!document.querySelector(".layout-source").innerText.includes("your own")`)}`);
  const restored = (await homeRows()).map((r) => r.id);
  if (!restored.includes("seasonal:halloween")) fail("customize home", `Reset did not bring the Halloween row back: ${restored.join(" ")}`);
  if (exceptions.length) fail("customize home", `threw: ${exceptions[0]}`);

  // Search as you type: suggestions after two characters, arrow keys and Enter
  // open one, Escape closes, Enter with none highlighted goes to the results.
  console.log("search as you type");
  exceptions = [];
  const sug = await typeSearch("riv");
  if (!sug.n || sug.hidden) fail("search as you type", `no suggestions: ${sug.text.slice(0, 120)}`);
  if (sug.n > 8) fail("search as you type", `${sug.n} suggestions, at most 8 expected`);
  if (!/River/.test(sug.text)) fail("search as you type", `no River title in: ${sug.text.slice(0, 160).replace(/\n/g, " ")}`);
  if (sug.expanded !== "true") fail("search as you type", "the input does not say the list is open (aria-expanded)");
  const junk = sug.text.match(/\b(null|undefined|NaN)\b|\[object \w+\]/);
  if (junk) fail("search as you type", `shows "${junk[0]}"`);
  await press("ArrowDown", "ArrowDown", 40);
  await press("Enter", "Enter", 13, "\r");
  const picked = await evaluate(`${wait(`location.hash.startsWith("#/item/") && document.querySelector(".hero h1")`)}
    const l = document.getElementById("search-suggest");
    return { hash: location.hash, open: !!l && !l.hidden };`);
  if (!picked.hash.startsWith("#/item/")) fail("search as you type", `ArrowDown and Enter went to ${picked.hash}`);
  if (picked.open) fail("search as you type", "the list stayed open after picking a title");
  await typeSearch("riv");
  await press("Escape", "Escape", 27);
  const closed = await evaluate(`const l = document.getElementById("search-suggest"); return !l || l.hidden;`);
  if (!closed) fail("search as you type", "Escape did not close the list");
  await press("Enter", "Enter", 13, "\r");
  const full = await evaluate(`${wait(`location.hash.startsWith("#/search")`)} return location.hash;`);
  if (full !== "#/search?q=riv") fail("search as you type", `Enter with nothing highlighted went to ${full}`);
  if (exceptions.length) fail("search as you type", `threw: ${exceptions[0]}`);

  // The shortcuts list: ? opens it outside a text field, Escape closes it.
  console.log("keyboard shortcuts");
  exceptions = [];
  await s("Page.navigate", { url: `${base}/#/` });
  await evaluate(`${wait(`document.querySelector("#view .row")`)} document.activeElement && document.activeElement.blur();`);
  await press("?", "Slash", 191, "?", 8);
  const help = await evaluate(`const o = document.getElementById("shortcuts"); return { open: !!o && !o.hidden, text: o ? o.innerText : "" };`);
  if (!help.open) fail("keyboard shortcuts", "? did not open the list");
  else {
    if (!/Play or pause/.test(help.text)) fail("keyboard shortcuts", "the list does not show the player's keys");
    await press("Escape", "Escape", 27);
    if (await evaluate(`return !document.getElementById("shortcuts").hidden;`)) fail("keyboard shortcuts", "Escape did not close the list");
  }
  if (exceptions.length) fail("keyboard shortcuts", `threw: ${exceptions[0]}`);

  // Home's featured title: a title, and a Play button that, clicked with a
  // real mouse, opens the player.
  console.log("home feature");
  exceptions = [];
  await s("Page.navigate", { url: `${base}/#/` });
  const feat = await evaluate(`${wait(`document.querySelector(".feature .actions button")`)}
    const f = document.querySelector(".feature");
    const b = f && f.querySelector(".actions button.btn-primary");
    if (!b) return { title: f ? f.querySelector("h1")?.innerText : null, text: f ? f.innerText : "" };
    const r = b.getBoundingClientRect();
    const x = r.left + r.width / 2, y = r.top + r.height / 2;
    return { title: f.querySelector("h1")?.innerText || "", text: f.innerText, label: b.innerText, x, y,
      hit: document.elementFromPoint(x, y)?.closest("button") === b };`);
  if (!feat.title) fail("home feature", "no featured title at the top of Home");
  const featJunk = (feat.text || "").match(/\b(null|undefined|NaN)\b|\[object \w+\]/);
  if (featJunk) fail("home feature", `shows "${featJunk[0]}"`);
  if (!feat.label) fail("home feature", "no Play button");
  else {
    if (!feat.hit) fail("home feature", "the Play button is covered by something else");
    await s("Input.dispatchMouseEvent", { type: "mouseMoved", x: feat.x, y: feat.y });
    await s("Input.dispatchMouseEvent", { type: "mousePressed", x: feat.x, y: feat.y, button: "left", clickCount: 1 });
    await s("Input.dispatchMouseEvent", { type: "mouseReleased", x: feat.x, y: feat.y, button: "left", clickCount: 1 });
    const went = await evaluate(`${wait(`location.hash.startsWith("#/play/") && document.querySelector(".player")`)} return location.hash;`);
    if (!/^#\/play\/\d+/.test(went)) fail("home feature", `Play went to ${went}`);
  }
  if (exceptions.length) fail("home feature", `threw: ${exceptions[0]}`);

  // A show's seasons are tabs: the open one lists its episodes, and the arrow
  // keys move to the next season and list that one's.
  console.log(`season tabs (#/item/${ids.show})`);
  exceptions = [];
  await s("Page.navigate", { url: `${base}/#/item/${ids.show}` });
  const tabs = await evaluate(`${wait(`document.querySelector(".season-panel .ep-card")`)}
    const tabs = [...document.querySelectorAll('.season-tabs [role="tab"]')];
    const seasons = (await (await fetch("/api/v1/items/${ids.show}/children")).json()).items;
    const sel = () => tabs.findIndex((t) => t.getAttribute("aria-selected") === "true");
    const eps = () => [...document.querySelectorAll(".season-panel .ep-card a")].map((a) => a.getAttribute("href"));
    const first = { tabs: tabs.length, seasons: seasons.length, sel: sel(), eps: eps() };
    if (tabs.length < 2) return { first };
    tabs[sel()].focus();
    return { first, seasonIds: seasons.map((x) => x.id) };`);
  if (!tabs.first.tabs) fail("season tabs", "the show page has no season tabs");
  else if (tabs.first.tabs !== tabs.first.seasons) fail("season tabs", `${tabs.first.tabs} tabs for ${tabs.first.seasons} seasons`);
  if (!tabs.first.eps.length) fail("season tabs", "the open season lists no episodes");
  if (tabs.seasonIds) {
    await press("ArrowRight", "ArrowRight", 39);
    const moved = await evaluate(`
      const tabs = [...document.querySelectorAll('.season-tabs [role="tab"]')];
      const sel = tabs.findIndex((t) => t.getAttribute("aria-selected") === "true");
      const want = (await (await fetch("/api/v1/items/" + ${JSON.stringify(tabs.seasonIds)}[sel] + "/children")).json()).items.map((e) => "#/item/" + e.id);
      ${wait(`[...document.querySelectorAll(".season-panel .ep-card a")].length && [...document.querySelectorAll(".season-panel .ep-card a")][0].getAttribute("href") === want[0]`)}
      const got = [...document.querySelectorAll(".season-panel .ep-card a")].map((a) => a.getAttribute("href"));
      return { sel, focused: document.activeElement === tabs[sel], same: JSON.stringify(got) === JSON.stringify(want), got };`);
    if (moved.sel !== (tabs.first.sel + 1) % tabs.first.tabs) fail("season tabs", `ArrowRight selected tab ${moved.sel}, from ${tabs.first.sel}`);
    if (!moved.focused) fail("season tabs", "focus did not follow the selected tab");
    if (!moved.same) fail("season tabs", `the panel did not switch to that season's episodes: ${moved.got.join(" ")}`);
  }
  if (exceptions.length) fail("season tabs", `threw: ${exceptions[0]}`);

  await music(s, evaluate, press, ids, { reset: () => { exceptions = []; }, first: () => exceptions[0] });
  await audiobooks(s, evaluate, ids, { reset: () => { exceptions = []; }, first: () => exceptions[0] });
  const net = interceptor(s, (fn) => listeners.push((m) => { if (m.sessionId === sessionId) fn(m); }));
  await audiobookDashboard(s, evaluate, ids, { reset: () => { exceptions = []; }, first: () => exceptions[0] }, net);
  await podcasts(s, evaluate, ids, { reset: () => { exceptions = []; }, first: () => exceptions[0] });
  await podcastDashboard(s, evaluate, ids, { reset: () => { exceptions = []; }, first: () => exceptions[0] }, net);
  await liveMusicArchive(s, evaluate, ids, { reset: () => { exceptions = []; }, first: () => exceptions[0] });
  // Extras: Harbor Lights has a -trailer file and two extras folders, and Quiet
  // Street a theme.mp3 (scripts/dev-server.sh). None may become a title of its
  // own. The film's page shows an Extras row and a Trailer button; the trailer,
  // clicked with a real mouse, plays in the VCRX player as a direct stream.
  console.log(`trailer and extras (#/item/${ids.cast})`);
  exceptions = [];
  const indexed = await evaluate(`
    const j = (p) => fetch("/api/v1" + p).then((r) => r.json());
    const titles = [];
    for (const l of (await j("/libraries")).libraries) titles.push(...(await j("/libraries/" + l.id + "/items?limit=200")).items.map((i) => i.title));
    const files = (await j("/items/${ids.cast}")).versions.map((v) => v.file_name);
    return { titles, files };`);
  const leaked = indexed.titles.filter((t) => /trailer|Raising the Lighthouse|The Long Night|theme|Ashfall|Dune Glass|Low Orbit/i.test(t));
  if (leaked.length) fail("extras", `extras became titles: ${leaked.join(", ")}`);
  // With title_year grouping, an extra read as a film would join Harbor Lights as a version instead.
  if (indexed.files.length !== 1) fail("extras", `Harbor Lights has ${indexed.files.length} versions: ${indexed.files.join(", ")}`);
  await s("Page.navigate", { url: `${base}/#/item/${ids.cast}` });
  const ex = await evaluate(`${wait(`document.querySelector(".extras .extra") && document.querySelector(".hero .trailer-btn")`)}
    const b = document.querySelector(".hero .trailer-btn");
    const row = document.querySelector(".extras");
    if (!b) return { tiles: row ? row.querySelectorAll(".extra").length : 0, text: row ? row.innerText : "" };
    b.scrollIntoView({ block: "center" });
    const r = b.getBoundingClientRect();
    const x = r.left + r.width / 2, y = r.top + r.height / 2;
    return { tiles: row ? row.querySelectorAll(".extra").length : 0, text: row ? row.innerText : "", x, y,
      hit: document.elementFromPoint(x, y)?.closest("button") === b };`);
  if (ex.tiles < 3) fail("extras", `the Extras row shows ${ex.tiles} extras, want the trailer, a featurette and a deleted scene`);
  if (!/Raising the Lighthouse/.test(ex.text) || !/Deleted scene/.test(ex.text)) fail("extras", `Extras row: ${ex.text.replace(/\n/g, " ").slice(0, 160)}`);
  const exJunk = ex.text.match(/\b(null|undefined|NaN)\b|\[object \w+\]/);
  if (exJunk) fail("extras", `shows "${exJunk[0]}"`);
  if (ex.x === undefined) fail("trailer", "no Trailer button on the film's page");
  else {
    if (!ex.hit) fail("trailer", "the Trailer button is covered by something else");
    await evaluate(`document.querySelectorAll("video").forEach((v) => { v.dataset.stale = "1"; v.pause(); });`);
    await s("Input.dispatchMouseEvent", { type: "mouseMoved", x: ex.x, y: ex.y });
    await s("Input.dispatchMouseEvent", { type: "mousePressed", x: ex.x, y: ex.y, button: "left", clickCount: 1 });
    await s("Input.dispatchMouseEvent", { type: "mouseReleased", x: ex.x, y: ex.y, button: "left", clickCount: 1 });
    const tr = await evaluate(`
      const fresh = () => document.querySelector("video:not([data-stale])");
      for (let i = 0; i < 60 && !fresh(); i++) await new Promise((r) => setTimeout(r, 150));
      const v = fresh();
      if (!v) return { ok: false, hash: location.hash, why: document.getElementById("view").innerText.slice(0, 200) };
      v.muted = true;
      v.play().catch(() => {});
      for (let i = 0; i < 80 && !(v.currentTime > 1.5); i++) await new Promise((r) => setTimeout(r, 150));
      return { ok: v.currentTime > 1.5, t: v.currentTime, err: v.error && v.error.code, hash: location.hash, src: v.currentSrc,
        title: (document.querySelector(".player .ptitle") || {}).innerText || "" };`);
    if (!/^#\/play\/\d+\?extra=\d+$/.test(tr.hash)) fail("trailer", `the Trailer button went to ${tr.hash}`);
    if (!tr.ok) fail("trailer", `trailer did not play (t=${tr.t}, media error ${tr.err}) ${tr.why || ""}`);
    if (!/\/api\/v1\/extras\/\d+\/file\?session=/.test(tr.src || "")) fail("trailer", `played ${tr.src}, not the extra's file`);
    if (!/Harbor Lights · Trailer/.test(tr.title)) fail("trailer", `player title "${tr.title}"`);
  }
  // Theme music: a button on the show's page, which plays only when pressed.
  await s("Page.navigate", { url: `${base}/#/item/${ids.show}` });
  const theme = await evaluate(`${wait(`document.querySelector(".hero .theme-btn")`)}
    const b = document.querySelector(".hero .theme-btn");
    if (!b) return { found: false };
    const before = b.getAttribute("aria-pressed");
    b.click();
    ${wait(`b.getAttribute("aria-pressed") === "true"`)}
    return { found: true, before, after: b.getAttribute("aria-pressed") };`);
  if (!theme.found) fail("theme music", "no Theme music button on the show's page");
  else if (theme.before !== "false" || theme.after !== "true") fail("theme music", `played before a click or not after one (${theme.before} then ${theme.after})`);
  if (exceptions.length) fail("trailer and extras", `threw: ${exceptions[0]}`);

  // Playback: a file the browser plays directly, one whose audio it needs
  // converted, and one whose video it cannot decode at all. The pill says
  // which conversion the server chose.
  for (const [label, id, wantDecision, wantPill] of [["direct play", ids.direct, "direct", null],
    ["converted", ids.converted, "converted", "Audio converted"], ["transcoded", ids.transcoded, "converted", "Video converted"]]) {
    if (!id) {
      fail(`play ${label}`, "sample clip not found (run against scripts/dev-server.sh)");
      continue;
    }
    console.log(`play ${label} (#/play/${id})`);
    exceptions = [];
    // Page.navigate returns before the app handles hashchange, so the previous
    // clip's player can still be on the page: mark its video so this clip is
    // never judged by the last one's.
    await evaluate(`document.querySelectorAll("video").forEach((v) => { v.dataset.stale = "1"; v.pause(); });`);
    await s("Page.navigate", { url: `${base}/#/play/${id}?start=0` });
    const res = await evaluate(`
      const fresh = () => document.querySelector("video:not([data-stale])");
      for (let i = 0; i < 60 && !fresh(); i++) await new Promise((r) => setTimeout(r, 150));
      const v = fresh();
      if (!v) return { ok: false, why: document.getElementById("view").innerText.slice(0, 200) };
      v.muted = true;
      v.play().catch(() => {});
      for (let i = 0; i < 80 && !(v.currentTime > 1.5); i++) await new Promise((r) => setTimeout(r, 150));
      const pill = document.querySelector(".player .pill");
      // All the player's text, hidden controls included: they show on the next
      // mouse move, so a "null" there is one the viewer will see.
      const shell = v.closest(".player");
      const mute = shell && shell.querySelector('.pc-icon[aria-label="Mute"], .pc-icon[aria-label="Unmute"]');
      const play = shell && shell.querySelector(".pc-main");
      const bar = shell && shell.querySelector(".pc-bar");
      await new Promise((r) => setTimeout(r, 100));
      return { ok: v.currentTime > 1.5, t: v.currentTime, err: v.error && v.error.code, converted: !v.controls, pill: pill ? pill.textContent : null,
        text: shell ? shell.textContent : "",
        focus: document.activeElement === document.body ? "body" : (document.activeElement && (document.activeElement.id || document.activeElement.tagName)),
        muteName: mute ? mute.getAttribute("aria-label") : null, muteText: mute ? (v.muted ? "Unmute" : "Mute") : null,
        playName: play ? play.getAttribute("aria-label") : null, playWant: v.paused ? "Play" : "Pause",
        skips: shell ? shell.querySelectorAll(".pc-skip").length : 0,
        valuetext: bar ? bar.getAttribute("aria-valuetext") : null,
        why: document.querySelector(".player .overlay:not([hidden])") ? document.querySelector(".player .overlay").innerText : "" };`);
    if (!res.ok) fail(`play ${label}`, `video did not advance (t=${res.t}, media error ${res.err}) ${res.why || ""}`);
    const playerJunk = (res.text || "").match(/\b(null|undefined|NaN)\b|\[object \w+\]/);
    if (playerJunk) fail(`play ${label}`, `the player shows "${playerJunk[0]}": ${res.text.slice(0, 160).replace(/\s+/g, " ")}`);
    if (res.converted !== (wantDecision === "converted")) fail(`play ${label}`, `expected a ${wantDecision} stream`);
    if (wantPill && res.pill !== wantPill) fail(`play ${label}`, `labelled "${res.pill}", expected "${wantPill}"`);
    if (res.focus === "body") fail(`play ${label}`, "keyboard focus was left on the page body after navigating");
    if (wantDecision === "converted") {
      // The converted player's own controls: names a screen reader can use.
      // Icon buttons are named for what a press does now.
      if (!res.muteText || res.muteName !== res.muteText) fail(`play ${label}`, `the mute button is announced as "${res.muteName}", expected "${res.muteText}"`);
      if (res.playName !== res.playWant) fail(`play ${label}`, `the play button is announced as "${res.playName}", expected "${res.playWant}"`);
      if (res.skips !== 2) fail(`play ${label}`, `${res.skips} skip buttons, expected back and forward`);
      if (!/^\d+:\d\d(:\d\d)? of \d+:\d\d(:\d\d)?$/.test(res.valuetext || "")) fail(`play ${label}`, `the position slider reads "${res.valuetext}", not a time`);
    }
    if (exceptions.length) fail(`play ${label}`, `threw: ${exceptions[0]}`);
  }

  // Safari: the same two conversions as HLS, then a seek, which starts a new
  // stream at the new position.
  const nativeHLS = process.env.VCRX_SMOKE_HLS !== "mse" &&
    (await evaluate(`return document.createElement("video").canPlayType("application/vnd.apple.mpegurl") !== ""`));
  if (nativeHLS) await hlsPlayer(s, evaluate, ids);
  else await hlsMSE(evaluate, ids);

  // Picture subtitles: the dev server's PGS sidecar is listed, greyed out
  // with its note, and cannot be chosen; the text tracks still can.
  if (ids.direct) {
    console.log(`subtitles: picture subtitles listed, not choosable (#/play/${ids.direct})`);
    exceptions = [];
    await s("Page.navigate", { url: `${base}/#/` });
    await sleep(500);
    await s("Page.navigate", { url: `${base}/#/play/${ids.direct}?start=0` });
    const pic = await evaluate(`
      const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
      const wait = async (fn, n = 80) => { for (let i = 0; i < n; i++) { const v = await fn(); if (v) return v; await sleep(150); } return null; };
      const sel = await wait(() => document.querySelector('.player select[aria-label="Subtitles"]'));
      if (!sel) return { why: "no subtitle menu" };
      const opts = [...sel.options];
      const picture = opts.filter((o) => /Picture subtitles need the TV app/.test(o.textContent));
      if (picture.length !== 1) return { why: "expected one picture subtitle in the menu, got " + picture.length + ": " + opts.map((o) => o.textContent).join(" | ") };
      const o = picture[0];
      if (!o.disabled) return { why: "the picture subtitle can be chosen: " + o.textContent };
      if (!/^\\S.* \\(PGS\\) · Picture/.test(o.textContent)) return { why: "the picture subtitle is not named with its format: " + o.textContent };
      if (getComputedStyle(o).color === getComputedStyle(sel).color) return { why: "the picture subtitle is not greyed out" };
      const text = opts.filter((x) => /^\\d+$/.test(x.value));
      if (!text.length || text.some((x) => x.disabled)) return { why: "the text subtitles are not choosable" };
      return { ok: true, label: o.textContent };`);
    if (!pic.ok) fail("picture subtitles", pic.why);
    else console.log(`  listed "${pic.label}", greyed out and disabled`);
    if (exceptions.length) fail("picture subtitles", `threw: ${exceptions[0]}`);
  }

  // Subtitles: "Search for subtitles…" (the dev server's offline stub, never
  // OpenSubtitles), download and switch in one click, then the timing control,
  // which must change the cues the server serves, and Delete on the item page.
  if (ids.direct) {
    console.log(`subtitles: search, download, timing (#/play/${ids.direct})`);
    exceptions = [];
    await s("Page.navigate", { url: `${base}/#/play/${ids.direct}?start=0` });
    const res = await evaluate(`
      const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
      const wait = async (fn, n = 80) => { for (let i = 0; i < n; i++) { const v = await fn(); if (v) return v; await sleep(150); } return null; };
      const sel = await wait(() => document.querySelector('.player select[aria-label="Subtitles"]'));
      if (!sel) return { why: "no subtitle menu" };
      if (![...sel.options].some((o) => o.value === "search")) return { why: "no Search for subtitles entry in the menu" };
      sel.value = "search";
      sel.dispatchEvent(new Event("change"));
      const btn = await wait(() => document.querySelector(".sub-search:not([hidden]) .sub-result button:not([disabled])"));
      if (!btn) return { why: "no search results: " + ((document.querySelector(".sub-search") || {}).innerText || "no panel") };
      const row = btn.closest(".sub-result").innerText;
      if (!/Matches this file/.test(row)) return { why: "first result has no hash-match badge: " + row };
      btn.click();
      const picked = await wait(() => sel.selectedOptions[0] && /downloaded/.test(sel.selectedOptions[0].textContent));
      if (!picked) return { why: "the downloaded subtitle was not selected" };
      const v = document.querySelector("video");
      const firstCue = () => { const t = [...v.textTracks].find((t) => t.mode === "showing"); return t && t.cues && t.cues.length ? t.cues[0] : null; };
      const c0 = await wait(firstCue);
      if (!c0 || !/Downloaded subtitle/.test(c0.text)) return { why: "downloaded cues not shown: " + (c0 && c0.text) };
      const start0 = c0.startTime;
      const item = await (await fetch("/api/v1/items/${ids.direct}")).json();
      const track = item.versions.flatMap((x) => x.subtitle_tracks).find((t) => t.is_downloaded);
      if (!track) return { why: "the item lists no downloaded track" };
      const served = async () => (await (await fetch("/api/v1/subtitles/" + track.id + "?format=vtt")).text()).match(/^\\S+ --> \\S+/m)[0];
      const before = await served();
      const plus = document.querySelector(".sub-timing-plus");
      if (!plus || plus.closest("[hidden]")) return { why: "no subtitle timing control" };
      plus.click();
      plus.click();
      const shown = await wait(() => { const c = firstCue(); return c && Math.abs(c.startTime - start0 - 0.5) < 0.01; });
      const after = await served();
      document.querySelector(".sub-timing-reset").click();
      await wait(async () => (await served()) === before);
      const reset = await served();
      return { ok: true, before, after, reset, shown: !!shown, label: document.querySelector(".sub-timing-value").textContent };`);
    if (!res.ok) fail("subtitles", res.why);
    else {
      console.log(`  served ${res.before}, then ${res.after} at +500 ms, then ${res.reset} after Reset`);
      // ffmpeg writes mm:ss.ttt and the shifted copy hh:mm:ss.ttt, so compare times.
      const ms = (line) => line.split(" --> ").map((t) => t.split(":").reduce((acc, p) => acc * 60 + Number(p), 0) * 1000);
      const [b0, b1] = ms(res.before), [a0, a1] = ms(res.after);
      if (b0 !== 2000 || b1 !== 5000) fail("subtitles", `unexpected first cue ${res.before}`);
      if (Math.round(a0 - b0) !== 500 || Math.round(a1 - b1) !== 500) fail("subtitles", `timing +500 ms served ${res.after}`);
      if (!res.shown) fail("subtitles", "the player did not show the shifted cue");
      if (res.reset !== res.before || res.label !== "0 ms") fail("subtitles", `Reset left ${res.reset} (${res.label})`);
    }
    if (exceptions.length) fail("subtitles", `threw: ${exceptions[0]}`);

    // Before a movie: with the pre-roll on, a movie started from the
    // beginning plays the dev server's clip first, Skip goes straight to the
    // movie, and Back to the setting's default leaves Play as it was.
    console.log(`before a movie: pre-roll, then the movie (#/play/${ids.direct}?start=0)`);
    const prerollSetting = (on) => evaluate(`await fetch("/api/v1/me/playback-settings", { method: "PUT",
      headers: { "Content-Type": "application/json", "X-VCRX-Client": "web" }, body: JSON.stringify({ before_movie_preroll: ${on} }) });`);
    await prerollSetting(true);
    let pre;
    try {
    await s("Page.navigate", { url: `${base}/#/` });
    await sleep(500);
    await s("Page.navigate", { url: `${base}/#/play/${ids.direct}?start=0` });
    pre = await evaluate(`
      const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
      const wait = async (fn, n = 80) => { for (let i = 0; i < n; i++) { const v = await fn(); if (v) return v; await sleep(150); } return null; };
      const skip = await wait(() => document.querySelector(".player.preroll .preroll-skip"));
      if (!skip) return { why: "no pre-roll before the movie" };
      const v = document.querySelector(".player.preroll video");
      if (new URL(v.src).searchParams.get("name") !== "Dev Countdown.mp4") return { why: "the clip is not the dev pre-roll: " + v.src };
      if (!(await wait(() => v.currentTime > 0.3))) return { why: "the pre-roll did not play" };
      skip.click();
      const movie = await wait(() => !document.querySelector(".player.preroll") && document.querySelector(".player video") && location.hash.includes("before=done"));
      if (!movie) return { why: "Skip did not start the movie: " + location.hash };
      const mv = document.querySelector(".player video");
      if (!(await wait(() => mv.currentTime > 0.3))) return { why: "the movie did not play after the pre-roll" };
      return { ok: true };`);
    } finally {
      // Off again whatever happened: every other check plays movies too.
      await prerollSetting(false);
    }
    if (!pre || !pre.ok) fail("before a movie", pre ? pre.why : "the check did not finish");

    // CC: C turns the track just downloaded on in one press (it is the only
    // one, and this profile chose its language last), and off with the next.
    console.log(`subtitles: C toggles captions (#/play/${ids.direct})`);
    // Home first: the same URL again would keep the player above, captions on.
    await s("Page.navigate", { url: `${base}/#/` });
    await sleep(500);
    await s("Page.navigate", { url: `${base}/#/play/${ids.direct}?start=0` });
    const cc = await evaluate(`
      const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
      const wait = async (fn, n = 80) => { for (let i = 0; i < n; i++) { const v = await fn(); if (v) return v; await sleep(150); } return null; };
      const btn = await wait(() => document.querySelector(".player .cc-btn"));
      if (!btn) return { why: "no CC button beside the subtitle menu" };
      const v = document.querySelector("video");
      const showing = () => [...v.textTracks].some((t) => t.mode === "showing" && t.cues && t.cues.length);
      const press = () => document.dispatchEvent(new KeyboardEvent("keydown", { key: "c", bubbles: true }));
      press();
      if (!(await wait(() => showing() && btn.getAttribute("aria-pressed") === "true"))) return { why: "C did not turn captions on" };
      press();
      if (!(await wait(() => !showing() && btn.getAttribute("aria-pressed") === "false"))) return { why: "C did not turn captions off" };
      btn.click();
      if (!(await wait(() => showing()))) return { why: "the CC button did not turn captions on" };
      return { ok: true };`);
    if (!cc.ok) fail("captions toggle", cc.why);

    console.log(`subtitles: delete on the item page (#/item/${ids.direct})`);
    await s("Page.navigate", { url: `${base}/#/item/${ids.direct}` });
    const del = await evaluate(`
      const wait = async (fn, n = 60) => { for (let i = 0; i < n; i++) { const v = fn(); if (v) return v; await new Promise((r) => setTimeout(r, 150)); } return null; };
      const btn = await wait(() => document.querySelector(".sub-admin:not([hidden]) .sub-admin-row button"));
      if (!btn) return { why: "no downloaded subtitle listed for the admin" };
      btn.click();
      const gone = await wait(() => document.querySelector(".sub-admin:not([hidden])") && !document.querySelector(".sub-admin-row"));
      return gone ? { ok: true } : { why: "the subtitle was still listed after Delete" };`);
    if (!del.ok) fail("subtitles delete", del.why);
  }
  await dlnaSettings(s, evaluate);
  await profilePicker(s, evaluate, () => exceptions, (v) => { exceptions = v; });
  await inviteLoop(s, evaluate, () => exceptions, (v) => { exceptions = v; });
  await invitedListening(s, evaluate, ids);
  if (peer) await friendsLoop(s, evaluate, () => exceptions, (v) => { exceptions = v; });
  else console.log("friends' servers: skipped (set VCRX_SMOKE_PEER to a second dev server)");
  await s("Page.navigate", { url: `${base}/#/` });
  await sleep(500);

  // History: the clip just played is listed on its details page for an admin.
  // The player reports stop as it unloads, so give that a moment to land.
  if (ids.direct) {
    const path = `/item/${ids.direct}`;
    console.log(`page #${path} (history)`);
    exceptions = [];
    let res = null;
    for (let attempt = 0; attempt < 10; attempt++) {
      await s("Page.navigate", { url: `${base}/#${path}?try=${attempt}` });
      res = await evaluate(`
        for (let i = 0; i < 40 && !document.querySelector(".hero h1"); i++) await new Promise((r) => setTimeout(r, 150));
        await new Promise((r) => setTimeout(r, 300));
        const sec = document.querySelector(".item-history");
        return { hero: !!document.querySelector(".hero h1"), rows: sec ? sec.querySelectorAll("tbody tr").length : 0,
          text: document.getElementById("view").innerText, error: !!document.querySelector("#view .error-box") };`);
      if (res.rows > 0) break;
      await sleep(500);
    }
    if (!res.hero) fail(`#${path}`, "no .hero h1 with history on the page");
    if (!res.rows) fail(`#${path}`, "no History rows after playing the clip");
    if (res.error) fail(`#${path}`, "shows an error box");
    const junk = res.text.match(/\b(null|undefined|NaN)\b|\[object \w+\]/);
    if (junk) {
      const at = res.text.slice(Math.max(0, junk.index - 60), junk.index + 20).replace(/\s+/g, " ");
      fail(`#${path}`, `shows "${junk[0]}" in "...${at}..."`);
    }
    if (exceptions.length) fail(`#${path}`, `threw: ${exceptions[0]}`);
  }

  // Skip Intro and Next Episode on the sample season with a shared theme. The
  // server detects the markers in the background after its scans, so wait
  // for them first.
  console.log("skip intro (Lantern Bay)");
  const bay = await evaluate(`
    const j = (p) => fetch("/api/v1" + p).then((r) => r.json());
    const found = (await j("/search?q=Lantern%20Bay")).items || [];
    const show = found.find((i) => i.kind === "show" && i.title === "Lantern Bay");
    if (!show) return { why: "no Lantern Bay show in the library" };
    const season = (await j("/items/" + show.id + "/children")).items[0];
    const eps = (await j("/items/" + season.id + "/children")).items;
    const ep = eps[1];
    for (let i = 0; i < 180; i++) {
      const d = await j("/items/" + ep.id);
      const intro = d.markers.find((m) => m.kind === "intro");
      const credits = d.markers.find((m) => m.kind === "credits");
      if (intro && credits) return { id: ep.id, intro, credits };
      await new Promise((r) => setTimeout(r, 1000));
    }
    return { why: "no intro and credits markers after 3 minutes" };`);
  if (!bay.id) {
    fail("skip intro", bay.why);
  } else {
    exceptions = [];
    await s("Page.navigate", { url: `${base}/#/play/${bay.id}?start=${bay.intro.start_ms + 1000}` });
    const res = await evaluate(`
      for (let i = 0; i < 60 && !document.querySelector("video"); i++) await new Promise((r) => setTimeout(r, 150));
      const v = document.querySelector("video");
      if (!v) return { why: "no video" };
      v.muted = true;
      v.play().catch(() => {});
      const shown = () => { const b = document.querySelector(".player .skip-btn"); return b && !b.hidden ? b : null; };
      for (let i = 0; i < 60 && !shown(); i++) await new Promise((r) => setTimeout(r, 150));
      const b = shown();
      if (!b) return { why: "no Skip button inside the intro (t=" + v.currentTime + ")" };
      const label = b.textContent;
      b.click();
      for (let i = 0; i < 40 && v.currentTime * 1000 < ${bay.intro.end_ms} - 500; i++) await new Promise((r) => setTimeout(r, 150));
      return { label, t: v.currentTime, hidden: !shown() };`);
    if (res.why) fail("skip intro", res.why);
    else {
      if (res.label !== "Skip Intro") fail("skip intro", `button says "${res.label}"`);
      if (res.t * 1000 < bay.intro.end_ms - 500) fail("skip intro", `still at ${res.t} s, intro ends at ${bay.intro.end_ms / 1000} s`);
      if (!res.hidden) fail("skip intro", "button still showing after the skip");
    }
    // Credits that run to the end, with an episode after: Next Episode, and Up Next.
    await s("Page.navigate", { url: `${base}/#/play/${bay.id}?start=${bay.credits.start_ms + 1000}` });
    const next = await evaluate(`
      for (let i = 0; i < 60 && !document.querySelector("video"); i++) await new Promise((r) => setTimeout(r, 150));
      const v = document.querySelector("video");
      v.muted = true;
      v.play().catch(() => {});
      const shown = () => { const b = document.querySelector(".player .skip-btn"); return b && !b.hidden ? b : null; };
      for (let i = 0; i < 60 && !shown(); i++) await new Promise((r) => setTimeout(r, 150));
      const b = shown();
      if (!b) return { why: "no button inside the credits" };
      const label = b.textContent;
      b.click();
      for (let i = 0; i < 60 && !document.querySelector(".player .up-next"); i++) await new Promise((r) => setTimeout(r, 150));
      return { label, upNext: !!document.querySelector(".player .up-next") };`);
    if (next.why) fail("next episode", next.why);
    else {
      if (next.label !== "Next Episode") fail("next episode", `button says "${next.label}"`);
      if (!next.upNext) fail("next episode", "Up Next did not appear");
    }
    if (exceptions.length) fail("skip intro", `threw: ${exceptions[0]}`);
    // The admin's marker editor on the episode page, and detection's progress.
    for (const [path, selector] of [[`/item/${bay.id}`, ".markers-edit .marker-row"], ["/settings/markers", "table.list"]]) {
      await s("Page.navigate", { url: `${base}/#${path}` });
      const page = await evaluate(`
        for (let i = 0; i < 40 && !document.querySelector(${JSON.stringify(selector)}); i++) await new Promise((r) => setTimeout(r, 150));
        const text = document.getElementById("view").innerText;
        return { found: !!document.querySelector(${JSON.stringify(selector)}), junk: (text.match(/\\b(null|undefined|NaN)\\b/) || [])[0] || "" };`);
      if (!page.found) fail(`#${path}`, `no ${selector}`);
      if (page.junk) fail(`#${path}`, `shows "${page.junk}"`);
    }
  }
  await lendLoop(s, evaluate, ids, () => exceptions, (v) => { exceptions = v; });
}

// Music: Play on a live album with a real mouse click; the bar keeps playing
// across a page change (it lives outside the routed view); the next track was
// loaded before the first ended, so the hand-over is near gapless; Space
// pauses and plays; the lock screen gets the track; the listen reaches
// Activity; a track Chrome cannot decode (ALAC) plays converted.
async function music(s, evaluate, press, ids, ex) {
  if (!ids.music || !ids.liveAlbum) {
    fail("music", "no music library with a live show (run against scripts/dev-server.sh)");
    return;
  }
  const wait = (cond, n = 60) => `for (let i = 0; i < ${n} && !(${cond}); i++) await new Promise((r) => setTimeout(r, 150));`;
  console.log(`music: play #/music/album/${ids.liveAlbum}`);
  ex.reset();
  await s("Page.navigate", { url: `${base}/#/music/album/${ids.liveAlbum}` });
  const btn = await evaluate(`${wait(`document.querySelector(".music-head .btn-primary")`)}
    const b = document.querySelector(".music-head .btn-primary");
    if (!b) return null;
    const r = b.getBoundingClientRect();
    const x = r.left + r.width / 2, y = r.top + r.height / 2;
    return { x, y, hit: document.elementFromPoint(x, y)?.closest("button") === b };`);
  if (!btn) {
    fail("music", "the album page has no Play button");
    return;
  }
  if (!btn.hit) fail("music", "the Play button is covered by something else");
  await s("Input.dispatchMouseEvent", { type: "mouseMoved", x: btn.x, y: btn.y });
  await s("Input.dispatchMouseEvent", { type: "mousePressed", x: btn.x, y: btn.y, button: "left", clickCount: 1 });
  await s("Input.dispatchMouseEvent", { type: "mouseReleased", x: btn.x, y: btn.y, button: "left", clickCount: 1 });
  const playing = `(() => { const a = [...document.querySelectorAll("audio.mb-audio")].find((e) => e.getAttribute("src") && !e.paused); return a ? a.currentTime : -1; })()`;
  const started = await evaluate(`${wait(`${playing} > 0.5`)}
    const bar = document.getElementById("music-bar");
    return { t: ${playing}, bar: !!bar && !bar.hidden, title: bar ? bar.querySelector(".mb-title").textContent : "" };`);
  if (!(started.t > 0.5)) fail("music", `the album did not start playing (t=${started.t})`);
  if (!started.bar) fail("music", "no player bar while music plays");

  // A page change: the router replaces #view, never the bar or the audio.
  await s("Page.navigate", { url: `${base}/#/library/${ids.libs[0]}` });
  const across = await evaluate(`${wait(`document.querySelector("#view .grid .card")`)}
    const before = ${playing};
    await new Promise((r) => setTimeout(r, 1200));
    const bar = document.getElementById("music-bar");
    return { before, after: ${playing}, bar: !!bar && !bar.hidden, hash: location.hash };`);
  if (!(across.after > across.before && across.before >= 0)) fail("music", `the music stopped on a page change (${across.before} then ${across.after})`);
  if (!across.bar) fail("music", "the player bar went away on a page change");

  // Into the second track: it was loaded while the first played.
  const handover = await evaluate(`
    const p = await import("/js/music/player.js");
    ${wait(`p.debug.transitions.length > 0 && p.debug.transitions[0].gapMs !== null`, 80)}
    const t = p.debug.transitions[0];
    const c = p.current();
    const ms = navigator.mediaSession && navigator.mediaSession.metadata;
    return { t: t || null, current: c ? c.title : "", session: ms ? ms.title : "", playing: p.isPlaying() };`);
  if (!handover.t) fail("music", "the first track never handed over to the second");
  else {
    if (!handover.t.preloaded) fail("music", "the next track was not loaded before the first ended (not gapless)");
    console.log(`  track change: next track preloaded ${handover.t.preloaded}, ${handover.t.gapMs} ms from ended to playing`);
  }
  if (handover.session !== handover.current) fail("music", `lock screen shows "${handover.session}", playing "${handover.current}"`);

  // Space pauses and plays again, from anywhere outside a text field.
  await evaluate(`document.activeElement && document.activeElement.blur && document.activeElement.blur();`);
  await press(" ", "Space", 32, " ");
  const paused = await evaluate(`${wait(`document.getElementById("music-bar").dataset.state === "paused"`, 20)}
    return document.getElementById("music-bar").dataset.state;`);
  if (paused !== "paused") fail("music", "Space did not pause the music");
  await press(" ", "Space", 32, " ");
  const resumed = await evaluate(`${wait(`document.getElementById("music-bar").dataset.state === "playing"`, 20)}
    return document.getElementById("music-bar").dataset.state;`);
  if (resumed !== "playing") fail("music", "Space did not start the music again");

  // The listens are in Activity, as tracks.
  const listens = await evaluate(`${wait(`false`, 8)}
    const h = await fetch("/api/v1/admin/activity/history?limit=50").then((r) => r.json());
    return JSON.stringify(h).includes("Glass Harbor · Low Tide");`);
  if (!listens) fail("music", "the listen is not in Activity history");

  // ALAC, which Chrome does not decode, plays as AAC made on the fly.
  if (ids.alacAlbum) {
    const conv = await evaluate(`
      const p = await import("/js/music/player.js");
      await p.playAlbum(${ids.alacAlbum});
      ${wait(`${playing} > 0.5`)}
      const c = p.current();
      return { t: ${playing}, protocol: c && c.stream ? c.stream.protocol : null };`);
    if (!(conv.t > 0.5)) fail("music", `the ALAC track did not play (t=${conv.t})`);
    if (conv.protocol !== "converted") fail("music", `ALAC came as ${conv.protocol}, expected a converted stream`);
  } else {
    fail("music", "no Low Orbit album (the ALAC sample)");
  }

  // Signing out stops the music and takes the bar away: the next person on
  // the device must not hear, or see the queue of, the last one's music.
  // The dev server signs this browser straight back in on the next load.
  await s("Page.navigate", { url: `${base}/#/settings` });
  const out = await evaluate(`${wait(`[...document.querySelectorAll("#view button")].some((b) => /^Sign out/.test(b.textContent))`)}
    const before = ${playing};
    [...document.querySelectorAll("#view button")].find((b) => /^Sign out/.test(b.textContent)).click();
    ${wait(`${playing} < 0 && !location.hash.startsWith("#/settings")`, 40)}
    const bar = document.getElementById("music-bar");
    return { before, after: ${playing}, bar: !!bar && !bar.hidden, hash: location.hash };`);
  if (!(out.before > 0)) fail("music sign-out", `no music was playing before signing out (t=${out.before})`);
  if (out.after >= 0) fail("music sign-out", "the music played on after signing out");
  if (out.bar) fail("music sign-out", "the player bar still shows after signing out");
  await s("Page.navigate", { url: "about:blank" });
  await s("Page.navigate", { url: `${base}/#/` });
  await evaluate(wait(`document.querySelector("#view .row")`));

  await evaluate(`const b = document.querySelector("#music-bar .mb-btn[aria-label^='Stop']"); if (b) b.click();`);
  if (ex.first()) fail("music", `threw: ${ex.first()}`);
}

// Audiobooks: Play on a book's page with a real mouse click starts the M4B in
// the player bar, now a book player; the next chapter and a 30 s skip move
// through the book; speed reaches the audio element; pausing saves the place
// in the book to the server; the book then shows in Home's Continue
// listening; and the multi-file book plays its second file from a position
// inside it.
async function audiobooks(s, evaluate, ids, ex) {
  if (!ids.books || !ids.m4b || !ids.mp3Book) {
    fail("audiobooks", "no audiobook library with The Sample Book and First Steps (run against scripts/dev-server.sh)");
    return;
  }
  const wait = (cond, n = 60) => `for (let i = 0; i < ${n} && !(${cond}); i++) await new Promise((r) => setTimeout(r, 150));`;
  console.log(`audiobooks: play #/audiobooks/book/${ids.m4b}`);
  ex.reset();
  const reset = `const { api } = await import("/js/api.js");
    await api("/audiobooks/books/${ids.m4b}/finished", { method: "DELETE" });
    await api("/audiobooks/books/${ids.mp3Book}/finished", { method: "DELETE" });`;
  await evaluate(reset);
  await s("Page.navigate", { url: `${base}/#/audiobooks/book/${ids.m4b}` });
  const btn = await evaluate(`${wait(`document.querySelector(".book-page .btn-primary")`)}
    const b = document.querySelector(".book-page .btn-primary");
    if (!b) return null;
    const r = b.getBoundingClientRect();
    const x = r.left + r.width / 2, y = r.top + r.height / 2;
    return { x, y, label: b.textContent, hit: document.elementFromPoint(x, y)?.closest("button") === b };`);
  if (!btn) {
    fail("audiobooks", "the book page has no Play button");
    return;
  }
  if (!btn.hit) fail("audiobooks", "the Play button is covered by something else");
  await s("Input.dispatchMouseEvent", { type: "mouseMoved", x: btn.x, y: btn.y });
  await s("Input.dispatchMouseEvent", { type: "mousePressed", x: btn.x, y: btn.y, button: "left", clickCount: 1 });
  await s("Input.dispatchMouseEvent", { type: "mouseReleased", x: btn.x, y: btn.y, button: "left", clickCount: 1 });
  const playing = `(() => { const a = [...document.querySelectorAll("audio.mb-audio")].find((e) => e.getAttribute("src") && !e.paused); return a ? a.currentTime : -1; })()`;
  const started = await evaluate(`${wait(`${playing} > 0.5`)}
    const bar = document.getElementById("music-bar");
    const shown = (sel) => { const e = bar && bar.querySelector(sel); return !!e && !e.hidden; };
    return { t: ${playing}, book: bar ? bar.dataset.book : null, title: bar ? bar.querySelector(".mb-title").textContent : "",
      skip: shown("[aria-label='Back 15 seconds']") && shown("[aria-label='Forward 30 seconds']"), shuffle: shown("[aria-label='Shuffle']"),
      session: navigator.mediaSession && navigator.mediaSession.metadata ? navigator.mediaSession.metadata.title : "" };`);
  if (!(started.t > 0.5)) fail("audiobooks", `the book did not start playing (t=${started.t})`);
  if (started.book !== String(ids.m4b)) fail("audiobooks", `the bar is not playing the book (book=${started.book})`);
  if (started.title !== "Opening") fail("audiobooks", `the bar shows "${started.title}", not the first chapter`);
  if (!started.skip || started.shuffle) fail("audiobooks", "the bar does not show the book controls in place of the music ones");
  if (started.session !== "Opening") fail("audiobooks", `the lock screen shows "${started.session}", not the chapter`);

  // Next chapter, then speed, then a 30 s skip past the end of a short book.
  const moved = await evaluate(`
    const p = await import("/js/music/player.js");
    document.querySelector("#music-bar [aria-label='Next chapter']").click();
    ${wait(`p.bookPos() >= 8 && document.querySelector("#music-bar .mb-title").textContent === "The Middle"`)}
    const chapter = document.querySelector("#music-bar .mb-title").textContent;
    const sel = document.querySelector("#music-bar select[aria-label='Playback speed']");
    sel.value = "1.5";
    sel.dispatchEvent(new Event("change"));
    const rate = [...document.querySelectorAll("audio.mb-audio")].find((e) => e.getAttribute("src")).playbackRate;
    return { pos: p.bookPos(), chapter, rate };`);
  if (moved.chapter !== "The Middle") fail("audiobooks", `Next chapter shows "${moved.chapter}" at ${moved.pos} s`);
  if (moved.rate !== 1.5) fail("audiobooks", `speed 1.5 did not reach the audio (${moved.rate})`);

  // Pausing saves the place to the server.
  const saved = await evaluate(`
    const p = await import("/js/music/player.js");
    const n = p.debug.saves.length;
    await new Promise((r) => setTimeout(r, 600));
    document.querySelector("#music-bar .mb-play").click();
    ${wait(`p.debug.saves.length > n`)}
    const want = p.bookPos();
    let got = null;
    for (let i = 0; i < 20; i++) {
      got = await fetch("/api/v1/audiobooks/books/${ids.m4b}/progress").then((r) => r.json());
      if (Math.abs(got.position_s - want) < 0.5) break;
      await new Promise((r) => setTimeout(r, 150));
    }
    return { want, got };`);
  if (!(saved.got.position_s >= 8) || Math.abs(saved.got.position_s - saved.want) > 0.5 || saved.got.finished) {
    fail("audiobooks", `pausing at ${saved.want} s saved ${JSON.stringify(saved.got)}`);
  }
  console.log(`  paused at ${saved.want.toFixed(1)} s, server has ${saved.got.position_s} s`);

  // Home shows it in Continue listening.
  await s("Page.navigate", { url: `${base}/#/` });
  const row = await evaluate(`${wait(`document.querySelector('[data-row="continue_listening"] .book-card')`)}
    return [...document.querySelectorAll('[data-row="continue_listening"] .book-card')].map((a) => a.getAttribute("href"));`);
  if (!row.includes(`#/audiobooks/book/${ids.m4b}`)) fail("audiobooks", `Continue listening on Home lists ${JSON.stringify(row)}`);

  // The two-file book, from 14 s: 2 s into its second 12 s file.
  const multi = await evaluate(`
    const p = await import("/js/music/player.js");
    await p.playBook(${ids.mp3Book}, { atS: 14 });
    ${wait(`${playing} > 0.3`)}
    const c = p.current();
    return { title: document.querySelector("#music-bar .mb-title").textContent, index: c ? c.index : -1, pos: p.bookPos() };`);
  if (multi.index !== 1 || multi.title !== "Departure" || !(multi.pos >= 14)) fail("audiobooks", `14 s into First Steps played ${JSON.stringify(multi)}`);

  // Stopping saves the place once more; the resets wait for that, so later
  // steps see a Home without Continue listening.
  await evaluate(`const b = document.querySelector("#music-bar .mb-btn[aria-label^='Stop']"); if (b) b.click();
    await new Promise((r) => setTimeout(r, 800));
    ${reset}`);
  if (ex.first()) fail("audiobooks", `threw: ${ex.first()}`);
}

// Podcasts: subscribing to the dev server's sample feed by typing its URL
// into the Podcasts page opens the show with its two episodes; Play with a
// real mouse click starts the newest through VCRX's stream route in the
// player bar, now a podcast player (skips and speed, no chapters); speed
// reaches the audio; pausing saves the place to the server; and the
// Podcasts page then lists the show.
async function podcasts(s, evaluate, ids, ex) {
  if (!ids.podcasts) {
    fail("podcasts", "podcasts are off for this user (run against scripts/dev-server.sh)");
    return;
  }
  const feed = process.env.VCRX_SMOKE_FEED || `http://127.0.0.1:${Number(new URL(base).port) + 1000}/feed.xml`;
  const wait = (cond, n = 60) => `for (let i = 0; i < ${n} && !(${cond}); i++) await new Promise((r) => setTimeout(r, 150));`;
  console.log(`podcasts: subscribe to ${feed}`);
  ex.reset();
  await s("Page.navigate", { url: `${base}/#/podcasts` });
  const shown = await evaluate(`${wait(`document.querySelector(".podcast-add input")`)}
    const input = document.querySelector(".podcast-add input");
    if (!input) return null;
    input.value = ${JSON.stringify(feed)};
    document.querySelector(".podcast-add button[type=submit]").click();
    ${wait(`location.hash.startsWith("#/podcasts/show/") && document.querySelector(".episodes .episode .episode-play")`, 120)}
    return { hash: location.hash, title: document.querySelector(".podcast-page h1")?.textContent || "",
      episodes: [...document.querySelectorAll(".episodes .episode .episode-title")].map((e) => e.textContent),
      art: !!document.querySelector(".podcast-page .music-head img") };`);
  if (!shown) {
    fail("podcasts", "the Podcasts page has no feed URL box");
    return;
  }
  if (shown.title !== "Harbor Radio Hour") fail("podcasts", `subscribing opened ${shown.hash} titled "${shown.title}"`);
  if (shown.episodes.length !== 2 || shown.episodes[0] !== "Episode Two: Fog Signals") fail("podcasts", `the show lists ${JSON.stringify(shown.episodes)}`);
  if (!shown.art) fail("podcasts", "the show has no artwork from VCRX");
  const showId = Number(shown.hash.split("/").pop());
  // A run before this one may have played it; start from its beginning.
  await evaluate(`const { api } = await import("/js/api.js");
    for (const e of (await api("/podcasts/shows/${showId}")).episodes) await api("/podcasts/episodes/" + e.id + "/played", { method: "PUT", body: { played: false } });`);
  await s("Page.reload");
  const btn = await evaluate(`${wait(`document.querySelector(".episodes .episode .episode-play")`)}
    const b = document.querySelector(".episodes .episode .episode-play");
    if (!b) return null;
    b.scrollIntoView({ block: "center" });
    const r = b.getBoundingClientRect();
    const x = r.left + r.width / 2, y = r.top + r.height / 2;
    return { x, y, id: b.closest("li").dataset.episode, hit: document.elementFromPoint(x, y)?.closest("button") === b };`);
  if (!btn) {
    fail("podcasts", "the episode has no Play button");
    return;
  }
  if (!btn.hit) fail("podcasts", "the episode's Play button is covered by something else");
  await s("Input.dispatchMouseEvent", { type: "mouseMoved", x: btn.x, y: btn.y });
  await s("Input.dispatchMouseEvent", { type: "mousePressed", x: btn.x, y: btn.y, button: "left", clickCount: 1 });
  await s("Input.dispatchMouseEvent", { type: "mouseReleased", x: btn.x, y: btn.y, button: "left", clickCount: 1 });
  const audio = `[...document.querySelectorAll("audio.mb-audio")].find((e) => e.getAttribute("src") && !e.paused)`;
  const started = await evaluate(`${wait(`(${audio})?.currentTime > 0.5`)}
    const a = ${audio};
    const bar = document.getElementById("music-bar");
    const visible = (sel) => { const e = bar && bar.querySelector(sel); return !!e && !e.hidden; };
    return { t: a ? a.currentTime : -1, src: a ? a.getAttribute("src") : "", episode: bar ? bar.dataset.episode : null,
      title: bar ? bar.querySelector(".mb-title").textContent : "", show: bar ? bar.querySelector(".mb-artist").textContent : "",
      skip: visible("[aria-label='Back 15 seconds']") && visible("[aria-label='Forward 30 seconds']"),
      chapters: visible("[aria-label='Next chapter']"), shuffle: visible("[aria-label='Shuffle']"),
      lit: !!document.querySelector(".episodes li.episode.is-current[data-episode='" + ${JSON.stringify(btn.id)} + "']"),
      session: navigator.mediaSession && navigator.mediaSession.metadata ? navigator.mediaSession.metadata.title : "" };`);
  if (!(started.t > 0.5)) fail("podcasts", `the episode did not start playing (t=${started.t})`);
  if (started.src !== `/api/v1/podcasts/episodes/${btn.id}/stream`) fail("podcasts", `the audio comes from ${started.src}, not VCRX's stream route`);
  if (started.episode !== btn.id) fail("podcasts", `the bar is not playing the episode (episode=${started.episode})`);
  if (started.title !== "Episode Two: Fog Signals" || started.show !== "Harbor Radio Hour") fail("podcasts", `the bar shows "${started.title}" by "${started.show}"`);
  if (!started.skip || started.chapters || started.shuffle) fail("podcasts", "the bar does not show the podcast controls (skips, no chapters, no shuffle)");
  if (!started.lit) fail("podcasts", "the playing episode is not lit on the show page");
  if (started.session !== "Episode Two: Fog Signals") fail("podcasts", `the lock screen shows "${started.session}"`);

  // Speed, then Back 15 seconds near the start (it stops at 0), then pausing
  // saves the place.
  const saved = await evaluate(`
    const p = await import("/js/music/player.js");
    const sel = document.querySelector("#music-bar select[aria-label='Playback speed']");
    sel.value = "1.5";
    sel.dispatchEvent(new Event("change"));
    const rate = ${audio}.playbackRate;
    document.querySelector("#music-bar [aria-label='Back 15 seconds']").click();
    await new Promise((r) => setTimeout(r, 1500));
    const n = p.debug.saves.length;
    document.querySelector("#music-bar .mb-play").click();
    ${wait(`p.debug.saves.length > n`)}
    const want = p.bookPos();
    let got = null;
    for (let i = 0; i < 20; i++) {
      got = await fetch("/api/v1/podcasts/episodes/${btn.id}/progress").then((r) => r.json());
      if (Math.abs(got.position_seconds - want) < 0.5) break;
      await new Promise((r) => setTimeout(r, 150));
    }
    return { rate, want, got, saves: p.debug.saves.slice(n) };`);
  if (saved.rate !== 1.5) fail("podcasts", `speed 1.5 did not reach the audio (${saved.rate})`);
  if (!(saved.got.position_seconds > 0.5) || Math.abs(saved.got.position_seconds - saved.want) > 0.5 || saved.got.played) {
    fail("podcasts", `pausing at ${saved.want} s saved ${JSON.stringify(saved.got)}`);
  }
  console.log(`  paused at ${saved.want.toFixed(1)} s, server has ${saved.got.position_seconds} s`);

  // The Podcasts page lists the show, with its unplayed count.
  await s("Page.navigate", { url: `${base}/#/podcasts` });
  const page = await evaluate(`${wait(`document.querySelector('[data-row="shows"] .podcast-card')`)}
    const c = document.querySelector('[data-row="shows"] .podcast-card[data-podcast="${showId}"]');
    return { card: !!c, badge: c && c.querySelector(".podcast-unplayed") ? c.querySelector(".podcast-unplayed").textContent : "",
      nav: [...document.querySelectorAll("#nav-more-menu a")].some((a) => a.getAttribute("href") === "#/podcasts") &&
        ![...document.querySelectorAll("#nav a")].some((a) => a.getAttribute("href") === "#/podcasts") };`);
  if (!page.card) fail("podcasts", "the Podcasts page does not list the show");
  if (page.badge !== "2") fail("podcasts", `the show's unplayed badge says "${page.badge}"`);
  if (!page.nav) fail("podcasts", "Podcasts is not under the top bar's More (or is still in the bar itself)");

  await evaluate(`const b = document.querySelector("#music-bar .mb-btn[aria-label^='Stop']"); if (b) b.click();
    await new Promise((r) => setTimeout(r, 500));`);
  if (ex.first()) fail("podcasts", `threw: ${ex.first()}`);
}

// interceptor answers the page's requests in flight, through the Fetch
// domain: intercept(pattern, stage, handler) hands each matching request,
// paused, to handler; stopIntercepting() lets everything through again.
// onEvent registers a listener for the page's CDP events. Made once, so two
// checks never both answer one paused request.
function interceptor(s, onEvent) {
  let paused = null;
  onEvent(async (m) => {
    if (m.method !== "Fetch.requestPaused") return;
    try {
      if (paused) await paused(m.params);
      else await s("Fetch.continueRequest", { requestId: m.params.requestId });
    } catch { /* the page went away */ }
  });
  const fulfill = (p, code, body, headers = [{ name: "Content-Type", value: "application/json" }]) => s("Fetch.fulfillRequest",
    { requestId: p.requestId, responseCode: code, responseHeaders: headers, body: Buffer.from(JSON.stringify(body)).toString("base64") });
  return {
    async intercept(urlPattern, requestStage, handler) {
      paused = handler;
      await s("Fetch.enable", { patterns: [{ urlPattern, requestStage }] });
    },
    async stopIntercepting() {
      await s("Fetch.disable");
      paused = null;
    },
    fulfill,
    // rewrite answers a paused response with its own JSON, changed by fn.
    rewrite: (fn) => async (p) => {
      const b = await s("Fetch.getResponseBody", { requestId: p.requestId });
      const json = JSON.parse(b.base64Encoded ? Buffer.from(b.body, "base64").toString("utf8") : b.body);
      await fulfill(p, p.responseStatusCode, fn(json, p), p.responseHeaders);
    },
  };
}

// freshPage loads the app anew at path: a new document, which asks for /me
// again and has counted no requests yet. (A reload right after a hash change
// can reload the page before the change, so it goes by way of about:blank.)
async function freshPage(s, path) {
  await s("Page.navigate", { url: "about:blank" });
  await s("Page.navigate", { url: `${base}/#${path}` });
  await sleep(300);
}

// The Podcasts dashboard, against the stand-in for Apple's directory that
// "vcrx dev-feeds" serves (scripts/dev-server.sh: Tidewater Talk, Harbor
// Radio Hour, which podcasts() above subscribed to, and the explicit Night
// Ferry Confessions). The search box sits above Continue listening, New
// episodes and Your shows, then Popular; the category picker shows on first
// open (or from Categories) and saving Comedy draws "Popular in Comedy" with
// Harbor Radio Hour already Subscribed; Subscribe on a Popular card, with a
// real mouse click, subscribes, reads Subscribed and adds the show to Your
// shows, and Subscribed opens it; search marks what the person subscribes to,
// and subscribing from the results never searches again; a show unsubscribed
// on its page reads Subscribe again on return; Continue listening resumes an
// episode from where it stopped, and after a pause from the newer place, and
// drops it once played to the end. New episodes lists five, then All (Daily
// Tide brings eight); Skip on first open saves a choice of none; a chart that
// failed says so and Try again draws it; an empty one draws no row. With
// podcasts.search off (the /me answer
// rewritten in flight) the page has no search, no Popular and asks nothing of
// the categories, charts or search routes.
async function podcastDashboard(s, evaluate, ids, ex, net) {
  if (!ids.podcasts) return; // podcasts() above has failed already
  const wait = (cond, n = 60) => `for (let i = 0; i < ${n} && !(${cond}); i++) await new Promise((r) => setTimeout(r, 150));`;
  const where = "podcast dashboard";
  console.log(where);
  ex.reset();
  const { intercept, stopIntercepting, fulfill, rewrite } = net;
  // Daily Tide: eight recent episodes, not in the directory (dev-feeds), so
  // there are more new episodes than the dashboard lists before "All".
  const daily = new URL("/directory/9004.xml", process.env.VCRX_SMOKE_FEED || `http://127.0.0.1:${Number(new URL(base).port) + 1000}/feed.xml`).href;
  const extras = ["Tidewater Talk", "Night Ferry Confessions", "Daily Tide"];
  const unsubscribeExtras = `const { api } = await import("/js/api.js");
    for (const p of (await api("/podcasts")).podcasts)
      if (${JSON.stringify(extras)}.includes(p.title)) await api("/podcasts/shows/" + p.id, { method: "DELETE" });`;
  const prep = await evaluate(`${unsubscribeExtras}
    await api("/podcasts", { method: "POST", body: { url: ${JSON.stringify(daily)} } });
    const newTotal = (await api("/podcasts/new?limit=50")).episodes.length;
    const me = await api("/me");
    const harbor = (await api("/podcasts")).podcasts.find((p) => p.title === "Harbor Radio Hour");
    let ep = null;
    if (harbor) {
      // The newest episode part way (Continue listening), the other not started (New episodes).
      const eps = (await api("/podcasts/shows/" + harbor.id)).episodes;
      for (const e of eps) await api("/podcasts/episodes/" + e.id + "/played", { method: "PUT", body: { played: false } });
      ep = eps[0];
      await api("/podcasts/episodes/" + ep.id + "/progress", { method: "PUT", body: { position_seconds: 5 } });
    }
    return { search: !!me.podcast_search, harbor: harbor ? harbor.id : null, ep: ep ? ep.id : null, newTotal,
      chosen: (await api("/podcasts/categories")).chosen };`);
  if (!prep.search) {
    fail(where, "podcasts.search is off on the dev server (scripts/dev-server.sh turns it on)");
    return;
  }
  if (!prep.harbor) {
    fail(where, "Harbor Radio Hour is not subscribed (podcasts() above subscribes to it)");
    return;
  }
  // A fresh page, so its requests can be counted.
  await freshPage(s, "/podcasts");
  const first = await evaluate(`${wait(`document.querySelector('[data-row="shows"] .podcast-card') && document.querySelector(".podcast-popular-head")`)}
    const page = document.querySelector(".podcasts-page");
    const at = (sel) => { const e = page && page.querySelector(sel); return e ? [...page.querySelectorAll("*")].indexOf(e) : -1; };
    return { order: [".podcast-search", '[data-row="continue"]', '[data-row="new"]', '[data-row="shows"]', ".podcast-popular-head"].map(at),
      picker: !!document.querySelector(".podcast-categories"),
      cont: [...document.querySelectorAll('[data-row="continue"] .podcast-continue')].map((b) => b.dataset.episode),
      left: (document.querySelector('[data-row="continue"] .podcast-continue .faint') || {}).textContent || "",
      newCount: document.querySelectorAll('[data-row="new"] .episode').length,
      allNew: (document.querySelector('[data-row="new"] .podcast-all-new') || {}).textContent || "" };`);
  if (first.order.some((i) => i < 0) || first.order.some((i, n) => n && i < first.order[n - 1])) {
    fail(where, `sections missing or out of order (search, continue, new, shows, popular): ${JSON.stringify(first.order)}`);
  }
  if (!prep.chosen && !first.picker) fail(where, "the category picker did not show on first open");
  if (!first.cont.includes(String(prep.ep))) fail(where, `Continue listening lists ${JSON.stringify(first.cont)}, not episode ${prep.ep}`);
  if (!/left$/.test(first.left)) fail(where, `a Continue listening card says "${first.left}", not the time left`);
  if (prep.newTotal <= 5) fail(where, `the server has ${prep.newTotal} new episodes; Daily Tide (dev-feeds) should bring more than five`);
  if (first.newCount !== Math.min(5, prep.newTotal)) fail(where, `New episodes lists ${first.newCount} before All new episodes, not the first five`);
  // The same rule as the page: at the load limit (50) there may be more, so no "All".
  const wantAll = prep.newTotal >= 50 ? `The ${prep.newTotal} newest episodes` : `All ${prep.newTotal} new episodes`;
  if (first.allNew !== wantAll) fail(where, `the button under New episodes reads "${first.allNew}", not "${wantAll}"`);
  const allNew = await evaluate(`document.querySelector('[data-row="new"] .podcast-all-new')?.click();
    ${wait(`document.querySelectorAll('[data-row="new"] .episode').length > 5`)}
    return document.querySelectorAll('[data-row="new"] .episode').length;`);
  if (allNew !== prep.newTotal) fail(where, `All new episodes lists ${allNew}, not the server's ${prep.newTotal}`);

  // Skip on first open saves a choice of none, and the picker stays closed
  // after a reload. Where categories were chosen already (a second run), the
  // first open is played by answering GET /podcasts/categories with chosen
  // false; Skip's PUT still reaches the server.
  if (!first.picker) {
    await intercept("*/api/v1/podcasts/categories", "Response",
      rewrite((c, p) => (p.request.method === "GET" ? { ...c, picked: [], chosen: false } : c)));
    await freshPage(s, "/podcasts");
  }
  const skipped = await evaluate(`${wait(`document.querySelector(".podcast-categories")`)}
    const shown = !!document.querySelector(".podcast-categories");
    const b = [...document.querySelectorAll(".podcast-categories button")].find((x) => x.textContent === "Skip");
    if (!b) return { shown, skip: false };
    b.click();
    ${wait(`!document.querySelector(".podcast-categories")`)}
    await new Promise((r) => setTimeout(r, 300));
    return { shown, skip: true, closed: !document.querySelector(".podcast-categories") };`);
  await stopIntercepting();
  const afterSkip = await evaluate(`return (await (await fetch("/api/v1/podcasts/categories")).json());`);
  if (!skipped.shown || !skipped.skip) fail(where, "no category picker with Skip on first open");
  else if (!skipped.closed) fail(where, "Skip did not close the category picker");
  if (!afterSkip.chosen || JSON.stringify(afterSkip.picked) !== "[]") fail(where, `after Skip the server has ${JSON.stringify({ picked: afterSkip.picked, chosen: afterSkip.chosen })}, not a choice of none`);
  await freshPage(s, "/podcasts");
  const reopened = await evaluate(`${wait(`document.querySelector(".podcast-popular-head")`)}
    return { picker: !!document.querySelector(".podcast-categories"), choose: (document.querySelector(".podcast-choose") || {}).textContent || "" };`);
  if (reopened.picker) fail(where, "after Skip the category picker opens again on reload");
  if (reopened.choose !== "Choose categories") fail(where, `after Skip the Popular button reads "${reopened.choose}"`);

  // Pick Comedy alone, from the picker on first open or from Categories.
  const picked = await evaluate(`
    if (!document.querySelector(".podcast-categories")) document.querySelector(".podcast-choose").click();
    ${wait(`document.querySelector(".podcast-categories .toggle-chip")`)}
    for (const c of document.querySelectorAll(".podcast-categories .toggle-chip"))
      if ((c.getAttribute("aria-pressed") === "true") !== (c.textContent === "Comedy")) c.click();
    [...document.querySelectorAll(".podcast-categories button")].find((b) => b.textContent === "Save").click();
    ${wait(`!document.querySelector(".podcast-categories") && document.querySelector('[data-row="chart-1303"] .podcast-chart-card')`)}
    const row = document.querySelector('[data-row="chart-1303"]');
    const card = (t) => row && [...row.querySelectorAll(".podcast-chart-card")].find((c) => c.querySelector(".title").textContent === t);
    const harbor = card("Harbor Radio Hour");
    return { picker: !!document.querySelector(".podcast-categories"), title: row ? row.querySelector("h2").textContent : "",
      titles: row ? [...row.querySelectorAll(".podcast-chart-card .title")].map((e) => e.textContent) : [],
      harbor: harbor && harbor.querySelector(".podcast-subscribed") ? harbor.querySelector(".podcast-subscribed").getAttribute("href") : "",
      saved: (await (await fetch("/api/v1/podcasts/categories")).json()).picked };`);
  if (picked.picker) fail(where, "the category picker is still open after Save");
  if (JSON.stringify(picked.saved) !== "[1303]") fail(where, `the server kept the categories ${JSON.stringify(picked.saved)}, not Comedy`);
  if (picked.title !== "Popular in Comedy") fail(where, `the Popular row is titled "${picked.title}"`);
  if (picked.titles.join("|") !== "Tidewater Talk|Harbor Radio Hour|Night Ferry Confessions") fail(where, `Popular in Comedy lists ${JSON.stringify(picked.titles)}`);
  if (picked.harbor !== `#/podcasts/show/${prep.harbor}`) fail(where, `Harbor Radio Hour does not read Subscribed, linking to its show (${picked.harbor})`);

  // Subscribe to Tidewater Talk from its Popular card with a real mouse click.
  const btn = await evaluate(`
    const card = [...document.querySelectorAll('[data-row="chart-1303"] .podcast-chart-card')].find((c) => c.querySelector(".title").textContent === "Tidewater Talk");
    const b = card && card.querySelector(".podcast-subscribe");
    if (!b) return null;
    b.scrollIntoView({ block: "center" });
    const r = b.getBoundingClientRect();
    const x = r.left + r.width / 2, y = r.top + r.height / 2;
    return { x, y, hit: document.elementFromPoint(x, y)?.closest("button") === b };`);
  if (!btn) {
    fail(where, "Tidewater Talk's Popular card has no Subscribe button");
    return;
  }
  if (!btn.hit) fail(where, "Tidewater Talk's Subscribe button is covered by something else");
  await s("Input.dispatchMouseEvent", { type: "mouseMoved", x: btn.x, y: btn.y });
  await s("Input.dispatchMouseEvent", { type: "mousePressed", x: btn.x, y: btn.y, button: "left", clickCount: 1 });
  await s("Input.dispatchMouseEvent", { type: "mouseReleased", x: btn.x, y: btn.y, button: "left", clickCount: 1 });
  const subbed = await evaluate(`
    const card = () => [...document.querySelectorAll('[data-row="chart-1303"] .podcast-chart-card')].find((c) => c.querySelector(".title").textContent === "Tidewater Talk");
    const mine = () => [...document.querySelectorAll('[data-row="shows"] .podcast-card .title')].map((e) => e.textContent);
    ${wait(`card() && card().querySelector(".podcast-subscribed") && mine().includes("Tidewater Talk")`, 120)}
    const link = card() && card().querySelector(".podcast-subscribed");
    const server = (await (await fetch("/api/v1/podcasts")).json()).podcasts.find((p) => p.title === "Tidewater Talk");
    return { href: link ? link.getAttribute("href") : "", mine: mine(), server: server ? server.id : null };`);
  if (!subbed.server) fail(where, "Subscribe on the Popular card did not subscribe on the server");
  if (subbed.href !== `#/podcasts/show/${subbed.server}`) fail(where, `the card reads "${subbed.href || "Subscribe"}", not Subscribed linking to show ${subbed.server}`);
  if (!subbed.mine.includes("Tidewater Talk")) fail(where, `Your shows did not reload with the new show: ${JSON.stringify(subbed.mine)}`);

  // Search: the server marks what the person subscribes to; subscribing from
  // the results changes the label from the server's answer, and sends nothing
  // to the directory again. The Popular card for the same show follows.
  const searched = await evaluate(`
    performance.clearResourceTimings();
    const searches = () => performance.getEntriesByType("resource").filter((e) => e.name.includes("/api/v1/podcasts/search")).length;
    const before = searches();
    const input = document.querySelector(".podcast-search input");
    input.value = "harbor";
    input.form.requestSubmit();
    ${wait(`document.querySelectorAll(".podcast-search-results li[data-feed]").length === 3`)}
    const result = (t) => [...document.querySelectorAll(".podcast-search-results li[data-feed]")].find((li) => li.querySelector("strong").textContent === t);
    const label = (t) => { const li = result(t); return !li ? "missing" : li.querySelector(".podcast-subscribed") ? "Subscribed" : li.querySelector(".podcast-subscribe") ? "Subscribe" : "?"; };
    const marks = ["Tidewater Talk", "Harbor Radio Hour", "Night Ferry Confessions"].map(label);
    const afterSearch = searches();
    result("Night Ferry Confessions").querySelector(".podcast-subscribe").click();
    ${wait(`label("Night Ferry Confessions") === "Subscribed"`, 120)}
    await new Promise((r) => setTimeout(r, 600));
    const popular = [...document.querySelectorAll('[data-row="chart-1303"] .podcast-chart-card')].find((c) => c.querySelector(".title").textContent === "Night Ferry Confessions");
    return { marks, searched: afterSearch - before, after: searches() - afterSearch, night: label("Night Ferry Confessions"),
      popular: !!(popular && popular.querySelector(".podcast-subscribed")) };`);
  if (searched.marks.join("|") !== "Subscribed|Subscribed|Subscribe") fail(where, `search results read ${JSON.stringify(searched.marks)}`);
  if (searched.searched !== 1) fail(where, `one search sent ${searched.searched} search requests`);
  if (searched.night !== "Subscribed") fail(where, `subscribing from search left the result reading "${searched.night}"`);
  if (searched.after !== 0) fail(where, `subscribing from search searched again (${searched.after} more requests)`);
  if (!searched.popular) fail(where, "the Popular card of a show subscribed from search does not read Subscribed");

  // Subscribed opens the show.
  await evaluate(`[...document.querySelectorAll('[data-row="chart-1303"] .podcast-chart-card')].find((c) => c.querySelector(".title").textContent === "Tidewater Talk").querySelector(".podcast-subscribed").click();`);
  const opened = await evaluate(`${wait(`location.hash.startsWith("#/podcasts/show/") && document.querySelector(".podcast-page h1")`)}
    return { hash: location.hash, title: (document.querySelector(".podcast-page h1") || {}).textContent || "" };`);
  if (opened.hash !== `#/podcasts/show/${subbed.server}` || opened.title !== "Tidewater Talk") fail(where, `Subscribed opened ${opened.hash} "${opened.title}"`);

  // Unsubscribed elsewhere, the dashboard says so: the label is the server's.
  await evaluate(`const { api } = await import("/js/api.js"); await api("/podcasts/shows/${subbed.server}", { method: "DELETE" });`);
  await s("Page.navigate", { url: `${base}/#/podcasts` });
  const back = await evaluate(`${wait(`document.querySelector('[data-row="chart-1303"] .podcast-chart-card')`)}
    const card = [...document.querySelectorAll('[data-row="chart-1303"] .podcast-chart-card')].find((c) => c.querySelector(".title").textContent === "Tidewater Talk");
    return { label: card ? (card.querySelector(".podcast-subscribe") ? "Subscribe" : "Subscribed") : "missing", picker: !!document.querySelector(".podcast-categories"),
      text: document.getElementById("view").innerText,
      mine: [...document.querySelectorAll('[data-row="shows"] .podcast-card .title')].map((e) => e.textContent) };`);
  if (back.label !== "Subscribe") fail(where, `after unsubscribing, Tidewater Talk's Popular card reads "${back.label}"`);
  if (back.mine.includes("Tidewater Talk")) fail(where, "after unsubscribing, Your shows still lists Tidewater Talk");
  if (back.picker) fail(where, "the category picker shows again after categories were saved");
  // The page check above may have seen only the first open, with the picker.
  const backJunk = back.text.match(/\b(null|undefined|NaN)\b|\[object \w+\]/);
  if (backJunk) fail(where, `with categories chosen the page shows "${backJunk[0]}" in "...${back.text.slice(Math.max(0, backJunk.index - 60), backJunk.index + 20).replace(/\s+/g, " ")}..."`);

  // A chart Apple did not answer (502): the row says so with Try again, which
  // draws it once the chart answers.
  await intercept("*/api/v1/podcasts/charts/*", "Request",
    (p) => fulfill(p, 502, { error: "chart_failed", message: "Apple's podcast charts did not answer. Try again later." }));
  await freshPage(s, "/podcasts");
  const failedChart = await evaluate(`${wait(`document.querySelector('.podcast-chart-slot[data-genre="1303"] .podcast-chart-failed button')`)}
    const f = document.querySelector('.podcast-chart-slot[data-genre="1303"] .podcast-chart-failed');
    return { text: f ? f.innerText : "", button: !!(f && f.querySelector("button")), row: !!document.querySelector('[data-row="chart-1303"]') };`);
  await stopIntercepting();
  const retried = await evaluate(`document.querySelector('.podcast-chart-slot[data-genre="1303"] .podcast-chart-failed button')?.click();
    ${wait(`document.querySelector('[data-row="chart-1303"] .podcast-chart-card')`)}
    return { row: !!document.querySelector('[data-row="chart-1303"] .podcast-chart-card'), failed: !!document.querySelector(".podcast-chart-failed") };`);
  if (!/Popular in Comedy/.test(failedChart.text) || !/did not answer/.test(failedChart.text) || !failedChart.button || failedChart.row) {
    fail(where, `a failed chart shows ${JSON.stringify(failedChart)}, not its message and Try again`);
  }
  if (!retried.row || retried.failed) fail(where, `Try again did not draw the chart: ${JSON.stringify(retried)}`);
  // An empty chart draws no row at all.
  await intercept("*/api/v1/podcasts/charts/*", "Request", (p) => fulfill(p, 200, { category: { id: 1303, name: "Comedy" }, shows: [] }));
  await freshPage(s, "/podcasts");
  const emptyChart = await evaluate(`${wait(`document.querySelector('.podcast-chart-slot[data-genre="1303"]') && !document.querySelector('.podcast-chart-slot [role="status"]')`)}
    await new Promise((r) => setTimeout(r, 300));
    const slot = document.querySelector('.podcast-chart-slot[data-genre="1303"]');
    return { slot: !!slot, children: slot ? slot.children.length : -1, text: slot ? slot.innerText : "" };`);
  await stopIntercepting();
  if (!emptyChart.slot || emptyChart.children !== 0) fail(where, `an empty chart drew "${emptyChart.text.replace(/\s+/g, " ").slice(0, 120)}"`);
  await freshPage(s, "/podcasts");

  // A slow place lookup never overrides a newer choice: Continue listening
  // is clicked while its place is held back in flight, then a new episode
  // is played; when the place arrives, the new episode keeps playing.
  await intercept("*/api/v1/podcasts/episodes/*/progress", "Request", async (p) => {
    if (p.request.method === "GET") await sleep(1500);
    await s("Fetch.continueRequest", { requestId: p.requestId });
  });
  const race = await evaluate(`const stop = document.querySelector("#music-bar .mb-btn[aria-label^='Stop']"); if (stop) stop.click();
    ${wait(`document.querySelector('[data-row="continue"] .podcast-continue[data-episode="${prep.ep}"]') && document.querySelector('[data-row="new"] .episode .episode-play')`)}
    document.querySelector('[data-row="continue"] .podcast-continue[data-episode="${prep.ep}"]').click();
    await new Promise((r) => setTimeout(r, 200));
    const b = document.querySelector('[data-row="new"] .episode');
    b.querySelector(".episode-play").click();
    await new Promise((r) => setTimeout(r, 2500));
    return { want: b.dataset.episode, got: (document.getElementById("music-bar") || {}).dataset?.episode || null };`);
  await stopIntercepting();
  if (race.got !== race.want) fail(where, `a slow Continue listening lookup took over: the bar plays episode ${race.got}, not ${race.want} chosen after it`);
  await evaluate(`const b = document.querySelector("#music-bar .mb-btn[aria-label^='Stop']"); if (b) b.click();
    await new Promise((r) => setTimeout(r, 800));`);

  // Continue listening resumes from where it stopped, with a real mouse click.
  const cont = await evaluate(`${wait(`document.querySelector('[data-row="continue"] .podcast-continue[data-episode="${prep.ep}"]')`)}
    const b = document.querySelector('[data-row="continue"] .podcast-continue[data-episode="${prep.ep}"]');
    if (!b) return null;
    b.scrollIntoView({ block: "center" });
    const r = b.getBoundingClientRect();
    const x = r.left + r.width / 2, y = r.top + r.height / 3;
    return { x, y, hit: document.elementFromPoint(x, y)?.closest("button") === b };`);
  if (!cont) fail(where, `no Continue listening card for episode ${prep.ep}`);
  else {
    if (!cont.hit) fail(where, "the Continue listening card is covered by something else");
    await s("Input.dispatchMouseEvent", { type: "mouseMoved", x: cont.x, y: cont.y });
    await s("Input.dispatchMouseEvent", { type: "mousePressed", x: cont.x, y: cont.y, button: "left", clickCount: 1 });
    await s("Input.dispatchMouseEvent", { type: "mouseReleased", x: cont.x, y: cont.y, button: "left", clickCount: 1 });
    const audio = `[...document.querySelectorAll("audio.mb-audio")].find((e) => e.getAttribute("src") && !e.paused)`;
    // The first moment it plays: from 5 s, not from the start.
    const resumed = await evaluate(`${wait(`(${audio})?.currentTime > 0.3`)}
      const a = ${audio};
      return { t: a ? a.currentTime : -1, episode: (document.getElementById("music-bar") || {}).dataset?.episode || null };`);
    if (resumed.episode !== String(prep.ep) || !(resumed.t >= 4.5 && resumed.t < 9)) fail(where, `Continue listening played ${JSON.stringify(resumed)}, not episode ${prep.ep} from 5 s`);
    // Paused further on, the same card resumes from the newer place, not the
    // one the page loaded with, and shows it.
    const card = `document.querySelector('[data-row="continue"] .podcast-continue[data-episode="${prep.ep}"]')`;
    const later = await evaluate(`const p = await import("/js/music/player.js");
      ${wait(`(${audio})?.currentTime > 7.5`, 80)}
      const n = p.debug.saves.length;
      document.querySelector("#music-bar .mb-play").click();
      ${wait(`p.debug.saves.length > n`)}
      const saved = p.debug.saves[p.debug.saves.length - 1];
      await new Promise((r) => setTimeout(r, 300));
      const c = ${card};
      if (!c) return { saved: saved ? saved.position_s : -1, card: false };
      c.scrollIntoView({ block: "center" });
      const r = c.getBoundingClientRect();
      return { saved: saved ? saved.position_s : -1, card: true, left: c.querySelector(".faint").textContent, x: r.left + r.width / 2, y: r.top + r.height / 3 };`);
    if (!later.card) fail(where, "the Continue listening card left the row after a pause part way");
    else {
      if (later.left === first.left) fail(where, `after a pause at ${later.saved} s the card still says "${later.left}"`);
      await s("Input.dispatchMouseEvent", { type: "mouseMoved", x: later.x, y: later.y });
      await s("Input.dispatchMouseEvent", { type: "mousePressed", x: later.x, y: later.y, button: "left", clickCount: 1 });
      await s("Input.dispatchMouseEvent", { type: "mouseReleased", x: later.x, y: later.y, button: "left", clickCount: 1 });
      const again = await evaluate(`${wait(`(${audio})?.currentTime > 0.3`)}
        const a = ${audio};
        return a ? a.currentTime : -1;`);
      if (!(later.saved > 7 && again >= later.saved - 0.5)) fail(where, `paused at ${later.saved} s, the same card played from ${again} s`);
      // Played to its end, the episode leaves Continue listening.
      const gone = await evaluate(`const a = ${audio};
        // The episode is 15 s long; a converted stream may not know its length.
        if (a) a.currentTime = Number.isFinite(a.duration) ? Math.max(0, a.duration - 0.4) : 14.6;
        ${wait(`!${card}`, 80)}
        return !${card};`);
      if (!gone) fail(where, "an episode played to its end stays in Continue listening");
      // Redrawing New episodes (All, then Fewer) does not bring it back.
      const toggled = await evaluate(`const seen = [];
        for (let i = 0; i < 2; i++) {
          const b = document.querySelector('[data-row="new"] .podcast-all-new');
          if (!b) break;
          const label = b.textContent;
          b.click();
          ${wait(`document.querySelector('[data-row="new"] .podcast-all-new') && document.querySelector('[data-row="new"] .podcast-all-new').textContent !== label`)}
          seen.push(!!${card});
        }
        return seen;`);
      if (toggled.length !== 2 || toggled.some(Boolean)) fail(where, `after All and Fewer the finished episode is back in Continue listening: ${JSON.stringify(toggled)}`);
    }
    await evaluate(`const b = document.querySelector("#music-bar .mb-btn[aria-label^='Stop']"); if (b) b.click();
      await new Promise((r) => setTimeout(r, 500));`);
  }
  await evaluate(unsubscribeExtras);
  if (ex.first()) fail(where, `threw: ${ex.first()}`);

  // podcasts.search off: the same page, with /me saying so.
  console.log("podcast dashboard, search off");
  ex.reset();
  await intercept("*/api/v1/me", "Response", rewrite((me) => ({ ...me, podcast_search: false })));
  // A new page, so the app asks for /me again.
  await freshPage(s, "/podcasts");
  const off = await evaluate(`${wait(`document.querySelector('[data-row="shows"] .podcast-card')`)}
    await new Promise((r) => setTimeout(r, 800));
    const asked = performance.getEntriesByType("resource").map((e) => e.name).filter((n) => /\\/api\\/v1\\/podcasts\\/(categories|charts|search)/.test(n));
    const view = document.getElementById("view");
    return { shows: !!document.querySelector('[data-row="shows"] .podcast-card'), search: !!document.querySelector(".podcast-search"),
      popular: !!document.querySelector(".podcast-popular, .podcast-categories, .podcast-chart-card"), asked, feed: !!document.querySelector(".podcast-add input"),
      error: !!document.querySelector("#view .error-box"), text: view ? view.innerText : "" };`);
  await stopIntercepting();
  if (!off.shows || !off.feed) fail(where, "with search off the page lost Your shows or the feed URL box");
  if (off.search) fail(where, "with search off the page still shows the search box");
  if (off.popular) fail(where, "with search off the page still shows Popular or the category picker");
  if (off.asked.length) fail(where, `with search off the page still asked ${JSON.stringify(off.asked)}`);
  if (off.error) fail(where, `with search off the page shows an error box: ${off.text.slice(0, 160)}`);
  const junk = off.text.match(/\b(null|undefined|NaN)\b|\[object \w+\]/);
  if (junk) fail(where, `with search off the page shows "${junk[0]}"`);
  await s("Page.navigate", { url: `${base}/#/` });
  if (ex.first()) fail(where, `with search off threw: ${ex.first()}`);
}

// An audiobook library's dashboard: Continue listening (the book in
// progress), Recently added (every book, newest first), then a row for the
// Sample Series in its order and one for B. Writer, both two books long, and
// none for A. Author's one book; All books opens the full grid. Continue
// listening asks this library's books in progress, not every library's. One
// request brings the library's author and series lists; each series or author row
// asks without them (facets=0), so the lists are not sent once per row.
async function audiobookDashboard(s, evaluate, ids, ex, net) {
  if (!ids.books || !ids.mp3Book) return; // audiobooks() above has failed already
  const wait = (cond, n = 60) => `for (let i = 0; i < ${n} && !(${cond}); i++) await new Promise((r) => setTimeout(r, 150));`;
  const where = "audiobook dashboard";
  console.log(`${where} (#/audiobooks/${ids.books})`);
  ex.reset();
  const progress = (body) => evaluate(`const { api } = await import("/js/api.js");
    await api("/audiobooks/books/${ids.mp3Book}/progress", { method: "PUT", body: ${JSON.stringify(body)} });`);
  await progress({ position_s: 3 });
  // A fresh page, so its requests can be counted.
  await freshPage(s, `/audiobooks/${ids.books}`);
  const dash = await evaluate(`${wait(`document.querySelector('[data-row="series:Sample Series"] .book-card') && document.querySelector('[data-row="author:B. Writer"] .book-card')`)}
    await new Promise((r) => setTimeout(r, 300));
    const titles = (key) => [...document.querySelectorAll('[data-row="' + key + '"] .book-card .title')].map((e) => e.textContent);
    const asked = performance.getEntriesByType("resource").map((e) => e.name);
    const books = asked.filter((n) => n.includes("/api/v1/audiobooks/libraries/${ids.books}/books"));
    const rowQ = (n) => n.includes("facets=0") && !n.includes("state=");
    return { text: document.getElementById("view").innerText, rows: [...document.querySelectorAll(".books-dashboard [data-row]")].map((r) => r.dataset.row + " " + r.querySelector("h2").textContent),
      cont: titles("continue"), added: titles("added"), series: titles("series:Sample Series"), author: titles("author:B. Writer"),
      all: (document.querySelector(".books-dashboard .books-all") || {}).getAttribute?.("href") || "",
      full: books.filter((n) => !n.includes("facets=0")).length, light: books.filter(rowQ).length,
      started: books.filter((n) => n.includes("state=in_progress") && n.includes("facets=0")).length,
      across: asked.filter((n) => n.includes("/api/v1/audiobooks/continue")).length };`);
  const wantRows = ["continue Continue listening", "added Recently added", "series:Sample Series Sample Series series", "author:B. Writer By B. Writer"];
  if (dash.rows.join("|") !== wantRows.join("|")) fail(where, `rows are ${JSON.stringify(dash.rows)}`);
  if (dash.cont.join("|") !== "First Steps") fail(where, `Continue listening lists ${JSON.stringify(dash.cont)}`);
  if (dash.added.length !== 3) fail(where, `Recently added lists ${JSON.stringify(dash.added)}`);
  if (dash.series.join("|") !== "First Steps|Second Steps") fail(where, `the series row lists ${JSON.stringify(dash.series)}, not the series in order`);
  if (dash.author.length !== 2) fail(where, `B. Writer's row lists ${JSON.stringify(dash.author)}`);
  if (dash.full !== 1 || dash.light !== 2) fail(where, `the dashboard asked for the author and series lists ${dash.full} times and without them ${dash.light} times (want 1 and 2)`);
  // Continue listening asks this library's books in progress, so another library's books cannot crowd out this one's.
  if (dash.started !== 1 || dash.across !== 0) fail(where, `Continue listening asked this library ${dash.started} times and every library ${dash.across} times (want 1 and 0)`);
  if (dash.all !== `#/audiobooks/${ids.books}/all`) fail(where, `All books links to "${dash.all}"`);
  const dashJunk = dash.text.match(/\b(null|undefined|NaN)\b|\[object \w+\]/);
  if (dashJunk) fail(where, `shows "${dashJunk[0]}"`);
  await s("Page.navigate", { url: `${base}/#/audiobooks/${ids.books}/all` });
  const grid = await evaluate(`${wait(`document.querySelector(".book-grid .book-card")`)}
    return { cards: document.querySelectorAll(".book-grid .book-card").length, crumb: (document.querySelector(".books-crumb a") || {}).getAttribute?.("href") || "" };`);
  if (grid.cards !== 3) fail(where, `All books shows ${grid.cards} books`);
  if (grid.crumb !== `#/audiobooks/${ids.books}`) fail(where, `All books does not link back to the dashboard (${grid.crumb})`);
  // Continue listening failing (500) leaves its row out, and the rest of the page draws.
  await net.intercept("*/api/v1/audiobooks/libraries/*/books?*state=in_progress*", "Request",
    (p) => net.fulfill(p, 500, { error: "internal", message: "Something went wrong." }));
  await freshPage(s, `/audiobooks/${ids.books}`);
  const failedRow = await evaluate(`${wait(`document.querySelector('[data-row="added"] .book-card') || document.querySelector("#view .error-box")`)}
    return { added: !!document.querySelector('[data-row="added"] .book-card'), cont: !!document.querySelector('[data-row="continue"]'),
      error: !!document.querySelector("#view .error-box") };`);
  await net.stopIntercepting();
  if (!failedRow.added || failedRow.error || failedRow.cont) fail(where, `with Continue listening failing the page shows ${JSON.stringify(failedRow)}, not the other rows`);
  await evaluate(`const { api } = await import("/js/api.js"); await api("/audiobooks/books/${ids.mp3Book}/finished", { method: "DELETE" });`);
  if (ex.first()) fail(where, `threw: ${ex.first()}`);
}

// The Live Music Archive, against the invented band "vcrx dev-feeds" serves
// in place of archive.org (scripts/dev-server.sh): search finds it, its page
// lists the year's two recordings of one night under one heading, a show
// lists its MP3 tracks and says the soundboard is stream-only, and pressing a
// track plays it through VCRX in the music bar, which links back to the show.
// Before any search, the page is the front page: the featured band and rows
// of its recordings, every picture served by VCRX.
async function liveMusicArchive(s, evaluate, ids, ex) {
  if (!ids.lma) {
    fail("lma", "the Live Music Archive is off for this user (run against scripts/dev-server.sh)");
    return;
  }
  const wait = (cond, n = 60) => `for (let i = 0; i < ${n} && !(${cond}); i++) await new Promise((r) => setTimeout(r, 150));`;
  console.log("lma: the top bar's More menu, search, open a band, open a show, play a track");
  ex.reset();
  // Podcasts, Audiobooks and Live Music sit under More in the top bar, not in it:
  // the button opens the menu, Escape closes it, a choice goes there and closes it.
  await s("Page.navigate", { url: `${base}/#/` });
  const more = await evaluate(`${wait(`document.querySelector("#nav-more:not([hidden]) #nav-more-btn")`)}
    const btn = document.getElementById("nav-more-btn"), menu = document.getElementById("nav-more-menu");
    if (!btn || document.getElementById("nav-more").hidden) return null;
    const bar = [...document.querySelectorAll("#nav a")].map((a) => a.textContent);
    btn.click();
    const opened = !menu.hidden && btn.getAttribute("aria-expanded") === "true";
    const labels = [...menu.querySelectorAll("a")].map((a) => a.textContent);
    // Escape with focus outside the menu, as after a mouse click in Safari.
    document.body.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    const escaped = menu.hidden;
    // Focus leaving the menu (Tab past its last link) closes it as well.
    btn.focus();
    btn.click();
    document.querySelector("#search input").focus();
    const blurred = menu.hidden;
    btn.click();
    [...menu.querySelectorAll("a")].find((a) => a.getAttribute("href") === "#/lma").click();
    ${wait(`location.hash === "#/lma" && document.querySelector(".lma-search input")`)}
    return { bar, opened, labels, escaped, blurred, hash: location.hash, closed: menu.hidden, lit: btn.classList.contains("active") };`);
  if (!more) {
    fail("more", "the top bar has no More menu");
  } else {
    if (!more.opened || !more.escaped || !more.blurred || !more.closed) fail("more", `the menu does not open and close: ${JSON.stringify(more)}`);
    if (more.labels.join("|") !== "Podcasts|Audiobooks|Live Music") fail("more", `More holds ${JSON.stringify(more.labels)}`);
    if (more.bar.some((t) => ["Podcasts", "Audiobooks", "Live Music"].includes(t))) fail("more", `the bar itself still lists ${JSON.stringify(more.bar)}`);
    if (more.hash !== "#/lma" || !more.lit) fail("more", `choosing Live Music: ${JSON.stringify(more)}`);
  }
  await s("Page.navigate", { url: `${base}/#/lma` });
  // The front page: the featured band with its picture, then rows of its recordings, each a link to the show.
  const home = await evaluate(`${wait(`document.querySelector(".lma-home .lma-card img.loaded")`, 80)}
    const band = document.querySelector(".lma-home .artist-card");
    return { band: band?.querySelector(".title")?.textContent || "", bandHref: band?.getAttribute("href") || "",
      bandImg: band?.querySelector("img")?.naturalWidth || 0,
      rows: [...document.querySelectorAll(".lma-home .row-head h2")].map((e) => e.textContent),
      cardHref: document.querySelector(".lma-home .lma-card")?.getAttribute("href") || "",
      cardImg: document.querySelector(".lma-home .lma-card img")?.getAttribute("src") || "" };`);
  if (home.band !== "The Harbor Band" || home.bandHref !== "#/lma/artist/HarborBand" || home.bandImg !== 1)
    fail("lma", `the front page's featured band: ${JSON.stringify(home)}`);
  if (home.rows.join("|") !== "Featured bands|New uploads|Popular this week|Most played of all time|Other bands trending this week")
    fail("lma", `the front page's rows: ${JSON.stringify(home.rows)}`);
  if (!home.cardHref.startsWith("#/lma/show/harbor1999-07-04.") || !home.cardImg.startsWith("/api/v1/lma/img/harbor1999-07-04."))
    fail("lma", `a front page card: ${JSON.stringify(home)}`);
  const none = await evaluate(`${wait(`document.querySelector(".lma-search input")`)}
    const input = document.querySelector(".lma-search input");
    if (!input) return null;
    input.value = "no such band";
    document.querySelector(".lma-search").requestSubmit();
    ${wait(`location.hash.includes("q=no") && document.querySelector(".lma-page .empty")`)}
    return { hash: location.hash, empty: document.querySelector(".lma-page .empty")?.textContent || "",
      nav: [...document.querySelectorAll("#nav-more-menu a")].some((a) => a.getAttribute("href") === "#/lma") };`);
  if (!none) {
    fail("lma", "the Live Music Archive page has no search box");
    return;
  }
  if (!none.empty.includes("No band")) fail("lma", `a search with no match shows ${JSON.stringify(none)}`);
  if (!none.nav) fail("lma", "the top bar's More menu has no Live Music link");
  const band = await evaluate(`const input = document.querySelector(".lma-search input");
    input.value = "Harbor";
    document.querySelector(".lma-search").requestSubmit();
    ${wait(`document.querySelector(".lma-list .lma-row")`)}
    const row = document.querySelector(".lma-list .lma-row");
    if (!row) return null;
    const text = row.textContent;
    row.click();
    ${wait(`location.hash.startsWith("#/lma/artist/") && document.querySelector(".lma-night")`)}
    return { text, hash: location.hash, h1: document.querySelector(".lma-page h1")?.textContent || "",
      year: document.querySelector(".lma-year")?.value || "",
      nights: [...document.querySelectorAll(".lma-night h2")].map((e) => e.textContent),
      recordings: [...document.querySelectorAll(".lma-night .lma-row")].map((e) => e.textContent) };`);
  if (!band) {
    fail("lma", "searching for Harbor listed no band");
    return;
  }
  if (!band.text.startsWith("The Harbor Band") || band.hash !== "#/lma/artist/HarborBand" || band.h1 !== "The Harbor Band" || band.year !== "1999")
    fail("lma", `the band page: ${JSON.stringify(band)}`);
  if (band.nights.length !== 1 || band.nights[0] !== "1999-07-04 · Pier Hall · Port Town, ME" || band.recordings.length !== 2)
    fail("lma", `the year lists ${JSON.stringify(band)}`);
  const show = await evaluate(`const row = [...document.querySelectorAll(".lma-night .lma-row")].find((e) => e.textContent.startsWith("Soundboard"));
    if (!row) return null;
    row.click();
    ${wait(`location.hash.startsWith("#/lma/show/") && document.querySelector(".lma-track")`)}
    return { hash: location.hash, h1: document.querySelector(".lma-show h1")?.textContent || "",
      tracks: [...document.querySelectorAll(".lma-track .lma-title")].map((e) => e.textContent),
      streamOnly: !!document.querySelector(".lma-show .faint") };`);
  if (!show) {
    fail("lma", "the band page has no Soundboard recording to open");
    return;
  }
  if (show.hash !== "#/lma/show/harbor1999-07-04.sbd" || show.h1 !== "1999-07-04 · Pier Hall" || show.tracks.join("|") !== "Harbor Lights|Low Tide" || !show.streamOnly)
    fail("lma", `the show page: ${JSON.stringify(show)}`);
  const played = await evaluate(`document.querySelectorAll(".lma-track")[1].click();
    const playing = () => [...document.querySelectorAll("audio")].find((a) => a.getAttribute("src") && !a.paused && a.currentTime > 0.5);
    ${wait(`playing()`, 80)}
    const a = playing();
    const bar = document.getElementById("music-bar");
    return { src: a ? a.getAttribute("src") : "", t: a ? a.currentTime : -1, title: bar?.querySelector(".mb-title")?.textContent || "",
      titleHref: bar?.querySelector(".mb-title")?.getAttribute("href") || "", artist: bar?.querySelector(".mb-artist")?.textContent || "",
      current: document.querySelector(".lma-track.is-current .lma-title")?.textContent || "" };`);
  if (played.t <= 0.5) fail("lma", `the track did not play: ${JSON.stringify(played)}`);
  if (played.src !== "/api/v1/lma/shows/harbor1999-07-04.sbd/tracks/2/stream") fail("lma", `the track played from ${played.src}, not through VCRX`);
  if (played.title !== "Low Tide" || played.titleHref !== "#/lma/show/harbor1999-07-04.sbd" || played.artist !== "The Harbor Band")
    fail("lma", `the music bar shows ${JSON.stringify(played)}`);
  if (played.current !== "Low Tide") fail("lma", `the show marks ${JSON.stringify(played.current)} as playing`);
  console.log(`  playing "${played.title}" at ${played.t.toFixed(1)} s`);
  await evaluate(`const b = document.querySelector("#music-bar .mb-btn[aria-label^='Stop']"); if (b) b.click();
    await new Promise((r) => setTimeout(r, 500));`);
  if (ex.first()) fail("lma", `threw: ${ex.first()}`);
}

const safariUA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15";

async function hlsPlayer(s, evaluate, ids) {
  const { userAgent } = await send("Browser.getVersion");
  await s("Emulation.setUserAgentOverride", { userAgent: safariUA });
  try {
    for (const [label, id, wantPill] of [["HLS converted", ids.converted, "Audio converted"], ["HLS transcoded", ids.transcoded, "Video converted"]]) {
      if (!id) {
        fail(`play ${label}`, "sample clip not found (run against scripts/dev-server.sh)");
        continue;
      }
      console.log(`play ${label} as Safari (#/play/${id})`);
      // As in the plays above: the previous clip's player can still be on the page
      // when this one is judged, so mark its video and read only a fresh one.
      await evaluate(`document.querySelectorAll("video").forEach((v) => { v.dataset.stale = "1"; v.pause(); });`);
      await s("Page.navigate", { url: `${base}/#/play/${id}?start=0` });
      const res = await evaluate(`
        const fresh = () => document.querySelector("video:not([data-stale])");
        for (let i = 0; i < 60 && !fresh(); i++) await new Promise((r) => setTimeout(r, 150));
        const v = fresh();
        if (!v) return { ok: false, why: document.getElementById("view").innerText.slice(0, 200) };
        const player = v.closest(".player") || document;
        v.muted = true;
        v.play().catch(() => {});
        const advanced = async () => {
          for (let i = 0; i < 100 && !(v.currentTime > 1.5); i++) await new Promise((r) => setTimeout(r, 150));
          return v.currentTime > 1.5;
        };
        const ok = await advanced();
        const src = v.currentSrc;
        const pill = player.querySelector(".pill");
        // Seek 30 s on: a new stream, and the clock shows the new position.
        document.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowRight" }));
        for (let i = 0; i < 60 && v.currentSrc === src; i++) await new Promise((r) => setTimeout(r, 100));
        const seeked = v.currentSrc !== src && await advanced();
        const clock = player.querySelector(".pc-time") ? player.querySelector(".pc-time").textContent : "";
        return { ok, seeked, t: v.currentTime, src, err: v.error && v.error.code, clock, converted: !v.controls,
          pill: pill ? pill.textContent : null, ua: navigator.userAgent.includes("Version/18.0 Safari"),
          why: player.querySelector(".overlay:not([hidden])") ? player.querySelector(".overlay").innerText : "" };`);
      if (!res.ua) fail(`play ${label}`, "the user agent override did not take");
      if (!res.ok) fail(`play ${label}`, `video did not advance (t=${res.t}, media error ${res.err}) ${res.why || ""}`);
      if (!/\/hls\/[0-9a-f]{16}\/index\.m3u8$/.test(res.src || "")) fail(`play ${label}`, `played ${res.src}, not an HLS playlist`);
      if (!res.converted) fail(`play ${label}`, "expected VCRX controls on a converted stream");
      if (res.pill !== wantPill) fail(`play ${label}`, `labelled "${res.pill}", expected "${wantPill}"`);
      const at = (res.clock.match(/^(\d+):(\d+)/) || []).slice(1).map(Number);
      if (!res.seeked || !(at[0] * 60 + at[1] >= 30)) fail(`play ${label}`, `seek 30 s on: new stream ${res.seeked}, clock "${res.clock}"`);
    }
  } finally {
    await s("Emulation.setUserAgentOverride", { userAgent });
  }
}

async function hlsMSE(evaluate, ids) {
  console.log("play HLS converted through Media Source Extensions (no native HLS in this Chrome)");
  if (!ids.converted) {
    fail("play HLS", "sample clip not found (run against scripts/dev-server.sh)");
    return;
  }
  const res = await evaluate(`
    const caps = { containers: ["mp4"], video_codecs: [{ codec: "h264" }], audio_codecs: [{ codec: "aac" }],
      hls_stream: true, default_audio_only: true };
    const json = (r) => r.json();
    const sess = await fetch("/api/v1/playback/sessions", { method: "POST", headers: { "Content-Type": "application/json", "X-VCRX-Client": "web" },
      body: JSON.stringify({ item_id: ${ids.converted}, start_position_ms: 0, capabilities: caps }) }).then(json);
    if (!sess.stream || sess.stream.protocol !== "hls") return { ok: false, why: "protocol " + JSON.stringify(sess.stream) };
    const at = await fetch(sess.stream.seek_url + "?position_ms=0").then(json);
    let pl = "";
    for (let i = 0; i < 100 && !pl.includes("#EXT-X-ENDLIST"); i++) {
      pl = await fetch(at.url).then((r) => r.text());
      await new Promise((r) => setTimeout(r, 200));
    }
    const dir = at.url.replace(/index\\.m3u8$/, "");
    const total = [...pl.matchAll(/#EXTINF:([0-9.]+)/g)].reduce((a, m) => a + Number(m[1]), 0);
    const files = [/#EXT-X-MAP:URI="([^"]+)"/.exec(pl)[1], ...pl.split("\\n").filter((l) => l && !l.startsWith("#"))];
    const v = document.createElement("video");
    v.muted = true;
    document.body.append(v);
    const ms = new MediaSource();
    v.src = URL.createObjectURL(ms);
    await new Promise((r) => ms.addEventListener("sourceopen", r, { once: true }));
    const sb = ms.addSourceBuffer('video/mp4; codecs="avc1.640028, mp4a.40.2"');
    for (const f of files) {
      const buf = await fetch(dir + f).then((r) => r.arrayBuffer());
      await new Promise((res, rej) => { sb.addEventListener("updateend", res, { once: true }); sb.addEventListener("error", rej, { once: true }); sb.appendBuffer(buf); });
    }
    ms.endOfStream();
    v.play().catch(() => {});
    for (let i = 0; i < 80 && !(v.currentTime > 1.5); i++) await new Promise((r) => setTimeout(r, 150));
    await fetch("/api/v1/playback/sessions/" + sess.session_id + "/events", { method: "POST",
      headers: { "Content-Type": "application/json", "X-VCRX-Client": "web" }, body: JSON.stringify({ type: "stop", position_ms: 0 }) });
    return { ok: v.currentTime > 1.5, t: v.currentTime, total, duration: v.duration, err: v.error && v.error.code };`);
  if (!res.ok) fail("play HLS (MSE)", `video did not advance (t=${res.t}, media error ${res.err}) ${res.why || ""}`);
  if (!(Math.abs(res.total - 90) < 1 && Math.abs(res.duration - 90) < 1)) fail("play HLS (MSE)", `playlist ${res.total} s, media ${res.duration} s, want 90`);
}

// "Who's watching?" on a phone: a kid's profile with a PIN refuses a wrong
// PIN on the pad and opens with the right one; back on the admin, reached
// from the kid, it asks for the password. Leaves the browser as the admin.
// Settings > DLNA: a save that leaves the port field alone sends back exactly
// what was stored, so an unrelated save never adds or drops an override (even
// one equal to the default); typing a port stores it, even the default's own
// number; Use the default port only stages a reset (nothing reaches the
// server until Save, not even other unsaved changes), and Save then stores 0.
// The page also names the network DLNA would use. DLNA stays off.
async function dlnaSettings(s, evaluate) {
  console.log("settings: DLNA keeps the stored port unless one is typed or the default chosen and saved");
  await s("Page.navigate", { url: `${base}/#/settings/dlna` });
  const r = await evaluate(`
    const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
    const wait = async (sel) => { for (let i = 0; i < 40 && !document.querySelector(sel); i++) await sleep(150); return document.querySelector(sel); };
    const status = () => fetch("/api/v1/admin/dlna").then((r) => r.json());
    // Fresh page, as after a reload: away and back, so nothing staged survives.
    const reopen = async () => {
      location.hash = "#/settings/home";
      for (let i = 0; i < 40 && document.querySelector(".dlna-form"); i++) await sleep(150);
      location.hash = "#/settings/dlna";
      return wait(".dlna-form input[name=port]");
    };
    const type = (input, port) => {
      input.value = String(port);
      input.dispatchEvent(new Event("input", { bubbles: true }));
    };
    const submit = async () => {
      const before = document.querySelector(".dlna-form");
      document.querySelector(".dlna-form button[type=submit]").click();
      for (let i = 0; i < 40 && document.querySelector(".dlna-form") === before; i++) await sleep(150);
      return status();
    };
    const save = async (port) => {
      const input = await wait(".dlna-form input[name=port]");
      if (!input) return null;
      if (port !== undefined) type(input, port);
      return submit();
    };
    // Start from no override and off, whatever an earlier run left.
    const start = await status();
    await fetch("/api/v1/admin/dlna", { method: "PUT", headers: { "Content-Type": "application/json", "X-VCRX-Client": "web" },
      body: JSON.stringify({ enabled: false, port: 0, library_ids: start.libraries.filter((l) => l.shared).map((l) => l.id) }) });
    await reopen();
    const first = await status();
    const d = first.default_port;
    const steps = [];
    const step = (what, p) => steps.push([what, p ? p.configured_port : "no form"]);
    if (!(await wait(".dlna-form"))) return { why: "no DLNA form" };
    step("untouched", await save());
    step("typed", await save(d + 7));
    step("untouched again", await save());
    step("typed the default", await save(d));
    step("untouched with an override equal to the default", await save());

    // Use the default port, plus unsaved changes to the switch and a tick,
    // and no Save: the server keeps everything as it was.
    const held = await status();
    const reset = document.querySelector(".dlna-use-default");
    if (!reset) return { why: "no Use the default port button while a port is stored", steps };
    document.querySelector(".dlna-form input[name=enabled]").click();
    document.querySelector(".dlna-libraries input[type=checkbox]").click();
    reset.click();
    await sleep(600);
    const staged = { field: document.querySelector(".dlna-form input[name=port]").value, note: document.querySelector(".dlna-port-note").textContent };
    await reopen();
    const after = await status();
    const unsaved = { port: after.configured_port === held.configured_port, enabled: after.enabled === held.enabled,
      ticks: JSON.stringify(after.libraries) === JSON.stringify(held.libraries) };

    // Use the default port, then Save: 0.
    const again = document.querySelector(".dlna-use-default");
    if (!again) return { why: "Use the default port is gone after a reload with nothing saved", steps, staged, unsaved };
    again.click();
    step("use the default, then save", await submit());

    // From no override, typing the number shown (the default) pins it.
    const input = await wait(".dlna-form input[name=port]");
    const shownDefault = Number(input.value);
    step("retyped the shown default", await save(shownDefault));
    return { d, shownDefault, enabled: (await status()).enabled, steps, staged, unsaved, network: !!document.querySelector(".dlna-interfaces") };`);
  for (const [what, same] of Object.entries(r.unsaved || {})) {
    if (!same) fail("dlna", `Use the default port without Save changed the server's ${what}`);
  }
  if (r.why) return fail("dlna", r.why + (r.steps ? ` after ${JSON.stringify(r.steps)}` : ""));
  if (r.enabled) fail("dlna", "a save turned DLNA on");
  const want = [["untouched", 0], ["typed", r.d + 7], ["untouched again", r.d + 7], ["typed the default", r.d],
    ["untouched with an override equal to the default", r.d], ["use the default, then save", 0], ["retyped the shown default", r.d]];
  for (const [i, [what, port]] of want.entries()) {
    const got = r.steps[i];
    if (!got || got[1] !== port) fail("dlna", `${what}: stored ${got ? got[1] : "nothing"}, want ${port}`);
  }
  if (r.shownDefault !== r.d) fail("dlna", `with no override the field shows ${r.shownDefault}, want the default ${r.d}`);
  if (Number(r.staged.field) !== r.d || !/will follow the default/.test(r.staged.note)) {
    fail("dlna", `Use the default port staged field ${r.staged.field}, note "${r.staged.note}"`);
  }
  if (!r.network) fail("dlna", "the page does not say which network DLNA uses");
}

async function profilePicker(s, evaluate, getExceptions, setExceptions) {
  console.log("profile picker (PIN pad, 390 px)");
  setExceptions([]);
  await s("Emulation.setDeviceMetricsOverride", { width: 390, height: 844, deviceScaleFactor: 2, mobile: true });
  const helpers = `
    const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
    const wait = async (sel) => { for (let i = 0; i < 40 && !document.querySelector(sel); i++) await sleep(150); return document.querySelector(sel); };
    const me = () => fetch("/api/v1/me").then((r) => r.json()).then((m) => m.username);
    const left = async () => { for (let i = 0; i < 40 && location.hash.startsWith("#/profiles"); i++) await sleep(150); };`;
  const ids = await evaluate(`
    const call = (p, method = "GET", body) => fetch("/api/v1" + p, { method, body: body && JSON.stringify(body),
      headers: { "X-VCRX-Client": "web", "Content-Type": "application/json" } }).then((r) => (r.status === 204 ? null : r.json()));
    const all = (await call("/admin/profiles")).profiles;
    const kid = all.find((p) => p.username === "Smoke Kid") || (await call("/admin/profiles", "POST", { name: "Smoke Kid", kid: true }));
    await call("/admin/profiles/" + kid.id + "/pin", "PUT", { pin: "2468" });
    return { kid: kid.id, admin: all.find((p) => p.username === "dev").id };`);
  await s("Page.navigate", { url: `${base}/#/profiles` });
  const kid = await evaluate(`${helpers}
    const card = await wait('.profile[data-id="${ids.kid}"]');
    if (!card) return { why: "the kid's profile is not in the picker: " + document.getElementById("view").innerText.slice(0, 160) };
    card.click();
    if (!(await wait(".pin-keys"))) return { why: "choosing a profile with a PIN showed no PIN pad" };
    const press = (k) => document.querySelector('.pin-key[data-key="' + k + '"]').click();
    for (const k of "1111") press(k);
    press("ok");
    let wrong = "";
    for (let i = 0; i < 40 && !wrong; i++) { wrong = document.querySelector(".pin-error").textContent; await sleep(150); }
    const width = document.documentElement.scrollWidth;
    for (const k of "2468") press(k);
    press("ok");
    await left();
    return { wrong, width, screen: screen.width, me: await me() };`);
  if (kid.why) fail("profile picker", kid.why);
  else {
    if (!kid.wrong) fail("profile picker", "a wrong PIN showed no error");
    if (kid.width > kid.screen + 1) fail("profile picker on a phone", `PIN pad is ${kid.width}px wide on a ${kid.screen}px screen`);
    if (kid.me !== "Smoke Kid") fail("profile picker", `the right PIN left the browser signed in as ${kid.me}`);
  }
  await s("Page.navigate", { url: `${base}/#/profiles` });
  const back = await evaluate(`${helpers}
    const card = await wait('.profile[data-id="${ids.admin}"]');
    if (!card) return { why: "no admin profile in the picker" };
    card.click();
    const pw = await wait(".pin-password input");
    if (!pw) return { why: "the admin, reached from a kid's profile, did not ask for a password" };
    pw.value = "devpassword";
    document.querySelector(".pin-password button").click();
    await left();
    return { me: await me() };`);
  if (back.why) fail("profile picker", back.why);
  else if (back.me !== "dev") fail("profile picker", `switching back left the browser as ${back.me}`);
  if (getExceptions().length) fail("profile picker", `threw: ${getExceptions()[0]}`);
  await s("Emulation.clearDeviceMetricsOverride");
}

// The invite is the account: the admin mints an invite for Movies only, a
// second browser (its own cookie jar, so not the admin) opens the link and
// joins with no password, sees Movies and nothing else, never the profile
// picker, and cannot replay the link; then the admin revokes it from Settings
// and its next request is refused. Then a TV's pairing code is approved from
// the admin's phone page and the TV's poll gets its session.
async function inviteLoop(s, evaluate, getExceptions, setExceptions) {
  console.log("invite: mint, redeem, scope, revoke; pair a TV");
  setExceptions([]);
  const helpers = `
    const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
    const wait = async (sel, n = 40) => { for (let i = 0; i < n && !document.querySelector(sel); i++) await sleep(150); return document.querySelector(sel); };`;
  await s("Page.navigate", { url: `${base}/#/settings/devices` });
  const minted = await evaluate(`${helpers}
    const form = await wait(".scope-form");
    if (!form) return { why: "no invite form under Settings > Devices" };
    form.elements.name.value = "Smoke Phone";
    const libs = (await fetch("/api/v1/libraries").then((r) => r.json())).libraries;
    const movies = libs.find((l) => l.name === "Movies");
    for (const box of form.querySelectorAll(".checks input[type=checkbox][value]")) box.checked = box.value === String(movies.id);
    form.querySelector("button[type=submit]").click();
    const link = await wait(".invite-card .invite-link");
    const img = await wait(".invite-card img.qr");
    if (!link || !img) return { why: "minting showed no invite: " + document.getElementById("view").innerText.slice(0, 200) };
    for (let i = 0; i < 20 && !img.naturalWidth; i++) await sleep(100);
    let decoded = null;
    if ("BarcodeDetector" in window) {
      try { decoded = ((await new BarcodeDetector({ formats: ["qr_code"] }).detect(img))[0] || {}).rawValue || ""; } catch { decoded = null; }
    }
    return { url: link.value, qr: img.naturalWidth, decoded, card: document.querySelector(".invite-card").innerText };`);
  if (minted.why) return fail("invite", minted.why);
  if (!/#\/invite\/[a-z2-7]{32}$/.test(minted.url)) fail("invite", `the invite link looks wrong: ${minted.url}`);
  if (!minted.qr) fail("invite", "the QR code image did not load");
  if (minted.decoded !== null && minted.decoded !== minted.url) fail("invite", `the QR code reads "${minted.decoded}", not the link`);
  if (minted.decoded !== null) console.log("  QR code decodes to the invite link");
  // The invited device: a browser context of its own, at phone width.
  const { browserContextId } = await send("Target.createBrowserContext");
  const { targetId } = await send("Target.createTarget", { url: "about:blank", browserContextId });
  const { sessionId } = await send("Target.attachToTarget", { targetId, flatten: true });
  const d = (m, p) => send(m, p, sessionId);
  const devErrors = [];
  listeners.push((m) => {
    if (m.sessionId === sessionId && m.method === "Runtime.exceptionThrown") devErrors.push(m.params.exceptionDetails.text);
  });
  await d("Runtime.enable");
  await d("Page.enable");
  await d("Emulation.setDeviceMetricsOverride", { width: 390, height: 844, deviceScaleFactor: 2, mobile: true });
  const devEval = async (expr) => {
    const r = await d("Runtime.evaluate", { expression: `(async () => { ${helpers} ${expr} })()`, awaitPromise: true, returnByValue: true });
    if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception?.description || r.exceptionDetails.text);
    return r.result.value;
  };
  const call = `const call = (p, method = "GET", body) => fetch("/api/v1" + p, { method, body: body && JSON.stringify(body),
      headers: { "X-VCRX-Client": "web", "Content-Type": "application/json" } }).then(async (r) => ({ status: r.status, body: await r.json().catch(() => null) }));`;
  try {
    await d("Page.navigate", { url: minted.url });
    const joined = await devEval(`${call}
      const join = await wait(".invite-page button");
      if (!join) return { why: "the invite link showed no Join button: " + document.getElementById("view").innerText.slice(0, 160) };
      const before = (await call("/me")).status;
      const width = document.documentElement.scrollWidth;
      join.click();
      for (let i = 0; i < 40 && location.hash.startsWith("#/invite/"); i++) await sleep(150);
      await wait(".row .card, .empty, .grid .card");
      const me = (await call("/me")).body || {};
      const libs = ((await call("/libraries")).body || {}).libraries || [];
      const picker = (await call("/profiles")).status;
      const switched = (await call("/auth/switch", "POST", { user_id: 1 })).status;
      const replay = (await call("/invites/redeem", "POST", { invite: ${JSON.stringify(minted.url.split("/").pop())} })).status;
      const avatarBtn = !document.getElementById("nav-profile").hidden;
      location.hash = "#/settings";
      await wait(".settings dl");
      return { before, width, screen: screen.width, hash: location.hash, me, libs: libs.map((l) => l.name), picker, switched, replay, avatarBtn,
        settings: document.querySelector(".settings dl").innerText };`);
    if (joined.why) fail("invite", joined.why);
    else {
      if (joined.before !== 401) fail("invite", `before joining, the new browser was already signed in (${joined.before})`);
      if (joined.width > joined.screen + 1) fail("invite on a phone", `the invite page is ${joined.width}px wide on a ${joined.screen}px screen`);
      if (joined.me.kind !== "token" || joined.me.display_name !== "Smoke Phone") fail("invite", `joined as ${JSON.stringify(joined.me)}, not the invited device`);
      if (joined.libs.join() !== "Movies") fail("invite", `the invited device sees ${joined.libs.join(", ") || "nothing"}, not Movies only`);
      if (joined.picker !== 403 || joined.switched !== 403) fail("invite", `the invited device reached the profile picker (${joined.picker}) or a switch (${joined.switched})`);
      if (joined.avatarBtn) fail("invite", "the invited device shows the Switch profile button");
      if (joined.replay !== 401) fail("invite", `replaying the spent invite answered ${joined.replay}, not 401`);
      if (!/Smoke Phone \(invited\)/.test(joined.settings)) fail("invite", `Settings does not say this is an invited device: ${joined.settings.slice(0, 120)}`);
    }
    // The admin revokes it from Settings > Devices (a fresh load of the list).
    await s("Page.navigate", { url: `${base}/#/settings/devices?after=join` });
    const revoked = await evaluate(`${helpers}
      window.confirm = () => true;
      let row = null;
      for (let i = 0; i < 40 && !row; i++) {
        row = [...document.querySelectorAll(".device-row")].find((r) => r.innerText.includes("Smoke Phone") && r.dataset.state === "active");
        if (!row) await sleep(150);
      }
      if (!row) return { why: "the redeemed device is not listed as active: " + document.getElementById("view").innerText.slice(0, 200) };
      const seen = row.innerText;
      row.querySelector("button").click();
      let state = "";
      for (let i = 0; i < 40 && state !== "revoked"; i++) {
        await sleep(150);
        const r = [...document.querySelectorAll(".device-row")].find((x) => x.innerText.includes("Smoke Phone"));
        state = r ? r.dataset.state : "";
      }
      return { state, seen };`);
    if (revoked.why) fail("invite", revoked.why);
    else {
      if (revoked.state !== "revoked") fail("invite", `after Revoke the device shows ${revoked.state}`);
      if (!/Last seen/.test(revoked.seen)) fail("invite", `the device row has no last seen: ${revoked.seen}`);
    }
    const after = await devEval(`${call}
      const me = (await call("/me")).status;
      location.hash = "#/";
      for (let i = 0; i < 40 && !location.hash.startsWith("#/login"); i++) await sleep(150);
      return { me, hash: location.hash };`);
    if (after.me !== 401) fail("invite", `after the revoke the device's next request answered ${after.me}, not 401`);
    if (!after.hash.startsWith("#/login")) fail("invite", `after the revoke the device stayed on ${after.hash}`);

    // A TV pairs: it asks for a code (here from the signed-out browser), the
    // admin approves it on #/pair/<code>, and the TV's poll gets its session.
    const tv = await devEval(`${call}
      const r = await call("/pair", "POST", { device: { id: "smoke-tv", name: "Smoke TV", platform: "android_tv", client: "vcrx-tv", client_version: "1" } });
      return r.body;`);
    if (!tv || !tv.user_code) fail("pair", `no pairing code: ${JSON.stringify(tv)}`);
    else {
      await s("Page.navigate", { url: `${base}/#/pair/${tv.user_code.replace("-", "")}` });
      const approved = await evaluate(`${helpers}
        const form = await wait(".pair-page .scope-form");
        if (!form) return { why: "the approval page has no scope form: " + document.getElementById("view").innerText.slice(0, 200) };
        const who = document.querySelector(".pair-who").innerText;
        form.querySelector("button[type=submit]").click();
        for (let i = 0; i < 40 && document.querySelector(".pair-page .scope-form"); i++) await sleep(150);
        return { who, text: document.getElementById("view").innerText };`);
      if (approved.why) fail("pair", approved.why);
      else {
        if (!approved.who.includes("Smoke TV") || !approved.who.includes(tv.user_code)) fail("pair", `the approval page does not name the TV and its code: ${approved.who}`);
        if (!/is paired/.test(approved.text)) fail("pair", `approving did not confirm: ${approved.text.slice(0, 160)}`);
      }
      const polled = await devEval(`${call}
        const r = await call("/pair/poll", "POST", { device_code: ${JSON.stringify(tv.device_code)} });
        const again = await call("/pair/poll", "POST", { device_code: ${JSON.stringify(tv.device_code)} });
        const me = r.body && r.body.token ? await fetch("/api/v1/me", { headers: { Authorization: "Bearer " + r.body.token } }).then((x) => x.json()) : null;
        return { status: r.body && r.body.status, me, again: again.status };`);
      if (polled.status !== "approved" || !polled.me || polled.me.kind !== "token") fail("pair", `the TV's poll after approval: ${JSON.stringify(polled)}`);
      if (polled.again !== 404) fail("pair", `a second poll answered ${polled.again}, not 404: the code is single-use`);
    }
    if (devErrors.length) fail("invite", `the invited device threw: ${devErrors[0]}`);
  } finally {
    await send("Target.closeTarget", { targetId }).catch(() => {});
    await send("Target.disposeBrowserContext", { browserContextId }).catch(() => {});
  }
  if (getExceptions().length) fail("invite", `threw: ${getExceptions()[0]}`);
}

// An invited device is stream only for music and audiobooks too: granted
// Music and Audiobooks, it plays an album and a book in the player bar, each
// file asked for inside its own listen (session= on the URL), and the same
// file outside a listen is refused as stream_only.
async function invitedListening(s, evaluate, ids) {
  if (!ids.music || !ids.liveAlbum || !ids.books || !ids.m4b) {
    fail("invited listening", "no music or audiobook library (run against scripts/dev-server.sh)");
    return;
  }
  console.log("invited device: music and an audiobook, stream only");
  const minted = await evaluate(`
    const r = await fetch("/api/v1/admin/devices", { method: "POST", headers: { "X-VCRX-Client": "web", "Content-Type": "application/json" },
      body: JSON.stringify({ name: "Smoke Speaker", expires_in_days: 1, library_ids: [${ids.music}, ${ids.books}], allow_transcode: true }) });
    const b = await r.json().catch(() => null);
    return { status: r.status, invite: b && b.invite, id: b && b.device && b.device.id };`);
  if (minted.status !== 201 || !minted.invite) {
    fail("invited listening", `minting the device answered ${minted.status}`);
    return;
  }
  const { browserContextId } = await send("Target.createBrowserContext");
  const { targetId } = await send("Target.createTarget", { url: "about:blank", browserContextId });
  const { sessionId } = await send("Target.attachToTarget", { targetId, flatten: true });
  const d = (m, p) => send(m, p, sessionId);
  const devErrors = [];
  listeners.push((m) => {
    if (m.sessionId === sessionId && m.method === "Runtime.exceptionThrown") devErrors.push(m.params.exceptionDetails.text);
  });
  const devEval = async (expr) => {
    const r = await d("Runtime.evaluate", { expression: `(async () => { ${expr} })()`, awaitPromise: true, returnByValue: true });
    if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception?.description || r.exceptionDetails.text);
    return r.result.value;
  };
  const wait = (cond, n = 60) => `for (let i = 0; i < ${n} && !(${cond}); i++) await new Promise((r) => setTimeout(r, 150));`;
  const playing = `(() => { const a = [...document.querySelectorAll("audio.mb-audio")].find((e) => e.getAttribute("src") && !e.paused); return a ? a : null; })()`;
  try {
    await d("Runtime.enable");
    await d("Page.enable");
    await d("Emulation.setAutoplayPolicy", { autoplayPolicy: "no-user-gesture-required" }).catch(() => {});
    // Joined the way a person joins: the invite link and its Join button.
    await d("Page.navigate", { url: `${base}/#/invite/${minted.invite}` });
    const join = await devEval(`
      ${wait(`document.querySelector(".invite-page button")`)}
      const b = document.querySelector(".invite-page button");
      if (!b) return "no Join button: " + document.getElementById("view").innerText.slice(0, 160);
      b.click();
      ${wait(`!location.hash.startsWith("#/invite/")`, 40)}
      return (await fetch("/api/v1/me")).status;`);
    if (join !== 200) {
      fail("invited listening", `joining by the invite: ${join}`);
      return;
    }
    await d("Page.navigate", { url: `${base}/#/` });
    const heard = await devEval(`
      ${wait(`document.querySelector("#nav")`)}
      const me = await fetch("/api/v1/me").then((r) => r.json());
      const p = await import("/js/music/player.js");
      await p.playAlbum(${ids.liveAlbum});
      ${wait(`${playing} && ${playing}.currentTime > 0.5`)}
      const a = ${playing};
      const track = p.current();
      const bare = track ? await fetch("/api/v1/music/tracks/" + track.id + "/file").then(async (r) => ({ status: r.status, code: (await r.json().catch(() => ({}))).error })) : null;
      const album = { kind: me.kind, t: a ? a.currentTime : -1, src: a ? a.getAttribute("src") : "", bare };
      await p.playBook(${ids.m4b}, { fromStart: true });
      ${wait(`${playing} && /audiobooks/.test(${playing}.getAttribute("src")) && ${playing}.currentTime > 0.5`)}
      const b = ${playing};
      const book = { t: b ? b.currentTime : -1, src: b ? b.getAttribute("src") : "" };
      const st = document.querySelector("#music-bar .mb-btn[aria-label^='Stop']");
      if (st) st.click();
      return { album, book };`);
    if (heard.album.kind !== "token") fail("invited listening", `the browser is ${heard.album.kind}, not the invited device`);
    if (!(heard.album.t > 0.5)) fail("invited listening", `the album did not play on the invited device (t=${heard.album.t})`);
    if (!/[?&]session=/.test(heard.album.src)) fail("invited listening", `the track was asked for outside its listen: ${heard.album.src}`);
    if (!heard.album.bare || heard.album.bare.status !== 403 || heard.album.bare.code !== "stream_only") {
      fail("invited listening", `the track with no listen answered ${JSON.stringify(heard.album.bare)}, not 403 stream_only`);
    }
    if (!(heard.book.t > 0.5)) fail("invited listening", `the book did not play on the invited device (t=${heard.book.t})`);
    if (!/[?&]session=/.test(heard.book.src)) fail("invited listening", `the book's file was asked for outside its listen: ${heard.book.src}`);
    console.log(`  album played to ${heard.album.t.toFixed(1)} s and the book to ${heard.book.t.toFixed(1)} s, each in its listen; a bare track URL: ${heard.album.bare.status} ${heard.album.bare.code}`);
    if (devErrors.length) fail("invited listening", `the invited device threw: ${devErrors[0]}`);
  } finally {
    await send("Target.closeTarget", { targetId }).catch(() => {});
    await send("Target.disposeBrowserContext", { browserContextId }).catch(() => {});
    if (minted.id) await evaluate(`await fetch("/api/v1/admin/devices/${minted.id}", { method: "DELETE", headers: { "X-VCRX-Client": "web" } }); return true;`);
  }
}

// Lend a tape: the admin lends a movie from its page and gets the card; the
// card fits 6 by 4 inches when printed and its QR code decodes to the invite;
// the owner can no longer play the movie; a phone redeems the card, sees that
// one movie and nothing else, plays it, cannot download it; the admin returns
// it early from Activity > Loans and the phone lands on "Be kind, rewind."
// Natural expiry runs the same ending; the Go tests cover it with a clock.
async function lendLoop(s, evaluate, ids, getExceptions, setExceptions) {
  console.log("lend a tape: card, print, QR, redeem, play, return, rewind");
  setExceptions([]);
  const movie = ids.direct || ids.movie;
  const helpers = `
    const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
    const wait = async (sel, n = 40) => { for (let i = 0; i < n && !document.querySelector(sel); i++) await sleep(150); return document.querySelector(sel); };
    const call = (p, method = "GET", body) => fetch("/api/v1" + p, { method, body: body && JSON.stringify(body),
      headers: { "X-VCRX-Client": "web", "Content-Type": "application/json" } }).then(async (r) => ({ status: r.status, body: await r.json().catch(() => null) }));`;
  await s("Page.navigate", { url: `${base}/#/item/${movie}?lend` });
  const card = await evaluate(`${helpers}
    const lend = await wait(".hero a[href^='#/lend/']");
    if (!lend) return { why: "the movie's page has no Lend this tape button: " + document.getElementById("view").innerText.slice(0, 200) };
    lend.click();
    const form = await wait(".lend-form");
    if (!form) return { why: "no lend form: " + document.getElementById("view").innerText.slice(0, 200) };
    form.elements.name.value = "Smoke Friend";
    form.querySelector("button[type=submit]").click();
    const img = await wait(".tape-card img.qr");
    if (!img) return { why: "lending showed no card: " + document.getElementById("view").innerText.slice(0, 200) };
    for (let i = 0; i < 20 && !img.naturalWidth; i++) await sleep(100);
    let decoded = null;
    if ("BarcodeDetector" in window) {
      try { decoded = ((await new BarcodeDetector({ formats: ["qr_code"] }).detect(img))[0] || {}).rawValue || ""; } catch { decoded = null; }
    }
    const code = document.querySelector(".tape-code").textContent.split(" ").join("");
    return { decoded, code, qr: img.naturalWidth, text: document.querySelector(".tape-card").innerText, width: document.documentElement.scrollWidth };`);
  if (card.why) return fail("lend", card.why);
  if (!card.qr) fail("lend", "the card's QR code image did not load");
  if (!/Due back/i.test(card.text) || !/Smoke Friend/.test(card.text) || !/Be kind, rewind\./.test(card.text)) fail("lend", `the card reads: ${card.text}`);
  if (/\b(null|undefined|NaN)\b/.test(card.text)) fail("lend", `the card shows junk: ${card.text}`);
  const invite = `${base}/#/invite/${card.code}`;
  if (card.decoded !== null && card.decoded !== invite) fail("lend", `the card's QR code reads "${card.decoded}", not its invite ${invite}`);
  if (card.decoded !== null) console.log("  card QR code decodes to the invite link");
  // Printed: 6 by 4 inches (576 by 384 CSS pixels), nothing else on the page.
  await s("Emulation.setEmulatedMedia", { media: "print" });
  const printed = await evaluate(`
    const r = document.querySelector(".tape-inner").getBoundingClientRect();
    const shown = (sel) => [...document.querySelectorAll(sel)].some((e) => getComputedStyle(e).display !== "none" && e.getClientRects().length);
    return { w: Math.round(r.width), h: Math.round(r.height), topbar: shown(".topbar"), buttons: shown(".lend-page .actions") };`);
  await s("Emulation.setEmulatedMedia", { media: "" });
  if (printed.w !== 576 || printed.h !== 384) fail("lend print", `the printed card is ${printed.w}x${printed.h} px, not 6x4 inches (576x384)`);
  if (printed.topbar || printed.buttons) fail("lend print", "the top bar or the buttons print with the card");
  const pdf = await s("Page.printToPDF", { preferCSSPageSize: true, printBackground: true });
  const pages = (Buffer.from(pdf.data, "base64").toString("latin1").match(/\/Type\s*\/Page[^s]/g) || []).length;
  if (pages !== 1) fail("lend print", `the card prints on ${pages} pages, not one`);
  // The owner's copy is out: the admin cannot play it.
  const owner = await evaluate(`${helpers}
    const r = await call("/playback/sessions", "POST", { item_id: ${movie}, capabilities: { containers: ["mp4", "mkv"], video_codecs: [{ codec: "h264" }], audio_codecs: [{ codec: "aac" }] } });
    location.hash = "#/item/${movie}?out";
    const note = await wait(".loan-note");
    return { status: r.status, error: r.body && r.body.error, note: note ? note.innerText : "", ret: !!(note && note.querySelector("button")) };`);
  if (owner.status !== 409 || owner.error !== "on_loan") fail("lend", `the owner playing a lent tape got ${owner.status} ${owner.error}, not 409 on_loan`);
  if (!/Out on loan/.test(owner.note) || !owner.ret) fail("lend", `the movie's page does not say it is out with a Return early button: ${owner.note}`);

  // The borrower: a phone of its own.
  const { browserContextId } = await send("Target.createBrowserContext");
  const { targetId } = await send("Target.createTarget", { url: "about:blank", browserContextId });
  const { sessionId } = await send("Target.attachToTarget", { targetId, flatten: true });
  const d = (m, p) => send(m, p, sessionId);
  const devErrors = [];
  listeners.push((m) => {
    if (m.sessionId === sessionId && m.method === "Runtime.exceptionThrown") devErrors.push(m.params.exceptionDetails.text);
  });
  await d("Runtime.enable");
  await d("Page.enable");
  await d("Emulation.setDeviceMetricsOverride", { width: 390, height: 844, deviceScaleFactor: 2, mobile: true });
  const devEval = async (expr) => {
    const r = await d("Runtime.evaluate", { expression: `(async () => { ${helpers} ${expr} })()`, awaitPromise: true, returnByValue: true });
    if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception?.description || r.exceptionDetails.text);
    return r.result.value;
  };
  try {
    await d("Page.navigate", { url: card.decoded || invite });
    const joined = await devEval(`
      const join = await wait(".invite-page button");
      if (!join) return { why: "the card's link showed no Join button: " + document.getElementById("view").innerText.slice(0, 160) };
      join.click();
      for (let i = 0; i < 40 && !location.hash.startsWith("#/item/"); i++) await sleep(150);
      await wait(".hero h1");
      const me = (await call("/me")).body || {};
      const libs = ((await call("/libraries")).body || {}).libraries || [];
      let titles = [];
      for (const l of libs) titles = titles.concat((((await call("/libraries/" + l.id + "/items")).body || {}).items || []).map((i) => i.title));
      const others = ${JSON.stringify([ids.converted, ids.transcoded, ids.show].filter(Boolean))};
      const guessed = [];
      for (const id of others) guessed.push((await call("/items/" + id)).status);
      const item = (await call("/items/${movie}")).body || {};
      const file = (await call("/versions/" + ((item.versions || [])[0] || {}).id + "/file")).status;
      return { hash: location.hash, me, titles, guessed, file, note: (document.querySelector(".loan-note") || {}).innerText || "",
        width: document.documentElement.scrollWidth, screen: screen.width };`);
    if (joined.why) fail("lend borrower", joined.why);
    else {
      if (joined.hash !== `#/item/${movie}`) fail("lend borrower", `the card opened ${joined.hash}, not the lent movie`);
      if (joined.me.kind !== "token" || !joined.me.loan) fail("lend borrower", `joined as ${JSON.stringify(joined.me)}, not a borrower`);
      if (joined.titles.length !== 1) fail("lend borrower", `the borrower's libraries list ${joined.titles.join(", ")}, not the one movie`);
      if (joined.guessed.some((c) => c !== 404)) fail("lend borrower", `guessed ids of other titles answered ${joined.guessed.join(", ")}, not 404`);
      if (joined.file !== 403) fail("lend borrower", `the bare file URL answered ${joined.file}, not 403: a borrower streams, never downloads`);
      if (!/On loan to you/.test(joined.note)) fail("lend borrower", `the movie's page does not say it is on loan to them: ${joined.note}`);
      if (joined.width > joined.screen + 1) fail("lend borrower", `the page is ${joined.width}px wide on a ${joined.screen}px phone`);
    }
    const played = await devEval(`
      location.hash = "#/play/${movie}";
      const v = await wait("video");
      if (!v) return { why: "no video element: " + document.getElementById("view").innerText.slice(0, 160) };
      v.muted = true;
      v.play().catch(() => {});
      for (let i = 0; i < 80 && !(v.currentTime > 1.5); i++) await sleep(150);
      return { t: v.currentTime, err: v.error && v.error.code };`);
    if (played.why) fail("lend borrower", played.why);
    else if (!(played.t > 1.5)) fail("lend borrower", `the lent movie did not play (t=${played.t}, error ${played.err})`);

    // The admin returns it early from Activity > Loans; the phone, still
    // playing, is told "Be kind, rewind."
    await s("Page.navigate", { url: `${base}/#/activity/loans` });
    const returned = await evaluate(`${helpers}
      window.confirm = () => true;
      let row = null;
      for (let i = 0; i < 40 && !row; i++) {
        row = [...document.querySelectorAll("table.loans tbody tr")].find((r) => r.innerText.includes("Smoke Friend") && r.dataset.state === "out");
        if (!row) await sleep(150);
      }
      if (!row) return { why: "Activity > Loans does not list the loan as out: " + document.getElementById("view").innerText.slice(0, 200) };
      const scanned = row.innerText;
      row.querySelector("button").click();
      let state = "";
      for (let i = 0; i < 40 && state !== "returned"; i++) {
        await sleep(150);
        const r = [...document.querySelectorAll("table.loans tbody tr")].find((x) => x.innerText.includes("Smoke Friend"));
        state = r ? r.dataset.state : "";
      }
      const again = await call("/playback/sessions", "POST", { item_id: ${movie}, capabilities: { containers: ["mp4", "mkv"], video_codecs: [{ codec: "h264" }], audio_codecs: [{ codec: "aac" }] } });
      return { state, scanned, again: again.status };`);
    if (returned.why) fail("lend return", returned.why);
    else {
      if (returned.state !== "returned") fail("lend return", `after Return early the loan shows ${returned.state}`);
      if (!/Scanned/.test(returned.scanned)) fail("lend return", `the loan does not say its card was scanned: ${returned.scanned}`);
      if (returned.again !== 201) fail("lend return", `the owner after the return got ${returned.again}, not 201: the tape is not back on the shelf`);
    }
    const rewound = await devEval(`
      for (let i = 0; i < 140 && location.hash !== "#/rewind"; i++) await sleep(150);
      const page = await wait(".rewind-page", 20);
      return { hash: location.hash, text: page ? page.innerText : document.getElementById("view").innerText.slice(0, 160),
        me: (await call("/me")).body, width: document.documentElement.scrollWidth, screen: screen.width };`);
    if (rewound.hash !== "#/rewind" || !/Be kind, rewind\./.test(rewound.text)) fail("lend rewind", `the borrower did not land on "Be kind, rewind." (${rewound.hash}): ${rewound.text}`);
    if (!rewound.me || rewound.me.error !== "loan_ended") fail("lend rewind", `the borrower's next request answered ${JSON.stringify(rewound.me)}, not loan_ended`);
    if (/\b(null|undefined|NaN)\b/.test(rewound.text)) fail("lend rewind", `the rewind page shows junk: ${rewound.text}`);
    if (rewound.width > rewound.screen + 1) fail("lend rewind", `the rewind page is ${rewound.width}px wide on a ${rewound.screen}px phone`);
    if (devErrors.length) fail("lend borrower", `the borrower's page threw: ${devErrors[0]}`);
  } finally {
    await send("Target.closeTarget", { targetId }).catch(() => {});
    await send("Target.disposeBrowserContext", { browserContextId }).catch(() => {});
  }
  if (getExceptions().length) fail("lend", `threw: ${getExceptions()[0]}`);
}

// Friends' servers (milestone 9, item 3), against a second dev server: its
// admin mints a server invite (over its API: that server signs this machine
// in without a password), this server's admin pastes it into Settings >
// Friends, Home shows the friend's titles badged with where they live, one
// plays from the friend's server through this one, and once this side
// unlinks, the friend's titles leave Home.
async function friendsLoop(s, evaluate, getExceptions, setExceptions) {
  console.log(`friends' servers: link ${peer}, badge, play, unlink`);
  setExceptions([]);
  const helpers = `
    const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
    const wait = async (sel, n = 40) => { for (let i = 0; i < n && !document.querySelector(sel); i++) await sleep(150); return document.querySelector(sel); };`;
  const json = { "Content-Type": "application/json" };
  const auto = await fetch(`${peer}/api/v1/auth/auto`, { method: "POST", headers: json,
    body: JSON.stringify({ device: { id: "smoke-peer-admin", name: "Smoke", platform: "web", client: "web-smoke" } }) }).then((r) => r.json());
  const auth = { ...json, Authorization: `Bearer ${auto.token}` };
  const libs = ((await fetch(`${peer}/api/v1/libraries`, { headers: auth }).then((r) => r.json())).libraries || []).map((l) => l.id);
  const minted = await fetch(`${peer}/api/v1/admin/peers/invites`, { method: "POST", headers: auth,
    body: JSON.stringify({ name: "Smoke server", library_ids: libs, max_resolution: "1080p", allow_transcode: true, expires_in_days: 1 }) })
    .then((r) => r.json());
  if (!/#\/link\/[a-z2-7]{32}$/.test(minted.url || "")) return fail("friends", `the friend's server minted no server invite: ${JSON.stringify(minted).slice(0, 200)}`);

  await s("Page.navigate", { url: `${base}/#/settings/friends` });
  const linked = await evaluate(`${helpers}
    const form = await wait(".link-form");
    if (!form) return { why: "no link form under Settings > Friends" };
    form.elements.invite.value = ${JSON.stringify(minted.url)};
    form.elements.name.value = "Smoke Friend";
    form.querySelector("button[type=submit]").click();
    let row = null;
    for (let i = 0; i < 60 && !row; i++) {
      row = [...document.querySelectorAll(".peer-row")].find((r) => r.innerText.includes("Smoke Friend"));
      if (!row) await sleep(150);
    }
    if (!row) return { why: "the friend's server is not listed after linking: " + form.querySelector(".form-error").textContent };
    return { id: Number(row.dataset.id), state: row.dataset.state };`);
  if (linked.why) return fail("friends", linked.why);
  try {
    if (linked.state !== "online") fail("friends", `the linked server shows ${linked.state}, not online`);
    await s("Page.navigate", { url: `${base}/#/?friends=1` });
    const home = await evaluate(`${helpers}
      if (!(await wait(".friends-row .card", 80))) return { why: "Home has no row from friends' servers: " + document.getElementById("view").innerText.slice(0, 200) };
      const cards = [...document.querySelectorAll(".friends-row .card")];
      const copper = cards.find((c) => c.title === "Copper Valley");
      return { badges: cards.map((c) => (c.querySelector(".source-badge") || {}).textContent || ""), href: copper && copper.getAttribute("href"),
        text: document.querySelector(".friends-row").innerText };`);
    if (home.why) return fail("friends", home.why);
    if (!home.badges.length || home.badges.some((b) => !b.startsWith("on Smoke Friend"))) fail("friends", `cards without a source badge: ${JSON.stringify(home.badges)}`);
    if (!home.badges.some((b) => b === "on Smoke Friend, 720p")) fail("friends", `no badge names the resolution: ${JSON.stringify(home.badges)}`);
    const junk = home.text.match(/\b(null|undefined|NaN)\b|\[object \w+\]/);
    if (junk) fail("friends", `the friends row shows "${junk[0]}"`);
    if (!home.href) return fail("friends", "Copper Valley is not in the friends row");
    console.log(`  ${home.badges.length} titles badged "${home.badges[0]}"`);

    // The phone: the friends row fits.
    await s("Emulation.setDeviceMetricsOverride", { width: 390, height: 844, deviceScaleFactor: 2, mobile: true });
    await s("Page.navigate", { url: `${base}/#/?friends=phone` });
    const phone = await evaluate(`${helpers}
      await wait(".friends-row .card", 80);
      await sleep(200);
      return { row: !!document.querySelector(".friends-row .source-badge"), scroll: document.documentElement.scrollWidth, width: screen.width };`);
    await s("Emulation.clearDeviceMetricsOverride");
    if (!phone.row) fail("friends on a phone", "no badged friends row");
    if (phone.scroll > phone.width + 1) fail("friends on a phone", `Home is ${phone.scroll}px wide on a ${phone.width}px screen`);

    // The title's page, then Play: it streams from the friend's server.
    await s("Page.navigate", { url: `${base}/${home.href}` });
    const page = await evaluate(`${helpers}
      const btn = await wait(".hero .actions .btn-primary", 60);
      if (!btn) return { why: "the friend's title page has no Play: " + document.getElementById("view").innerText.slice(0, 200) };
      const text = document.getElementById("view").innerText;
      document.querySelectorAll("video").forEach((v) => { v.dataset.stale = "1"; });
      btn.click();
      const fresh = () => document.querySelector("video:not([data-stale])");
      for (let i = 0; i < 60 && !fresh(); i++) await sleep(150);
      const v = fresh();
      if (!v) return { why: "Play showed no video: " + document.getElementById("view").innerText.slice(0, 200), text };
      v.muted = true;
      v.play().catch(() => {});
      for (let i = 0; i < 80 && !(v.currentTime > 1.5); i++) await sleep(150);
      return { text, t: v.currentTime, src: v.currentSrc, hash: location.hash, err: v.error && v.error.code,
        overlay: document.querySelector(".player .overlay:not([hidden])") ? document.querySelector(".player .overlay").innerText : "" };`);
    if (page.why) fail("friends", page.why);
    else {
      if (!/on Smoke Friend/i.test(page.text)) fail("friends", `the title page does not say where it lives: ${page.text.slice(0, 160)}`);
      const junk2 = page.text.match(/\b(null|undefined|NaN)\b|\[object \w+\]/);
      if (junk2) fail("friends", `the title page shows "${junk2[0]}"`);
      if (!(page.t > 1.5)) fail("friends", `the friend's title did not play (t=${page.t}, media error ${page.err}) ${page.overlay}`);
      if (!new RegExp(`/api/v1/peers/${linked.id}/playback/sessions/[0-9a-f]{32}/`).test(page.src)) fail("friends", `the video did not stream through this server: ${page.src}`);
      else console.log(`  played ${page.hash} through ${new URL(page.src).pathname.replace(/[0-9a-f]{32}/, "<session>")}`);
    }
    await s("Page.navigate", { url: `${base}/#/settings/friends?after=play` });
    await sleep(300);
  } finally {
    // Unlink from Settings > Friends; the friend's titles leave Home.
    const gone = await evaluate(`${helpers}
      window.confirm = () => true;
      let row = null;
      for (let i = 0; i < 40 && !row; i++) {
        row = document.querySelector('.peer-row[data-id="${linked.id}"]');
        if (!row) await sleep(150);
      }
      if (!row) return { why: "the linked server is not listed to unlink" };
      row.querySelector("button").click();
      for (let i = 0; i < 40 && document.querySelector('.peer-row[data-id="${linked.id}"]'); i++) await sleep(150);
      return { listed: !!document.querySelector('.peer-row[data-id="${linked.id}"]') };`);
    if (gone.why || gone.listed) fail("friends", gone.why || "Unlink left the server listed");
  }
  await s("Page.navigate", { url: `${base}/#/?friends=gone` });
  const after = await evaluate(`${helpers}
    await wait("#view .row", 40);
    await sleep(1500);
    return { row: !!document.querySelector(".friends-row .card") };`);
  if (after.row) fail("friends", "the friend's titles are still on Home after unlinking");
  const told = await fetch(`${peer}/api/v1/admin/peers`, { headers: auth }).then((r) => r.json());
  const mine = (told.linked_servers || []).find((d) => d.name === "Smoke server" && d.state === "active");
  if (mine) fail("friends", "the friend's server still lists the link as active after unlinking");
  if (getExceptions().length) fail("friends", `threw: ${getExceptions()[0]}`);
}

try {
  await main();
} catch (e) {
  failures.push(`harness: ${e.message}`);
} finally {
  proc.kill();
  await sleep(300);
  rmSync(profile, { recursive: true, force: true });
}
if (failures.length) {
  console.log(`\nweb-smoke: ${failures.length} failure(s)\n` + failures.map((f) => "  " + f).join("\n"));
  process.exit(1);
}
console.log("\nweb-smoke: every page, every playback path (HLS included), Continue Watching removal, search as you type, the shortcuts list, " +
  "the Home feature and rows, Customize Home, season tabs, the manifest and icons, the phone tab bar and Back, the History section, the trailer, extras and theme music, " +
  "Skip Intro and Next Episode, the invite and pairing loop, lending a tape, music (playing across pages, gapless hand-over, Space), audiobooks (chapters, speed, saved place, Continue listening, the dashboard), " +
  "podcasts (subscribe by URL, play through VCRX, speed, saved place, the dashboard with search, Popular and search off), the Live Music Archive (search, a band's year, a show, a track through VCRX)" +
  (peer ? ", and linking, badging, playing and unlinking a friend's server" : "") + " passed");
