// The library and the viewer. The library is every run of the person's,
// newest first by day, filtered by kind or to the runs that did not work,
// and searched by prompt (GET /api/jobs); the viewer is one run on a sheet,
// at /r/<job id>, with what can be done with it. The page's views and their addresses live here
// too: / is the composer, /library the library. The Mini App keeps its
// address and walks back with Telegram's back button instead.
import { $, $$, h, ic, isWide, isPhone, keepFocus, markOf, findMark } from "./dom.js";
import { anim, morph, opt, placeSegs, leadSeg, motion, EASE, OUT, DUR, LOOP } from "kit:motion.js";
import { t, lang, fmtNum, fmtSecs, fmtRel, fmtDay, fmtWhen } from "./i18n.js";
import { api, isFinal, outsOf } from "./api.js";
import { C, vname, famLogo, lg, show, SHOWN, VOICES, label, ratioNum, ratioOfSize } from "./catalog.js";
import { S, reopenText, frt } from "./state.js";
import { failure } from "./errors.js";
import { known, priceEl, priceText, onPrices, sumOf, knownTotal, needTotal } from "./price.js";
import { thumbMedia } from "./clips.js";
import { player, fmtClock } from "./player.js";
import { isGif, gifView, gifButton } from "./gif.js";
import { grounding } from "./ground.js";
import { openSheet, closeSheets, toast, ask, layer, goBack, inHistory, takeEntry } from "./ui.js";
import { view, B, actRow, ticking, renderStage, refit } from "./stage.js";
import { voicePlayer, voiceWait, voiceFlat, voiceTrack, TRACK, voiceEl, resultBtn, stopSamples } from "./voice.js";
import { showLink } from "./link.js";
import { runOfJob, runOfBatch, frameRun, again, removeJob, signIn, closeMini, shownOf, onLeave, copyPrompt, refreshMe } from "./run.js";
import { account, signinMark, signinText } from "./account.js";

/* Views and addresses. */

const RUN = /^\/r\/([1-9]\d{0,17})$/;
// A change waits for a back of the page's own that is on its way (ui.js), and
// a new address pushed while a sheet or the whole screen has the entry takes
// that entry's place.
function setPath(path, how, state = null) {
  if (S.mini || how === "none") return;
  inHistory(() => {
    if (!(how === "push" && location.pathname === path)) history[how === "push" && !takeEntry() ? "pushState" : "replaceState"](state, "", path);
    nameTab();
  });
}
// The browser's tab says the view, so several open tabs, and the entries of
// the history, tell the library and a run from the composer.
function nameTab() {
  if (S.mini) return;
  const p = location.pathname, name = RUN.test(p) ? (V.j ? t("kind." + V.j.kind) : "") : p === "/library" ? t("tab.library") : p === "/link" ? t("link.title") : "";
  document.title = name ? name + " · framy" : "framy";
}

// go shows one view: "create", "library" or "link" (the page where a device is confirmed, which the
// address /link?c=<code> opens and nothing in the page leads to). how is what it does to the
// address: push it, replace it, or leave it (a load, the back button).
export function go(v, how = "push") {
  if (S.view !== v) {
    stopSamples();
    S.view = v;
    $("#app").dataset.view = v;
    $("#create").hidden = v !== "create";
    $("#library").hidden = v !== "library";
    $("#link").hidden = v !== "link";
    if (v === "library") showLibrary();
    else if (v === "link") showLink();
    else { placeSegs($("#create")); renderStage(); refit(); }
    if (how !== "none") {
      scrollTo(0, 0);
      anim($("#" + v), [{ opacity: 0, transform: "translateY(8px)" }, { opacity: 1, transform: "none" }], { duration: DUR.s });
    }
    window.dispatchEvent(new Event("framy:view"));
    polling();
  }
  if (v !== "link") setPath(v === "library" ? "/library" : "/", how);
}

// route shows what the address names, at load and on back and forward.
export function route() {
  const p = location.pathname, m = RUN.exec(p);
  closeFull(true);
  if (m) {
    go("library", "none");
    if (V.id !== +m[1]) openRun(+m[1], !!history.state?.lib);
    return;
  }
  if (viewerOpen()) { V.quiet = true; V.pushed = false; closeSheets(); }
  go(p === "/library" ? "library" : p === "/link" && !S.mini ? "link" : "create", "none");
  nameTab();
}
addEventListener("popstate", () => { if (!S.mini) route(); });

// The tabs in the header, for whoever is signed in.
export function tabs() {
  if (!S.signed) return null;
  const tab = (v, icon, label, href) => h("a", { class: "tab", href, "data-v": v, "aria-current": S.view === v ? "page" : null,
    onclick: (e) => { if (!S.mini && (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey)) return; e.preventDefault(); leadSeg("view"); go(v); } },
  ic(icon), h("span", { class: "t" }, label));
  return h("nav", { class: "tabs", "data-seg": "view", "aria-label": t("tab.label") },
    tab("create", "spark", t("tab.create"), "/"), tab("library", "grid", t("tab.library"), "/library"));
}

// A run of the library that goes back to the composer (Again, Edit, Continue)
// takes the page there first.
onLeave(() => { closeFull(true); if (viewerOpen()) { V.quiet = true; closeSheets(true); } go("create"); });

/* The library. */

const PAGE = 30;
// busy is "page" while the first page loads, "more" while the next one does.
const L = { kind: "all", q: "", failed: false, clearing: false, jobs: [], next: 0, busy: "", loaded: false, err: "", more: "", gen: 0, at: 0, any: false, dirty: false };
const TILES = new Map();
let Q = null, reading = null;

export function mountLibrary() {
  return h("main", { class: "library", id: "library", hidden: true, "aria-label": t("tab.library") },
    h("div", { class: "libhead" }, h("h1", {}, t("tab.library"))),
    h("div", { class: "libitems" }));
}

// A run that ended with no result: it failed, was cancelled or ran out of time.
const bad = (j) => j.status === "failed" || j.status === "cancelled" || j.status === "expired";
const matches = (j) => (L.kind === "all" || j.kind === L.kind) && (!L.failed || bad(j)) && (!L.q || (j.prompt || "").toLocaleLowerCase().includes(L.q.toLocaleLowerCase()));
const shown = () => L.jobs.filter(matches);
const libOn = () => S.view === "library";

function params(more) {
  const p = new URLSearchParams({ limit: String(PAGE) });
  if (L.kind !== "all") p.set("kind", L.kind);
  if (L.q) p.set("q", L.q);
  if (L.failed) p.set("failed", "1");
  if (more) p.set("before", String(L.next));
  return p;
}
const stamp = (js) => { const now = Date.now(); for (const j of js) j._at = now; return js; };

// The first page for what the library shows now, or with more the next one.
async function load(more = false) {
  if (!S.signed || (more && (L.busy || !L.next))) return;
  const gen = more ? L.gen : ++L.gen;
  reading?.abort();
  const request = reading = new AbortController();
  L.busy = more ? "more" : "page"; L.more = "";
  if (more) footer();
  try {
    const r = await api("/api/jobs?" + params(more), { signal: request.signal });
    if (gen !== L.gen) return;
    const got = stamp(r?.jobs || []);
    L.busy = "";
    swap(() => {
      L.jobs = more ? L.jobs.concat(got.filter((j) => !L.jobs.some((x) => x.id === j.id))) : got;
      L.next = r?.next || 0; L.loaded = true; L.err = "";
      if (!more) L.at = Date.now();
      if (got.length) L.any = true;
    }, !more);
  } catch (e) {
    if (gen !== L.gen) return;
    L.busy = "";
    if (e.status === 401) { refreshMe(); return; }
    if (more) { L.more = e.code; footer(); } else swap(() => { L.err = e.code; L.loaded = true; }, true);
  } finally {
    if (reading === request) reading = null;
  }
}
// Back in the library: the newest page is read again, so runs made in the bot
// or in another tab show up, and the older pages already read stay.
async function refresh() {
  if (!L.loaded || L.err || L.busy) return load();
  const gen = L.gen;
  try {
    const r = await api("/api/jobs?" + params(false));
    if (gen !== L.gen || L.busy) return;
    const got = stamp(r?.jobs || []), low = r?.next ? got.at(-1).id : 0, older = L.jobs.filter((j) => j.id < low);
    swap(() => { L.jobs = got.concat(older); L.next = older.length ? L.next : r?.next || 0; L.at = Date.now(); if (got.length) L.any = true; });
  } catch (e) { if (e.status === 401) refreshMe(); }
}

