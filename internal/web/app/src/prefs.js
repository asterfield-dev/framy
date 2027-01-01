// The settings: the person's keys, the default models,
// the DM, the currency, the language and the account. Each change goes to
// the server first; the sheet shows what it said.
import { $, $$, h, ic, keepFocus } from "./dom.js";
import { t, lang, fmtNum, fmtInSecs, fmtCurrency, fmtDay, fmtAt } from "./i18n.js";
import { api } from "./api.js";
import { S, connection, autoModel, ownDefault, reopenText } from "./state.js";
import { C, PNAME, provMark, vname, famLogo, lg } from "./catalog.js";
import { openPicker } from "./picker.js";
import { clearPrices, sumOf } from "./price.js";
import { openSheet, closeSheets, toast, ask, outLink, withLinks } from "./ui.js";
import { anim, morph, DUR } from "kit:motion.js";
import { signOut, signOutAll, forget, refreshMe } from "./run.js";
import { launchGone } from "./errors.js";
import { keepDraft } from "./draft.js";
import { openAgent } from "./agent.js";
import { account, botClosed, botLink } from "./account.js";
import { LANGS, CURRENCIES } from "assets:lists";

const PROVIDERS = ["openrouter", "openai", "gemini", "xai", "alibaba", "elevenlabs", "fal"];
// Where each provider makes and revokes keys.
const KEYS_AT = {
  openrouter: "https://openrouter.ai/settings/keys",
  openai: "https://platform.openai.com/api-keys",
  gemini: "https://aistudio.google.com/apikey",
  xai: "https://console.x.ai",
  alibaba: "https://modelstudio.console.alibabacloud.com/ap-southeast-1/subscription/token-plan/personal",
  elevenlabs: "https://elevenlabs.io/app/settings/api-keys",
  fal: "https://fal.ai/dashboard/keys",
};
const keysURL = (p, c) => (p === "alibaba" && c?.region
  ? (c.region.startsWith("cn-") ? "https://bailian.console.aliyun.com" : `https://modelstudio.console.alibabacloud.com/${c.region}/subscription/token-plan/personal`)
  : KEYS_AT[p]);
const LOOK = { openrouter: "sk-or-v1-…", openai: "sk-…", gemini: "AIza…", xai: "xai-…", alibaba: "sk-sp-…", elevenlabs: "sk_…", fal: "fal_…:…" };
// What the key of ElevenLabs says of its plan (the connection's capabilities): the plan, the credits used of those it has,
// and whether Image & Video is open, which a Pro plan and the permission on the key do.
function planLine(c) {
  const cp = c.capabilities;
  // A key that was refused says nothing true about its plan.
  if (c.provider !== "elevenlabs" || !cp || c.status === "invalid") return "";
  const bits = [], tier = String(cp.tier || "").replace(/_/g, " ").trim();
  if (tier) bits.push(t("key.el_plan", { plan: tier[0].toLocaleUpperCase(lang) + tier.slice(1) }));
  if (cp.credits_limit > 0) bits.push(t("key.el_credits", { used: fmtNum(cp.credits_used || 0), limit: fmtNum(cp.credits_limit) }));
  // A plan that has Image & Video but a key that does not: the permission is what is missing, not the plan.
  const pro = PRO_PLUS.has(String(cp.tier || "").toLowerCase().replace(/\s+/g, "_"));
  bits.push(t(cp.image_video ? "key.el_flows_on" : pro ? "key.el_flows_perm" : "key.el_flows_off"));
  return bits.join(" · ");
}
// The ElevenLabs plans that open Image & Video (Pro and above).
const PRO_PLUS = new Set(["pro", "scale", "business", "enterprise", "growing_business"]);
export const OAUTH_START = "/oauth/openrouter/start";
const OAUTH_TICKET = "/oauth/openrouter/ticket";
// How a connect through OpenRouter ended (internal/oauth, Result).
const OAUTH = new Set(["connected", "cancelled", "expired", "refused", "unavailable", "signin"]);
// What a run showed about a key; Check asks the provider again once it is fixed.
const PROBLEM = new Set(["invalid", "no_credits", "needs_verification", "needs_billing"]);

// What each key's row is doing: edit (the form is open), draft (what is in
// it), busy, err (a refusal that kept nothing), wait (when it may be tried
// again), said (how a connect ended), away (the Mini App sent the person to
// the browser), going (the site is leaving for OpenRouter) and revoked (just
// disconnected).
const KS = {};
const ks = (p) => (KS[p] ||= {});
// Deleting the account: null, "busy" or "fail" (pressing again carries on).
let ACC = null;

export function mountPrefs() {
  // Back from OpenRouter with the browser's Back button: the page is the one it left.
  addEventListener("pageshow", (e) => { if (e.persisted && KS.openrouter?.going) update(() => { KS.openrouter.going = false; }); });
  return h("section", { class: "sheet wide", id: "prefs", hidden: true, "aria-label": t("prefs.title"), role: "dialog", "aria-modal": "true" },
    h("header", { role: "none" }, h("h3", {}, t("prefs.title")), h("button", { type: "button", class: "x", "data-close": "" }, t("pick.done"))),
    h("div", { class: "body", id: "prefsBody" }));
}

