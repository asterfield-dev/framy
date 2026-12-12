// The model picker: recommended models first, then every family, by company
// or by price, with a search. On a wide screen the family under the pointer
// shows its card on the right.
import { $, $$, h, ic, isWide, keepFocus } from "./dom.js";
import { anim, rise, morph, opt, placeSegs, placeSeg, fly, ticker, EASE, OUT, SPRING, DUR } from "./motion.js";
import { t, fmtNum, fmtList, byName, lang, spaced } from "./i18n.js";
import { C, PNAME, vname, homeOf, switchesOf, toolName, makesGif, famText, famLogo, makerLogo, lg, provMark, facts, refsOf, framesOf, needsImage, needsVideo, resRangeOf, durRangeOf, union, hasAudio, deprecation, fieldsOf, label, langName, textLimit, textless, needsSound } from "./catalog.js";
import { S, M, asRun, images, payOf, keyOk, settings, altItem, misfit, famMisfit, refuses, going } from "./state.js";
import { minEl, lowest, need, priceText } from "./price.js";
import { openSheet, closeSheets } from "./ui.js";
import { act, render, setModel } from "./composer.js";

let query = "";
// Opened from the settings, the picker chooses the model a kind opens on,
// not the composer's: FOR is {kind, cur, pick, back}. What the composer holds
// does not rule a model out there.
let FOR = null;
const K = () => FOR?.kind || S.kind;
const fit = (m) => (FOR ? "" : misfit(m));
const famFit = (f) => (FOR ? "" : famMisfit(f));
// The variants offered: a video model that cannot take what is in the slots is
// left out, not dimmed (docs/design.md, Video).
const ok = (v) => FOR || !refuses(v.m);
const shown = (f) => f.cur.filter(ok);
const oldShown = (f) => f.old.filter(ok);
const ROWS = (o = {}) => ({ dur: o.dur || DUR.l, ease: EASE,
  enter: (el, i) => anim(el, [{ opacity: 0, transform: "translateY(10px)" }, { opacity: 1, transform: "none" }], { duration: DUR.m, delay: 80 + Math.min(i, 12) * (o.step ?? 30), fill: "backwards" }),
  leave: (g) => anim(g, [{ opacity: 1, transform: "none" }, { opacity: 0, transform: "scale(.97)" }], { duration: DUR.xs, easing: OUT, fill: "forwards" }) });
const listUpdate = (fn, o) => keepFocus(() => morph($("#pkrows"), fn, ROWS(o)));

export function mountPicker() {
  return h("section", { class: "sheet wide", id: "picker", hidden: true, "aria-label": t("pick.label"), role: "dialog", "aria-modal": "true", onclosed: () => { FOR = null; } },
    h("header", { role: "none" }, h("h3", { id: "pickTitle" }), h("button", { type: "button", class: "x", "data-close": "" }, t("pick.done"))),
    h("div", { class: "body" }, h("div", { class: "pk" },
      h("div", { class: "pkl" },
        h("div", { class: "pktools" },
          h("input", { class: "search", id: "pksearch", type: "search", placeholder: t("pick.search"), "aria-label": t("pick.search_label"), autocomplete: "off", "data-first": "",
            oninput: (e) => listUpdate(() => { query = e.target.value; renderPicker(); }, { dur: DUR.m, step: 15 }) }),
          h("div", { class: "seg", id: "pksort", role: "radiogroup", "aria-label": t("pick.order"), "data-seg": "sort", "data-dur": DUR.m })),
        h("div", { id: "pkrows" })),
      h("div", { class: "pkd", id: "pkd" }))));
}

// The cheapest way to run a model now: by the person's working keys if they have any for it.
function bestItems(m0) {
  const m = asRun(m0);
  const ps = m.offers.map((o) => o.provider), mine = ps.filter(keyOk);
  return (S.signed && mine.length ? mine : ps).map((p) => altItem(m, p, settings(m, p, {})));
}
// The picker's prices, asked for while the page is idle, a few models at a time.
export function prefetchPicker() {
  const ms = C.models.filter((m) => C.famOf[m.id]), idle = window.requestIdleCallback || ((f) => setTimeout(() => f(null), 16));
  let i = 0;
  const step = (dl) => {
    const end = performance.now() + 8;
    while (i < ms.length && (dl ? dl.timeRemaining() > 2 : performance.now() < end)) bestItems(ms[i++]).forEach(need);
    if (i < ms.length) idle(step);
  };
  idle(step);
}

