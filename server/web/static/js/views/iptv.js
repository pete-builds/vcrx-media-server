import { api } from "../api.js";
import { h, when, toast, errorBox } from "../dom.js";

// Settings > IPTV: the providers whose channels the IPTV page lists. An admin
// adds one by its playlist (M3U) link or file path, an optional guide
// (XMLTV) and a connection limit; it is read at once, so its channels are
// there when Add finishes, with no restart. Providers listed under live_tv in
// vcrx.yaml show here too, read-only. Admin only; the server enforces it.
//
// A provider's link usually carries its account (user name and password in
// the path or the query), so the server never sends it back: the table shows
// its host only, and an edit leaves a link field empty to keep the stored one.

const LIMIT_MAX = 64;

function origin(src) {
  if (src.origin === "admin") return "Added here";
  return src.retired ? "vcrx.yaml (no longer listed)" : "vcrx.yaml";
}

function problems(src) {
  const out = [];
  if (src.last_error) out.push(`Playlist: ${src.last_error}`);
  if (src.guide_error) out.push(`Guide: ${src.guide_error}`);
  return out;
}

export async function iptvTab(body) {
  let editing = null; // the provider in the form, or null to add one
  const table = h("div", {});
  const err = h("div", { class: "form-error", role: "alert" });
  const title = h("h3", {});
  const name = h("input", { name: "name", required: true, maxlength: "100", autocomplete: "off" });
  const playlist = h("input", { name: "playlist", autocomplete: "off", spellcheck: "false" });
  const guide = h("input", { name: "guide", autocomplete: "off", spellcheck: "false" });
  const limit = h("input", { name: "max_streams", type: "number", min: 0, max: LIMIT_MAX, step: 1, value: 0, class: "port" });
  const dropGuide = h("input", { type: "checkbox", name: "remove_guide" });
  const dropGuideLabel = h("label", { class: "check", hidden: true }, dropGuide, "Remove the guide");
  const playlistHint = h("span", { class: "faint iptv-hint" });
  const guideHint = h("span", { class: "faint iptv-hint" });
  const submit = h("button", { class: "btn btn-primary", type: "submit" });
  const cancel = h("button", { class: "btn", type: "button", hidden: true }, "Cancel");
  const form = h("form", { class: "panel add-user iptv-add" },
    title,
    h("div", { class: "user-grid" },
      h("label", { class: "field" }, "Name", name),
      h("label", { class: "field" }, "Connection limit", limit,
        h("span", { class: "faint iptv-hint" }, "How many channels the provider lets you watch at once. 0 is no limit."))),
    h("label", { class: "field" }, "Playlist (M3U): a link or a file path", playlist, playlistHint),
    h("label", { class: "field" }, "Guide (XMLTV), optional: a link or a file path", guide, guideHint),
    dropGuideLabel,
    err,
    h("div", { class: "actions" }, submit, cancel));

  const setMode = (src) => {
    editing = src;
    err.textContent = "";
    name.value = src ? src.name : "";
    playlist.value = "";
    guide.value = "";
    limit.value = String(src ? src.max_streams : 0);
    dropGuide.checked = false;
    dropGuideLabel.hidden = !(src && src.guide);
    playlist.required = !src;
    playlist.placeholder = src ? src.playlist : "https://provider.example/get.php?username=…  or  /config/iptv/channels.m3u";
    guide.placeholder = src ? (src.guide || "None") : "https://provider.example/xmltv.php?…  or  /config/iptv/guide.xml.gz";
    playlistHint.textContent = src ? "Leave empty to keep the current one." : "A link with a password in it stays on the server; only its host is ever shown.";
    guideHint.textContent = src ? "Leave empty to keep the current one." : "A file must be under the config folder or a media folder.";
    title.textContent = src ? `Edit ${src.name}` : "Add a provider";
    submit.textContent = src ? "Save" : "Add provider";
    cancel.hidden = !src;
  };

  let sending = false;
  form.addEventListener("submit", async (e) => {
    e.preventDefault();
    if (sending) return;
    const n = Number(limit.value);
    if (!Number.isInteger(n) || n < 0 || n > LIMIT_MAX) {
      err.textContent = `The connection limit must be a whole number from 0 to ${LIMIT_MAX}.`;
      return;
    }
    sending = true;
    submit.disabled = true;
    const label = submit.textContent;
    submit.textContent = "Reading the playlist…";
    err.textContent = "";
    try {
      let src;
      if (editing) {
        src = await api(`/admin/live/sources/${editing.id}`, { method: "PUT",
          body: { name: name.value, playlist: playlist.value, guide: guide.value, remove_guide: dropGuide.checked, max_streams: n } });
      } else {
        src = await api("/admin/live/sources", { method: "POST",
          body: { name: name.value, playlist: playlist.value, guide: guide.value, max_streams: n } });
      }
      toast(src.last_error ? `${src.name} saved, but its playlist could not be read` : `${src.name}: ${src.channel_count} channels`);
      setMode(null);
      await draw();
    } catch (e2) {
      err.textContent = e2.message;
    } finally {
      sending = false;
      submit.disabled = false;
      if (submit.textContent === "Reading the playlist…") submit.textContent = label;
    }
  });
  cancel.addEventListener("click", () => setMode(null));

  const draw = async () => {
    let data;
    try {
      data = await api("/admin/live/sources");
    } catch (e) {
      table.replaceChildren(errorBox("Could not load the IPTV providers", e.message));
      return;
    }
    const sources = data.sources || [];
    if (!sources.length) {
      table.replaceChildren(h("p", { class: "muted iptv-none" }, "No providers yet. Add your first one below."));
      return;
    }
    table.replaceChildren(h("table", { class: "list iptv-sources" },
      h("thead", {}, h("tr", {}, ["Provider", "From", "Playlist", "Guide", "Channels", "Limit", "Last read", ""]
        .map((c, i) => h("th", { class: i === 4 || i === 5 ? "num" : "" }, c)))),
      h("tbody", {}, sources.map((src) => {
        const read = h("button", { class: "btn btn-small", type: "button" }, "Read now");
        read.addEventListener("click", async () => {
          read.disabled = true;
          read.textContent = "Reading…";
          try {
            const s = await api(`/admin/live/sources/${src.id}/refresh`, { method: "POST" });
            toast(s.last_error ? `${s.name}: ${s.last_error}` : `${s.name}: ${s.channel_count} channels`);
          } catch (e) {
            toast(e.message);
          }
          await draw();
        });
        // A vcrx.yaml source the file dropped is never read again.
        const buttons = src.retired ? [] : [read];
        if (src.origin === "admin") {
          const edit = h("button", { class: "btn btn-small", type: "button" }, "Edit");
          edit.addEventListener("click", () => {
            setMode(src);
            form.scrollIntoView({ block: "nearest" });
            name.focus();
          });
          const remove = h("button", { class: "btn btn-small iptv-remove", type: "button" }, "Remove");
          remove.addEventListener("click", async () => {
            if (!confirm(`Remove ${src.name}? Its ${src.channel_count} channels and their guide go too, and anyone watching one stops.`)) return;
            remove.disabled = true;
            try {
              await api(`/admin/live/sources/${src.id}`, { method: "DELETE" });
              toast(`${src.name} removed`);
              if (editing && editing.id === src.id) setMode(null);
            } catch (e) {
              toast(e.message);
            }
            await draw();
          });
          buttons.push(edit, remove);
        }
        const trouble = problems(src);
        return h("tr", { "data-source": src.id },
          h("td", {}, h("strong", {}, src.name), trouble.length ? h("div", { class: "iptv-error" }, trouble.map((t) => h("div", {}, t))) : null),
          h("td", { class: "faint" }, origin(src)),
          h("td", {}, h("code", { class: "iptv-where" }, src.playlist)),
          h("td", {}, src.guide ? h("code", { class: "iptv-where" }, src.guide) : h("span", { class: "faint" }, "None")),
          h("td", { class: "num" }, src.channel_count),
          h("td", { class: "num" }, src.max_streams ? String(src.max_streams) : "None"),
          h("td", {}, src.refreshed_at ? when(src.refreshed_at) : "Never"),
          h("td", {}, h("div", { class: "iptv-actions" }, buttons)));
      }))));
  };

  setMode(null);
  body.replaceChildren(h("section", { class: "section iptv" },
    h("h2", {}, "IPTV providers"),
    h("p", { class: "muted" }, "Channels on the IPTV page come from these playlists, read when added and then every 12 hours by default, with each one's guide if it has one. ",
      "Who may watch is set per person in Settings, Users. VCRX ships no playlist and suggests none."),
    table,
    form));
  await draw();
}