const LIBMORPH = { dur: DUR.m,
  enter: (el, i, wait) => anim(el, [{ opacity: 0, transform: "translateY(10px)" }, { opacity: 1, transform: "none" }], { duration: DUR.m, delay: wait + Math.min(i, 6) * 14, fill: "backwards" }),
  leave: (g) => {
    // A loading word still waiting to show stays as it is while it goes, never showing on the way out.
    for (const w of g.querySelectorAll(".libmore > .w")) w.getAnimations().forEach((a) => a.pause());
    return anim(g, [{ opacity: 1 }, { opacity: 0 }], { duration: DUR.xs, easing: OUT, fill: "forwards" });
  } };
// A change of the list: shown at once where the library is in view, else when it is next.
function swap(fn, page = false) {
  const box = $("#library .libitems");
  if (!libOn() || $("#library").hidden) { fn(); L.dirty = true; }
  else if (page) {
    // A different filter is a single list change. Flying each day and tile
    // to its new slot makes unrelated covers pass through one another.
    fn();
    renderLibrary();
    anim(box, [{ opacity: .58, transform: "translateY(5px)" }, { opacity: 1, transform: "none" }]);
  } else if (box.inert) fn();
  else morph(box, () => { fn(); renderLibrary(); }, LIBMORPH);
  if (viewerOpen()) nav();
  polling();
}

function showLibrary() {
  renderLibrary();
  if (!S.signed) return;
  if (!L.loaded || L.err) load();
  else if (Date.now() - L.at > 15000) refresh();
}

export function libMe() {
  if (!S.signed) {
    L.gen++;
    reading?.abort();
    Object.assign(L, { jobs: [], next: 0, busy: "", loaded: false, err: "", more: "", at: 0, any: false, failed: false });
    TILES.clear();
    if (viewerOpen()) { V.quiet = true; closeSheets(true); setPath("/library", "replace"); }
  }
  if (libOn()) { renderLibrary(); if (S.signed && !L.loaded && !L.busy) load(); }
  polling();
}

// Keep the buttons and their moving indicator mounted across responses,
// polling and pagination. The search field also keeps its selection.
function drawHead() {
  const head = $("#library .libhead");
  const tools = S.signed && L.loaded && (L.any || L.kind !== "all" || !!L.q || L.failed);
  if (!tools) {
    if (head.childElementCount > 1) head.replaceChildren(head.firstChild);
    return;
  }
  if (head.childElementCount === 1) head.append(kinds(), h("div", { class: "lfind" }, searchBox(), failedBtn()));
  const group = $("[data-seg=lib]", head);
  if (group.dataset.kind !== L.kind) {
    group.dataset.kind = L.kind;
    for (const button of $$(":scope > button", group)) {
      const on = button.dataset.v === L.kind;
      button.setAttribute("aria-checked", String(on));
      button.tabIndex = on ? 0 : -1;
    }
    placeSegs(head);
  }
  $(".lfail", head).setAttribute("aria-pressed", String(L.failed));
}

function renderLibrary() { keepFocus(drawLibrary); }
function drawLibrary() {
  const box = $("#library .libitems");
  if (!box) return;
  L.dirty = false;
  drawHead();
  box.getAnimations().forEach((a) => a.cancel());
  box.inert = false;
  box.removeAttribute("aria-busy");
  const list = shown();
  let body;
  // framy has not said yet who is here: no sign-in for someone who may be signed in.
  if (!S.signed) body = [S.unsure ? loading() : signedOut()];
  else if (!L.loaded || (!list.length && L.busy === "page")) body = [loading()];
  else if (L.err && !list.length) body = [slim(t("lib.failed"), "again", t("act.retry"), () => { swap(() => { L.err = ""; L.loaded = false; }); load(); })];
  else if (!list.length) body = [empty()];
  else body = [...days(entries(list)).map(dayEl), foot(list)];
  pruneTiles();
  const bulk = S.signed && L.failed && list.length ? h("div", { class: "lbulk", "data-k": "lbulk" }, clearBtn()) : null;
  box.replaceChildren(...[bulk, ...body].filter(Boolean));
  watchFoot();
}

// A tile is kept so its picture never loads twice while its run stays in the list. One whose run is
// not in the list any more (another search, another kind, a page replaced) is not coming back as it
// was, and holds its picture in memory: it goes.
function pruneTiles() {
  const live = new Set();
  for (const j of L.jobs) { live.add(j.id); if (j.batch) live.add("b:" + j.batch); }
  for (const k of TILES.keys()) if (!live.has(k)) TILES.delete(k);
}
function kinds() {
  return h("div", { class: "seg", role: "radiogroup", "aria-label": t("lib.show"), "data-seg": "lib", "data-ease": EASE },
    [["all", "grid", t("lib.all")], ["image", "image", t("lib.images")], ["video", "video", t("lib.videos")], ["speech", "speech", t("lib.voices")]].map(([k, i, label]) =>
      opt({ key: "lib", v: k, get on() { return L.kind === k; }, pick: () => setKind(k) }, h("span", { class: "row" }, ic(i), label))));
}
// Leave the previous page in place until the requested one is ready.
// A slow or superseded request must never flash an empty grid.
function filterLibrary() {
  L.next = 0;
  io.disconnect();
  drawHead();
  const box = $("#library .libitems");
  if (!box.inert) {
    box.inert = true;
    box.setAttribute("aria-busy", "true");
    anim(box, [{ opacity: 1 }, { opacity: .58 }], { duration: DUR.xs, fill: "forwards" });
  }
  load();
}
function setKind(k) {
  if (L.kind === k) return;
  L.kind = k;
  filterLibrary();
}
// Only the runs that did not work: to see what went wrong, to take them again, or to clear them.
function failedBtn() {
  return h("button", { type: "button", class: "lfail", "aria-pressed": String(L.failed), onclick: () => setFailed(!L.failed) }, ic("warn"), h("span", {}, t("lib.only_failed")));
}
function setFailed(on) {
  if (L.failed === on || L.clearing) return;
  L.failed = on;
  filterLibrary();
}
// Delete all: every run of the list, after the pages not read yet are, so the
// question says how many go. Each is deleted as one run is, one after another,
// and the list follows once it is over.
let BK = null;
function clearBtn() {
  if (!BK) BK = h("button", { type: "button", class: "x", onclick: clearFailed }, ic("trash"), h("span", {}));
  BK.disabled = L.clearing;
  BK.lastChild.textContent = t("lib.delete_all");
  return BK;
}
const deleteError = (e) => (e.code === "job_active" ? t("view.del_active") : e.code === "network" ? t("err.network") : e.code === "storage_unavailable" ? t("view.del_storage") : t("view.del_failed"));
async function clearFailed() {
  if (L.clearing || !L.failed) return;
  L.clearing = true; clearBtn();
  const ids = new Set();
  let error = null;
  try {
    // A page the observer is reading is waited for; one that failed ends the wait.
    for (let tries = 0; L.next && tries < 400; tries++) {
      if (L.busy) await new Promise((r) => setTimeout(r, 100));
      else { await load(true); if (L.more) break; }
    }
    const list = shown().filter(bad);
    if (L.more || L.next) { toast(t("lib.more_failed")); return; }
    if (!list.length || !(await ask({ title: t("lib.delete_q"), text: t("lib.delete_text", { n: fmtNum(list.length) }), yes: t("view.delete") }))) return;
    for (const j of list) {
      try { await removeJob(j.id); ids.add(j.id); TILES.delete(j.id); }
      catch (e) { error = e; break; }
    }
  } finally {
    L.clearing = false;
    if (ids.size) {
      const open = ids.has(V.id) && viewerOpen();
      swap(() => { L.jobs = L.jobs.filter((x) => !ids.has(x.id)); });
      if (open) { closeFull(true); closeSheets(); }
    } else clearBtn();
  }
  if (error) { if (error.status === 401) refreshMe(); else toast(deleteError(error)); }
  else if (ids.size) toast(t("lib.deleted_n", { n: fmtNum(ids.size) }));
}
// The search field is one element kept across renders, so typing never loses it.
function searchBox() {
  if (Q) return Q.box;
  const input = h("input", { type: "search", class: "lq", placeholder: t("lib.search"), "aria-label": t("lib.search"), autocomplete: "off", spellcheck: "false", maxlength: "200", enterkeyhint: "search" });
  const clr = h("button", { type: "button", class: "clr", "aria-label": t("lib.clear"), title: t("lib.clear"), tabindex: "-1", onclick: () => { input.value = ""; find(""); input.focus(); } }, ic("close"));
  const box = h("label", { class: "lsearch" }, ic("search"), input, clr);
  let tm = 0;
  input.addEventListener("input", () => { box.classList.toggle("has", !!input.value); clearTimeout(tm); tm = setTimeout(() => find(input.value), 250); });
  input.addEventListener("keydown", (e) => {
    if (e.key === "Enter") { clearTimeout(tm); find(input.value); }
    else if (e.key === "Escape" && input.value) { e.preventDefault(); clearTimeout(tm); input.value = ""; find(""); }
  });
  Q = { box, input };
  return box;
}
function find(v) {
  Q?.box.classList.toggle("has", !!v);
  const q = v.trim();
  if (q === L.q) return;
  L.q = q;
  filterLibrary();
}