// openPrefs opens the settings; with a provider, at that key: the form to
// paste it where one is needed, else its row.
export function openPrefs(p) {
  if (!S.signed) return;
  if (p) {
    const c = connection(p), k = ks(p);
    if (c ? c.status === "invalid" : p !== "openrouter") Object.assign(k, { edit: true, err: null, said: null });
  }
  renderPrefs();
  const fresh = $("#prefs").hidden;
  const keyControl = () => {
    const r = $(`#prefsBody [data-p="${p}"]`);
    if (!r) return;
    r.scrollIntoView({ block: "nearest" });
    return $(`#prefsBody [data-k="pk-${p}"] input`) || r.querySelector("button.primary") || r.querySelector("button");
  };
  openSheet("#prefs", { focus: p && keyControl });
  if (p && !fresh) keyControl()?.focus({ preventScroll: true });
  // Keys may have changed in another tab or in the bot: the sheet redraws when the answer is in.
  if (fresh) { refreshMe(); loadSessions(); }
  if (fresh) $$("#prefsBody > .ptop, #prefsBody .pcol > *").slice(0, 12).forEach((el, i) => anim(el, [{ opacity: 0, transform: "translateY(8px)" }, { opacity: 1, transform: "none" }], { duration: DUR.s, delay: 20 + i * 9, fill: "backwards" }));
}

const MORPH = { dur: DUR.m, enter: (el, i) => anim(el, [{ opacity: 0, transform: "translateY(6px)" }, { opacity: 1, transform: "none" }], { duration: DUR.s, delay: Math.min(i * 12, 72), fill: "backwards" }),
  leave: (g) => anim(g, [{ opacity: 1 }, { opacity: 0 }], { duration: DUR.xs, fill: "forwards" }) };
// A change of the sheet: rows glide to their new places, new ones rise.
function update(fn) {
  const body = $("#prefsBody");
  if (!body || $("#prefs").hidden) { fn?.(); return; }
  morph(body, () => { fn?.(); renderPrefs(); }, MORPH);
}
// The keys changed: the rest of the page follows.
const meChanged = () => window.dispatchEvent(new Event("framy:me"));
export const prefsOpen = () => !!$("#prefs") && !$("#prefs").hidden;

/* Links and lines. */
// One alone is its {link}.
const withLink = (key, vars, el) => withLinks(key, vars, { link: el });
// framy's place among its siblings, once, at the foot of the settings (owner, 23 December 2026).
const SIBLINGS = { asterfield: ["Asterfield", "https://asterfield.dev"], ranky: ["ranky", "https://ranky.asterfield.dev"], maply: ["maply", "https://maply.asterfield.dev"] };
const siblings = () => h("p", { class: "note foot", "data-k": "n-about" }, withLinks("prefs.about", {},
  Object.fromEntries(Object.entries(SIBLINGS).map(([k, [name, url]]) => [k, outLink(url, name, { rel: "noopener" })]))));
const warn = (text) => h("span", { class: "warn" }, ic("warn"), h("span", {}, text));
function size(bytes) {
  const mb = bytes / 1048576;
  if (mb >= 1024) return t("unit.gb", { n: fmtNum(mb / 1024, { maximumFractionDigits: 1 }) });
  return t("unit.mb", { n: fmtNum(mb, { maximumFractionDigits: mb < 10 ? 1 : 0 }) });
}

/* Keys. */
// The server's own check of a paste (internal/keys): 20 to 512 printable
// ASCII characters without spaces. Providers change how their keys begin, so
// the beginning is not checked.
const shaped = (v) => v.length >= 20 && v.length <= 512 && /^[\x21-\x7e]+$/.test(v);
function keyErr(p, code, saving) {
  const P = PNAME[p] || p;
  switch (code) {
    // key_in_use: a video sent with the key still needs it, so the key stays.
    case "bad_key": case "key_rejected": case "key_forbidden": case "key_region": case "key_unreadable": case "key_in_use": case "keys_off": return t("key." + code, { provider: P });
    case "check_unavailable": return t(saving ? "key.check_unavailable" : "key.recheck_unavailable", { provider: P, in: fmtInSecs(ks(p).retry || RETRY_S) });
    case "network": return t("err.network");
    case "http_429": return t("err.busy");
    default: return t("key.failed", { provider: P });
  }
}
function putConn(c) {
  S.meV++;
  if (S.me) S.me.connections = [...(S.me.connections || []).filter((x) => x.provider !== c.provider), c];
}

