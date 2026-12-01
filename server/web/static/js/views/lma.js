import { api } from "../api.js";
import { h, clock } from "../dom.js";
import { go } from "../app.js";
import { playShow, onChange, current } from "../music/player.js";
import { squareArt } from "./music.js";
import { scroller } from "./home.js";

// The Live Music Archive: archive.org's live recordings, searched by band,
// browsed by year, played through VCRX. The server fetches everything from
// archive.org when asked and stores nothing; tracks stream, never download.

const enc = encodeURIComponent;

// lmaView searches bands. The search words live in the address (?q=), so
// Back returns to the results.
export async function lmaView({ params }) {
  const q = (params.get("q") || "").trim();
  const input = h("input", { type: "search", name: "q", value: q, placeholder: "Search for a band", "aria-label": "Band", autofocus: true });
  const form = h("form", { class: "lma-search" }, input, h("button", { class: "btn btn-primary", type: "submit" }, "Search"));
  form.addEventListener("submit", (e) => {
    e.preventDefault();
    const v = input.value.trim();
    go(v ? `/lma?q=${enc(v)}` : "/lma");
  });
  let results = null;
  if (!q) {
    // The front page fills in behind the search box, so a slow archive.org
    // never holds search up.
    results = h("div", { class: "lma-home-slot" }, h("p", { class: "muted", role: "status" }, "Loading the front page"));
    dashboard().then((home) => results.replaceChildren(...(home ? [home] : [])),
      (err) => results.replaceChildren(h("p", { class: "muted" },
        `The front page did not load: ${err.message || "archive.org did not answer"}. Search for a band, or try again in a minute.`)));
  }
  if (q) {
    const { artists } = await api(`/lma/artists?q=${enc(q)}`);
    results = artists.length
      ? h("ul", { class: "lma-list" }, artists.map((a) => h("li", {},
        h("a", { class: "lma-row", href: `#/lma/artist/${enc(a.id)}` }, h("strong", {}, a.name),
          h("span", { class: "muted" }, `${a.shows.toLocaleString()} ${a.shows === 1 ? "recording" : "recordings"}`)))))
      : h("div", { class: "empty" }, `No band in the Live Music Archive matches "${q}".`);
  }
  const el = h("div", { class: "music-page lma-page" },
    h("div", { class: "toolbar" }, h("h1", {}, "Live Music Archive")),
    h("p", { class: "muted lma-intro" }, "Live recordings from archive.org, streamed. Nothing is downloaded or kept."),
    form, results);
  return { el, title: "Live Music Archive" };
}

// The front page's rows of recordings, in order, and what each card says
// under the band's name.
const ROWS = [
  ["recent", "New uploads", (u) => `Added ${shortDate(u.added)}`],
  ["popular_week", "Popular this week", (u) => `${count(u.plays_week)} this week`],
  ["all_time", "Most played of all time", (u) => `${count(u.plays)} plays`],
  ["trending", "Other bands trending this week", (u) => `${count(u.plays_week)} this week`],
];

const count = (n) => (n >= 1e6 ? `${(n / 1e6).toFixed(1)}M` : n >= 1e4 ? `${Math.round(n / 1e3)}K` : (n || 0).toLocaleString());

function shortDate(ymd) {
  const d = new Date(`${ymd}T12:00:00Z`);
  return isNaN(d) ? ymd : d.toLocaleDateString(undefined, { month: "short", day: "numeric", year: "numeric" });
}

// dashboard is the front page under the search: the featured bands, then
// their new uploads, the week's and all time's most played, and what the
// rest of the archive is playing this week. Rows that came back empty are left out.
async function dashboard() {
  const home = await api("/lma/home");
  const row = (title, cards) => h("section", { class: "row lma-row-strip", "aria-label": title },
    h("div", { class: "row-head" }, h("h2", {}, title)), scroller(h("div", { class: "strip lma-strip" }, cards), title));
  const sections = [];
  if (home.featured.length) {
    sections.push(row("Featured bands", home.featured.map((a) => h("a", { class: "card music-card artist-card", href: `#/lma/artist/${enc(a.id)}`, title: a.name },
      squareArt(a.image_url, a.name, { round: true }), h("div", { class: "title" }, a.name),
      h("div", { class: "sub" }, `${a.shows.toLocaleString()} ${a.shows === 1 ? "recording" : "recordings"}`)))));
  }
  for (const [key, title, note] of ROWS) {
    const uploads = home[key] || [];
    if (!uploads.length) continue;
    sections.push(row(title, uploads.map((u) => h("a", { class: "card music-card lma-card", href: `#/lma/show/${enc(u.id)}`,
      title: [u.artist, u.date, u.venue].filter(Boolean).join(" · ") },
    squareArt(u.image_url, u.artist), h("div", { class: "title" }, u.artist || u.id),
    h("div", { class: "sub" }, [u.date, u.venue].filter(Boolean).join(" · ")), h("div", { class: "sub faint" }, note(u))))));
  }
  return sections.length ? h("div", { class: "rows lma-home" }, sections) : null;
}

