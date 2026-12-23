// The model picker: recommended models first, then every family, by company,
// by price or by strength, with a search. On a wide screen the family under
// the pointer shows its card on the right.
import { $, $$, h, ic, isWide, keepFocus } from "./dom.js";
import { anim, rise, opt, placeSegs, placeSeg, fly, ticker, DUR } from "kit:motion.js";
import { t, fmtNum, fmtList, byName, lang, spaced } from "./i18n.js";
import { C, PNAME, vname, homeOf, toolName, famText, famLogo, lg, provMark, deprecation, textless, abilities, extras, purpose, badges, said } from "./catalog.js";
import { S, M, asRun, images, sources, payOf, keyOk, settings, altItem, misfit, famMisfit, refuses, going } from "./state.js";
import { minEl, lowest, need, priceText, onPrices } from "./price.js";
import { openSheet, closeSheets, tips } from "./ui.js";
import { act, render, setModel } from "./composer.js";
import { rankyFact, fieldsOf, placeIn, byPlace, bestTitle, noPlace, placeOf, placeShort, placeText, ENOUGH } from "./ranky.js";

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
// Sorting changes the groups as well as their order. Moving every row
// between both grids forces two full layouts and makes unrelated rows cross.
function listUpdate(fn) {
  keepFocus(fn);
  anim($("#pkrows"), [{ opacity: .7, transform: "translateY(4px)" }, { opacity: 1, transform: "none" }]);
}

let searchFrame = 0;
function search() {
  if (searchFrame) return;
  searchFrame = requestAnimationFrame(() => {
    searchFrame = 0;
    const value = $("#pksearch").value;
    if (value === query) return;
    query = value;
    S.hover = null;
    clearTimeout(hoverT);
    // Keep the search field in place. Measuring every old and new row on
    // every keystroke is more work than painting the matches.
    renderPicker();
    anim($("#pkrows"), [{ opacity: .8 }, { opacity: 1 }], { duration: DUR.xs });
  });
}
function closed() {
  FOR = null;
  drawing++;
  cancelAnimationFrame(searchFrame);
  searchFrame = 0;
  clearTimeout(hoverT);
  $("#pkrows").removeAttribute("aria-busy");
  $("#pkrows").replaceChildren();
  $("#pkd").replaceChildren();
  detFam = null;
  pendingSort = false;
}

function rowsBox() { const b = h("div", { id: "pkrows" }); tips(b); return b; }
export function mountPicker() {
  return h("section", { class: "sheet wide", id: "picker", hidden: true, "aria-label": t("pick.label"), role: "dialog", "aria-modal": "true", onclosed: closed },
    h("header", { role: "none" }, h("h3", { id: "pickTitle" }), h("button", { type: "button", class: "x", "data-close": "" }, t("pick.done"))),
    h("div", { class: "body" }, h("div", { class: "pk" },
      h("div", { class: "pkl" },
        h("div", { class: "pktools" },
          h("input", { class: "search", id: "pksearch", type: "search", placeholder: t("pick.search"), "aria-label": t("pick.search_label"), autocomplete: "off", "data-first": "",
            oninput: search }),
          h("div", { class: "seg", id: "pksort", role: "radiogroup", "aria-label": t("pick.order"), "data-seg": "sort", "data-dur": DUR.m })),
        rowsBox()),
      h("div", { class: "pkd", id: "pkd" }))));
}

// The cheapest way to run a model now: by the person's working keys if they have any for it.
function bestItems(m0) {
  const m = asRun(m0);
  const ps = m.offers.map((o) => o.provider), mine = ps.filter(keyOk);
  return (S.signed && mine.length ? mine : ps).map((p) => altItem(m, p, settings(m, p, {})));
}
// The form goes first. Only warm its recommendations, and only after
// the first paint. The remaining rows ask as they come into the picker.
export function prefetchPicker() {
  const warm = () => {
    if (document.hidden || S.view !== "create" || !$("#picker").hidden) return;
    const key = K() === "image" && images().length > 5 ? "many_photos" : K();
    for (const id of C.recommend[key] || []) {
      const m = C.byId[id];
      if (m && C.famOf[id] && !refuses(m)) bestItems(m).forEach(need);
    }
  };
  if (window.requestIdleCallback) requestIdleCallback(warm);
  else setTimeout(warm, 0);
}