// PUT /api/connections/{provider}: the provider checks the key before framy keeps it.
async function save(p, value) {
  const k = ks(p), v = String(value || "").trim();
  if (k.busy) return;
  k.draft = value;
  if (!shaped(v)) return update(() => { k.err = "bad_key"; });
  update(() => { Object.assign(k, { busy: true, err: null, said: null }); });
  try {
    putConn(await api(`/api/connections/${p}`, { method: "PUT", body: { key: v } }));
    clearInterval(k.tick);
    update(() => { Object.assign(k, { busy: false, edit: false, draft: "", revoked: false, wait: 0 }); });
    meChanged();
  } catch (e) {
    if (gone(e)) return lost(e);
    update(() => { k.busy = false; k.err = e.code; if (e.code === "check_unavailable") waitFor(p, e.retryAfter || RETRY_S); });
  }
}
// POST /api/connections/{provider}/check: Check. A refused key comes back as invalid.
async function recheck(p) {
  const k = ks(p);
  if (k.busy) return;
  update(() => { Object.assign(k, { busy: true, err: null, said: null }); });
  try {
    putConn(await api(`/api/connections/${p}/check`, { method: "POST" }));
    update(() => { k.busy = false; });
    meChanged();
  } catch (e) {
    if (gone(e)) return lost(e);
    // Gone meanwhile, from another tab or the bot: the list is read again.
    if (e.code === "not_found") { k.busy = false; await refreshMe(); update(); return; }
    update(() => { k.busy = false; k.err = e.code; if (e.code === "key_unreadable") k.edit = true; if (e.code === "check_unavailable") waitFor(p, e.retryAfter || RETRY_S); });
  }
}
// DELETE /api/connections/{provider}: framy forgets the key. The provider
// still knows it, so the sheet says where to revoke it.
async function disconnect(p) {
  const k = ks(p);
  if (k.busy) return;
  try { await api(`/api/connections/${p}`, { method: "DELETE" }); }
  catch (e) {
    if (gone(e)) return lost(e);
    if (e.code !== "not_found") { toast(keyErr(p, e.code)); return; }
  }
  S.meV++;
  if (S.me) S.me.connections = (S.me.connections || []).filter((x) => x.provider !== p);
  update(() => { Object.assign(k, { revoked: true, err: null, said: null, edit: false, draft: "" }); });
  meChanged();
}
// A check the provider did not answer may be tried again after Retry-After:
// the button counts down where it stands, and the message says the same wait.
// RETRY_S stands in when the answer had no Retry-After.
const RETRY_S = 10;
function waitFor(p, secs) {
  const k = ks(p);
  k.retry = secs;
  k.wait = Date.now() + secs * 1000;
  clearInterval(k.tick);
  const tick = () => {
    const left = Math.ceil((k.wait - Date.now()) / 1000);
    for (const b of $$(`#prefsBody [data-wait="${p}"]`)) { b.disabled = left > 0 || !!k.busy; b.lastChild.textContent = left > 0 ? t("key.in_s", { n: left }) : b.dataset.label; }
    if (left <= 0) { clearInterval(k.tick); k.wait = 0; }
  };
  k.tick = setInterval(tick, 250);
}
function waitBtn(p, label, attrs) {
  const k = ks(p), left = k.wait ? Math.ceil((k.wait - Date.now()) / 1000) : 0;
  return h("button", { type: "button", ...attrs, "data-wait": p, "data-label": label, disabled: !!k.busy || left > 0 },
    h("span", {}, k.busy ? t("key.checking") : left > 0 ? t("key.in_s", { n: left }) : label));
}
function edit(p) {
  update(() => { Object.assign(ks(p), { edit: true, err: null, said: null }); });
  setTimeout(() => $(`#prefsBody [data-k="pk-${p}"] input`)?.focus({ preventScroll: true }), 60);
}

/* OpenRouter by OAuth. The site leaves for openrouter.ai and comes back to
   /?connect=openrouter&result=…; the Mini App opens it in the browser and
   reads /api/me again when the person is back. */