// Days: today and yesterday by name, the others by date, with the year when it is another.
const dayStart = (x) => new Date(x.getFullYear(), x.getMonth(), x.getDate()).getTime();
function dayName(d) {
  const now = new Date(), ago = Math.max(0, Math.round((dayStart(now) - dayStart(d)) / 864e5));
  if (ago < 2) {
    const s = fmtRel(-ago, "day");
    return s.charAt(0).toLocaleUpperCase(lang) + s.slice(1);
  }
  return fmtDay(d.getTime(), d.getFullYear() !== now.getFullYear());
}
// The runs of the list: a press of several frames is one run, its jobs in the
// order of their frames (the server never cuts a press across pages).
function entries(list) {
  const out = [], at = new Map();
  for (const j of list) {
    const g = j.batch && at.get(j.batch);
    if (g) { g.jobs.push(j); continue; }
    const e = { jobs: [j], batch: j.batch || "" };
    if (e.batch) at.set(e.batch, e);
    out.push(e);
  }
  const lo = (j) => Math.min(...(j.frames || [0]));
  for (const e of out) e.jobs.sort((a, b) => lo(a) - lo(b));
  return out;
}
function days(list) {
  const out = [];
  for (const e of list) {
    const d = new Date(e.jobs[0].created_at), k = d.toDateString(), g = out.at(-1);
    if (g && g.k === k) g.runs.push(e); else out.push({ k, d, runs: [e] });
  }
  return out;
}
// A voice has nothing to look at: the voices of a day are lines under one another (owner, 14 December 2026), the
// pictures and videos a grid, and the block with the newest run stands first.
const isLine = (e) => e.jobs[0].kind === "speech" && !e.jobs.some((j) => outsOf(j).some((r) => r.content_type?.startsWith("video/")));
function dayEl(g) {
  const pics = g.runs.filter((e) => !isLine(e)), says = g.runs.filter(isLine);
  const blocks = [pics.length ? h("div", { class: "libgrid" }, pics.map((e) => (e.batch ? pressTile(e.jobs) : tile(e.jobs[0])))) : null,
    says.length ? h("div", { class: "liblines" }, says.map((e) => voiceLine(e.jobs))) : null];
  if (isLine(g.runs[0])) blocks.reverse();
  return h("section", { class: "lday" }, h("h2", { "data-k": "ld-" + g.k }, dayName(g.d)), blocks);
}