// o is the settings' choice of a default; the composer's buttons pass their click.
export function openPicker(o) {
  o = o?.pick ? o : null;
  FOR = o;
  S.info = null; S.hover = null; query = "";
  $("#pksearch").value = "";
  $("#pickTitle").textContent = t(o ? (o.kind === "video" ? "prefs.def_pick_video" : "prefs.def_pick_image") : S.kind === "video" ? "pick.video" : S.kind === "speech" ? "pick.speech" : "pick.image");
  // Built while hidden, so the sheet is laid out once, with its new rows.
  renderSort(false);
  renderPicker({ fresh: true });
  // With a mouse and a keyboard the search has the focus, to type in at
  // once; on a touch screen it would bring up the keyboard over the list.
  openSheet("#picker", { back: o?.back, focus: matchMedia("(pointer: fine)").matches ? "#pksearch" : null });
  $("#picker .body").scrollTop = 0;
  placeSegs($("#picker"));
}
function renderSort(place = true) {
  $("#pksort").replaceChildren(...[["maker", "grid", t("pick.by_maker")], ["price", "sort", t("pick.cheaper")]].map(([k, i, l]) =>
    opt({ key: "sort", v: k, on: S.sort === k, pick: () => listUpdate(() => { S.sort = k; renderSort(); renderPicker(); }, { dur: DUR.l }) }, ic(i), l)));
  if (place) placeSeg($("#pksort"));
}

// The card on the right is of the family under the mouse, or of the one the
// keyboard is on: its row, a variant's pill or a suggestion.
let hoverT = 0;
const shows = (f, vid) => S.info == null && !(S.hover === f.idx && (!vid || S.detVar[f.idx] === vid));
const showFam = (f, vid) => { S.hover = f.idx; if (vid) S.detVar[f.idx] = vid; renderDetail(); };
const hoverFam = (f, wide, vid) => (e) => {
  if (!wide || e.pointerType !== "mouse" || !shows(f, vid)) return;
  clearTimeout(hoverT);
  hoverT = setTimeout(() => showFam(f, vid), 90);
};
const focusFam = (f, vid) => () => { if (isWide() && shows(f, vid)) { clearTimeout(hoverT); showFam(f, vid); } };
let found = [];
function clearSearch() { listUpdate(() => { query = ""; $("#pksearch").value = ""; renderPicker(); }, { dur: DUR.m, step: 15 }); $("#pksearch").focus(); }
const focusId = () => (FOR ? FOR.cur : M()?.id);
const lowUsd = (f) => Math.min(...shown(f).map((v) => { const e = lowest(bestItems(v.m)); return !e || e.kind === "unknown" ? Infinity : e.usd; }));