// The Mini App's link carries a ticket of five minutes, which stands in for
// a second sign-in in the browser (oauth.Connector.Ticket). It is asked for
// as soon as Connect shows: Telegram opens a link only straight from a tap,
// not after a request. Without one the browser asks to sign in, as before.
const TICKET_FRESH = 4 * 60e3;
let ticket = null, ticketing = false;
function askTicket() {
  if (!S.mini || !S.signed || ticketing || (ticket && Date.now() - ticket.at < TICKET_FRESH)) return;
  ticketing = true;
  api(OAUTH_TICKET, { method: "POST" }).then((r) => { if (r?.url) ticket = { url: r.url, at: Date.now() }; })
    .catch(() => {}).finally(() => { ticketing = false; });
}
async function oauthStart() {
  const k = ks("openrouter");
  if (S.mini) {
    const url = ticket && Date.now() - ticket.at < TICKET_FRESH ? ticket.url : location.origin + OAUTH_START;
    ticket = null;
    if (S.tg?.openLink) S.tg.openLink(url); else open(url, "_blank", "noopener");
    update(() => { Object.assign(k, { away: true, said: null }); });
    return;
  }
  update(() => { Object.assign(k, { going: true, said: null }); });
  try { sessionStorage.setItem("framy.draft", $("#prompt").value); } catch {}
  await keepDraft();
  location.assign(OAUTH_START);
}
// The site, back with the result in its address. A connect the Mini App
// started ends in a browser that may know nobody: its framy is in Telegram.
export function oauthResult(res, tg = false) {
  res = OAUTH.has(res) ? res : "unavailable";
  if (tg) { toast(t("oauth." + res) + " " + t("oauth.tg_back"), { ms: 12000 }); if (S.signed && res === "connected") openPrefs(); return; }
  if (res === "signin" || !S.signed) { toast(t("oauth.signin"), { ms: 8000 }); return; }
  if (res === "connected") { toast(t("oauth.connected")); openPrefs(); return; }
  ks("openrouter").said = t("oauth." + res);
  openPrefs();
}
// The Mini App, visible again after openLink. It does not learn why no key
// came: the browser showed that.
export function oauthBack() {
  const k = KS.openrouter;
  if (!k?.away) return false;
  refreshMe().then(() => {
    const got = !!connection("openrouter");
    update(() => { Object.assign(k, { away: false, said: got ? null : t("oauth.mini_none") }); });
    if (got) toast(t("oauth.connected"));
  });
  return true;
}

function keyRows(p) {
  const c = connection(p), k = ks(p), P = PNAME[p], out = [];
  const row = (sub, ...btns) => sheetRow("key-" + p, provMark(p), P, sub, ...btns);
  let r;
  if (c) {
    const bad = c.status === "invalid" || k.err === "key_unreadable", problem = PROBLEM.has(c.status) ? t("key." + c.status, { provider: P }) : "";
    const baseSub = t(c.status === "verified" ? "key.works" : "key.accepted", { last4: c.last4 });
    const sub = k.edit ? t("key.last4", { last4: c.last4 }) : k.err ? warn(keyErr(p, k.err)) : problem ? warn(problem)
      : c.region ? baseSub + " · " + c.region : baseSub;
    // What framy's runs on the key cost by the provider's bill, since it was saved: two figures at the end of its line.
    const spent = c.spent?.usd > 0 ? h("div", { class: "figs", title: t("key.spent", { all: c.spent.label, month: c.spent_30d?.label || "" }) },
      [["key.fig_month", c.spent_30d?.label || ""], ["key.fig_all", c.spent.label]].map(([n, v]) => h("span", {}, h("b", {}, v), h("small", {}, t(n))))) : null;
    const plan = !k.edit && planLine(c) ? h("small", { class: "spent", "data-k": "p-plan-" + p }, planLine(c)) : null;
    r = row(plan ? [sub, plan] : sub,
      bad ? (k.edit ? null : h("button", { type: "button", class: "primary", onclick: () => edit(p) }, t("key.repaste"))) : waitBtn(p, t("key.check"), { onclick: () => recheck(p) }),
      h("button", { type: "button", disabled: !!k.busy, onclick: () => disconnect(p) }, t("key.disconnect")), keysLink(p, c));
    if (spent) r.querySelector(".sinfo").append(spent);
    r.classList.add("on");
    if (problem || (k.err && !k.edit)) r.classList.add("bad");
  } else if (p === "openrouter") {
    askTicket();
    const paste = h("button", { type: "button", class: "link-t", onclick: () => edit(p) }, t("key.paste_link"));
    r = row(k.away ? t("key.away") : [t(S.mini ? "key.or_sub_mini" : "key.or_sub") + " ", paste],
      k.away ? h("button", { type: "button", class: "fixw", onclick: oauthStart }, t("key.open_again"))
        : h("button", { type: "button", class: "primary fixw", disabled: !!k.going, onclick: oauthStart }, ic(S.mini ? "out" : "plus"), h("span", {}, t(k.going ? "key.going" : "key.connect"))));
  } else {
    // What the key needs to make anything, since the check on save cannot
    // see it: credits at OpenAI, a project with billing at AI Studio.
    r = row(t("key." + p + "_sub"), k.edit ? null : h("button", { type: "button", onclick: () => edit(p) }, ic("plus"), h("span", {}, t("key.add"))));
  }
  r.dataset.p = p;
  out.push(r);
  if (k.edit) {
    // A key is no password of the site: password managers are asked not to
    // offer or keep it. What was pasted comes back as the field's value, never
    // as an attribute, so it does not stand in the page's markup for anything
    // that reads it (an extension, a page translator, a report of the page).
    const input = h("input", { type: "password", autocomplete: "off", autocapitalize: "off", spellcheck: "false", placeholder: LOOK[p],
      "data-1p-ignore": "", "data-lpignore": "true", "data-bwignore": "", "data-form-type": "other",
      "aria-label": t("key.field", { provider: P }), "aria-invalid": String(!!k.err) });
    input.value = k.draft || "";
    input.addEventListener("input", () => { k.draft = input.value; });
    out.push(h("form", { class: "kform", "data-k": "pk-" + p, onsubmit: (e) => { e.preventDefault(); save(p, input.value); } }, input,
      waitBtn(p, t("key.check"), { class: "primary", type: "submit" }),
      h("button", { type: "button", class: "sq", "aria-label": t("cancel"), title: t("cancel"), onclick: () => update(() => { Object.assign(k, { edit: false, err: null, draft: "" }); }) }, ic("close")),
      h("p", { class: k.err ? "kerr" : "khint" }, k.err ? [ic("warn"), h("span", {}, keyErr(p, k.err, true))] : withLink(p === "elevenlabs" ? "key.hint_elevenlabs" : "key.hint", {}, outLink(keysURL(p, c))))));
  }
  if (k.said && !k.edit && !c) out.push(h("p", { class: "note said", "data-k": "ps-" + p }, ic("warn"), h("span", {}, k.said)));
  if (k.revoked && !c) out.push(h("p", { class: "note", "data-k": "pr-" + p }, withLink("key.revoked", { provider: P }, outLink(keysURL(p, c)))));
  return h("div", { class: "kcell" + (p === "openrouter" || k.edit || k.said || k.revoked ? " whole" : ""), "data-k": "kc-" + p }, out);
}
// Where the provider lists its keys and what was paid on them: the host, opened outside.
function keysLink(p, c) {
  const a = outLink(keysURL(p, c));
  a.className = "klink";
  a.replaceChildren(h("span", {}, new URL(a.href).host.replace(/^(www|platform|console|modelstudio\.console|bailian\.console)\./, "")), ic("out"));
  return a;
}

