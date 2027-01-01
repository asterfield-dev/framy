// The page at /link: the person confirms the code `framy login` shows (docs/agents.md, Sign-in).
// It shows what the device says of itself, where its request came from beside where the person's
// browser is, and the code to compare with the terminal, and connects the device with one press.
// GET /api/device/<code> gives what to show; POST .../approve and .../deny answer.
import { $, h, ic, keepFocus } from "./dom.js";
import { t, fmtRegion } from "./i18n.js";
import { api } from "./api.js";
import { S } from "./state.js";
import { toast } from "./ui.js";
import { signIn, forget } from "./run.js";
import { signinMark, signinText } from "./account.js";

// The letters of a user code, agentapi.UserCodeAlphabet: consonants only, so a code spells no word
// (a test keeps the two together).
const CODE_ALPHABET = "BCDFGHJKLMNPQRSTVWXZ";
const norm = (s) => {
  const c = String(s || "").toUpperCase().replace(/[-\s]/g, "");
  return c.length === 8 && [...c].every((x) => CODE_ALPHABET.includes(x)) ? c : "";
};
const shown = (c) => c.slice(0, 4) + "-" + c.slice(4);

// phase: "" (nothing asked yet), "ask" (no code in the address), "load", "pending" (the device
// waits for the person), "done", "denied", "gone" (the server knows no such code), "unsure" (an
// answer failed on its way and the code is gone now: whether it was heard is not known), "error".
// tried is the answer whose fate is not known (the request failed on its way).
const L = { code: "", phase: "", req: null, err: "", busy: false, tried: null, gen: 0 };

export function mountLink() {
  return h("main", { class: "confirm", id: "link", hidden: true, "aria-label": t("link.title") });
}

// The page was opened, or came back to: the code is read from the address.
export function showLink() {
  Object.assign(L, { code: norm(new URLSearchParams(location.search).get("c")), phase: "", req: null, err: "", busy: false, tried: null, gen: L.gen + 1 });
  sync();
}
export const linkOn = () => S.view === "link";
// The person signed in or out meanwhile.
export function linkMe() {
  if (!linkOn()) return;
  if (S.signed && !L.phase) sync();
  // The account is read again now and then: the page is drawn anew only when who is here changed,
  // so a code being typed stays.
  else if (who() !== drawnFor) draw();
}
const who = () => (S.signed ? "in" : S.unsure ? "unsure" : "out");
let drawnFor = "";

function sync() {
  if (S.signed && !L.phase) {
    if (!L.code) L.phase = "ask";
    else { load(); return; }
  }
  draw();
}

async function load() {
  const gen = ++L.gen;
  L.phase = "load"; L.err = "";
  draw();
  try {
    const req = await api("/api/device/" + L.code);
    if (gen !== L.gen) return;
    L.req = req; L.phase = "pending";
  } catch (e) {
    if (gen !== L.gen) return;
    fail(e);
  }
  draw();
}

// What a failed call says: nothing is known of the code any more (404), the person is out (401), or
// the answer did not come. A call that may have reached the server remembers what it sent.
function fail(e, sent = null) {
  if (e.status === 401 || e.code === "sign_in") { L.phase = L.req ? "pending" : ""; forget(true); toast(t("err.sign_in"), { ms: 6000 }); return; }
  if (e.status === 404) { L.phase = "gone"; return; }
  if (sent != null && (e.code === "network" || e.status >= 500)) L.tried = sent;
  L.err = e.code === "network" ? t("err.network") : e.status === 429 ? t("err.busy") : t("err.generic", { code: e.code });
  if (!L.req) L.phase = "error";
}

async function answer(approve) {
  if (L.busy || L.phase !== "pending") return;
  L.busy = true; L.err = "";
  draw();
  const done = approve ? "done" : "denied";
  try {
    await api(`/api/device/${L.code}/${approve ? "approve" : "deny"}`, { method: "POST" });
    L.phase = done;
  } catch (e) {
    // An answer that may have been heard, and the code unknown now: it was taken, or it expired
    // unheard. Neither "connected" nor "did not work" is known, so the page says neither.
    if (e.status === 404 && L.tried != null) L.phase = "unsure"; else fail(e, approve);
  }
  L.busy = false;
  draw();
}