const nameOf = (id) => String(id || "").split("/").pop();
// The picture that stands for a result: its thumbnail, or the result itself when that is a picture. A sound or a video is never one.
const picOf = (r) => (r ? r.thumb?.url || (r.content_type?.startsWith("image/") ? r.url || "" : "") : "");
const coverOf = (j) => picOf(outsOf(j)[0]);
const sigOf = (j) => [j.status, outsOf(j).length, coverOf(j), outsOf(j)[0]?.url ? 1 : 0, j.cost?.label || "", j.error?.class || "", j.retry_at || "", j.prompt].join("|");
// Where a run stands, or its price once it is done. A past run of the free
// allowance framy had until 10 December 2026 (j.free) cost the person
// nothing, and what it cost framy is not theirs: it says no price.
function said(j) {
  switch (j.status) {
    case "done": return j.free ? "" : j.cost?.label || (j.estimate && j.estimate.kind !== "unknown" ? priceText(j.estimate) : "");
    case "queued": return t(j.retry_at ? "stage.retry" : "stage.queued");
    case "running": return t("stage.running");
    case "cancelled": return t("stage.cancelled");
    default: return failure(j).label;
  }
}
// What the line under a tile says after the model. A run still going, or one
// that gave nothing, says where it stands on its cover, so the line does not
// say it again and the model keeps its room; it says only what the provider
// billed for such a run, if anything.
const lineOf = (cv, j) => (cv.classList.contains("none") ? (j.cost?.usd > 0 ? j.cost.label : "") : said(j));
// A tile keeps its element while the run is the same, so its picture never
// loads twice; one that left the list (morph takes its key) is made anew.
function tile(j) {
  const sig = sigOf(j), old = TILES.get(j.id);
  if (old && old._sig === sig && old.dataset.k && !old.inert) return old;
  const m = C.byId[j.model], f = m && C.famOf[m.id], cv = cover(j);
  const a = h("a", { class: "li", href: "/r/" + j.id, "data-k": "li-" + j.id,
    onclick: (e) => { if (!S.mini && (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey)) return; e.preventDefault(); openView(L.jobs.find((x) => x.id === j.id) || j, true); } },
  cv, h("p", { class: "p" }, j.prompt || t("kind." + j.kind)),
  h("span", { class: "m" }, f ? lg(famLogo(f), f.maker, "s") : null,
    h("span", {}, [m ? vname(m) : nameOf(j.model), lineOf(cv, j), j.surface === "guest" ? t("lib.guest") : ""].filter(Boolean).join(" · "))));
  a._sig = sig;
  TILES.set(j.id, a);
  return a;
}
function cover(j) {
  const res = outsOf(j)[0], movie = !!res?.content_type?.startsWith("video/"), vid = j.kind === "video" || movie;
  if (j.status === "done" && res) {
    const src = coverOf(j), kids = [];
    if (src) {
      const im = h("img", { src, alt: "", loading: "lazy", decoding: "async" });
      // A link read more than an hour ago no longer opens: the run is read again for new ones.
      im.addEventListener("error", () => relink(j.id), { once: true });
      if (!im.complete) im.addEventListener("load", () => anim(im, [{ opacity: 0 }, { opacity: 1 }], { duration: DUR.s }), { once: true });
      kids.push(im);
    } else kids.push(h("span", { class: "c" }, ic(vid ? "film" : "image"), res.url ? null : h("small", {}, t("lib.gone"))));
    if (vid && res.seconds) kids.push(h("span", { class: "badge" }, ic("play"), fmtSecs(res.seconds)));
    // A GIF's tile is its first frame, and says it moves.
    else if (isGif(res)) kids.push(h("span", { class: "badge" }, ic("loop"), "GIF"));
    if (outsOf(j).length > 1) kids.push(h("span", { class: "badge n" }, "×" + fmtNum(outsOf(j).length)));
    return h("span", { class: "cover" }, kids);
  }
  const wait = j.status === "queued" || j.status === "running", stop = j.status === "cancelled";
  return h("span", { class: "cover none" + (wait ? " wait" : " fail") }, h("i"), h("i"), h("i"), h("i"),
    h("span", { class: "c" }, ic(wait ? "clock" : stop ? "stop" : "warn"), h("b", {}, said(j))));
}
// A voice, or a press of several: Play, its words, who reads them, the model and the price, and how long it is.
function voiceLine(js) {
  const first = js[0], key = first.batch ? "b:" + first.batch : first.id, sig = "v" + js.map(sigOf).join("#"), old = TILES.get(key);
  if (old && old._sig === sig && old.dataset.k && !old.inert) return old;
  const done = js.find((j) => j.status === "done" && outsOf(j)[0]), going = js.find((j) => !isFinal(j.status)), now = () => L.jobs.find((x) => x.id === (done || first).id) || done || first;
  const ids = [...new Set(js.map((j) => j.model))], m = C.byId[ids[0]], f = m && C.famOf[m.id], bar = h("i", { class: "vbar" });
  const v = (done || first).settings?.voice, n = js.reduce((a, j) => a + (j.status === "done" ? outsOf(j).length : 0), 0), res = done && outsOf(done)[0];
  // Its link is read again once it may have run out.
  const link = async () => {
    let j = now();
    if (Date.now() - (j._at || 0) > 50 * 60e3) try { j = await api(`/api/jobs/${j.id}`); took(j, true); } catch {}
    return outsOf(j)[0]?.url;
  };
  const cv = going ? h("span", { class: "cover voice wait" }, voiceWait(first.id, 5))
    : res?.url ? h("span", { class: "cover voice" }, resultBtn(first.prompt || t("kind.speech"), link, bar)) : h("span", { class: "cover voice" }, ic(res ? "speech" : first.status === "cancelled" ? "stop" : "warn"));
  const says = going || !done ? said(going || first) : "", price = js.length > 1 ? pressSaid(js) : said(first), gone = res && !res.url;
  const a = h("div", { class: "li line", "data-k": "li-" + first.id,
    onclick: (e) => { if (!S.mini && (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey)) return; e.preventDefault(); openView(L.jobs.find((x) => x.id === first.id) || first, true); } },
  h("a", { class: "lhit", href: "/r/" + first.id, "aria-label": first.prompt || t("kind.speech") }),
  cv, h("div", { class: "lt" }, h("p", { class: "p", "aria-hidden": "true" }, first.prompt || t("kind.speech")),
    h("span", { class: "m" }, f ? lg(famLogo(f), f.maker, "s") : null,
      h("span", {}, says ? h("b", {}, says) : v != null && js.length === 1 ? voiceEl(m, v) : null, says || (v != null && js.length === 1) ? " · " : "",
        [(m ? vname(m) : nameOf(ids[0])) + (ids.length > 1 ? " +" + fmtNum(ids.length - 1) : ""), says ? "" : price, gone ? t("lib.gone") : "", first.surface === "guest" ? t("lib.guest") : ""].filter(Boolean).join(" · ")))),
  n > 1 ? h("span", { class: "lx" }, "×" + fmtNum(n)) : null, res?.seconds ? h("span", { class: "ltime" }, fmtClock(res.seconds)) : null, bar);
  a._sig = sig;
  TILES.set(key, a);
  return a;
}
// A press of several frames: its results together in one cover, its models
// (the first by name), and what it cost or where it stands.
function pressTile(js) {
  const first = js[0], key = "b:" + first.batch, sig = js.map(sigOf).join("#"), old = TILES.get(key);
  if (old && old._sig === sig && old.dataset.k && !old.inert) return old;
  const ids = [...new Set(js.map((j) => j.model))], m = C.byId[ids[0]], f = m && C.famOf[m.id];
  const name = (m ? vname(m) : nameOf(ids[0])) + (ids.length > 1 ? " +" + fmtNum(ids.length - 1) : ""), cv = pressCover(js);
  // With no picture yet, the cover says where the press stands, and the line only what was billed.
  const billed = js.map((j) => j.cost).filter((c) => c?.usd > 0), line = !cv.classList.contains("none") ? pressSaid(js)
    : billed.length ? sumOf(billed.map((c) => ({ ...c, kind: "exact" }))).label : "";
  const a = h("a", { class: "li", href: "/r/" + first.id, "data-k": "li-" + first.id,
    onclick: (e) => { if (!S.mini && (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey)) return; e.preventDefault(); openView(L.jobs.find((x) => x.id === first.id) || first, true); } },
  cv, h("p", { class: "p" }, first.prompt || t("kind." + first.kind)),
  h("span", { class: "m" }, f ? lg(famLogo(f), f.maker, "s") : null,
    h("span", {}, [name, line, first.surface === "guest" ? t("lib.guest") : ""].filter(Boolean).join(" · "))));
  a._sig = sig;
  TILES.set(key, a);
  return a;
}
// The results in the order of their frames, four of them in the cover.
function pressCover(js) {
  const n = Math.max(...js.flatMap((j) => j.frames || [0])) + 1, pics = [];
  for (let i = 0; i < n; i++) {
    const j = js.find((x) => x.frames?.includes(i)), r = j?.status === "done" ? outsOf(j)[j.frames.indexOf(i)] : null;
    const src = picOf(r);
    if (src) pics.push([j, src]);
  }
  if (!pics.length) return cover(js.find((j) => !isFinal(j.status)) || js.find((j) => j.status === "done") || js[0]);
  const k = Math.min(pics.length, 4), kids = pics.slice(0, 4).map(([j, src]) => {
    const im = h("img", { src, alt: "", loading: "lazy", decoding: "async" });
    im.addEventListener("error", () => relink(j.id), { once: true });
    return im;
  });
  if (pics.length > 1) kids.push(h("span", { class: "badge n" }, "×" + fmtNum(pics.length)));
  return h("span", { class: "cover" + (k > 1 ? " mosaic m" + k : "") }, kids);
}
function pressSaid(js) {
  const going = js.find((j) => !isFinal(j.status));
  if (going) return said(going);
  if (!js.some((j) => j.status === "done")) return said(js[0]);
  const costs = js.filter((j) => !j.free).map((j) => j.cost).filter((c) => c?.label);
  return costs.length ? sumOf(costs.map((c) => ({ ...c, kind: "exact" }))).label : "";
}
// A run is read again for new links when its picture does not load, as one
// read over an hour ago does not. Its new links live 10 minutes at the least,
// so it is read at most once in that time: a picture broken for good is not
// asked for again and again, and one whose links ran out once more, in a tab
// open for hours, is read again.
const relinked = new Map();
async function relink(id) {
  if (Date.now() - (relinked.get(id) || 0) < 10 * 60e3) return;
  relinked.set(id, Date.now());
  try { took(await api(`/api/jobs/${id}`), true); } catch (e) { if (e.status === 404) gone(id); }
}

const frame = () => h("div", { class: "lframe", "aria-hidden": "true" }, h("i"), h("i"), h("i"), h("i"));
const slim = (text, icon, label, fn) => h("div", { class: "lempty slim", "data-k": "lempty" },
  h("div", { class: "t" }, h("p", {}, text), h("button", { type: "button", class: "x", onclick: fn }, ic(icon), label)));