function renderPicker(o = {}) {
  const box = $("#pkrows"), wide = isWide(), ql = query.trim().toLowerCase();
  const fams = C.FAM.filter((f) => f.kind === K() && (!ql || famText(f).includes(ql)) && shown(f).length);
  found = [];
  const rows = [], ghead = (k, icon, title, cnt) => h("div", { class: "ghead", "data-k": "g-" + k }, icon, title, cnt ? h("span", { class: "cnt" }, cnt) : null);
  const count = (fs) => fmtNum(fs.reduce((a, f) => a + rowOf(f).length, 0));
  if (!ql) {
    const many = !FOR && S.kind === "image" && images().length > 5;
    const recKey = many ? "many_photos" : K();
    const rec = (C.recommend[recKey] || []).map((id) => C.byId[id]).filter((m) => m && C.famOf[m.id] && (FOR || !refuses(m)));
    if (rec.length) rows.push(ghead("rec", ic("spark"), many ? t("pick.rec_photos", { n: images().length }) : t("pick.rec")),
      h("div", { class: "recs", "data-k": "recs" }, rec.map((m) => recCard(m, wide))));
  }
  // The models that only work on a file of the person's and belong to no other: after every maker.
  const makes = fams.filter((f) => !f.util), utils = fams.filter((f) => f.util);
  if (S.sort === "price") {
    const low = new Map(fams.map((f) => [f, lowUsd(f)]));
    const byPrice = (a, b) => a.fromFile - b.fromFile || low.get(a) - low.get(b), sorted = makes.sort(byPrice);
    utils.sort(byPrice);
    found = [...sorted];
    if (sorted.length) rows.push(ghead("all", ic("sort"), ql ? t("pick.found") : t("pick.cheap_first"), count(sorted)), ...sorted.map((f) => famRow(f, wide)));
  } else {
    if (ql && fams.length) rows.push(ghead("all", ic("search"), t("pick.found"), count(fams)));
    for (const mk of [...new Set(makes.map((f) => f.maker))].sort(byName)) {
      const fs = makes.filter((f) => f.maker === mk).sort((a, b) => a.fromFile - b.fromFile || a.order - b.order);
      found.push(...fs);
      rows.push(ghead("m-" + mk, lg(makerLogo(mk, fs[0]), mk, "s"), mk, count(fs)), ...fs.map((f) => famRow(f, wide)));
    }
  }
  if (utils.length) {
    found.push(...utils);
    rows.push(ghead("tools", ic("sliders"), t("pick.tools_" + K()), count(utils)), ...utils.map((f) => famRow(f, wide)));
  }
  if (!fams.length) rows.push(h("div", { class: "pkempty", "data-k": "none" }, h("p", {}, t("pick.nothing", { q: query.trim() })),
    h("button", { type: "button", class: "x", onclick: clearSearch }, ic("close"), t("pick.reset"))));
  box.replaceChildren(...rows);
  if (o.fresh) rise(rows.flatMap((r) => (r.classList.contains("recs") ? [...r.children] : [r])).slice(0, 16), wide ? { x: 24, y: 0, step: 26, delay: 90, dur: DUR.l } : { y: 14, step: 26, delay: 90 });
  renderDetail();
  placeSegs($("#picker"));
}

