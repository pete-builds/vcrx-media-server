// Podcast pages: a dashboard of the user's podcasts (Continue listening, new
// episodes across their shows, their shows) with, when the server has search
// on, Apple directory search and Popular rows for the categories they pick;
// adding a show by its feed URL, OPML import and export; and a show's page
// with its episodes. Playing
// an episode hands it to the player in music/player.js, whose bar becomes a
// podcast player (skips, speed, sleep timer) and saves the place as it goes.
//
// Every image and every byte of audio comes from VCRX, never from the
// podcast's host: the server fetched the artwork and passes the audio on.

import { api } from "../api.js";
import { h, clock, fadeImg, toast } from "../dom.js";
import { state, go } from "../app.js";
import { micon } from "../music/icons.js";
import * as player from "../music/player.js";
import { scroller } from "./home.js";

const PAGE = 50;

const showArtUrl = (id) => `/api/v1/podcasts/shows/${id}/artwork`;

// showArt is a show's artwork, or its title on a dark gradient.
function showArt(p, cls = "") {
  const art = h("div", { class: "art music-art podcast-art " + cls });
  const placeholder = () => art.prepend(h("div", { class: "placeholder" }, h("span", {}, p.title || "")));
  if (p.has_artwork) art.append(fadeImg(showArtUrl(p.id), { onFail: placeholder }));
  else placeholder();
  return art;
}

function showCard(p) {
  const art = showArt(p);
  if (p.unplayed_count > 0) {
    art.append(h("span", { class: "badge podcast-unplayed", title: `${p.unplayed_count} unplayed` }, String(p.unplayed_count)));
  }
  return h("a", { class: "card music-card podcast-card", href: `#/podcasts/show/${p.id}`, title: p.title, "data-podcast": String(p.id) },
    art, h("div", { class: "title" }, p.title), h("div", { class: "sub" }, p.author || ""));
}

// published is an episode's date: "Nov 3", or with the year when not this one.
function published(ms) {
  if (!ms) return "";
  const d = new Date(ms);
  return d.toLocaleDateString([], { month: "short", day: "numeric", year: d.getFullYear() === new Date().getFullYear() ? undefined : "numeric" });
}

function length(s) {
  if (!s) return "";
  if (s < 60) return `${s} s`;
  const m = Math.round(s / 60);
  return m < 60 ? `${m} min` : `${Math.floor(m / 60)} h ${m % 60} min`;
}

// episodeRow is one episode: play, title and facts, the place reached, and
// mark played. withShow adds the show's name, for lists across shows.
function episodeRow(ep, { withShow = false, onChange = () => {} } = {}) {
  const li = h("li", { class: "episode", "data-episode": String(ep.id) });
  const draw = () => {
    const facts = [published(ep.published_at), length(ep.duration_seconds)];
    if (ep.season != null && ep.episode != null) facts.push(`S${ep.season} E${ep.episode}`);
    else if (ep.episode != null) facts.push(`Episode ${ep.episode}`);
    if (ep.episode_type && ep.episode_type !== "full") facts.push(ep.episode_type === "trailer" ? "Trailer" : "Bonus");
    if (ep.explicit) facts.push("Explicit");
    const started = !ep.played && ep.position_seconds > 0;
    const mark = ep.played ? h("span", { class: "episode-state is-played" }, micon("check"), "Played")
      : started ? h("span", { class: "episode-state" }, `${clock(ep.position_seconds * 1000)} in`)
        : ep.new ? h("span", { class: "episode-state is-new" }, "New") : null;
    const bar = started && ep.duration_seconds
      ? h("div", { class: "progress episode-progress" }, h("i", { style: { width: `${Math.min(100, (100 * ep.position_seconds) / ep.duration_seconds)}%` } }))
      : null;
    const toggle = async () => {
      try {
        const p = await api(`/podcasts/episodes/${ep.id}/played`, { method: "PUT", body: { played: !ep.played } });
        ep.played = p.played;
        ep.position_seconds = p.position_seconds;
        ep.new = false;
        draw();
        onChange();
      } catch (e) {
        toast(e.message || "Could not save that.");
      }
    };
    li.replaceChildren(
      h("button", { type: "button", class: "mb-btn episode-play", "aria-label": `Play ${ep.title}`, title: "Play", onclick: () => player.playEpisode(ep) }, micon("play")),
      h("div", { class: "episode-body" },
        withShow ? h("a", { class: "episode-show", href: `#/podcasts/show/${ep.podcast_id}` }, ep.podcast_title) : null,
        h("div", { class: "episode-title" }, ep.title),
        h("div", { class: "episode-facts muted" }, facts.filter(Boolean).join(" · "), mark ? " · " : null, mark),
        bar,
        ep.description ? h("p", { class: "episode-desc" }, ep.description) : null),
      h("button", { type: "button", class: "btn btn-small episode-mark", onclick: toggle }, ep.played ? "Mark unplayed" : "Mark played"));
  };
  draw();
  li.update = (changes) => {
    Object.assign(ep, changes);
    draw();
  };
  return li;
}

