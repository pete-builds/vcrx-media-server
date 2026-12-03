import { api } from "../api.js";
import { h, toast, errorBox } from "../dom.js";

// DLNA: TVs, consoles, VLC and Kodi on the home network browse and play the
// libraries ticked here, with no VCRX app. Admin only; the server enforces it.

const kinds = { movie: "Movies", show: "TV", music: "Music", audiobook: "Audiobooks" };

export async function dlnaTab(body) {
  let st;
  try {
    st = await api("/admin/dlna");
  } catch (e) {
    body.replaceChildren(errorBox("Could not load the DLNA settings", e.message));
    return;
  }
  // A refused save (a port in use) shows here until the next save works.
  let saveError = "";
  const draw = () => {
    const portNote = () => (st.configured_port
      ? `TCP, set here (${st.default_port} by default). `
      : "TCP, the default (dlna.port in vcrx.yaml). ");
    const enabled = h("input", { type: "checkbox", name: "enabled", checked: st.enabled });
    const port = h("input", { type: "number", name: "port", min: 1024, max: 65535, step: 1, value: st.port, "aria-label": "DLNA port", class: "port" });
    const ticks = st.libraries.map((l) => ({ l, box: h("input", { type: "checkbox", name: `lib-${l.id}`, checked: l.shared }) }));
    const form = h("form", { class: "dlna-form" },
      h("label", { class: "check" }, enabled, "Share with TVs and players on the home network (DLNA)"),
      h("fieldset", { class: "dlna-libraries" },
        h("legend", {}, "Libraries it shares"),
        ticks.length ? ticks.map(({ l, box }) => h("label", { class: "check" }, box, l.name,
          kinds[l.kind] === l.name ? null : h("span", { class: "muted" }, ` (${kinds[l.kind] || l.kind})`)))
          : h("p", { class: "muted" }, "No libraries yet.")),
      h("div", { class: "when" }, h("label", { for: "dlna-port" }, "Port"), Object.assign(port, { id: "dlna-port" }),
        h("span", { class: "muted dlna-port-note" }, portNote()),
        h("span", { class: "muted" }, `Discovery always uses UDP ${st.ssdp_port}, which DLNA fixes.`)),
      h("div", { class: "dlna-actions" }, h("button", { class: "btn btn-primary", type: "submit" }, "Save"),
        st.configured_port ? h("button", { class: "btn dlna-use-default", type: "button" }, `Use the default port (${st.default_port})`) : null));
    // What Save sends for the port. Left alone, the field sends back exactly
    // what was stored (0 is "follow dlna.port"), so an unrelated save never
    // drops or adds an override. Typing in it (edited) sends that number,
    // even if it is the default. Use the default port only stages a reset
    // (reset): nothing is sent until Save, which then sends 0.
    let edited = false;
    let reset = false;
    const note = form.querySelector(".dlna-port-note");
    port.addEventListener("input", () => {
      edited = true;
      reset = false;
      note.textContent = "TCP, as typed here once saved. ";
    });
    const save = async (portToSend) => {
      try {
        st = await api("/admin/dlna", { method: "PUT",
          body: { enabled: enabled.checked, port: portToSend, library_ids: ticks.filter((t) => t.box.checked).map((t) => t.l.id) } });
        saveError = "";
        toast(st.enabled ? "DLNA on" : "DLNA off");
      } catch (err) {
        saveError = err.message;
        try {
          st = await api("/admin/dlna");
        } catch {
          // keep what was shown
        }
      }
      draw();
    };
    const useDefault = form.querySelector(".dlna-use-default");
    if (useDefault) {
      useDefault.addEventListener("click", () => {
        reset = true;
        edited = false;
        port.value = String(st.default_port);
        note.textContent = "TCP, will follow the default (dlna.port in vcrx.yaml) once saved. ";
        useDefault.disabled = true;
      });
    }
    form.addEventListener("submit", async (e) => {
      e.preventDefault();
      if (reset) {
        await save(0);
        return;
      }
      if (!edited) {
        await save(st.configured_port);
        return;
      }
      const n = Number(port.value);
      if (!Number.isInteger(n) || n < 1024 || n > 65535) {
        saveError = "The port must be a whole number from 1024 to 65535.";
        draw();
        return;
      }
      if (n === st.main_port) {
        saveError = `Port ${n} is the main server's port; DLNA needs a port of its own.`;
        draw();
        return;
      }
      await save(n);
    });
    const problem = saveError || st.error;
    body.replaceChildren(h("section", { class: "section dlna" },
      h("h2", {}, "DLNA"),
      h("p", { class: "muted" }, "Smart TVs, game consoles, VLC and Kodi on your home network find this server under ",
        h("strong", {}, st.friendly_name || "VCRX"), " and play the libraries ticked here, without a VCRX app. Files play as they are, with no converting, so a TV that cannot play a file's format will not play it."),
      h("p", { class: "notice" }, "DLNA has no sign-in. Anything ticked here plays for any device on your home network, ",
        "and per-user limits, invites and stream-only rules do not apply to it. It is never offered beyond the home network: ",
        "not over Tailscale and not through a reverse proxy."),
      problem ? h("p", { class: "notice dlna-error", role: "alert" }, problem) : null,
      form,
      h("dl", {},
        h("dt", {}, "Status"), h("dd", { class: "dlna-status" }, st.running ? `Running on port ${st.port}` : "Off"),
        // Which network it picked, so a container bridge would show at once.
        h("dt", {}, st.running ? "Home network" : "Would use"), h("dd", { class: "dlna-interfaces" },
          st.interfaces.length
            ? st.interfaces.map((i) => h("div", {}, h("code", {}, i.address), " on ", h("strong", {}, i.name),
              h("span", { class: "muted" }, `, answering ${i.subnet}`)))
            : (st.interfaces_error || "No home network interface found")),
        h("dt", {}, "Found at"), h("dd", {}, st.addresses.length ? st.addresses.map((a) => h("div", {}, h("code", {}, a.url), h("span", { class: "muted" }, ` (${a.interface})`))) : "Nowhere while it is off"))));
  };
  draw();
}