// A voice is priced by its text (or a thousand characters before there is one),
// and an audio tool by its recording (or a minute before one is attached).
function perWord(f) {
  if (f.kind === "image") return t("pick.per_image");
  if (f.kind !== "speech") return t("pick.per_video");
  if (f.cur.every((v) => textless(v.m, v.m.offers[0].provider))) {
    return t(going(f.def.m, payOf(f.def.m)).length ? "pick.per_clip" : "pick.per_min");
  }
  return t(S.said ? "pick.per_text" : "pick.per_1k");
}
// A row is its models, and is priced by them: a tool of the row (an edit, an upscale) works on a file of the
// person's.
// A price per second (state.js, perFile) has its "per second" on the line under it, not beside the figure.
function rowOf(f) {
  const all = shown(f), own = all.filter((v) => !v.tool);
  return own.length ? own : all;
}
function famPrice(f, id) {
  const items = rowOf(f).flatMap((v) => bestItems(v.m));
  return h("span", { class: "fprice", id }, h("b", {}, minEl(items, { text: (e) => priceText({ ...e, per_s: false }) })), h("small", {}, minEl(items, { wait: "", text: (e) => (e.kind === "unknown" ? t("pick.no_price") : (e.discount ? "−" + Math.round(e.discount * 100) + "% · " : "") + (e.per_s ? t("pick.per_s") : perWord(f))) })));
}
// What the row's tools add: to a video's, that it works on a clip; to an image's, what each does.
function does(f) {
  const xs = f.cur.filter((v) => v.tool && !f.vers.includes(v) && !v.m.words);
  if (f.kind !== "video") return [...(f.vers.some((v) => v.m.offers.some(makesGif)) ? [t("val.gif")] : []), ...xs.map(toolName)];
  return xs.some((v) => needsVideo(v.m)) ? [t("fact.works_clip")] : [];
}
// What a model can do, fact by fact: a line that has to wrap breaks between
// two facts, never inside one, which left a lone "5" of "Fotos: bis zu 5".
const factLine = (xs) => xs.flatMap((x, i) => [i ? " · " : "", h("span", { class: "fact" }, x)]);
function recCard(m, wide) {
  const f = C.famOf[m.id], why = fit(m);
  const reason = why || factLine(facts(m, 4).map((x) => x[1]).filter(Boolean).slice(0, 2));
  return h("button", { type: "button", class: "rcard" + (why ? " dim" : ""), "aria-current": String(homeOf(focusId())?.id === m.id), onclick: (e) => choose(C.varOf[m.id], e.currentTarget), onpointermove: hoverFam(f, wide, m.id), onfocus: focusFam(f, m.id) },
    lg(famLogo(f), f.maker), h("span", { class: "nm" }, vname(m)), h("span", { class: "why" }, reason), h("span", { class: "pr" }, minEl(bestItems(m))));
}
// A family is one row: the whole row picks it, the variants are pills inside it.
// A screen reader hears the row's button with what the row shows, its facts
// and its price, and a pill as the variant's whole name with its price.
function famRow(f, wide) {
  // A tool of the row (an edit, an extension, an upscale) is chosen once the
  // row is, in the composer and the row's detail, never in the list: the row
  // says that it has them.
  const cur = focusId(), home = homeOf(cur)?.id, mine = C.famOf[cur] === f, all = shown(f), id = "pk" + f.idx;
  const why = f.util && !S.files.length ? "" : famFit(f), vs = rowOf(f);
  // The row picks the model itself: a tool of it that is on goes off.
  const want = homeOf(mine ? cur : S.lastVar[f.idx]) || f.def;
  const pick = vs.includes(want) || (f.old.includes(want) && ok(want)) ? want : vs.includes(f.def) ? f.def : vs[0];
  const sub = why ? [ic("warn"), why] : f.util && f.def.note ? [f.def.note] : factLine([...facts(vs.map((v) => v.m), 3).map((x) => x[1]), ...does(f)]);
  const olds = S.sort === "price" || query.trim() ? oldShown(f) : [];
  // A pill's price is written when the pill gets the focus, where it is
  // heard: the picker opens without a price to keep for every variant. An
  // outdated variant says so before it, as its title says to the mouse.
  const prices = [];
  const pill = (v, old) => {
    const say = h("span", { id: `${id}-v${prices.length}` }), show = focusFam(f, v.id);
    const was = old ? h("span", { id: say.id + "-old" }, t("pick.newer", { v: v.by.label })) : null;
    prices.push(say, was);
    return h("button", { type: "button", class: "pill" + (old ? " old" : ""), "aria-pressed": String(v.id === home), "aria-label": vname(v.m), "aria-describedby": was ? `${was.id} ${say.id}` : say.id, title: was?.textContent ?? null,
      onclick: () => choose(v, $(`#pkrows [data-k="fam-${f.idx}"]`)), onpointermove: old ? null : hoverFam(f, wide, v.id),
      onfocus: () => { if (!say.firstChild) say.append(minEl(bestItems(v.m))); show(); } }, h("bdi", {}, v.label));
  };
  const pills = all.filter((v) => !v.tool);
  const vars = pills.length > 1 || olds.length ? h("div", { class: "fvars" }, pills.length > 1 ? pills.map((v) => pill(v, false)) : null, olds.map((v) => pill(v, true))) : null;
  return h("div", { class: "frow" + (why ? " dim" : ""), "aria-current": String(mine), "data-k": "fam-" + f.idx, onpointermove: hoverFam(f, wide) },
    h("button", { type: "button", class: "fhit", "aria-label": t("pick.choose_name", { name: f.title }), "aria-describedby": sub && sub.length ? `${id}-sub ${id}-pr` : `${id}-pr`,
      onclick: (e) => choose(pick, e.currentTarget.parentNode), onfocus: focusFam(f) }),
    lg(famLogo(f), f.maker), h("span", { class: "fbody" }, h("span", { class: "nm" }, f.title), sub && sub.length ? h("span", { class: "fsub" + (why ? " why" : ""), id: id + "-sub" }, sub) : null),
    famPrice(f, id + "-pr"), vars, prices.length ? h("span", { hidden: true }, prices) : null);
}

let detFam = null;
function renderDetail() {
  const box = $("#pkd");
  if (!isWide()) { box.replaceChildren(); detFam = null; return; }
  const cur = C.famOf[focusId()], q = query.trim() && found.length && !found.includes(cur) ? found[0] : cur;
  const f = (S.hover != null ? C.FAM[S.hover] : null) || q;
  const ok = f && f.kind === K(), prev = detFam;
  detFam = ok ? f.idx : null;
  box.replaceChildren(ok ? detail(f) : "");
  if (ok && prev !== null && prev !== f.idx) anim(box.firstChild, [{ opacity: 0.4 }, { opacity: 1 }], { duration: DUR.xs });
  placeSegs(box);
}