// follow lights the episode playing in list, and updates a row's place each
// time the player saves one. It returns the cleanup.
function follow(list) {
  const mark = () => {
    const cur = player.currentEpisode();
    for (const li of list.querySelectorAll("li.episode")) {
      const on = !!cur && li.dataset.episode === String(cur.id);
      li.classList.toggle("is-current", on);
      li.classList.toggle("is-playing", on && player.isPlaying());
    }
  };
  mark();
  let seen = player.debug.saves.length;
  const stop = player.onChange(() => {
    mark();
    while (seen < player.debug.saves.length) {
      const s = player.debug.saves[seen++];
      const li = s.episode != null && list.querySelector(`li.episode[data-episode="${s.episode}"]`);
      if (li && li.update) li.update({ position_seconds: s.finished ? 0 : s.position_s, played: s.finished, new: false });
    }
  });
  return stop;
}

// subscribe adds a show by its feed URL and opens it.
async function subscribe(url, button) {
  if (button) button.disabled = true;
  try {
    const r = await api("/podcasts", { method: "POST", body: { url } });
    go(`/podcasts/show/${r.podcast.id}`);
  } catch (e) {
    toast(e.message || "Could not add that show.");
  } finally {
    if (button) button.disabled = false;
  }
}

function addForm() {
  const input = h("input", { type: "url", name: "url", required: true, placeholder: "https://example.com/feed.xml", "aria-label": "Feed URL",
    autocomplete: "off", spellcheck: "false" });
  const button = h("button", { class: "btn btn-primary", type: "submit" }, "Subscribe");
  return h("form", { class: "podcast-add", onsubmit: (e) => { e.preventDefault(); subscribe(input.value.trim(), button); } },
    h("label", {}, "Add a show by its feed URL"), h("div", { class: "podcast-add-row" }, input, button));
}

function opmlTools() {
  const file = h("input", { type: "file", accept: ".opml,.xml,text/xml,text/x-opml,application/xml", hidden: true });
  file.addEventListener("change", async () => {
    const f = file.files && file.files[0];
    if (!f) return;
    try {
      const r = await api("/podcasts/opml", { method: "POST", raw: { type: "text/x-opml", data: await f.text() } });
      const failed = r.failed.length ? `, ${r.failed.length} could not be added` : "";
      toast(`Added ${r.added} ${r.added === 1 ? "show" : "shows"}${r.already ? `, ${r.already} already here` : ""}${failed}.`);
      go("/podcasts");
    } catch (e) {
      toast(e.message || "Could not import that file.");
    } finally {
      file.value = "";
    }
  });
  return h("div", { class: "podcast-opml" },
    h("a", { class: "btn btn-small", href: "/api/v1/podcasts/opml", download: "vcrx-podcasts.opml" }, "Export OPML"),
    h("button", { class: "btn btn-small", type: "button", onclick: () => file.click() }, "Import OPML"), file);
}

// How many new episodes the dashboard lists before "All new episodes", and
// the most it loads.
const NEW_PREVIEW = 5;
const NEW_LIMIT = 50;

// timeLeft is "12 min left" for an episode part way through, or how far in
// it is when the feed gave no length.
function timeLeft(ep) {
  const left = Math.round((ep.duration_seconds || 0) - (ep.position_seconds || 0));
  if (!ep.duration_seconds || left <= 0) return `${clock(ep.position_seconds * 1000)} in`;
  return `${length(left)} left`;
}