// The code typed in, when the address had none: the way to a terminal that printed only the code.
function codeForm() {
  const input = h("input", { type: "text", inputmode: "text", autocomplete: "off", autocapitalize: "characters", spellcheck: "false", maxlength: "16", placeholder: "XXXX-XXXX", dir: "ltr",
    "aria-label": t("link.code"), "aria-invalid": "false" });
  const go = () => {
    const c = norm(input.value);
    if (!c) { input.setAttribute("aria-invalid", "true"); input.focus(); return; }
    L.code = c; L.phase = ""; L.err = "";
    history.replaceState(null, "", "/link?c=" + shown(c));
    sync();
  };
  return h("form", { class: "lform", onsubmit: (e) => { e.preventDefault(); go(); } }, input,
    h("button", { type: "submit", class: "primary" }, t("link.next")));
}

// A row of the page, as the settings draw theirs.
const row = (mark, title, ...lines) => h("div", { class: "srow" }, mark, h("div", { class: "l" }, h("b", {}, title), ...lines.filter(Boolean).map((x) => h("span", {}, x))));
// What the device wrote is its own words: text, in its own direction, never taken for framy's.
const own = (text) => h("bdi", { dir: "auto" }, text);
const trim = (x) => String(x || "").trim();

function pending() {
  const r = L.req, label = trim(r.label), client = trim(r.client);
  const ours = r.country ? fmtRegion(r.country) : "", yours = r.your_country ? fmtRegion(r.your_country) : "";
  // A country that is not known is not the same as one that matches: with only one side known the
  // row warns, and says "?" for the other. The row stays out only when neither is known.
  const differ = (r.country || "") !== (r.your_country || "");
  const out = [
    h("div", { class: "group" }, t("link.says")),
    row(ic("terminal"), own(label || client || t("prefs.dev_cli")), label && client ? own(client) : null),
  ];
  if (ours || yours) {
    out.push(h("div", { class: differ ? "srow bad" : "srow", "data-k": "link-from" }, ic("info"), h("div", { class: "l" },
      h("b", {}, t("link.from", { country: ours || "?" })),
      h("span", {}, t("link.you", { country: yours || "?" })),
      differ ? h("span", { class: "warn" }, ic("warn"), h("span", {}, t("link.differ"))) : null)));
  }
  out.push(h("div", { class: "srow", "data-k": "link-code" }, ic("key"), h("div", { class: "l" },
    // A code is Latin letters whichever way the page reads: an island in a line from the right.
    h("b", { class: "lcode" }, h("bdi", { dir: "ltr" }, shown(L.code))),
    h("span", {}, t("link.check")))));
  out.push(h("div", { class: "lact" },
    h("button", { type: "button", class: "primary", disabled: L.busy, onclick: () => answer(true) }, t("link.approve")),
    h("button", { type: "button", disabled: L.busy, onclick: () => answer(false) }, t("link.deny"))));
  if (L.err) out.push(h("p", { class: "lerr", role: "alert" }, ic("warn"), h("span", {}, L.err)));
  return out;
}

function draw() {
  const main = $("#link");
  if (!main) return;
  const body = [h("h1", {}, t("link.title"))];
  if (!S.signed) {
    // Not known to be signed out when framy cannot be reached: it is asked again meanwhile (main.js).
    if (S.unsure) body.push(h("p", { class: "lerr", role: "alert" }, ic("warn"), h("span", {}, t("err.network"))));
    else body.push(h("p", { class: "lsay" }, t("link.signin")),
      h("div", { class: "lact" }, h("button", { type: "button", class: "primary", onclick: signIn }, signinMark(), h("span", {}, signinText()))));
  } else {
    switch (L.phase) {
      case "ask": body.push(h("p", { class: "lsay" }, t("link.ask")), codeForm()); break;
      case "pending": body.push(...pending()); break;
      case "done": body.push(row(ic("key"), t("link.done"), t("link.done_sub"))); break;
      case "denied": body.push(row(ic("close"), t("link.denied"))); break;
      case "unsure": body.push(h("p", { class: "lsay" }, t("link.unsure"))); break;
      case "gone": body.push(row(ic("warn"), t("link.gone"), t("link.gone_sub"))); break;
      case "error": body.push(h("p", { class: "lerr", role: "alert" }, ic("warn"), h("span", {}, L.err)),
        h("div", { class: "lact" }, h("button", { type: "button", onclick: load }, t("act.retry")))); break;
      default: body.push(h("p", { class: "lsay", "aria-busy": "true" }, "")); break;
    }
  }
  drawnFor = who();
  keepFocus(() => main.replaceChildren(...body));
  if (S.signed && L.phase === "ask") $("#link input")?.focus({ preventScroll: true });
}