// o is the settings' choice of a default; the composer's buttons pass their click.
export function openPicker(o) {
  o = o?.pick ? o : null;
  FOR = o;
  field = fieldNow();
  S.info = null; S.hover = null; S.detVar = {}; query = "";
  $("#pksearch").value = "";
  $("#pickTitle").textContent = t(o ? (o.kind === "video" ? "prefs.def_pick_video" : "prefs.def_pick_image") : S.kind === "video" ? "pick.video" : S.kind === "speech" ? "pick.speech" : "pick.image");
  // Built while hidden, so the sheet is laid out once, with its new rows.
  renderSort(false);
  renderPicker({ fresh: true });
  // With a mouse and a keyboard the search has the focus, to type in at
  // once; on a touch screen it would bring up the keyboard over the list.
  openSheet("#picker", { back: o?.back, focus: matchMedia("(pointer: fine)").matches ? "#pksearch" : null });
  // Batch the layout reads in the next frame. Measuring segment
  // widths here would synchronously lay out the entire sheet on the tap.
  requestAnimationFrame(() => {
    if ($("#picker").hidden) return;
    $("#picker .body").scrollTop = 0;
    placeSegs($("#picker"));
  });
}
// What the list goes by. By strength it goes by a field of ranky's board, chosen as the picker opens: without one the
// option is not there, and a list that went by strength before goes by maker until it is.
let field = "";
const order = () => (S.sort === "best" && !field ? "maker" : S.sort);
function fieldNow() {
  const fams = C.FAM.filter((f) => f.kind === K() && !f.util && shown(f).length);
  const draft = FOR ? {} : { photo: images().length > 0, clip: sources().length > 0 };
  return fieldsOf(K(), draft).find((x) => fams.filter((f) => topOf(f, x)).length >= ENOUGH) || "";
}
function renderSort(place = true) {
  const orders = [["maker", "grid", t("pick.by_maker")], ["price", "sort", t("pick.cheaper")]];
  if (field) orders.push(["best", "bars", t("pick.best")]);
  $("#pksort").replaceChildren(...orders.map(([k, i, l]) =>
    opt({ key: "sort", v: k, on: order() === k, pick: () => listUpdate(() => { S.sort = k; S.detVar = {}; renderSort(); renderPicker(); }) }, ic(i), l)));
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
function clearSearch() { const input = $("#pksearch"); input.value = ""; search(); input.focus(); }
const focusId = () => (FOR ? FOR.cur : M()?.id);
let pendingSort = false;
function lowUsd(f) {
  return Math.min(...shown(f).map((v) => {
    const items = bestItems(v.m), e = lowest(items);
    if (!e) { pendingSort = true; items.forEach(need); }
    return !e || e.kind === "unknown" ? Infinity : e.usd;
  }));
}
// A price sort may be the first view of a kind. Reorder once the missing
// quotes arrive, without moving the row under a keyboard user's focus.
onPrices(() => {
  if (!pendingSort || $("#picker").hidden || order() !== "price") return;
  const before = found.slice();
  pendingSort = false;
  const prices = new Map(before.map((f) => [f, lowUsd(f)]));
  if (pendingSort) return;
  const outOfOrder = before.some((f, i) => {
    const prev = before[i - 1];
    return prev && !!f.util === !!prev.util && !!f.fromFile === !!prev.fromFile && prices.get(f) < prices.get(prev);
  });
  if (outOfOrder) listUpdate(() => renderPicker());
});

let drawing = 0;
function renderPicker(o = {}) {
  const box = $("#pkrows"), wide = isWide(), ql = query.trim().toLowerCase(), by = order();
  const fams = C.FAM.filter((f) => f.kind === K() && (!ql || famText(f).includes(ql)) && shown(f).length);
  found = [];
  pendingSort = false;
  // Each row is drawn by a function of its own: a list just opened draws them a few at a time.
  const rows = [], row = (f) => () => famRow(f, wide), ghead = (k, icon, title, cnt, cls = "") => h("div", { class: "ghead" + cls, "data-k": "g-" + k }, icon, title, cnt ? h("span", { class: "cnt" }, cnt) : null);
  // A group of the list in the order of makers: its name is a cell beside its rows, as tall as they are,
  // without its mark: the rows have theirs, most often the same one.
  const group = (k, title, fs) => {
    rows.push(() => h("div", { class: "ghead side", "data-k": "g-" + k, style: { "--n": fs.length } }, h("span", {}, title)),
      ...fs.map((f, i) => () => { const el = famRow(f, wide); el.classList.toggle("first", !i); return el; }));
  };
  const count = (fs) => fmtNum(fs.reduce((a, f) => a + rowOf(f).length, 0));
  if (!ql) {
    const many = !FOR && S.kind === "image" && images().length > 5;
    const recKey = many ? "many_photos" : K();
    const rec = (C.recommend[recKey] || []).map((id) => C.byId[id]).filter((m) => m && C.famOf[m.id] && (FOR || !refuses(m)));
    if (rec.length) rows.push(() => ghead("rec", ic("spark"), many ? t("pick.rec_photos", { n: images().length }) : t("pick.rec")),
      () => h("div", { class: "recs", "data-k": "recs" }, rec.map((m) => recCard(m, wide))));
  }
  // The models that only work on a file of the person's and belong to no other: after every maker.
  const makes = fams.filter((f) => !f.util), utils = fams.filter((f) => f.util);
  const makers = (fs) => [...new Set(fs.map((f) => f.maker))].sort(byName).map((mk) => [mk, fs.filter((f) => f.maker === mk).sort((a, b) => a.fromFile - b.fromFile || a.order - b.order)]);
  if (by === "price") {
    const low = new Map(fams.map((f) => [f, lowUsd(f)]));
    const byPrice = (a, b) => a.fromFile - b.fromFile || low.get(a) - low.get(b), sorted = makes.sort(byPrice);
    utils.sort(byPrice);
    found = [...sorted];
    if (sorted.length) rows.push(() => ghead("all", ic("sort"), ql ? t("pick.found") : t("pick.cheap_first"), count(sorted)), ...sorted.map(row));
  } else if (by === "best") {
    // The models the field does not rank come after those it does, as the makers' list has them.
    const tops = byPlace(makes.map((f) => topOf(f)).filter(Boolean).map((x) => ({ ...x, name: vname(x.v.m), usd: lowest(bestItems(x.v.m))?.usd })));
    const ranked = tops.map((x) => x.f), rest = makers(makes.filter((f) => !ranked.includes(f))).flatMap(([, fs]) => fs);
    found = [...ranked, ...rest];
    if (tops.length) rows.push(() => ghead("all", ic("bars"), h("span", {}, bestTitle(tops[0].p, tops[0].v.m)), placeOf(tops[0].p), " placed"), ...tops.map((x) => () => famRow(x.f, wide, x)));
    if (rest.length) rows.push(() => ghead("none", null, noPlace(field), count(rest), " quiet"), ...rest.map(row));
  } else {
    if (ql && fams.length) rows.push(() => ghead("all", ic("search"), t("pick.found"), count(fams)));
    for (const [mk, fs] of makers(makes)) {
      found.push(...fs);
      group("m-" + mk, mk, fs);
    }
  }
  if (utils.length) {
    found.push(...utils);
    if (by !== "maker") rows.push(() => ghead("tools", ic("sliders"), t("pick.tools_" + K()), count(utils)), ...utils.map(row));
    else group("tools", t("pick.tools_" + K()), utils);
  }
  if (!fams.length) rows.push(() => h("div", { class: "pkempty", "data-k": "none" }, h("p", {}, t("pick.nothing", { q: query.trim() })),
    h("button", { type: "button", class: "x", onclick: clearSearch }, ic("close"), t("pick.reset"))));
  box.classList.toggle("sided", by === "maker");
  // If prices catch up while tabbing through the list, keep the focused
  // row in the same update so keepFocus can restore it synchronously.
  const now = ++drawing, staged = !box.contains(document.activeElement);
  const first = rows.splice(0, staged ? 5 : rows.length).map((f) => f());
  box.replaceChildren(...first);
  box.setAttribute("aria-busy", String(!!rows.length));
  // The rest comes after the sheet's first frame, below what is in sight.
  const more = () => {
    if (now !== drawing) return;
    const end = performance.now() + 4, chunk = [];
    do { chunk.push(rows.shift()()); } while (rows.length && chunk.length < 8 && performance.now() < end);
    box.append(...chunk);
    if (rows.length) requestAnimationFrame(() => setTimeout(more));
    else box.setAttribute("aria-busy", "false");
  };
  if (rows.length) requestAnimationFrame(() => setTimeout(more));
  if (o.fresh) rise(first.slice(0, 5), { y: 5, step: 14, delay: 16, dur: DUR.s });
  renderDetail();
}

// A voice is priced by its text (or a thousand characters before there is one).
function perWord(f) {
  if (f.kind === "image") return t("pick.per_image");
  if (f.kind !== "speech") return t("pick.per_video");
  return t(S.said ? "pick.per_text" : "pick.per_1k");
}
// A row is its models, and is priced by them: a tool of the row (an edit, an upscale) works on a file of the
// person's.
// A price per second or per minute (state.js, runItem) says so on the line under it, not beside the figure.
function rowOf(f) {
  const all = shown(f), own = all.filter((v) => !v.tool);
  return own.length ? own : all;
}
// The version a row picks: the one of it that is on or was last, else the one it opens on.
function pickOf(f) {
  const vs = rowOf(f), cur = focusId(), want = homeOf(C.famOf[cur] === f ? cur : S.lastVar[f.idx]) || f.def;
  return vs.includes(want) || (f.old.includes(want) && ok(want)) ? want : vs.includes(f.def) ? f.def : vs[0];
}
// By strength a row stands by its best placed version among those that take what is attached, and picks that one, at
// its price. An outdated version counts only while it is the one the row would pick. Null without a place.
function topOf(f, by = field) {
  const best = (vs) => vs.map((v) => ({ f, v, p: placeIn(v.m, by) })).filter((x) => x.p).sort((a, b) => a.p.place - b.p.place)[0];
  const vs = rowOf(f), fits = vs.filter((v) => !fit(v.m));
  return best(fits.length ? fits : vs) || best([pickOf(f)]) || null;
}
function famPrice(f, id, items = rowOf(f).flatMap((v) => bestItems(v.m))) {
  const unit = { text: (e, el) => {
    // The title already names images. Keep the unit for screen readers
    // and always spell out time prices, discounts and missing prices.
    el.classList.toggle("sr", f.kind === "image" && e.kind !== "unknown" && !e.discount && !e.per_s && !e.per_min);
    return e.kind === "unknown" ? t("pick.no_price") : (e.discount ? "−" + Math.round(e.discount * 100) + "% · " : "") + (e.per_s ? t("pick.per_s") : e.per_min ? t("pick.per_min") : perWord(f));
  }, wait: "" };
  return h("span", { class: "fprice", id }, h("b", {}, minEl(items, { text: (e) => priceText({ ...e, per_s: false, per_min: false }) })), h("small", {}, minEl(items, unit)));
}
function recCard(m, wide) {
  const f = C.famOf[m.id], why = fit(m);
  return h("button", { type: "button", class: "rcard" + (why ? " dim" : ""), "aria-current": String(homeOf(focusId())?.id === m.id), onclick: (e) => choose(C.varOf[m.id], e.currentTarget), onpointermove: hoverFam(f, wide, m.id), onfocus: focusFam(f, m.id) },
    lg(famLogo(f), f.maker), h("span", { class: "nm" }, vname(m)), h("span", { class: "why" }, why || badges(asRun(m), payOf(asRun(m)))), famPrice(f, null, bestItems(m)));
}
// A family named as its maker, with one model of it on offer, goes by the model: "Fish Audio" twice says less than "S3 Pro".
const nameOf = (f) => { const vs = versions(f); return f.title === f.maker && vs.length === 1 ? vname(vs[0].m) : f.title; };
// A family is one row: the whole row picks it, the variants are pills inside it.
// A screen reader hears the row's button with what the row shows, its facts
// and its price, and a pill as the variant's whole name with its price.
// By strength, top is the version it stands by (topOf): the row goes by that model's name and price, with its place.
function famRow(f, wide, top) {
  // A tool of the row (an edit, an extension, an upscale) is chosen once the
  // row is, in the composer and the row's detail, never in the list: the row
  // says that it has them.
  const cur = focusId(), home = homeOf(cur)?.id, mine = C.famOf[cur] === f, all = shown(f), id = "pk" + f.idx;
  const why = f.util && !S.files.length ? "" : famFit(f), vs = rowOf(f);
  // The row picks the model itself: a tool of it that is on goes off.
  const pick = top?.v || pickOf(f);
  const sub = why ? [ic("warn"), why] : f.util && f.def.note ? f.def.note : purpose(pick.m);
  // The badges are those of the model the row picks; a tool in a group of its own is said by its note.
  const caps = f.util ? null : badges(pick.m, payOf(pick.m));
  if (caps) { caps.id = id + "-caps"; caps.onclick = (e) => e.currentTarget.closest(".frow").querySelector(".fhit").click(); }
  // By strength an outdated version is here for its own place: it may have one before the version that followed it does.
  const by = order(), at = (v) => (by === "best" ? placeIn(v.m, field) : null);
  const olds = by === "price" || query.trim() ? oldShown(f) : by === "best" ? oldShown(f).filter(at) : [];
  // A pill's price is written when the pill gets the focus, where it is
  // heard: the picker opens without a price to keep for every variant. An
  // outdated variant says so before it, as its title says to the mouse.
  const prices = [];
  const pill = (v, old) => {
    const say = h("span", { id: `${id}-v${prices.length}` }), show = focusFam(f, v.id);
    const was = old ? h("span", { id: say.id + "-old" }, t("pick.newer", { v: v.by.label })) : null;
    const p = at(v), place = p ? h("span", { id: say.id + "-pl" }, placeText(p)) : null;
    prices.push(say, was, place);
    return h("button", { type: "button", class: "pill" + (old ? " old" : ""), "aria-pressed": String(v.id === home), "aria-label": vname(v.m), "aria-describedby": [was, place, say].filter(Boolean).map((x) => x.id).join(" "), title: was?.textContent ?? null,
      onclick: () => choose(v, $(`#pkrows [data-k="fam-${f.idx}"]`)), onpointermove: old ? null : hoverFam(f, wide, v.id),
      onfocus: () => { if (!say.firstChild) say.append(minEl(bestItems(v.m))); show(); } }, h("bdi", {}, v.label), p ? h("small", {}, placeShort(p)) : null);
  };
  const pills = all.filter((v) => !v.tool);
  const vars = pills.length > 1 || olds.length ? h("div", { class: "fvars" }, pills.length > 1 ? pills.map((v) => pill(v, false)) : null, olds.map((v) => pill(v, true))) : null;
  const name = top?.name || nameOf(f), hover = hoverFam(f, wide, top?.v.id);
  // The card is of the model whose place the row shows, except over the versions, which show their own.
  return h("div", { class: "frow" + (why ? " dim" : "") + (top ? " placed" : ""), "aria-current": String(mine), "data-k": "fam-" + f.idx, onpointermove: (e) => { if (!top || !e.target.closest(".fvars")) hover(e); } },
    h("button", { type: "button", class: "fhit", "aria-label": t("pick.choose_name", { name }), "aria-describedby": [top ? id + "-pl" : "", sub && sub.length ? id + "-sub" : "", caps ? id + "-caps" : "", id + "-pr"].filter(Boolean).join(" "),
      onclick: (e) => choose(pick, e.currentTarget.parentNode), onfocus: focusFam(f, top?.v.id) }),
    lg(famLogo(f), f.maker), h("span", { class: "fbody" }, h("span", { class: "nm" }, name), sub && sub.length ? h("span", { class: "fsub" + (why ? " why" : ""), id: id + "-sub" }, sub) : null, caps),
    famPrice(f, id + "-pr", top ? bestItems(top.v.m) : undefined),
    top ? h("span", { class: "fplace", id: id + "-pl" }, h("b", { "aria-hidden": "true" }, placeShort(top.p)), h("span", { class: "sr" }, placeText(top.p))) : null, vars, prices.length ? h("span", { hidden: true }, prices) : null);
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
  if (!$("#picker").hidden) placeSegs(box);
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
  const vs = versions(f), sel0 = (want && C.famOf[want] === f && homeOf(want)) || (C.famOf[cur] === f && homeOf(cur)) || (order() === "best" && topOf(f)?.v) || f.def;
  const sel = ok(sel0) || !vs.length ? sel0 : vs[0], m = sel.m;
  const pickIt = (v) => { S.detVar[f.idx] = v.id; if (S.info == null) S.hover = f.idx; renderDetail(); rise($("#pkd .dl")?.children || [], { y: 4, step: 18, dur: DUR.s }); };
  const rows = [], dep = deprecation(m);
  if (vs.length < 2) rows.push([t("det.price_now"), minEl(bestItems(m))]);
  // Through the payment the composer has for it, as its badges in the list.
  const pay = payOf(m), { takes, gives } = abilities(m, pay), more = extras(m, pay, vs.length > 1);
  if (takes.length) rows.push([t("det.takes"), said(takes)]);
  if (gives.length) rows.push([t("det.gives"), said(gives)]);
  if (more.length) rows.push([t("det.also"), more.map((x) => h("span", { class: "fact" }, x))]);
  if (m.traits?.faces) rows.push([t("det.people"), t(m.traits.faces === "adults" ? "det.people_adults" : "det.people_no")]);
  rows.push([t("det.keys"), m.offers.map((o) => h("span", { class: "prov" }, provMark(o.provider), PNAME[o.provider] || o.provider))]);
  const place = rankyFact(m);
  if (place) rows.push(place);
  const isCur = cur === asRun(m).id, why = fit(m), many = f.vars.length > 1;
  const sub = [f.maker, f.vers.length > 1 ? t("pick.versions", { n: vs.filter((v) => !v.tool).length || vs.length }) : ""].filter(Boolean).join(" · ");
  return h("div", { class: "det" },
    h("div", { class: "dhead" }, lg(famLogo(f), f.maker, "l"), h("div", {}, h("h4", {}, nameOf(f)), h("div", { class: "mk" }, sub))),
    vs.length > 1 ? vlist(f, sel, pickIt) : null,
    dep ? h("p", { class: "dwarn" }, ic("clock"), h("span", {}, dep.text))
      : sel.by ? h("p", { class: "dwarn" }, ic("clock"), h("span", {}, spaced(t("var.outdated", { v: sel.by.label })), h("button", { type: "button", class: "link-t", onclick: () => pickIt(sel.by) }, t("pick.see", { v: sel.by.label })))) : null,
    // The provider's description is English, and stays out of a page in
    // another language; the facts and the variants' notes are in its words.
    m.description && lang === "en" ? h("p", { class: "ddesc", dir: "auto" }, m.description) : null,
    h("div", { class: "dl" }, rows.map(([k, v]) => h("div", {}, h("span", {}, k), h("span", {}, v)))),
    f.old.length ? h("p", { class: "dold" }, t("pick.old") + " ", f.old.map((v, i) => [i ? ", " : "", h("button", { type: "button", "aria-pressed": String(v.id === sel.id), title: t("pick.newer", { v: v.by.label }), onclick: () => pickIt(v) }, h("bdi", {}, v.label))])) : null,
    h("button", { type: "button", class: "choose", disabled: isCur, onclick: (e) => choose(sel, e.currentTarget.closest(".det")) },
      isCur ? t("pick.chosen") : (many ? t("pick.choose_v", { v: sel.label }) : t("pick.choose")) + (why ? ` (${why})` : "")));
}