// continueCard is a Continue listening card: the episode's artwork with how
// far through it is, its title, show and time left. One click plays it from
// where it stopped now, not where it was when the page loaded: the place the
// player has, for the episode it holds, else the server's. clicks is the
// row's click count, shared by its cards: only the latest click plays, and
// not if something else started playing while the place was being read.
// update() redraws the card from ep, which the row updates in place.
function continueCard(ep, clicks) {
  const art = h("div", { class: "art music-art podcast-art" });
  const placeholder = () => art.prepend(h("div", { class: "placeholder" }, h("span", {}, ep.podcast_title || ep.title)));
  art.append(fadeImg(ep.artwork_url || showArtUrl(ep.podcast_id), { onFail: placeholder }));
  const bar = h("i");
  if (ep.duration_seconds) art.append(h("div", { class: "progress" }, bar));
  art.append(h("span", { class: "podcast-resume" }, micon("play")));
  const left = h("div", { class: "sub faint" });
  const resume = async () => {
    const click = ++clicks.n;
    const cur = player.currentEpisode();
    if (cur && cur.id === ep.id) {
      player.playEpisode({ ...ep, position_seconds: player.bookPos(), played: false });
      return;
    }
    const before = player.current();
    let place = { position_seconds: ep.position_seconds, played: ep.played };
    try {
      const p = await api(`/podcasts/episodes/${ep.id}/progress`);
      place = { position_seconds: p.position_seconds, played: p.played };
    } catch { /* the place the page has */ }
    if (click !== clicks.n || player.current() !== before) return;
    player.playEpisode({ ...ep, ...place });
  };
  const card = h("button", { type: "button", class: "card music-card podcast-continue", "data-episode": String(ep.id), title: `Resume ${ep.title}`,
    onclick: resume }, art, h("div", { class: "title" }, ep.title), h("div", { class: "sub" }, ep.podcast_title), left);
  card.update = () => {
    if (ep.duration_seconds) bar.style.width = `${Math.min(100, (100 * ep.position_seconds) / ep.duration_seconds)}%`;
    left.textContent = timeLeft(ep);
    card.setAttribute("aria-label", `Resume ${ep.title}, ${ep.podcast_title}, ${timeLeft(ep)}`);
  };
  card.update();
  return card;
}

// continueRow is the Continue listening row. Its episodes come only from GET
// /podcasts/continue: set() draws a fetched list, and a save the player
// reports moves a card's place in that same list (between fetches); a save
// that finishes an episode, or is for one not in the list, fetches the list
// again, so the server says what the row holds. It returns the slot to put
// on the page, with set() and stop().
function continueRow() {
  const slot = h("div", { class: "podcast-continue-slot" });
  const clicks = { n: 0 };
  let list = [];
  let cards = new Map();
  let gen = 0;
  const set = (episodes) => {
    gen++;
    list = episodes;
    cards = new Map(list.map((ep) => [ep.id, continueCard(ep, clicks)]));
    slot.replaceChildren(...(list.length ? [dashRow("continue", "Continue listening", [...cards.values()], { cls: "podcast-strip" })] : []));
  };
  const refetch = async () => {
    const mine = ++gen;
    try {
      const r = await api("/podcasts/continue");
      if (mine === gen) set(r.episodes || []);
    } catch { /* the row catches up on the next fetch */ }
  };
  let seen = player.debug.saves.length;
  const stop = player.onChange(() => {
    let again = false;
    while (seen < player.debug.saves.length) {
      const sv = player.debug.saves[seen++];
      if (sv.episode == null) continue;
      const ep = list.find((e) => e.id === sv.episode);
      if (sv.finished || !ep) {
        again = true;
      } else {
        Object.assign(ep, { position_seconds: sv.position_s, played: false });
        cards.get(ep.id)?.update();
      }
    }
    if (again) refetch();
  });
  return { slot, set, stop };
}

// dashRow is a titled row of cards that scrolls sideways.
function dashRow(key, title, cards, { cls = "", extra = null } = {}) {
  return h("section", { class: "row podcast-row", "data-row": key, "aria-label": title },
    h("div", { class: "row-head" }, h("h2", {}, title), extra),
    scroller(h("div", { class: "strip " + cls }, cards), title));
}