// Signed out: the library asks for the sign-in, and the composer stays a press
// away for whoever came by a link and would rather try it first.
function signedOut() {
  // The Mini App whose session ended signs in only by being opened again.
  const gone = S.mini && S.expired;
  return h("div", { class: "lempty", "data-k": "lempty" }, frame(), h("div", { class: "t" }, h("h2", {}, t("lib.signin_title")), h("p", {}, gone ? reopenText() : t(account() ? "lib.signin_account" : "lib.signin_text")),
    gone ? h("button", { type: "button", class: "go", onclick: closeMini }, t("go.close")) : h("div", { class: "two" }, h("button", { type: "button", class: "go", onclick: signIn }, signinMark(), signinText()),
      h("a", { class: "x", href: "/", onclick: (e) => { if (S.mini || !(e.metaKey || e.ctrlKey || e.shiftKey || e.altKey)) { e.preventDefault(); go("create"); } } }, ic("spark"), t("tab.create")))));
}
function empty() {
  if (L.q) return slim(t("lib.none_q", { q: L.q }), "close", t("lib.reset"), () => { if (Q) Q.input.value = ""; find(""); });
  if (L.failed) return slim(t("lib.none_failed"), "grid", t("lib.show_all"), () => setFailed(false));
  if (L.kind !== "all") return slim(t(L.kind === "video" ? "lib.none_videos" : L.kind === "speech" ? "lib.none_voices" : "lib.none_images"), "grid", t("lib.show_all"), () => setKind("all"));
  return h("div", { class: "lempty", "data-k": "lempty" }, frame(), h("div", { class: "t" }, h("h2", {}, t("lib.empty_title")), h("p", {}, t("lib.empty_text")),
    h("button", { type: "button", class: "go", onclick: () => { go("create"); if (!isPhone()) $("#prompt").focus(); } }, ic("spark"), t("go.create"))));
}
function spinner() {
  const s = h("i", { class: "lspin", "aria-hidden": "true" });
  anim(s, [{ transform: "rotate(0deg)" }, { transform: "rotate(360deg)" }], { duration: LOOP, iterations: Infinity, easing: "linear" });
  return s;
}
// The word shows only when the wait is long enough to see: an answer that comes
// sooner goes straight to the tiles, with no word flashing in their place.
function loading() {
  const w = h("span", { class: "w" }, spinner(), t("lib.loading"));
  anim(w, [{ opacity: 0 }, { opacity: 1 }], { duration: DUR.s, delay: DUR.l, fill: "backwards" });
  return h("div", { class: "libmore", "data-k": "lload", role: "status" }, w);
}
// The end of the list: where the next page loads, or a word that there is no more.
// While another kind, filter or search is read, the list already shows what was
// read of it, and its end keeps its room with no word, so nothing jumps.
function foot(list) {
  const el = (...kids) => h("div", { class: "libmore", "data-k": "lmore", role: "status" }, ...kids);
  if (L.busy === "more") return el(spinner(), t("lib.more"));
  if (L.busy) return el();
  if (L.more) return el(t("lib.more_failed"), h("button", { type: "button", class: "x", onclick: () => load(true) }, ic("again"), t("act.retry")));
  if (L.next) return el();
  return list.length > PAGE ? el(t("lib.end")) : null;
}
function footer() {
  const old = $("#library .libmore"), list = shown();
  if (!old || !list.length || !libOn()) return;
  const nx = foot(list);
  if (nx) old.replaceWith(nx); else old.remove();
  watchFoot();
}
const io = new IntersectionObserver((es) => { if (es.some((e) => e.isIntersecting && e.target.isConnected)) load(true); }, { rootMargin: "0px 0px 600px 0px" });
function watchFoot() {
  io.disconnect();
  const f = $("#library .libmore");
  if (f && L.next && !L.busy && libOn()) io.observe(f);
}

/* Fresh states of the runs: from the stage's own run as it goes, and read
   every 5 seconds for the ones still going that the stage does not follow. */

// took puts a new state of a job in the list and the viewer. quiet: a job
// read again, never one to add.
function took(j, quiet = false) {
  if (!j?.id) return;
  j._at ??= Date.now();
  const i = L.jobs.findIndex((x) => x.id === j.id);
  let changed = false;
  if (i >= 0) { changed = sigOf(L.jobs[i]) !== sigOf(j); L.jobs[i] = j; }
  else if (L.loaded && !quiet && (!L.jobs.length || j.id > L.jobs[0].id)) { L.jobs.unshift(j); changed = matches(j); if (j.status) L.any = true; }
  if (V.press && j.batch === V.press.batch) {
    // Any job of the press shown: its picks and the frame shown read it again.
    const was = V.press.jobs.map(sigOf).join("#");
    setRun(V.j.id === j.id ? j : L.jobs.find((x) => x.id === V.id) || V.j, V.f);
    if (was !== V.press.jobs.map(sigOf).join("#")) fill();
  } else if (V.j?.id === j.id) {
    const was = sigOf(V.j);
    V.j = j; V.run.job = j;
    if (was !== sigOf(j)) fill();
  }
  if (changed) swap(() => {});
  else polling();
}
addEventListener("framy:job", (e) => took(e.detail));

let pollT = 0, polling_ = false;
function actives() {
  const own = S.run?.phase === "job" && !isFinal(S.run.job?.status) ? S.run.job.id : 0, out = new Map();
  for (const j of [V.j, ...(libOn() ? shown() : [])]) if (j && !isFinal(j.status) && j.id !== own) out.set(j.id, j);
  return [...out.values()].slice(0, 6);
}
function polling() {
  const on = S.signed && (libOn() || viewerOpen()) && actives().length > 0;
  if (on && !pollT) pollT = setInterval(poll, 5000);
  else if (!on && pollT) { clearInterval(pollT); pollT = 0; }
}
async function poll() {
  if (document.hidden || polling_) return;
  polling_ = true;
  try {
    for (const j of actives()) {
      try { took(await api(`/api/jobs/${j.id}`), true); }
      catch (e) { if (e.status === 404) gone(j.id); if (e.status === 401) { refreshMe(); break; } }
    }
  } finally { polling_ = false; polling(); }
}

// A run that is no longer there: deleted here or elsewhere. The viewer goes on to the next one.
function gone(id) {
  const list = shown(), at = list.findIndex((x) => x.id === id), nx = list[at + 1] || list[at - 1];
  TILES.delete(id);
  swap(() => { L.jobs = L.jobs.filter((x) => x.id !== id); });
  if (V.id !== id) return;
  closeFull(true);
  if (nx && viewerOpen()) showIn(nx);
  else if (viewerOpen()) closeSheets();
}

/* The viewer. */

// press and f: a run of several frames, and the frame shown; run is then that
// frame, j its job and i its result in the job.
const V = { id: 0, j: null, run: null, i: 0, press: null, f: 0, pushed: false, quiet: false, want: 0 };
const viewerOpen = () => !!V.id && !$("#viewer").hidden;
// The run the viewer shows: a job, or a frame of its press (with the jobs of
// the press the list has read), the frame of j unless f names another.
function setRun(j, f = null) {
  V.press = null;
  if (j.batch) {
    const sibs = L.jobs.filter((x) => x.batch === j.batch);
    V.press = runOfBatch(sibs.some((x) => x.id === j.id) ? sibs : [j]);
    V.f = Math.min(f ?? V.press.jobs.find((x) => x.id === j.id)?.frames[0] ?? 0, V.press.frames.length - 1);
    V.run = frameRun(V.press, V.f); V.j = V.run.job; V.i = V.run.k;
  } else { V.run = runOfJob(j); V.j = j; V.i = 0; }
  V.id = V.j.id;
}
const runsShown = () => entries(shown());
const runAt = (list) => list.findIndex((e) => e.jobs.some((x) => x.id === V.id));

export function mountViewer() {
  const el = h("section", { class: "sheet wide", id: "viewer", hidden: true, role: "dialog", "aria-modal": "true", "aria-labelledby": "viewTitle" },
    h("header", { role: "none" }, h("h3", { id: "viewTitle" }), h("div", { class: "vnav", id: "vnav" }), h("button", { type: "button", class: "x", "data-close": "" }, t("view.close"))),
    h("div", { class: "body", id: "viewBody" }));
  el.addEventListener("closed", closed);
  return el;
}
function closed() {
  const quiet = V.quiet;
  V.quiet = false;
  closeFull(true);
  $("#viewBody").replaceChildren();
  V.id = 0; V.j = null; V.run = null; V.press = null;
  polling();
  if (quiet) return;
  // Closed by its own button: the address goes back to the library.
  if (V.pushed) { V.pushed = false; inHistory(goBack); } else setPath("/library", "replace");
}