// Choosing a model: its mark flies from the row into the composer while the sheet slides away.
function choose(v, from) {
  if (FOR) { FOR.pick(v.id); return; }
  const src = from?.querySelector(".lg"), r0 = src?.getBoundingClientRect();
  const m0 = M(), same = m0.id === v.id, old = vname(m0);
  act(() => { setModel(v.id); render(); });
  closeSheets();
  if (!same) {
    const dst = $$("#how .mcard .lg, #dtools .chipbtn .lg").find((el) => el.offsetParent);
    fly(src, r0, dst);
    ticker($$("#how .mname, #dtools .chipbtn .nm").find((el) => el.offsetParent), old, 1);
  }
}

function vlist(f, sel, pickIt) {
  const key = "dl-" + f.idx;
  return h("div", { class: "vlist", role: "radiogroup", "aria-label": t("var.label"), "data-seg": key, "data-dur": DUR.m }, versions(f).map((v, i, vs) => [
    v.tool && !vs[i - 1]?.tool && i ? h("span", { class: "vk", role: "presentation" }, t("var.work_" + f.kind)) : null,
    opt({ key, v: v.id, on: v.id === sel.id, cls: "vl", pick: () => pickIt(v) }, h("b", {}, h("bdi", {}, v.tool ? toolName(v) : v.label)),
      h("span", { class: "p" }, minEl(bestItems(v.m))), v.note ? h("span", { class: "n" }, h("bdi", {}, v.note)) : null)]));
}
// What the row's card lists: its versions and the tools of none of them. A switch is said as a fact of its model.
const versions = (f) => shown(f).filter((v) => !v.base);
function detail(f) {
  const want = S.detVar[f.idx], cur = focusId();
  const vs = versions(f), sel0 = (want && C.famOf[want] === f && homeOf(want)) || (C.famOf[cur] === f && homeOf(cur)) || f.def;
  const sel = ok(sel0) || !vs.length ? sel0 : vs[0], m = sel.m;
  const pickIt = (v) => { S.detVar[f.idx] = v.id; if (S.info == null) S.hover = f.idx; renderDetail(); rise($("#pkd .dl")?.children || [], { y: 4, step: 18, dur: DUR.s }); };
  const rows = [], dep = deprecation(m);
  if (vs.length < 2) rows.push(["coin", t("det.price_now"), minEl(bestItems(m))]);
  if (m.kind === "speech") {
    const sp = m.traits?.speaking || {}, voices = Math.max(0, ...m.offers.map((o) => o.params.voice?.values?.length || 0)), langs = sp.languages || [];
    // A tool that works on a sound or a clip of the person's (Voice Changer, Isolator, Dubbing) says what it takes, and speaks no text.
    const tool = textless(m, m.offers[0].provider);
    if (tool) rows.push(["audio", t("det.works_on"), t(m.offers.some((o) => o.inputs?.videos) ? "det.on_sound_clip" : "det.on_sound")]);
    if (voices > 1) rows.push(["speech", t("det.voices"), fmtNum(voices)]);
    if (!tool || langs.length) rows.push(["globe", t("det.languages"), langs.length === 1 ? langName(langs[0]) : langs.length ? fmtNum(langs.length) : t("det.lang_text")]);
    if (m.offers.some((o) => o.params.second_voice)) rows.push(["stack", t("det.two_voices"), t("det.yes")]);
    const lim = Math.max(0, ...m.offers.map(textLimit));
    if (lim && !tool) rows.push(["edit", t("det.text"), t("fact.chars", { n: fmtNum(lim) })]);
  } else if (m.kind === "image") { const refs = refsOf(m); rows.push(["photos", t("det.photos_in"), needsImage(m) ? t("det.photos_need", { n: refs }) : refs ? t("det.up_to", { n: refs }) : t("det.none")]); }
  else {
    const fr = framesOf(m), refs = refsOf(m);
    if (fr) rows.push(["frames", t("det.frames"), t(fr > 1 ? "det.first_last" : "det.first")]);
    if (refs) rows.push(["photos", t("det.refs"), t("det.up_to", { n: refs })]);
    if (needsVideo(m)) rows.push(["film", t("det.clip"), t("det.clip_need")]);
    if (needsSound(m)) rows.push(["audio", t("det.sound_in"), t("det.sound_need")]);
  }
  if (m.traits?.faces) rows.push(["warn", t("det.people"), t(m.traits.faces === "adults" ? "det.people_adults" : "det.people_no")]);
  const r = resRangeOf(m.offers); if (r) rows.push(["res", t("det.resolution"), r[0] === r[1] ? r[0] : `${r[0]} – ${r[1]}`]);
  const ar = union(m, "aspect_ratio"), sz = union(m, "size");
  if (ar.length || sz.length) rows.push(["ratio", t("det.ratios"), ar.length ? (ar.includes("auto") ? t("det.ratios_auto", { n: ar.filter((x) => x !== "auto").length }) : String(ar.length)) : String(sz.length)]);
  if (m.kind === "speech") { /* a voice has no shape, length or count of results to say */ }
  else if (m.kind === "video") {
    const d = durRangeOf([m]); if (d) rows.push(["clock", t("det.length"), d[0] === d[1] ? t("unit.s", { n: d[0] }) : t("fact.len", { a: d[0], b: d[1] })]);
    rows.push([hasAudio(m) ? "audio" : "mute", t("det.sound"), t(hasAudio(m) ? "det.yes" : "det.no")]);
  } else {
    const n = Math.max(0, ...m.offers.map((o) => o.params.n?.max || 0));
    rows.push(["stack", t("det.at_once"), n > 1 ? t("det.at_once_n", { n }) : t("det.at_once_one")]);
  }
  rows.push(["key", t("det.keys"), m.offers.map((o) => h("span", { class: "prov" }, provMark(o.provider), PNAME[o.provider] || o.provider))]);
  const sets = [...new Set(m.offers.flatMap(fieldsOf))];
  if (sets.length) rows.push(["sliders", t("det.settings"), fmtList(sets.map(label))]);
  const more = [...(m.offers.some(makesGif) ? [t("val.gif")] : []), ...switchesOf(m.id).map(toolName)];
  if (more.length) rows.push(["spark", t("det.also"), fmtList(more)]);
  const isCur = cur === asRun(m).id, why = fit(m), many = f.vars.length > 1;
  const sub = [f.maker, f.vers.length > 1 ? t("pick.versions", { n: vs.filter((v) => !v.tool).length || vs.length }) : ""].filter(Boolean).join(" · ");
  return h("div", { class: "det" },
    h("div", { class: "dhead" }, lg(famLogo(f), f.maker, "l"), h("div", {}, h("h4", {}, f.title), h("div", { class: "mk" }, sub))),
    vs.length > 1 ? vlist(f, sel, pickIt) : null,
    dep ? h("p", { class: "dwarn" }, ic("clock"), h("span", {}, dep.text))
      : sel.by ? h("p", { class: "dwarn" }, ic("clock"), h("span", {}, spaced(t("var.outdated", { v: sel.by.label })), h("button", { type: "button", class: "link-t", onclick: () => pickIt(sel.by) }, t("pick.see", { v: sel.by.label })))) : null,
    // The provider's description is English, and stays out of a page in
    // another language; the facts and the variants' notes are in its words.
    m.description && lang === "en" ? h("p", { class: "ddesc", dir: "auto" }, m.description) : null,
    h("div", { class: "dl" }, rows.map(([i, k, v]) => h("div", {}, h("span", {}, ic(i), k), h("span", {}, v)))),
    f.old.length ? h("p", { class: "dold" }, t("pick.old") + " ", f.old.map((v, i) => [i ? ", " : "", h("button", { type: "button", "aria-pressed": String(v.id === sel.id), title: t("pick.newer", { v: v.by.label }), onclick: () => pickIt(v) }, h("bdi", {}, v.label))])) : null,
    h("button", { type: "button", class: "choose", disabled: isCur, onclick: (e) => choose(sel, e.currentTarget.closest(".det")) },
      isCur ? t("pick.chosen") : (many ? t("pick.choose_v", { v: sel.label }) : t("pick.choose")) + (why ? ` (${why})` : "")));
}