// Directory shows (search results and Popular) say Subscribed by the server's
// own list of the person's shows (GET /podcasts, matched by feed URL, the way
// the server marks search and charts), loaded again after every subscribe. So
// the label is always what the server says, a show unsubscribed on its page
// reads Subscribe again on return, and nothing is sent to Apple again.
function subscriptions() {
  let feeds = new Map();
  // root is the page; once it is showing, a control no longer on it is forgotten.
  let root = null;
  const busy = new Set();
  const controls = new Set();
  const self = {
    // set replaces the list with the server's: [{id, feed_url}].
    set(shows) {
      feeds = new Map(shows.filter((p) => p.feed_url).map((p) => [p.feed_url, p.id]));
      self.redraw();
    },
    page(el) { root = el; },
    idOf: (show) => (show.feed_url && feeds.get(show.feed_url)) || null,
    busy: (show) => busy.has(show.feed_url),
    redraw() {
      for (const c of [...controls]) {
        if (!c.isConnected && root && root.isConnected) controls.delete(c);
        else c.draw();
      }
    },
    // control is a show's Subscribe button, or Subscribed, a link to it.
    control(show, onSubscribe) {
      const el = h("div", { class: "podcast-sub" });
      el.draw = () => {
        const id = self.idOf(show);
        if (id) {
          el.replaceChildren(h("a", { class: "btn btn-small podcast-subscribed", href: `#/podcasts/show/${id}`, title: `Open ${show.title}` },
            micon("check"), "Subscribed"));
          return;
        }
        const adding = self.busy(show);
        el.replaceChildren(h("button", { class: "btn btn-small btn-primary podcast-subscribe", type: "button", disabled: adding || !show.feed_url,
          "aria-label": `Subscribe to ${show.title}`, onclick: () => onSubscribe(show) }, adding ? "Adding" : "Subscribe"));
      };
      controls.add(el);
      el.draw();
      return el;
    },
    start(show) { busy.add(show.feed_url); self.redraw(); },
    // done marks the show with the server's answer until the list reloads.
    done(show, podcast) {
      busy.delete(show.feed_url);
      if (podcast && show.feed_url) feeds.set(show.feed_url, podcast.id);
      self.redraw();
    },
  };
  return self;
}

// chartCard is a Popular show: its letter tile (the directory sends no
// artwork, and the page never loads any from Apple), title, author, and
// Subscribe or Subscribed.
function chartCard(show, subs, onSubscribe) {
  const open = () => { const id = subs.idOf(show); if (id) go(`/podcasts/show/${id}`); };
  return h("div", { class: "card music-card podcast-chart-card", "data-feed": show.feed_url, title: show.title },
    h("div", { class: "art music-art podcast-art podcast-tile", onclick: open },
      h("div", { class: "placeholder" }, h("span", {}, (show.title || "?").trim().charAt(0).toUpperCase()))),
    h("div", { class: "title" }, show.title),
    h("div", { class: "sub" }, [show.author, show.explicit ? "Explicit" : null].filter(Boolean).join(" · ")),
    subs.control(show, onSubscribe));
}

// searchBox searches Apple's directory through the server, only when asked:
// each search sends its words to Apple, so subscribing never searches again.
function searchBox(subs, onSubscribe) {
  const input = h("input", { type: "search", name: "q", required: true, maxlength: "200", placeholder: "Search for a show", "aria-label": "Search for a show" });
  const button = h("button", { class: "btn", type: "submit" }, "Search");
  const results = h("div", { class: "podcast-search-results", hidden: true });
  const clear = () => { results.hidden = true; results.replaceChildren(); input.value = ""; };
  const run = async (e) => {
    e.preventDefault();
    const q = input.value.trim();
    if (!q) return;
    button.disabled = true;
    try {
      const r = await api(`/podcasts/search?q=${encodeURIComponent(q)}`);
      results.hidden = false;
      results.replaceChildren(
        h("div", { class: "row-head" }, h("h2", {}, `Shows matching "${q}"`),
          h("button", { class: "btn btn-small", type: "button", onclick: clear }, "Clear")),
        r.results.length ? h("ul", { class: "podcast-results" }, r.results.map((x) => h("li", { "data-feed": x.feed_url },
          h("div", { class: "podcast-result" }, h("strong", {}, x.title),
            h("span", { class: "muted" }, [x.author, x.genre, x.explicit ? "Explicit" : null].filter(Boolean).join(" · "))),
          subs.control(x, onSubscribe))))
          : h("p", { class: "muted" }, "No shows found."));
    } catch (err) {
      toast(err.message || "Search failed.");
    } finally {
      button.disabled = false;
    }
  };
  return h("div", { class: "podcast-search" },
    h("form", { class: "podcast-add-row", onsubmit: run }, input, button),
    h("p", { class: "muted small" }, "Search asks Apple's podcast directory; only the words you type are sent."),
    results);
}