// The run with id, at its own address: from the list read already, else read now.
async function openRun(id, pushed) {
  if (!S.signed) return;
  const have = L.jobs.find((j) => j.id === id);
  if (have) { openView(have, false, pushed); return; }
  V.want = id;
  try {
    const j = await api(`/api/jobs/${id}`);
    if (V.want !== id || !libOn()) return;
    j._at = Date.now();
    openView(j, false, pushed);
  } catch (e) {
    if (V.want !== id) return;
    if (e.status === 404) { toast(t("view.not_found")); setPath("/library", "replace"); }
    else if (e.status === 401) refreshMe();
    else toast(e.code === "network" ? t("err.network") : t("lib.failed"));
  } finally { if (V.want === id) V.want = 0; }
}
function openView(j, push, pushed = push) {
  stopSamples();
  V.want = 0;
  const origin = push && motion() ? TILES.get(j.id)?.querySelector(".cover img")?.getBoundingClientRect() : null;
  setRun(j); V.pushed = !S.mini && pushed;
  if (push) setPath("/r/" + V.id, "push", { lib: 1 });
  fill();
  // On the site its address is its entry in the history; the Mini App has none.
  openSheet("#viewer", { own: !S.mini, origin });
  size();
  fresh();
  polling();
}
// Another run in the open viewer: the next one, the one before, or the one after a deleted one.
function showIn(j, d = 0) {
  setRun(j);
  setPath("/r/" + V.id, "replace", V.pushed ? { lib: 1 } : null);
  fill();
  if (d) anim($("#viewBody").firstChild, [{ opacity: 0, transform: `translateX(${d * (document.dir === "rtl" ? -18 : 18)}px)` }, { opacity: 1, transform: "none" }], { duration: DUR.m });
  fresh();
  polling();
}
// Links live 70 minutes: a run read long ago is read again before its file is opened.
function fresh() {
  const j = V.j;
  if (j && Date.now() - (j._at || 0) > 50 * 60e3) api(`/api/jobs/${j.id}`).then((x) => { x._at = Date.now(); took(x, true); }, (e) => { if (e.status === 404) gone(j.id); });
}

async function step(d) {
  const list = runsShown(), i = runAt(list), k = i + d;
  if (i < 0 || k < 0) return;
  if (k >= list.length) {
    if (!L.next) return;
    await load(true);
    if (runsShown().length <= k || !viewerOpen()) return;
    return step(d);
  }
  showIn(list[k].jobs[0], d);
}
addEventListener("keydown", (e) => {
  if (!viewerOpen() || !$("#ask").hidden || e.metaKey || e.ctrlKey || e.altKey || e.target.closest?.("input, textarea, select, video, .ptrack")) return;
  const rtl = document.dir === "rtl";
  if (e.key === "ArrowLeft") { e.preventDefault(); step(rtl ? 1 : -1); }
  else if (e.key === "ArrowRight") { e.preventDefault(); step(rtl ? -1 : 1); }
});

function nav() {
  const el = $("#vnav"), list = runsShown(), i = runAt(list);
  if (!el) return;
  if (i < 0 || (list.length < 2 && !L.next)) { el.replaceChildren(); return; }
  el.replaceChildren(
    h("button", { type: "button", class: "ib", "aria-label": t("view.prev"), title: t("view.prev"), disabled: i === 0, onclick: () => step(-1) }, ic("chevl")),
    h("span", { "aria-live": "polite" }, t("view.of", { i: fmtNum(i + 1), n: fmtNum(list.length) })),
    h("button", { type: "button", class: "ib", "aria-label": t("view.next"), title: t("view.next"), disabled: i === list.length - 1 && !L.next, onclick: () => step(1) }, ic("chev")));
}

function ratioOf(j) {
  const r = outsOf(j)[V.i] || outsOf(j)[0];
  const movie = !!r?.content_type?.startsWith("video/");
  if (r?.width && r?.height) return r.width / r.height;
  const s = j.settings || {};
  if (s.size && /x/.test(s.size)) return ratioNum(ratioOfSize(s.size));
  if (s.aspect_ratio && s.aspect_ratio !== "auto") return ratioNum(s.aspect_ratio);
  const f = j.inputs?.[0];
  return f?.width && f?.height ? f.width / f.height : j.kind === "video" || movie ? 16 / 9 : 1;
}
// A voice on its way keeps its wave while the viewer is drawn again for it, so the wave never restarts.
let waiting = null;
const waitOf = (j) => (waiting?._id === j.id ? waiting : (waiting = Object.assign(voiceWait(j.id, TRACK), { _id: j.id })));
// The result, or the frame with what the run is at, as on the stage but without the dots.
function mediaOf(j, v) {
  const res = v.res;
  if (v.done && res.url) {
    // A video has its own player, with its own whole screen.
    if (res.content_type?.startsWith("video/")) return h("div", { class: "vbox vfit" }, player(res));
    // A voice is a line that plays, over the text it read.
    if (isVoice(res)) return h("div", { class: "vsound" }, voicePlayer(res));
    const gif = isGif(res) ? gifView(res, j.prompt || "") : null, el = gif ? gif._img : h("img", { src: res.url, alt: j.prompt || "", decoding: "async" });
    // The thumbnail stands in while the original loads.
    const ph = res.thumb?.url ? h("img", { class: "ph", src: res.thumb.url, alt: "" }) : null;
    if (ph) el.addEventListener("load", () => ph.remove(), { once: true });
    (gif || el).addEventListener("click", () => openFull(fullStart()));
    const big = h("button", { type: "button", class: "vexp", "aria-label": t("full.open"), title: t("full.open"), onclick: () => openFull(fullStart()) }, ic("expand"));
    return h("div", { class: "vbox vfit zoom" }, ph, gif || el, big, gif ? gifButton(gif) : null);
  }
  const st = v.status || h("div", { class: "c" }, ic(j.kind), h("b", {}, t("lib.gone")));
  if (j.kind === "speech") return h("div", { class: "jbox vw" + (v.fail ? " failed" : "") }, voiceTrack(v.fail ? voiceFlat() : waitOf(j), st, v.fail ? "warn" : "speech"));
  return h("div", { class: "jbox vfit" + (v.fail ? " failed" : "") }, h("i"), h("i"), h("i"), h("i"), st);
}
// The largest box of the run's shape that fits beside (or, on a phone, over) what it says.
function size() {
  const box = $("#viewBody .vfit"), main = $("#viewBody .vmain");
  if (!box || !main || !main.clientWidth) return;
  const r = ratioOf(V.j), W = main.clientWidth, top = $("#viewer header").offsetHeight;
  const H = Math.max(180, isWide() ? innerHeight - top - 48 - ($("#viewBody .vpicks")?.offsetHeight || 0) : innerHeight * 0.56);
  let w = W, hh = W / r;
  if (hh > H) { hh = H; w = H * r; }
  box.style.width = Math.round(w) + "px";
  box.style.height = Math.round(hh) + "px";
}
addEventListener("resize", () => { if (viewerOpen()) size(); });