// lmaArtistView is a band's recordings, one year at a time (?year=, the
// latest year by default). Recordings of the same night are grouped.
export async function lmaArtistView({ match, params }) {
  const id = decodeURIComponent(match[1]);
  const artist = await api(`/lma/artists/${enc(id)}`);
  let year = Number(params.get("year")) || artist.last_year;
  if (year < artist.first_year || year > artist.last_year) year = artist.last_year;
  const years = [];
  for (let y = artist.last_year; y >= artist.first_year; y--) years.push(y);
  const picker = h("select", { class: "lma-year", "aria-label": "Year" }, years.map((y) => h("option", { value: String(y), selected: y === year }, String(y))));
  picker.addEventListener("change", () => go(`/lma/artist/${enc(id)}?year=${picker.value}`));
  const { shows } = await api(`/lma/artists/${enc(id)}/shows?year=${year}`);
  const byDate = new Map();
  for (const s of shows) {
    if (!byDate.has(s.date)) byDate.set(s.date, []);
    byDate.get(s.date).push(s);
  }
  const nights = [...byDate.entries()].map(([date, recs]) => h("section", { class: "lma-night" },
    h("h2", {}, [date, recs[0].venue, recs[0].location].filter(Boolean).join(" · ")),
    h("ul", { class: "lma-list" }, recs.map((r) => h("li", {},
      h("a", { class: "lma-row", href: `#/lma/show/${enc(r.id)}` },
        h("span", {}, r.source || "Recording"),
        h("span", { class: "muted" }, r.rating ? `${r.rating.toFixed(1)} ★` : "")))))));
  const el = h("div", { class: "music-page lma-page" },
    h("p", { class: "lma-crumb" }, h("a", { class: "link", href: "#/lma" }, "Live Music Archive")),
    h("div", { class: "toolbar" }, h("h1", {}, artist.name), picker,
      h("span", { class: "count" }, `${shows.length} ${shows.length === 1 ? "recording" : "recordings"} in ${year}`)),
    nights.length ? nights : h("div", { class: "empty" }, `No recordings in ${year}.`));
  return { el, title: artist.name };
}

// lmaShowView is one recording: its night, its source and its tracks. A
// track plays the show from there; the playing one is marked.
export async function lmaShowView({ match }) {
  const id = decodeURIComponent(match[1]);
  const show = await api(`/lma/shows/${enc(id)}`);
  const rows = show.tracks.map((t, i) => {
    const b = h("button", { class: "lma-track", type: "button", "data-n": String(t.n) },
      h("span", { class: "lma-n" }, String(t.n)), h("span", { class: "lma-title" }, t.title),
      h("span", { class: "muted lma-time" }, t.duration_s ? clock(Math.round(t.duration_s * 1000)) : ""));
    b.addEventListener("click", () => playShow(show, i));
    return h("li", {}, b);
  });
  const mark = () => {
    const c = current();
    const playing = c && c.lma && c.lma.show === show.id ? c.id : null;
    for (const r of rows) {
      const b = r.firstChild;
      b.classList.toggle("is-current", playing === `lma:${show.id}:${b.dataset.n}`);
    }
  };
  const stop = onChange(mark);
  mark();
  const playAll = h("button", { class: "btn btn-primary", type: "button", disabled: !show.tracks.length }, "Play show");
  playAll.addEventListener("click", () => playShow(show, 0));
  const el = h("div", { class: "music-page lma-page lma-show" },
    h("p", { class: "lma-crumb" }, h("a", { class: "link", href: "#/lma" }, "Live Music Archive"),
      show.artist_id ? [" › ", h("a", { class: "link", href: `#/lma/artist/${enc(show.artist_id)}?year=${show.date.slice(0, 4)}` }, show.artist)] : null),
    h("h1", {}, [show.date, show.venue].filter(Boolean).join(" · ")),
    h("p", { class: "muted" }, [show.artist, show.location].filter(Boolean).join(" · ")),
    show.source ? h("p", { class: "lma-source" }, show.source) : null,
    show.stream_only ? h("p", { class: "faint" }, "The band allows this recording to be streamed, not downloaded.") : null,
    h("div", { class: "actions" }, playAll),
    show.tracks.length ? h("ol", { class: "lma-tracks" }, rows) : h("div", { class: "empty" }, "This recording has no tracks to stream."));
  return { el, title: [show.artist, show.date].filter(Boolean).join(" "), cleanup: stop };
}
