import { api } from "../api.js";
import { h, toast, errorBox } from "../dom.js";

// Discovery: the VCRX TV and phone apps list this server on the home network
// (mDNS, _vcrx._tcp) and connect with one press. On by default; admin only,
// and the server enforces it.

export async function discoveryTab(body) {
  let st;
  try {
    st = await api("/admin/mdns");
  } catch (e) {
    body.replaceChildren(errorBox("Could not load the discovery setting", e.message));
    return;
  }
  // A refused switch (UDP 5353 held) shows here until the next one works.
  let saveError = "";
  const draw = () => {
    const enabled = h("input", { type: "checkbox", name: "enabled", checked: st.enabled });
    const form = h("form", { class: "discovery-form" },
      h("label", { class: "check" }, enabled, "Let the VCRX apps find this server on the home network"),
      h("p", { class: "muted" }, st.chosen
        ? "Set here, which holds over the default in vcrx.yaml."
        : `Following the default (mdns.enabled in vcrx.yaml), which is ${st.default ? "on" : "off"}.`),
      h("div", { class: "discovery-actions" }, h("button", { class: "btn btn-primary", type: "submit" }, "Save")));
    form.addEventListener("submit", async (e) => {
      e.preventDefault();
      try {
        st = await api("/admin/mdns", { method: "PUT", body: { enabled: enabled.checked } });
        saveError = "";
        toast(st.enabled ? "Discovery on" : "Discovery off");
      } catch (err) {
        saveError = err.message;
        try {
          st = await api("/admin/mdns");
        } catch {
          // keep what was shown
        }
      }
      draw();
    });
    const problem = saveError || st.error;
    body.replaceChildren(h("section", { class: "section discovery" },
      h("h2", {}, "Discovery"),
      h("p", { class: "muted" }, "A new TV or phone running the VCRX app lists this server under ",
        h("strong", {}, st.instance), " in Servers on this network, and connects with one press. Typing the address always works too."),
      h("p", { class: "notice" }, "Other devices on your home network can see that a VCRX server is here: its name, version and port. ",
        "Nothing about users, libraries or what anyone watches is sent, and signing in is still needed. ",
        "It is never offered beyond the home network: not over Tailscale and not through a reverse proxy."),
      problem ? h("p", { class: "notice discovery-error", role: "alert" }, problem) : null,
      form,
      h("dl", {},
        h("dt", {}, "Status"), h("dd", { class: "discovery-status" }, st.running ? `Advertised as ${st.service_type} on UDP ${st.mdns_port}` : "Off"),
        h("dt", {}, st.running ? "Home network" : "Would use"), h("dd", { class: "discovery-interfaces" },
          st.interfaces.length
            ? st.interfaces.map((i) => h("div", {}, h("code", {}, `${i.address}:${st.port}`), " on ", h("strong", {}, i.name),
              h("span", { class: "muted" }, `, answering ${i.subnet}`)))
            : (st.interfaces_error || "No home network interface found")),
        h("dt", {}, "Host name"), h("dd", {}, h("code", {}, st.host)))));
  };
  draw();
}