// The price of Again is the price now: the same run quoted again, with the
// files framy keeps by id, on the person's key (a past free run's too).
function itemOf(j) {
  const ids = (j.inputs || []).filter((f) => f.url).map((f) => f.id), it = { offer: j.offer, pay: "key", settings: j.settings || {}, files: [] };
  if (ids.length) it.inputs = ids;
  // A voice again is priced by its text.
  if (j.kind === "speech") it.prompt = j.prompt || "";
  return it;
}
const ready = (it) => !!known(it) && !S.busy;
function againBtn(label, cls) {
  if (V.press) return pressAgain(label, cls);
  const j = V.j;
  if (!C.byId[j.model]) return null;
  const it = itemOf(j), b = B("again", label, () => againNow(it), cls);
  b.dataset.again = "";
  b._it = it;
  b.querySelector(".t").append(" · ", priceEl(it));
  b.disabled = !ready(it);
  return b;
}
// A press again: every frame, at its price now, as framy sums them.
const pressItems = (p) => p.frames.map((fm) => {
  const ids = fm.files.map((f) => f.upload).filter(Boolean), it = { offer: fm.offer, pay: "key", settings: fm.settings, files: [] };
  if (ids.length) it.inputs = ids;
  return it;
});
const readyAll = (items) => (!items.length || !!knownTotal(items)?.total) && !S.busy;
function pressAgain(label, cls) {
  const p = V.press;
  if (p.frames.some((fm) => !C.byId[fm.model])) return null;
  const items = pressItems(p), b = B("again", label, () => {
    if (!readyAll(items)) return;
    const e = items.length ? knownTotal(items).total : null;
    p.shown = e ? shownOf(e) : null; p.shownLabel = e ? priceText(e) : ""; p.priceLabel = e?.label || "";
    again(p);
  }, cls);
  b.dataset.again = "";
  b._items = items;
  if (items.length) { b._usd = h("span", { class: "usd q" }); b.querySelector(".t").append(" · ", b._usd); needTotal(items); paintAll(b); }
  b.disabled = !readyAll(items);
  return b;
}
function paintAll(b) {
  const e = knownTotal(b._items)?.total;
  b._usd.textContent = e ? priceText(e) : "…";
  b._usd.classList.toggle("wait", !e);
}
onPrices(() => {
  for (const b of $$("#viewBody [data-again], #full [data-again]")) {
    if (b._items) { if (b._usd) paintAll(b); b.disabled = !readyAll(b._items); } else b.disabled = !ready(b._it);
  }
});
function againNow(it) {
  const got = known(it), run = V.run;
  if (!got || S.busy || !run) return;
  const e = got.estimate;
  run.shown = shownOf(e);
  run.shownLabel = e ? priceText(e) : ""; run.priceLabel = e?.label || "";
  again(run);
}

async function del() {
  const j = V.j;
  if (!j || !(await ask({ title: t("view.del_q"), text: t("view.del_text"), yes: t("view.delete") }))) return;
  try { await removeJob(j.id); }
  catch (e) {
    // storage_unavailable: the files did not go, so the run stays and a second press is safe.
    toast(deleteError(e));
    if (e.code === "job_active") api(`/api/jobs/${j.id}`).then((x) => took(x, true), () => {});
    return;
  }
  toast(t("view.deleted"));
  gone(j.id);
}

const zeroOf = (label) => (label || "$0").replace(/\d[\d.,]*/, "0");
function fill() {
  const j = V.j, run = V.run;
  if (!j) return;
  const m = C.byId[j.model];
  $("#viewTitle").replaceChildren(ic(j.kind), h("span", { class: "t" }, t("kind." + j.kind)));
  nameTab();
  nav();
  const v = view(run, { res: V.i, again: againBtn });
  const cost = j.free ? "" : j.cost?.label ? j.cost.label : v.zero ? zeroOf(j.estimate?.label) : j.estimate && !v.fail ? priceText(j.estimate) : "";
  const f = m && C.famOf[m.id];
  const line = h("p", { class: "jline" }, f ? lg(famLogo(f), f.maker) : null, h("b", {}, m ? vname(m) : nameOf(j.model)), cost ? h("span", { class: "cost" }, cost) : null);
  const [text, note] = v.why || [];
  const why = text || note ? h("div", { class: "jwhy" }, h("p", {}, text, text && note ? " " : "", note ? h("span", { class: "note" }, note) : null)) : null;
  // The actions are cells, two to a line; one left over takes the line.
  const acts = h("div", { class: "jacts acts" }, [...v.acts, isFinal(j.status) ? B("trash", t("view.delete"), del, "sq") : null].filter(Boolean));
  const prompt = j.prompt ? h("div", { class: "jprompt" }, h("p", { class: "tx", dir: "auto" }, j.prompt),
    h("button", { type: "button", class: "cp", "aria-label": t("act.copy"), title: t("act.copy"), onclick: () => copyPrompt(j.prompt) }, ic("copy"))) : null;
  // The words of a voice are what was made: they stand under its player, not among the settings.
  const says = j.kind === "speech";
  $("#viewBody").replaceChildren(h("div", { class: "vrun" + (says ? " says" : ""), "data-run": j.id },
    h("div", { class: "vmain" }, mediaOf(j, v), picks(j), says ? prompt : null),
    h("div", { class: "vside" }, line, why, acts, grounding(j), says ? null : prompt, facts(j), inputs(j))));
  size();
  ticking();
}
// More than one result: small pictures under the big one pick which shows.
function picks(j) {
  if (V.press) return framePicks(V.press);
  const rs = j.status === "done" ? outsOf(j) : [];
  if (rs.length < 2) return null;
  return h("div", { class: "vpicks", role: "group", "aria-label": t("stage.label") }, rs.map((r, i) =>
    h("button", { type: "button", "aria-pressed": String(i === V.i), "aria-label": t("view.result", { n: fmtNum(i + 1) }), onclick: () => { if (V.i !== i) { V.i = i; fill(); } } },
      picOf(r) ? h("img", { src: picOf(r), alt: "" }) : ic(j.kind))));
}
// A press: a small picture for each frame, or what became of it, and the frame shown at its own address.
function framePicks(p) {
  if (p.frames.length < 2) return null;
  const says = p.kind === "speech";
  return h("div", { class: "vpicks" + (says ? " says" : ""), role: "group", "aria-label": t("stage.label") }, p.frames.map((fm, f) => {
    const sub = frameRun(p, f), j = sub.job, r = j?.status === "done" ? outsOf(j)[sub.k] : null;
    const src = picOf(r);
    const pick = () => { if (V.f === f) return; setRun(V.j, f); setPath("/r/" + V.id, "replace", V.pushed ? { lib: 1 } : null); fill(); };
    return h("button", { type: "button", "aria-pressed": String(f === V.f), "aria-label": frt("n", { n: fmtNum(f + 1) }, p.kind), onclick: pick },
      src ? h("img", { src, alt: "" }) : ic(j && (j.status === "failed" || j.status === "cancelled") ? "warn" : p.kind),
      says && fm.settings?.voice != null ? voiceEl(C.byId[fm.model], fm.settings.voice) : null);
  }));
}
const isVoice = (r) => !!r?.content_type?.startsWith("audio/");
// What the whole screen goes between: the results of the run, or of every frame of the press.
function fullItems() {
  if (V.press) return V.press.frames.map((_, f) => {
    const sub = frameRun(V.press, f), r = sub.job?.status === "done" ? outsOf(sub.job)[sub.k] : null;
    return r?.url && !isVoice(r) ? { j: sub.job, res: r, run: sub, again: againBtn, f } : null;
  }).filter(Boolean);
  return V.j ? outsOf(V.j).filter((r) => r.url && !isVoice(r)).map((res) => ({ j: V.j, res, run: V.run, again: againBtn })) : [];
}
const fullStart = () => (V.press ? Math.max(0, fullItems().findIndex((it) => it.f === V.f)) : V.i);
/* The whole screen for a run's results: a swipe or the arrows go between
   them, Escape or Close goes back to the viewer. */