// categoryPicker asks which categories' Popular rows to show. On first open
// Skip saves a choice of none, so it is asked once; Categories brings it back.
function categoryPicker(cats, { onSaved, onClose }) {
  const first = !cats.chosen;
  let picked = [...cats.picked];
  const chips = cats.categories.map((c) => {
    const b = h("button", { type: "button", class: "toggle-chip", "data-genre": String(c.id), "aria-pressed": String(picked.includes(c.id)) }, c.name);
    b.addEventListener("click", () => {
      picked = picked.includes(c.id) ? picked.filter((x) => x !== c.id) : [...picked, c.id];
      b.setAttribute("aria-pressed", String(picked.includes(c.id)));
    });
    return b;
  });
  const save = async (ids, btn) => {
    for (const b of panel.querySelectorAll("button")) b.disabled = true;
    btn.textContent = "Saving";
    try {
      onSaved(await api("/podcasts/categories", { method: "PUT", body: { picked: ids } }));
    } catch (e) {
      toast(e.message || "Could not save the categories.");
      for (const b of panel.querySelectorAll("button")) b.disabled = false;
      btn.textContent = btn.dataset.label;
    }
  };
  const saveBtn = h("button", { type: "button", class: "btn btn-primary btn-small", "data-label": "Save" }, "Save");
  saveBtn.addEventListener("click", () => save(picked, saveBtn));
  const other = h("button", { type: "button", class: "btn btn-small", "data-label": first ? "Skip" : "Cancel" }, first ? "Skip" : "Cancel");
  other.addEventListener("click", () => (first ? save([], other) : onClose()));
  const panel = h("section", { class: "podcast-categories", "aria-label": "Podcast categories" },
    h("h2", {}, "What do you like to listen to?"),
    h("p", { class: "muted" }, "Pick categories to see their popular podcasts. You can change them later with Categories."),
    h("div", { class: "podcast-chips" }, chips),
    h("div", { class: "actions" }, saveBtn, other));
  return panel;
}