// A row of the settings is cells (owner, 14 December 2026): its mark with its title and line in one, and each
// of its buttons in one of its own.
function sheetRow(k, mark, title, sub, ...btns) {
  const bs = btns.filter(Boolean);
  return h("div", { class: "srow", "data-k": "p-" + k },
    h("div", { class: "sinfo" }, mark, h("div", { class: "l" }, h("b", {}, title), sub ? h("span", {}, sub) : null)), bs.length ? h("div", { class: "sacts" }, bs) : null);
}
// A list of the system's, its value in the cell and the arrow at its end.
const listOf = (label, options, cur, pick, o = {}) => h("div", { class: "psel" }, h("select", { "aria-label": label, disabled: !!o.off, onchange: (e) => pick(e.target.value) },
  options.map(([v, text, lg]) => h("option", { value: v, selected: v === cur, lang: lg || null }, text))), ic("chevd"));

/* The models the composer opens on, and the DM: PATCH /api/me. */
// The settings open with a read of the account, which may answer after a
// change made meanwhile: a read begun before a change's answer is dropped
// (S.meV, refreshMe).
async function patchMe(body) {
  S.meV++;
  try { return await api("/api/me", { method: "PATCH", body }); } finally { S.meV++; }
}
function defRow(kind) {
  const own = ownDefault(kind), m = C.byId[own || autoModel(kind)];
  if (!m) return null;
  const choose = () => openPicker({ kind, cur: m.id, pick: (id) => setDefault(kind, id), back: () => (S.signed ? openPrefs() : closeSheets(true)) });
  const f = C.famOf[m.id];
  return sheetRow("def-" + kind, f ? lg(famLogo(f), f.maker) : ic(kind), t(kind === "video" ? "prefs.def_video" : "prefs.def_image"), own ? vname(m) : t("prefs.def_auto", { name: vname(m) }),
    S.me.default_models?.[kind] ? h("button", { type: "button", onclick: () => setDefault(kind, "") }, t("prefs.def_reset")) : null,
    h("button", { type: "button", onclick: choose }, t("prefs.def_change")));
}
// A pick also moves the composer to it now; going back to framy's choice
// leaves the composer as it is.
async function setDefault(kind, id) {
  if (!S.me) return;
  const was = S.me.default_models || {};
  S.me.default_models = { ...was, [kind]: id || undefined };
  if (id && C.byId[id]) { S.model[kind] = id; const f = C.famOf[id]; if (f) S.lastVar[f.idx] = id; }
  if (prefsOpen()) update(); else openPrefs();
  try { S.me = await patchMe({ default_models: { [kind]: id } }); }
  catch (e) {
    if (gone(e)) return lost(e);
    S.me.default_models = was;
    toast(e.code === "network" ? t("err.network") : t("prefs.not_saved"));
  }
  meChanged();
  update();
}
function deliverRow() {
  const on = S.me.deliver_to_telegram !== false;
  return [sheetRow("tg", ic("send"), t("prefs.deliver"), t(on ? "prefs.deliver_on" : "prefs.deliver_off"),
    h("button", { type: "button", class: "tog", role: "switch", "aria-checked": String(on), "aria-label": t("prefs.deliver"), onclick: () => setDeliver(!on) },
      h("span", { class: "knob" }))),
    botClosed() ? sheetRow("bot", ic("warn"), t("prefs.bot_closed"), t("prefs.bot_closed_sub"), botLink("act.open_bot")) : null];
}
async function setDeliver(on) {
  if (!S.me) return;
  S.me.deliver_to_telegram = on;
  update();
  try { S.me = await patchMe({ deliver_to_telegram: on }); }
  catch (e) {
    if (gone(e)) return lost(e);
    S.me.deliver_to_telegram = !on;
    toast(e.code === "network" ? t("err.network") : t("prefs.not_saved"));
  }
  update();
}