let FULL = null;
export const fullOpen = () => !!FULL;
export function mountFull() {
  return h("div", { class: "full", id: "full", hidden: true, role: "dialog", "aria-modal": "true", "aria-label": t("full.label") });
}
const dirOf = () => (document.dir === "rtl" ? -1 : 1);
const fullAt = () => (FULL ? Math.round(Math.abs(FULL.strip.scrollLeft) / Math.max(1, FULL.strip.clientWidth)) : 0);
function fullGo(d) {
  if (!FULL) return;
  const k = Math.max(0, Math.min(FULL.items.length - 1, fullAt() + d));
  FULL.strip.scrollTo({ left: dirOf() * k * FULL.strip.clientWidth, behavior: motion() ? "smooth" : "auto" });
}
// items are the results to go between, each with its job and run (the stage's
// frames of a press); without them, the viewer's run.
export function openFull(at = 0, items = null) {
  items ||= fullItems();
  if (!items.length || FULL) return;
  const box = $("#full"), n = items.length, kind = items[0].j.kind;
  const cells = items.map(({ j, res: r }) => {
    const vid = r.content_type?.startsWith("video/"), ratio = r.width && r.height ? r.width / r.height : ratioOf(j);
    const gif = isGif(r) ? gifView(r, j.prompt || "") : null;
    const m = vid ? player(r, { autoplay: false }) : gif || h("img", { src: r.url, alt: j.prompt || "", decoding: "async" });
    return h("div", { class: "fcell" }, h("div", { class: "fimg", style: { "--r": String(ratio) } }, m, gif ? gifButton(gif) : null));
  });
  const strip = h("div", { class: "fstrip" }, cells), cnt = h("span", { class: "cnt", "aria-live": "polite" });
  const nav = n > 1 ? [h("button", { type: "button", class: "fnav s", "aria-label": t("view.prev"), title: t("view.prev"), onclick: () => fullGo(-1) }, ic("chevl")),
    h("button", { type: "button", class: "fnav e", "aria-label": t("view.next"), title: t("view.next"), onclick: () => fullGo(1) }, ic("chev"))] : [];
  const dots = n > 1 ? h("div", { class: "dots", "aria-hidden": "true" }, items.map(() => h("i"))) : null;
  const acts = h("div", { class: "jacts acts" });
  // The videos under the whole screen stop while it is open, and those that played go on after.
  const under = [...document.querySelectorAll("#app video")].filter((v) => !v.paused && !box.contains(v));
  under.forEach((v) => v.pause());
  FULL = { items, strip, at: -1, back: document.activeElement, mark: markOf(document.activeElement), under, tg: tgFull(true) };
  // What the strip shows now: the count, the dots, the arrows, the actions of that result, and only its video plays.
  const upd = () => {
    if (!FULL) return;
    const c = fullAt();
    if (c === FULL.at) return;
    FULL.at = c;
    cnt.textContent = n > 1 ? t("view.of", { i: fmtNum(c + 1), n: fmtNum(n) }) : t("kind." + kind);
    if (nav.length) { nav[0].disabled = c === 0; nav[1].disabled = c === n - 1; }
    dots?.querySelectorAll("i").forEach((e, i) => e.classList.toggle("on", i === c));
    const it = items[c];
    acts.replaceChildren(...actRow(view(it.run, { res: outsOf(it.j).indexOf(it.res), again: it.again }).acts, true));
    // With reduced motion the video shown waits for its Play.
    cells.forEach((cell, i) => { const v = cell.querySelector("video"); if (v && i === c && motion()) v.play().catch(() => {}); else v?.pause(); });
  };
  let raf = 0;
  strip.addEventListener("scroll", () => { if (!raf) raf = requestAnimationFrame(() => { raf = 0; upd(); }); }, { passive: true });
  // A press beside the picture closes it where there is a mouse; on a phone it would end a swipe.
  strip.addEventListener("click", (e) => { if (matchMedia("(hover: hover)").matches && !e.target.closest(".fimg")) closeFull(); });
  box.replaceChildren(h("div", { class: "fbar" }, cnt, h("button", { type: "button", class: "x", onclick: () => closeFull() }, ic("close"), t("view.close"))),
    h("div", { class: "fmid" }, strip, nav), h("div", { class: "fbot" }, dots, acts));
  box.hidden = false;
  layer("full", () => closeFull());
  document.documentElement.classList.add("full-on");
  box.tabIndex = -1;
  box.focus({ preventScroll: true });
  strip.scrollLeft = dirOf() * at * strip.clientWidth;
  upd();
  anim(box, [{ opacity: 0 }, { opacity: 1 }], { duration: DUR.s });
  anim(cells[at]?.firstChild, [{ transform: "scale(.94)", opacity: 0.4 }, { transform: "none", opacity: 1 }], { duration: DUR.m });
}
// In the Mini App the whole screen is Telegram's too, its header gone (Bot API 8.0); the bar of the
// view keeps clear of Telegram's buttons over it (app.css, --tg-content-safe-area-inset-top). Only a
// fullscreen it asked for is left again: one the person had already stays.
function tgFull(on) {
  const tg = S.tg;
  if (!tg?.requestFullscreen || !tg.isVersionAtLeast?.("8.0")) return false;
  try {
    if (on) { if (tg.isFullscreen) return false; tg.requestFullscreen(); return true; }
    if (tg.isFullscreen) tg.exitFullscreen();
  } catch {}
  return false;
}
export function closeFull(quick = false) {
  const box = $("#full");
  if (!FULL || !box) return;
  const { under } = FULL, back = FULL.back?.isConnected ? FULL.back : findMark(FULL.mark);
  if (FULL.tg) tgFull(false);
  FULL = null;
  layer("full", null);
  box.querySelectorAll("video").forEach((v) => v.pause());
  under.forEach((v) => { if (v.isConnected && !v._held) v.play().catch(() => {}); });
  const done = () => { if (FULL) return; box.hidden = true; box.replaceChildren(); document.documentElement.classList.remove("full-on"); if (!quick) back?.focus?.({ preventScroll: true }); };
  const a = quick ? null : anim(box, [{ opacity: 1 }, { opacity: 0 }], { duration: DUR.xs, fill: "forwards" });
  if (a) a.finished.then(done, done); else done();
}
// Caught before the viewer's own keys: Escape closes only this, the arrows go between results, not runs.
addEventListener("keydown", (e) => {
  if (!FULL || !$("#ask").hidden) return;
  if (e.key === "Escape") { e.stopPropagation(); e.preventDefault(); closeFull(); }
  else if ((e.key === "ArrowLeft" || e.key === "ArrowRight") && !e.target.closest?.("video, .ptrack")) {
    e.stopPropagation(); e.preventDefault();
    const d = e.key === "ArrowLeft" ? -1 : 1;
    fullGo(dirOf() < 0 ? -d : d);
  }
}, true);
addEventListener("resize", () => { if (FULL) FULL.strip.scrollLeft = dirOf() * FULL.at * FULL.strip.clientWidth; });

// Where a run was made, when not on the site.
const WHERE = new Set(["mini_app", "dm", "group", "guest"]);
// What a setting holds where its name stands beside it: the words of a direction whole, a seed as its number.
const WORDS = new Set(["instructions", "negative_prompt", "negativePrompt", "system_prompt", "keyterms", "seed"]);
function facts(j) {
  const s = j.settings || {}, m = C.byId[j.model];
  const row = (name, v) => h("div", { class: "vline" }, h("dt", {}, name), h("dd", {}, v));
  const out = SHOWN.filter((n) => s[n] != null && s[n] !== "").map((n) => row(label(n), VOICES.has(n) ? voiceEl(m, s[n]) : WORDS.has(n) ? h("span", { dir: "auto" }, String(s[n])) : show(n, s[n], s)));
  const when = fmtWhen(Date.parse(j.created_at)), where = WHERE.has(j.surface) ? t("view.where_" + j.surface) : "";
  return [out.length ? h("dl", { class: "vfacts" }, out) : null, h("p", { class: "vwhen" }, when, where ? h("br") : null, where)];
}
// The files the run took, the ones framy still keeps.
function inputs(j) {
  const fs = j.inputs || [];
  if (!fs.length) return null;
  return h("div", { class: "vins" }, h("span", { class: "gl" }, t("view.inputs")), h("div", { class: "gt" }, fs.map((f) => {
    const vid = String(f.content_type).startsWith("video/"), snd = String(f.content_type).startsWith("audio/");
    return h("span", { class: "thumb" + (vid ? " clip" : "") }, thumbMedia(snd ? { kind: "audio" } : { kind: vid ? "video" : "image", poster: vid ? f.thumb?.url || "" : "", url: vid ? f.url : f.thumb?.url || f.url }),
      (vid || snd) && f.seconds ? h("span", { class: "tag" }, ic(snd ? "audio" : "film"), fmtSecs(f.seconds)) : null);
  })));
}