// podcastsView is the Podcasts dashboard: search (with podcasts.search on),
// Continue listening, New episodes, Your shows, then a Popular row for each
// category the person picked, and adding a show by its feed URL or OPML at
// the foot. Rows with nothing in them are left out.
export async function podcastsView() {
  const discover = !!(state.me && state.me.podcast_search);
  const load = () => Promise.all([api("/podcasts"), api(`/podcasts/new?limit=${NEW_LIMIT}`),
    api("/podcasts/continue").catch(() => ({ episodes: [] }))]);
  const [subs0, fresh0, cont0] = await load();
  const subs = subscriptions();
  const count = h("span", { class: "count" });
  const top = h("div", { class: "podcast-top" });
  const mine = h("div", { class: "podcast-mine" });
  const popular = h("div", { class: "podcast-popular" });
  let allNew = false;
  // Each part of "mine" draws from the latest list fetched for it.
  const cont = continueRow();
  const newSlot = h("div", { class: "podcast-new-slot" });
  const showsSlot = h("div", { class: "podcast-shows-slot" });
  mine.append(cont.slot, newSlot, showsSlot);
  let fresh = [];
  let stopNew = () => {};
  const drawNew = () => {
    stopNew();
    stopNew = () => {};
    if (!fresh.length) {
      newSlot.replaceChildren();
      return;
    }
    const list = h("ol", { class: "episodes new-episodes" }, (allNew ? fresh : fresh.slice(0, NEW_PREVIEW)).map((ep) => episodeRow(ep, { withShow: true })));
    stopNew = follow(list);
    const more = fresh.length > NEW_PREVIEW ? h("button", { class: "btn btn-small podcast-all-new", type: "button",
      onclick: () => { allNew = !allNew; drawNew(); } }, allNew ? "Fewer"
      // At the limit there may be more than were loaded, so no count.
      : fresh.length >= NEW_LIMIT ? `The ${fresh.length} newest episodes` : `All ${fresh.length} new episodes`) : null;
    newSlot.replaceChildren(h("section", { class: "podcast-new", "data-row": "new", "aria-label": "New episodes" },
      h("div", { class: "row-head" }, h("h2", {}, "New episodes")), list, more));
  };
  const drawMine = (shows, newEpisodes, continuing) => {
    count.textContent = `${shows.length} ${shows.length === 1 ? "show" : "shows"}`;
    cont.set(continuing);
    fresh = newEpisodes;
    drawNew();
    showsSlot.replaceChildren(shows.length ? dashRow("shows", "Your shows", shows.map(showCard), { cls: "podcast-strip" })
      : h("div", { class: "empty podcast-none" }, discover
        ? "No podcasts yet. Search above, pick from Popular, or add one by its feed URL below."
        : "No podcasts yet. Add one by its feed URL below."));
    subs.set(shows);
  };
  drawMine(subs0.podcasts || [], fresh0.episodes || [], cont0.episodes || []);

  // After a subscribe, the rows the server answers for this person load
  // again; the latest reload wins.
  let gen = 0;
  const reload = async () => {
    const mineGen = ++gen;
    try {
      const [s, f, c] = await load();
      if (mineGen === gen && mine.isConnected) drawMine(s.podcasts || [], f.episodes || [], c.episodes || []);
    } catch { /* the page catches up on the next visit */ }
  };
  const onSubscribe = async (show) => {
    subs.start(show);
    let podcast = null;
    try {
      podcast = (await api("/podcasts", { method: "POST", body: { url: show.feed_url } })).podcast;
    } catch (e) {
      toast(e.message || "Could not add that show.");
    }
    subs.done(show, podcast);
    if (podcast) {
      toast(`Subscribed to ${podcast.title}.`);
      await reload();
    }
  };

  // Popular: a row per picked category, each loading on its own; the picker
  // first, the first time.
  let cats = null;
  const drawPopular = (picking = false) => {
    if (!cats) return;
    const byId = new Map(cats.categories.map((c) => [c.id, c]));
    const rows = cats.picked.map((id) => byId.get(id)).filter(Boolean);
    const choose = h("button", { class: "btn btn-small podcast-choose", type: "button", onclick: () => drawPopular(true) },
      rows.length ? "Categories" : "Choose categories");
    const picker = picking || !cats.chosen
      ? categoryPicker(cats, { onSaved: (c) => { cats = c; drawPopular(); }, onClose: () => drawPopular() }) : null;
    // replaceChildren would write a missing picker as the text "null".
    popular.replaceChildren(...[
      picker,
      h("div", { class: "row-head podcast-popular-head" }, h("h2", {}, "Popular"), choose),
      h("p", { class: "muted small" }, rows.length ? "From Apple's podcast charts." : "Pick the kinds of shows you like to see what is popular in each."),
      ...rows.map((c) => chartRow(c)),
    ].filter(Boolean));
    if (picker && picking) picker.querySelector("button")?.focus();
  };
  const chartRow = (c) => {
    const slot = h("div", { class: "podcast-chart-slot", "data-genre": String(c.id) });
    const fill = async () => {
      slot.replaceChildren(h("p", { class: "muted small", role: "status" }, `Loading Popular in ${c.name}`));
      try {
        const r = await api(`/podcasts/charts/${c.id}`);
        const seen = new Set();
        const shows = (r.shows || []).filter((s) => !seen.has(s.feed_url) && seen.add(s.feed_url));
        slot.replaceChildren(...(shows.length ? [dashRow(`chart-${c.id}`, `Popular in ${c.name}`,
          shows.map((s) => chartCard(s, subs, onSubscribe)), { cls: "podcast-strip" })] : []));
      } catch (e) {
        slot.replaceChildren(h("div", { class: "podcast-chart-failed" }, h("h2", {}, `Popular in ${c.name}`),
          h("p", { class: "muted small" }, e.message || "Apple's podcast charts did not answer."),
          h("button", { class: "btn btn-small", type: "button", onclick: fill }, "Try again")));
      }
    };
    fill();
    return slot;
  };
  if (discover) {
    popular.append(h("p", { class: "muted small", role: "status" }, "Loading Popular"));
    api("/podcasts/categories").then((c) => { cats = c; drawPopular(); },
      (e) => popular.replaceChildren(h("p", { class: "muted small" }, e.message || "The categories did not load.")));
    top.append(searchBox(subs, onSubscribe));
  }

  const el = h("div", { class: "music-page podcasts-page" },
    h("div", { class: "toolbar" }, h("h1", {}, "Podcasts"), count),
    top, mine, discover ? popular : null,
    h("section", { class: "podcast-tools", "aria-label": "Add a show" },
      h("h2", { class: "podcast-head" }, "Add a show"), addForm(), opmlTools()));
  subs.page(el);
  return { el, title: "Podcasts", cleanup: () => { stopNew(); cont.stop(); } };
}