/* Currency and language: PATCH /api/me. */
// The arrows choose a currency at every press, so the saves go one at a
// time: a choice made while one is saving waits for it, and only the newest
// is sent. Sent together, they could be answered, or kept, out of order, and
// the page and the account end on different currencies.
// c is a currency, or "" for Auto: by the country, else the language, as before any pick.
let curNext = null, curSaving = false;
async function setCurrency(c) {
  if (!S.me || (c ? S.me.currency_chosen && S.me.currency === c : !S.me.currency_chosen)) return;
  const was = { currency: S.me.currency, currency_chosen: S.me.currency_chosen };
  Object.assign(S.me, { currency: c || S.me.currency_auto || S.me.currency, currency_chosen: !!c });
  curNext = c;
  renderPrefs();
  if (curSaving) return;
  curSaving = true;
  let me = null, err = null;
  while (curNext !== null) {
    const want = curNext;
    curNext = null;
    try { me = await patchMe({ currency: want }); err = null; } catch (e) { err = e; }
  }
  curSaving = false;
  if (err && gone(err)) return lost(err);
  if (me) S.me = me;
  if (err) {
    if (!me) Object.assign(S.me, was);
    toast(err.code === "network" ? t("err.network") : t("prefs.not_saved"));
  }
  clearPrices();
  meChanged();
  update();
}
// The page speaks the new language from its next load: it reloads with the
// draft kept and the settings open, where the person was.
async function setLanguage(code) {
  let me;
  try { me = await patchMe({ language: code }); }
  catch (e) {
    if (gone(e)) return lost(e);
    toast(e.code === "network" ? t("err.network") : t("prefs.not_saved"));
    update();
    return;
  }
  S.me = me;
  const to = me.language || code || lang;
  if (to === lang) { meChanged(); update(); return; }
  try {
    localStorage.setItem("framy.language", to);
    sessionStorage.setItem("framy.prefs", "1");
    sessionStorage.setItem("framy.draft", $("#prompt").value);
  } catch {}
  await keepDraft();
  location.reload();
}

/* The account. */
// DELETE /api/me: refused while a job is queued or running (409 jobs_active).
async function deleteAccount() {
  if (ACC === "busy") return;
  if (ACC !== "fail" && !(await ask({ title: t("prefs.delete_q"), text: t("prefs.delete_text"), yes: t("prefs.delete") }))) return;
  update(() => { ACC = "busy"; });
  try { await api("/api/me", { method: "DELETE", body: { confirm: true } }); }
  catch (e) {
    if (gone(e)) { ACC = null; return lost(e); }
    if (e.code === "jobs_active") { update(() => { ACC = null; }); await activeJobs(); return; }
    // Files that did not go, or an answer that never came: the account is
    // there, and the next press goes on from what is left.
    update(() => { ACC = e.code === "storage_unavailable" || e.code === "network" || e.status >= 500 ? "fail" : null; });
    if (!ACC) toast(t("prefs.not_deleted"));
    return;
  }
  ACC = null;
  for (const p of Object.keys(KS)) { clearInterval(KS[p].tick); delete KS[p]; }
  closeSheets(true);
  forget();
  toast(t("prefs.deleted"), { ms: 6000 });
}
// What still runs: the waiting jobs can be cancelled; the started ones finish,
// an image in minutes and a video in up to the run's hour. Without the list
// both are said.
async function activeJobs() {
  let jobs = null;
  try { jobs = (await api("/api/jobs?limit=100")).jobs || []; } catch {}
  const queued = (jobs || []).filter((j) => j.status === "queued"), running = (jobs || []).filter((j) => j.status === "running");
  const kinds = new Set(running.length ? running.map((j) => j.kind) : ["image", "video"]);
  const started = [kinds.has("image") ? t("prefs.wait_image") : "", kinds.has("video") ? t("prefs.wait_video") : ""];
  const says = (...lines) => [...lines, t("prefs.wait_then")].filter(Boolean).join(" ");
  if (!queued.length) {
    await ask({ title: t("prefs.wait_q"), text: says(...started), yes: t("prefs.got_it"), one: true });
    return;
  }
  const text = says(t("prefs.wait_queued"), ...(running.length ? started : []));
  if (!(await ask({ title: t("prefs.wait_q"), text, yes: t("prefs.cancel_waiting"), no: t("prefs.wait") }))) return;
  await Promise.all(queued.map((j) => api(`/api/jobs/${j.id}/cancel`, { method: "POST" }).catch(() => null)));
  // Nothing else running: the deletion the person agreed to goes on.
  if (!running.length) { update(() => { ACC = "fail"; }); return deleteAccount(); }
  await ask({ title: t("prefs.wait_q"), text: says(...started), yes: t("prefs.got_it"), one: true });
}
// The session ended under the sheet, or in the Mini App its launch did (launchGone).
const gone = (e) => e.code === "sign_in" || !!launchGone(e);
function lost(e) {
  closeSheets(true);
  forget(true);
  toast(S.mini ? reopenText() : t(launchGone(e) || "err.sign_in"), { ms: 6000 });
}

