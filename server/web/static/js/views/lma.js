import { api } from "../api.js";
import { h, clock } from "../dom.js";
import { go } from "../app.js";
import { playShow, onChange, current } from "../music/player.js";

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