// podcastShowView is a show: artwork, description, and its episodes newest
// first, a page at a time.
export async function podcastShowView({ match }) {
  const id = Number(match[1]);
  const first = await api(`/podcasts/shows/${id}?limit=${PAGE}`);
  let p = first.podcast;
  const list = h("ol", { class: "episodes" });
  const counts = h("p", { class: "muted" });
  const drawCounts = () => {
    counts.textContent = [`${p.episode_count} ${p.episode_count === 1 ? "episode" : "episodes"}`,
      p.unplayed_count ? `${p.unplayed_count} unplayed` : "all played"].join(" · ");
  };
  drawCounts();
  const recount = async () => {
    try {
      p = (await api(`/podcasts/shows/${id}?limit=1`)).podcast;
      drawCounts();
    } catch { /* the counts catch up next time */ }
  };
  const add = (eps) => list.append(...eps.map((ep) => episodeRow(ep, { onChange: recount })));
  add(first.episodes);
  let loaded = first.episodes.length;
  const moreBtn = h("button", { class: "btn", type: "button" }, "Show more");
  const more = h("div", { class: "more" }, moreBtn);
  more.hidden = loaded >= first.total;
  moreBtn.addEventListener("click", async () => {
    moreBtn.disabled = true;
    try {
      const page = await api(`/podcasts/shows/${id}?limit=${PAGE}&offset=${loaded}`);
      add(page.episodes);
      loaded += page.episodes.length;
      more.hidden = loaded >= page.total || page.episodes.length === 0;
    } finally {
      moreBtn.disabled = false;
    }
  });
  const stop = follow(list);

  const status = h("p", { class: "muted podcast-error" });
  const drawStatus = () => {
    status.textContent = p.last_error ? `The last refresh failed: ${p.last_error}` : "";
    status.hidden = !p.last_error;
  };
  drawStatus();
  const refresh = async (e) => {
    const b = e.currentTarget;
    b.disabled = true;
    try {
      p = (await api(`/podcasts/shows/${id}/refresh`, { method: "POST" })).podcast;
      if (!p.last_error) go(`/podcasts/show/${id}`);
      else drawStatus();
    } catch (err) {
      toast(err.message || "Could not refresh.");
    } finally {
      b.disabled = false;
    }
  };
  const unsubscribe = async () => {
    if (!confirm(`Unsubscribe from ${p.title}? Your places in its episodes are forgotten.`)) return;
    try {
      await api(`/podcasts/shows/${id}`, { method: "DELETE" });
      const cur = player.currentEpisode();
      if (cur && cur.podcast_id === id) player.clear();
      go("/podcasts");
    } catch (e) {
      toast(e.message || "Could not unsubscribe.");
    }
  };
  const latest = first.episodes.find((ep) => !ep.played) || first.episodes[0];
  const el = h("div", { class: "music-page podcast-page" },
    h("header", { class: "music-head" },
      showArt(p),
      h("div", { class: "music-info" },
        h("div", { class: "kicker" }, "Podcast"),
        h("h1", {}, p.title),
        p.author ? h("p", { class: "music-by" }, p.author) : null,
        counts,
        status,
        h("div", { class: "actions" },
          latest ? h("button", { class: "btn btn-primary", type: "button", onclick: () => player.playEpisode(latest) }, micon("play"),
            latest.position_seconds > 0 && !latest.played ? "Resume latest" : "Play latest") : null,
          h("button", { class: "btn", type: "button", onclick: refresh }, "Refresh"),
          h("button", { class: "btn", type: "button", onclick: unsubscribe }, "Unsubscribe")))),
    p.description ? h("p", { class: "book-description podcast-description" }, p.description) : null,
    h("h2", { class: "podcast-head" }, "Episodes"),
    first.episodes.length ? list : h("div", { class: "empty" }, "This feed lists no episodes yet."),
    more);
  return { el, title: p.title, cleanup: stop };
}