// Whose account this is, by the name and picture of the Telegram sign-in:
// a key saved here goes to this account. The site signs out in its row of
// the sessions below, or everywhere here; the Mini App is signed in by
// Telegram for as long as it is open.
function whoRow() {
  const me = S.me, name = (me.name || "").trim();
  const av = me.photo_url ? h("img", { class: "av", src: me.photo_url, alt: "", referrerpolicy: "no-referrer" }) : h("span", { class: "av", "aria-hidden": "true" }, (name || "?").slice(0, 1).toUpperCase());
  if (S.mini) return sheetRow("out", av, name || t("prefs.signed_tg"), name ? t("prefs.signed_tg") : "");
  return sheetRow("out", av, name || t(account() ? "prefs.asterfield" : "prefs.signed_tg"), t("prefs.signed_sub"),
    h("button", { type: "button", onclick: async () => { await signOutAll(); if (!S.signed) closeSheets(); } }, t("auth.signout_all")));
}

/* Devices and agents: every session of the person on this stack (GET /api/sessions), the browsers, the
   Mini App and the agents, each with a button to end it (DELETE /api/sessions/<id>). The one the page
   runs on is tagged and signs out instead; it stands first, and is drawn before the list arrives, so
   the way out never waits for a request. The label and the client of an agent are what the device
   wrote of itself: shown as text, as the server kept them. */
const SESS = { list: null, failed: false, busy: new Set() };
const KIND = { site: ["browser", "prefs.dev_site"], miniapp: ["phone", "prefs.dev_miniapp"], cli: ["terminal", "prefs.dev_cli"] };
async function loadSessions() {
  try { SESS.list = (await api("/api/sessions")).sessions || []; SESS.failed = false; }
  catch (e) { if (gone(e)) return lost(e); SESS.failed = true; }
  if (prefsOpen()) update();
}
async function endSession(s) {
  if (SESS.busy.has(s.id)) return;
  update(() => { SESS.busy.add(s.id); });
  try { await api("/api/sessions/" + s.id, { method: "DELETE" }); }
  catch (e) {
    if (gone(e)) { SESS.busy.delete(s.id); return lost(e); }
    // Gone already, from another tab or by itself, is what the person wanted.
    if (e.status !== 404) {
      update(() => { SESS.busy.delete(s.id); });
      // Busy is the word for a limit or a server that is down; any other refusal gives its code.
      toast(e.code === "network" ? t("err.network") : e.status === 429 || e.status === 503 ? t("err.busy") : t("err.generic", { code: e.code }));
      return;
    }
  }
  update(() => { SESS.busy.delete(s.id); SESS.list = (SESS.list || []).filter((x) => x.id !== s.id); });
}
function sessionRow(s) {
  const [icon, key] = KIND[s.kind] || KIND.site, kind = t(key), label = String(s.label || "").trim(), client = String(s.client || "").trim(), title = label || client || kind;
  const first = [title === kind ? "" : kind, label ? client : ""].filter(Boolean).join(" · ");
  const made = s.created_at ? t("prefs.dev_created", { when: fmtDay(Date.parse(s.created_at), new Date(s.created_at).getFullYear() !== new Date().getFullYear()) }) : "";
  const used = s.last_used_at ? t("prefs.dev_used", { when: fmtAt(Date.parse(s.last_used_at)) }) : "";
  const times = [made, used].filter(Boolean).join(" · ");
  const btn = s.current ? (S.mini ? null : h("button", { type: "button", onclick: async () => { await signOut(); if (!S.signed) closeSheets(); } }, t("auth.signout")))
    : h("button", { type: "button", disabled: SESS.busy.has(s.id), "aria-label": t("prefs.dev_end_of", { name: title }), onclick: () => endSession(s) }, t("prefs.dev_end"));
  return sheetRow("sess-" + (s.id || "here"), ic(icon), [h("bdi", { dir: "auto" }, title), s.current ? h("span", { class: "here" }, t("prefs.dev_here")) : null],
    [h("bdi", { dir: "auto" }, first), times ? h("small", { class: "spent" }, times) : null], btn);
}
function sessionRows() {
  const all = SESS.list || [], cur = all.find((s) => s.current);
  const rows = [cur || { id: "", kind: S.mini ? "miniapp" : "site", current: true }, ...all.filter((s) => s !== cur)].map(sessionRow);
  if (SESS.failed) rows.push(sheetRow("sess-fail", ic("warn"), t("prefs.dev_failed"), "", h("button", { type: "button", onclick: loadSessions }, t("act.retry"))));
  return rows;
}

// The sheet is drawn anew on every change: the control the keyboard was on,
// and a form being typed in, keep the focus.
export function renderPrefs() { keepFocus(drawPrefs); }
function drawPrefs() {
  const body = $("#prefsBody");
  if (!body || !S.me) return;
  const typing = document.activeElement?.closest?.("#prefsBody .kform")?.dataset.k;
  const st = S.me.storage;
  // Automatic until the person picks one in framy, whatever the other bots of the family hold.
  const lang0 = S.me.language_chosen ? S.me.language || lang : "";
  const accSub = ACC === "busy" ? t("prefs.deleting") : ACC === "fail" ? warn(t("prefs.delete_failed")) : t("prefs.delete_sub");
  const defs = [defRow("image"), defRow("video")].filter(Boolean);
  const own = PROVIDERS.filter((p) => connection(p)), rest = PROVIDERS.filter((p) => !connection(p));
  const month = own.map((p) => connection(p).spent_30d).filter((x) => x?.usd > 0);
  const group = (k, text, ...more) => h("div", { class: "group", "data-k": k }, h("h4", {}, text), more);
  const cur = S.me.currency_chosen ? S.me.currency : "";
  body.replaceChildren(
    h("div", { class: "ptop" }, whoRow(), st ? sheetRow("store", ic("stack"), t("prefs.stored", { n: fmtNum(st.files) }), t("prefs.stored_sub", { size: size(st.bytes) })) : null),
    h("div", { class: "pcols" },
      h("div", { class: "pcol" },
        group("g-keys", t("prefs.keys"), month.length ? h("span", { class: "gsum" }, t("prefs.keys_sum"), h("b", {}, sumOf(month.map((x) => ({ ...x, kind: "exact" }))).label)) : null),
        own.map(keyRows),
        own.length && rest.length ? group("g-more", t("prefs.keys_more")) : null,
        rest.length ? h("div", { class: "kadds" }, rest.map(keyRows)) : null,
        h("p", { class: "note", "data-k": "n-keys" }, t("prefs.keys_note"))),
      h("div", { class: "pcol" },
        defs.length ? [group("g-def", t("prefs.models")), defs, h("p", { class: "note", "data-k": "n-def" }, t("prefs.models_note"))] : null,
        group("g-gen", t("prefs.general")),
        deliverRow(),
        sheetRow("lang", ic("globe"), t("prefs.lang_row"), t("prefs.lang_sub"), listOf(t("prefs.lang_row"), [["", t("prefs.lang_auto")], ...LANGS.map(([c, n]) => [c, n, c])], lang0, setLanguage, { off: S.busy })),
        sheetRow("cur", ic("coin"), t("prefs.currency"), "",
          listOf(t("prefs.currency"), [["", t("val.auto") + (S.me.currency_auto ? " · " + S.me.currency_auto : "")], ...CURRENCIES.map((c) => [c, c + " · " + fmtCurrency(c)])], cur, setCurrency)),
        h("p", { class: "note", "data-k": "n-cur" }, t("prefs.currency_note")),
        group("g-dev", t("prefs.devices")),
        sessionRows(),
        group("g-acc", t("prefs.account")),
        // Connecting another Telegram and signing out of every service at once are there.
        account() ? sheetRow("af", ic("user"), t("prefs.asterfield"), t("prefs.asterfield_sub"),
          h("a", { href: account() + "/account", target: "_blank", rel: "noopener", "aria-label": t("prefs.asterfield") }, ic("chev"))) : null,
        // Where Give to your agent stands when the header has no room for its button (fitTop in main.js).
        sheetRow("agent", ic("agent"), t("agent.button"), "",
          h("button", { type: "button", "aria-label": t("agent.button"), "aria-haspopup": "dialog", onclick: () => openAgent(() => openPrefs()) }, ic("chev"))),
        sheetRow("del", ic("trash"), t("prefs.delete"), accSub,
          h("button", { type: "button", class: "danger", disabled: ACC === "busy", onclick: deleteAccount }, ic("trash"),
            h("span", {}, t(ACC === "busy" ? "prefs.deleting_btn" : ACC === "fail" ? "prefs.delete_again" : "prefs.delete_btn")))))),
    siblings());
  if (typing) $(`#prefsBody [data-k="${typing}"] input`)?.focus({ preventScroll: true });
}
