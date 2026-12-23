// Voices (docs/design.md, Voice): the names and languages of a model's
// voices, their samples, the sheet a voice is picked in after hearing it, and
// the player of a voice framy made. A sample plays from framy's own address,
// which sends the browser on to the file in R2; one plays at a time.
import { $, h, ic, keepFocus, isPhone } from "./dom.js";
import { anim, rise, motion, opt, placeSegs, DUR, WAVE, EASE, SPRING } from "kit:motion.js";
import { t, lang as pageLang, fmtNum, fmtRegion, byName } from "./i18n.js";
import { api } from "./api.js";
import { openSheet, closeSheets } from "./ui.js";
import { fmtClock } from "./player.js";
import { voiceName, voiceLang, langName } from "./catalog.js";

/* The samples of a model: GET /api/voice-samples, read once a page. A list
   that did not come is asked again the next time it is needed, a minute on:
   a render on its failure would ask at once, and again, without end. */
const samples = new Map(); // model id -> {list, by} once read
const reading = new Map(); // model id -> promise
const failed = new Map(); // model id -> when it may be asked again
const SAMPLES_RETRY_MS = 60e3;
export const samplesOf = (model) => samples.get(model) || null; // {list, by, known}
export function needSamples(model, then) {
  if (!model || samples.has(model)) return samples.get(model) || null;
  if (Date.now() < (failed.get(model) || 0)) return null;
  if (!reading.has(model)) {
    reading.set(model, api("/api/voice-samples?model=" + encodeURIComponent(model)).then((r) => {
      const list = Array.isArray(r?.samples) ? r.samples : [];
      samples.set(model, { list, by: new Map(list.map((s) => [s.voice, s])), known: new Map((r?.voices || []).map((k) => [k.voice, k])) });
      failed.delete(model);
    }, () => { failed.set(model, Date.now() + SAMPLES_RETRY_MS); }).finally(() => { reading.delete(model); for (const fn of waiters.splice(0)) fn(); }));
  }
  if (then) waiters.push(then);
  return null;
}
const waiters = [];

// A voice by its name: the one framy knows it by, else the sample's own.
export const nameOf = (m, id) => {
  const smp = samplesOf(m?.id), k = String(id);
  return voiceName(m, id, smp?.known.get(k)?.name || smp?.by.get(k)?.name || "");
};

// The name as an element that corrects itself: a library's voice (Fish) is an id until its list is read. An id no
// list names shows as its beginning.
export function voiceEl(m, id) {
  const el = h("span", { class: "vname", dir: "auto" }), short = (x) => (/^[0-9a-f]{24,}$/i.test(x) ? x.slice(0, 8) + "…" : x);
  const paint = () => { const read = needSamples(m?.id, paint), name = m ? nameOf(m, id) : String(id); el.textContent = read ? short(name) : /^[0-9a-f]{24,}$/i.test(name) ? "…" : name; };
  paint();
  if (el.textContent === "…" && !reading.has(m?.id)) el.textContent = short(String(id));
  return el;
}

/* The voices of an offer, in order: the setting's own values, or, where the
   voice is free text (Fish), the voices framy has samples of. Each with what
   its maker says it is like: language, gender, age, tones and uses. */
export function voicesOf(m, o, name = "voice") {
  const p = o?.params?.[name];
  if (!p) return [];
  const smp = samplesOf(m.id);
  const ids = p.type === "enum" ? p.values.map(String) : (smp?.list || []).map((s) => s.voice);
  return ids.map((id) => {
    const s = smp?.by.get(id), k = smp?.known.get(id);
    return { id, name: voiceName(m, id, k?.name || s?.name || ""), lang: k?.language || voiceLang(m, id), group: s?.group || "", full: s?.name || "", desc: k?.description || s?.description || "",
      gender: k?.gender || "", age: k?.age || "", tones: k?.tones || [], uses: k?.uses || [], pop: k?.popularity || 0, sample: s || null };
  });
}
// A list of tones as the language sets its commas.
const COMMA = { ar: "، ", zh: "、", ja: "、" };
const listed = (xs) => xs.join(COMMA[pageLang] || ", ");
const capital = (s) => s.slice(0, 1).toLocaleUpperCase(pageLang) + s.slice(1);
const kin = (code) => code.split("-")[0];
// What a voice is like in the page's words: "female · young · soft, warm".
const likeOf = (v, n) => [v.gender && t("gender." + v.gender), v.age && t("age." + v.age), v.tones && listed(v.tones.slice(0, n).map((x) => t("tone." + x)))].filter(Boolean);
export const voiceLike = (v) => likeOf(v, 3).join(" · ");

/* Playing a sample: one element for the page, and the button that started it
   says Stop until it ends. A second press, or another sample, stops it. */
let audio = null, playing = null;
function stopSample() {
  if (!audio) return;
  audio.pause();
  const b = playing;
  playing = null;
  if (b) { paintPlay(b, false); if (b._bar) b._bar.style.transform = "scaleX(0)"; }
}
function paintPlay(b, on) {
  const label = t(on ? "voice.stop" : "voice.play", { name: b._name });
  b.replaceChildren(ic(on ? "stop" : "play"));
  b.setAttribute("aria-label", label); b.title = label;
  b.setAttribute("aria-pressed", String(on));
  b.classList.toggle("on", on);
  if (b._row) paintRow(b._row, on);
}
// The row of the voice that plays, wherever the list drew it last.
function paintRow(id, on) {
  const el = [...($("#vrows")?.children || [])].find((x) => x.dataset.k === "v-" + id)?.querySelector(".vplay");
  if (!el) return;
  el.classList.toggle("on", on);
  el.replaceChildren(ic(on ? "stop" : "play"));
}
function toggleSample(b, s) {
  if (playing === b) { stopSample(); return; }
  stopSample();
  if (!audio) {
    audio = new Audio();
    audio.preload = "none";
    audio.addEventListener("ended", stopSample);
    audio.addEventListener("error", () => { const p = playing; stopSample(); if (p) { p.disabled = true; p.title = p._lost || t("voice.no_sample"); } });
  }
  audio.src = s.url;
  playing = b;
  paintPlay(b, true);
  audio.play().catch(() => stopSample());
  if (b._bar) requestAnimationFrame(track);
}
// How far the sample has played, under the voice that plays.
function track() {
  const bar = playing?._bar;
  if (!bar?.isConnected) return;
  bar.style.transform = `scaleX(${audio.duration > 0 ? Math.min(1, audio.currentTime / audio.duration) : 0})`;
  requestAnimationFrame(track);
}
// The button that plays a voice's sample, or nothing where framy has none.
function sampleBtn(m, v) {
  const s = v.sample || samplesOf(m.id)?.by.get(v.id);
  if (!s) return null;
  const b = h("button", { type: "button", class: "vplay", onclick: (e) => { e.stopPropagation(); toggleSample(b, s); } });
  b._name = v.name;
  paintPlay(b, false);
  return b;
}
export const stopSamples = stopSample;
// Plays a voice framy made right in a list, with the samples' one element: url gives its link at the press, since
// links run out, and bar is drawn as far as it has played.
export function resultBtn(name, url, bar) {
  const b = h("button", { type: "button", class: "vplay", onclick: async (e) => {
    e.stopPropagation(); e.preventDefault();
    if (playing === b) { stopSample(); return; }
    const u = await url();
    if (u && b.isConnected) toggleSample(b, { url: u });
  } });
  b._name = name; b._bar = bar; b._lost = t("lib.gone");
  paintPlay(b, false);
  return b;
}

/* The sheet of voices: a search by name or by what a voice is like, filters
   where the makers say enough of their voices, and a row a voice. A press on a
   row plays the voice and marks it, and the foot of the sheet keeps the one
   marked with Choose; the sheet closed another way keeps it too. A model with
   Fish's library shows the maker's own voices apart from the community's. */
let SEL = null; // {m, o, name, cur, pick, none, back, mine}
let q = "", lang = "", gender = "", use = "", more = false, marked; // marked: the voice pressed and not yet given back
const STEP = 60; // rows drawn at once; the rest come with "more"
const FEW = 12; // a list this short needs no filters
const USES = ["narration", "teaching", "conversation", "social", "ads", "character", "news", "support"];
export function mountVoices() {
  return h("section", { class: "sheet", id: "voices", hidden: true, role: "dialog", "aria-modal": "true", "aria-labelledby": "voicesTitle",
    onclosed: () => { const s = SEL, id = marked; stopSample(); SEL = null; marked = undefined; if (s && id !== undefined) s.pick(id); } },
    h("header", { role: "none" }, h("h3", { id: "voicesTitle" }), h("button", { type: "button", class: "x", onclick: () => finish() }, t("pick.done"))),
    h("div", { class: "vtools" },
      h("input", { class: "search", id: "vsearch", type: "search", placeholder: t("voice.find"), "aria-label": t("voice.find"), autocomplete: "off", "data-first": "",
        oninput: (e) => { q = e.target.value; redraw(); } }),
      h("div", { class: "vfilters", id: "vfilters" },
        h("label", { class: "vlang", id: "vlangbox" }, ic("globe"), h("span", { class: "sr" }, t("voice.language")),
          h("select", { id: "vlang", "aria-label": t("voice.language"), onchange: (e) => { lang = e.target.value; redraw(); } }), ic("chevd")),
        h("div", { class: "seg vgen", id: "vgen", role: "radiogroup", "aria-label": t("voice.gender"), "data-seg": "vgen" })),
      h("div", { class: "vuses", id: "vuses", role: "group", "aria-label": t("voice.uses") })),
    h("div", { class: "body" },
      h("p", { class: "vnote", id: "vnote" }),
      h("div", { class: "vrows", id: "vrows", role: "radiogroup" })),
    h("footer", { class: "vdock", id: "vdock", hidden: true }));
}
const redraw = () => { more = false; keepFocus(drawVoices); $("#voices .body").scrollTop = 0; };
// o: {m, o (the offer), name, cur, chosen (the person picked cur), want (the language the voice is for), pick(id), none (a choice of no voice), back,
// mine: the voices the person keeps at the offer's provider, {list(), cur, provider, pick(id), add(), drop(voice, done)}}
export function openVoices(o) {
  SEL = o; q = ""; lang = null; gender = ""; use = ""; more = false; marked = undefined;
  $("#vsearch").value = "";
  $("#voicesTitle").textContent = t(o.name === "second_voice" ? "voice.title_second" : "voice.title");
  const sp = o.m.traits?.speaking || {}, n = (sp.languages || []).length;
  $("#vnote").textContent = sp.language_from === "voice" || n === 1 ? "" : n ? t("voice.any_lang", { n: fmtNum(n) }) : t("voice.lang_text");
  $("#vnote").hidden = !$("#vnote").textContent;
  drawVoices(); drawDock();
  openSheet("#voices", { back: o.back, focus: matchMedia("(pointer: fine)").matches ? "#vsearch" : null });
  placeSegs($("#voices"));
  $("#voices .body").scrollTop = 0;
  rise([...$("#vrows").children].slice(0, 12), { y: 5, step: 12, delay: 20, dur: DUR.s });
  needSamples(o.m.id, () => { if (SEL === o) { lang ||= null; keepFocus(() => { drawVoices(); drawDock(); }); } });
}
// The filters a list of voices can be sifted by: each only where the makers say it of enough voices to lose none by it.
function siftersOf(all) {
  const part = (f) => all.filter(f).length / (all.length || 1), langs = new Map();
  for (const v of all) if (v.lang) langs.set(kin(v.lang), (langs.get(kin(v.lang)) || 0) + 1);
  const many = all.length > FEW, some = (g) => all.some((v) => v.gender === g);
  return { langs: langs.size > 1 && part((v) => v.lang) >= 0.5 ? langs : new Map(), gender: many && some("female") && some("male") && part((v) => v.gender) >= 0.5,
    uses: many && part((v) => v.uses.length) >= 0.3 ? USES.filter((u) => all.some((v) => v.uses.includes(u))) : [] };
}
// The language the list opens on: that of the voice the person picked, else the one the voice is for, where enough
// voices speak it or where the voice decides the language.
function firstLang(all, langs) {
  const cur = SEL.chosen && all.find((v) => v.id === String(SEL.cur ?? ""));
  if (cur?.lang && langs.has(kin(cur.lang))) return kin(cur.lang);
  return langs.has(SEL.want) && (langs.get(SEL.want) > FEW || SEL.m.traits?.speaking?.language_from === "voice") ? SEL.want : "";
}
// Words are compared without case and accents: "теплый" finds "тёплый".
const plainText = (s) => String(s).toLocaleLowerCase().normalize("NFD").replace(/\p{M}/gu, "");
const split = (s) => plainText(s).split(/[\s,.;:·()]+/).filter(Boolean);
// Every word asked for is in the voice's name or id, or begins a word of what it is like ("male" is not in "female").
function fitsText(v, words) {
  if (!words.length) return true;
  v._names ||= plainText([v.name, v.full, v.id].join(" "));
  v._words ||= split([...likeOf(v), ...v.tones, v.gender, v.age, ...v.uses, ...v.uses.map((u) => t("vuse." + u)), v.lang && langName(v.lang), v.desc].join(" "));
  return words.every((w) => v._names.includes(w) || v._words.some((x) => x.startsWith(w)));
}
function drawVoices() {
  if (!SEL) return;
  const { m, o, name, none, mine } = SEL, words = split(q), cur = marked !== undefined ? marked : mine?.cur ? undefined : SEL.cur;
  const all = voicesOf(m, o, name), by = siftersOf(all);
  if (lang === null) lang = firstLang(all, by.langs);
  if (!by.langs.has(lang)) lang = "";
  const fits = (v, skip) => (!lang || kin(v.lang) === lang) && (!gender || v.gender === gender) && (skip || !use || v.uses.includes(use)) && fitsText(v, words);
  const list = all.filter((v) => fits(v)), ranked = all.some((v) => v.pop);
  // Popular first where the library counts it; elsewhere the voices that can be heard, then the ones their maker describes, each in the maker's order.
  const told = (v) => (v.sample ? 2 : 0) + (v.gender || v.age || v.tones.length || v.desc ? 1 : 0);
  if (ranked) list.sort((a, b) => b.pop - a.pop);
  else list.sort((a, b) => told(b) - told(a));
  const wide = all.filter((v) => fits(v, true));
  drawSifters(all, by, wide);
  // A region stands beside a voice only where the model's voices of the language differ in it.
  const regions = new Map();
  for (const v of all) if (v.lang) regions.set(kin(v.lang), (regions.get(kin(v.lang)) || new Set()).add(v.lang));
  const tongue = (v) => {
    if (!v.lang) return "";
    const at = regions.get(kin(v.lang)).size > 1 && v.lang.includes("-") ? fmtRegion(v.lang.split("-")[1]) : "";
    return [lang || regions.size < 2 ? "" : langName(kin(v.lang)), at].filter(Boolean).join(COMMA[pageLang] || ", ");
  };
  // The tones asked for stand first, so a row says why it is here.
  const hit = (x) => words.some((w) => split(t("tone." + x)).some((p) => p.startsWith(w)));
  const asked = (v) => (words.length ? { ...v, tones: [...v.tones.filter(hit), ...v.tones.filter((x) => !hit(x))] } : v);
  const rows = [], row = (v) => {
    const on = !(marked === undefined && mine?.cur) && String(cur ?? "") === v.id, plays = playing?._row === v.id;
    const facts = [...likeOf(asked(v), isPhone() ? 2 : 3), tongue(v)].filter(Boolean).join(" · ");
    return h("div", { class: "vrow" + (on ? " on" : ""), "data-k": "v-" + v.id },
      h("button", { type: "button", role: "radio", class: "vpick", "aria-checked": String(on), title: v.desc ? (v.desc.length > 300 ? v.desc.slice(0, 299).trimEnd() + "…" : v.desc) : null, onclick: () => mark(v) },
        v.sample ? h("span", { class: "vplay" + (plays ? " on" : ""), "aria-hidden": "true" }, ic(plays ? "stop" : "play")) : null,
        h("span", { class: "vt" }, h("span", { class: "vn" }, h("bdi", {}, v.name)), facts ? h("small", {}, facts) : null)));
  };
  // The person's own voices first: the ones kept at this provider, and a new one.
  const sifted = lang && lang !== firstLang(all, by.langs) || gender || use;
  if (mine && !sifted) rows.push(...mineRows(mine, q.trim().toLocaleLowerCase()));
  if (none && !words.length && !sifted) rows.push(h("div", { class: "vrow" + (cur == null && !mine?.cur ? " on" : ""), "data-k": "v-none" },
    h("button", { type: "button", role: "radio", class: "vpick", "aria-checked": String(cur == null && !mine?.cur), onclick: () => choose(null) }, h("span", { class: "vt" }, h("span", { class: "vn" }, t(none))))));
  // Fish's library: the maker's own voices apart from the ones people uploaded. Every sample has a group, so a maker with no community shows none.
  const groups = all.some((v) => v.group === "community") ? [["official", t("voice.official")], ["community", t("voice.community")], ["", t("voice.other")]] : [["", ""]];
  let shown = 0;
  for (const [g, title] of groups) {
    const gs = list.filter((v) => (groups.length > 1 ? (g ? v.group === g : v.group !== "official" && v.group !== "community") : true));
    if (!gs.length) continue;
    if (title) rows.push(h("div", { class: "ghead", "data-k": "vg-" + (g || "x") }, ic(g === "official" ? "spark" : "speech"), title,
      ranked && g === "community" ? h("small", {}, t("voice.popular")) : null, h("span", { class: "cnt" }, fmtNum(gs.length))));
    for (const v of gs) { if (!more && shown >= STEP) break; rows.push(row(v)); shown++; }
  }
  if (!more && list.length > STEP) rows.push(h("button", { type: "button", class: "morebtn", "data-k": "v-more", onclick: () => { more = true; keepFocus(drawVoices); } }, ic("plus"), t("voice.more", { n: fmtNum(list.length - STEP) })));
  if (!list.length) rows.push(h("p", { class: "vnote", "data-k": "v-empty" }, all.length ? t("voice.loosen") : t("voice.none_listed")));
  $("#vrows").setAttribute("aria-label", $("#voicesTitle").textContent);
  $("#vrows").replaceChildren(...rows);
}
function drawSifters(all, by, wide) {
  const sel = $("#vlang"), key = pageLang + [...by.langs].join();
  if (sel._key !== key) {
    sel._key = key;
    // The language the voice is for first, then the ones with most voices.
    const codes = [...by.langs.keys()].sort((a, b) => (b === SEL.want) - (a === SEL.want) || by.langs.get(b) - by.langs.get(a) || byName(langName(a), langName(b)));
    sel.replaceChildren(h("option", { value: "" }, t("voice.all_langs") + " · " + fmtNum(all.length)), ...codes.map((c) => h("option", { value: c }, capital(langName(c)) + " · " + fmtNum(by.langs.get(c)))));
  }
  sel.value = lang;
  $("#vlangbox").hidden = !by.langs.size;
  const gen = $("#vgen");
  gen.hidden = !by.gender;
  gen.replaceChildren(...(by.gender ? [["", "g_all"], ["female", "g_female"], ["male", "g_male"]] : []).map(([v, k]) =>
    opt({ key: "vgen", v, on: gender === v, pick: () => { gender = v; redraw(); } }, t("voice." + k))));
  if (!$("#voices").hidden) placeSegs($("#voices"));
  $("#vfilters").hidden = !by.langs.size && !by.gender;
  const box = $("#vuses"), at = box.scrollLeft;
  // A use every voice on the list is good for would sift nothing.
  const uses = by.uses.length < 2 ? [] : by.uses.map((u) => [u, wide.filter((v) => v.uses.includes(u)).length]).filter(([u, n]) => (n && n < wide.length) || u === use);
  box.hidden = !uses.length;
  box.replaceChildren(...uses.map(([u, n]) =>
    h("button", { type: "button", class: "vuse" + (use === u ? " on" : ""), "aria-pressed": String(use === u), "data-k": "vu-" + u, onclick: () => { use = use === u ? "" : u; redraw(); } }, t("vuse." + u), h("small", {}, fmtNum(n)))));
  box.scrollLeft = at;
}
// The foot of the sheet: the voice marked, its sample with how far it has played, and Choose.
function drawDock() {
  const box = $("#vdock"), { m, o, name, mine } = SEL, id = marked !== undefined ? marked : mine?.cur ? null : SEL.cur;
  const v = id == null ? null : voicesOf(m, o, name).find((x) => x.id === String(id));
  box.hidden = !v;
  if (!v) { box.replaceChildren(); return; }
  const bar = h("i"), b = sampleBtn(m, v), facts = [...likeOf(v, 5), listed(v.uses.map((u) => t("vuse." + u).toLocaleLowerCase(pageLang)).slice(0, 3))].filter(Boolean).join(" · ");
  if (b) { b._row = v.id; b._bar = bar; }
  box.replaceChildren(h("div", { class: "vprog", "aria-hidden": "true" }, bar), b || "", h("div", { class: "vt", "aria-live": "polite" }, h("span", { class: "vn" }, h("bdi", {}, v.name)), facts ? h("small", { title: v.desc || null }, facts) : null),
    h("button", { type: "button", class: "vgo", onclick: () => finish() }, t("voice.choose")));
}
// A press on a row: the voice is marked and heard; on the one that plays, it stops.
function mark(v) {
  const same = $("#vdock .vplay")?._row === v.id;
  if (!same) {
    stopSample();
    marked = v.id;
    for (const r of $("#vrows").children) {
      const on = r.dataset.k === "v-" + v.id;
      if (!r.classList.contains("vrow")) continue;
      r.classList.toggle("on", on);
      r.querySelector(".vpick").setAttribute("aria-checked", String(on));
    }
    drawDock();
  }
  const b = $("#vdock .vplay");
  if (b) toggleSample(b, v.sample);
}
// The sheet is done with: the voice marked is the run's.
function finish() {
  const s = SEL, id = marked;
  marked = undefined;
  stopSample();
  closeSheets();
  if (s && id !== undefined) s.pick(id);
}
function mineRows(mine, ql) {
  const list = mine.list().filter((v) => !ql || (v.name + " " + v.provider_voice_id).toLocaleLowerCase().includes(ql));
  const out = [h("div", { class: "ghead", "data-k": "vg-mine" }, ic("speech"), t("mine.title"), h("span", { class: "cnt" }, fmtNum(list.length)))];
  for (const v of list) {
    const on = mine.cur === v.id, nm = v.name || v.provider_voice_id;
    out.push(h("div", { class: "vrow mine" + (on ? " on" : ""), "data-k": "vm-" + v.id },
      h("button", { type: "button", role: "radio", class: "vpick", "aria-checked": String(on), onclick: () => { const s = SEL; marked = undefined; stopSample(); closeSheets(); s?.mine.pick(v.id); } },
        h("span", { class: "vt" }, h("span", { class: "vn" }, h("bdi", {}, nm)), v.name ? h("small", {}, h("bdi", {}, v.provider_voice_id)) : null)),
      h("button", { type: "button", class: "vplay vdrop", "aria-label": t("mine.delete_named", { name: nm }), title: t("mine.delete_named", { name: nm }),
        onclick: (e) => { e.stopPropagation(); mine.drop(v, () => keepFocus(drawVoices)); } }, ic("trash"))));
  }
  if (!ql) out.push(h("button", { type: "button", class: "morebtn vadd", "data-k": "vm-add", onclick: () => { stopSample(); mine.add(); } },
    ic("plus"), t(mine.provider === "gemini" ? "mine.add_gemini" : mine.provider === "elevenlabs" ? "mine.add_elevenlabs" : "mine.add_xai")));
  out.push(h("div", { class: "ghead", "data-k": "vg-model" }, ic("spark"), t("mine.model_voices")));
  return out;
}
function choose(id) {
  marked = id;
  finish();
}

// Still bars, the same for the same run each time, in swells as speech goes: a drawing of a voice, not its measure.
export function waveBars(seed, n) {
  let k = 7;
  for (const c of String(seed ?? "")) k = (k * 31 + c.codePointAt(0)) % 2147483647;
  const rnd = () => (k = (k * 48271) % 2147483647) / 2147483647, w = 4 + rnd() * 3, at = rnd() * 6;
  return Array.from({ length: n }, (_, i) => {
    const b = h("i"), swell = 0.35 + 0.65 * Math.abs(Math.sin(at + i / w));
    b.style.setProperty("--k", (0.14 + 0.86 * swell * (0.35 + 0.65 * rnd())).toFixed(3));
    return b;
  });
}

/* A voice being made: the bars of a player with a wave running along them,
   in place of a picture's frame and dots, since what comes is a sound. One
   element serves every render of the run, so the wave never restarts; with
   reduced motion the bars stand still. */
export function voiceWait(seed, n = 28) {
  const bars = h("span", { class: "vwave going", "aria-hidden": "true" }, waveBars(seed, n));
  if (motion()) [...bars.children].forEach((b, i) => b.animate([{ transform: "scaleY(.12)" }, { transform: "scaleY(1)" }, { transform: "scaleY(.12)" }],
    { duration: WAVE, easing: EASE, iterations: Infinity, delay: -WAVE * (n - i) / n }));
  return bars;
}
// The track of a voice is one line in every state (owner, 14 December 2026): a cell at the start, the bars, and what
// is said at the end. Before the run the bars are flat, while it is made a wave runs along them, and then they are
// the player's, so nothing on the stage moves from its place.
export const TRACK = 72;
export const voiceFlat = () => h("span", { class: "vwave flat", "aria-hidden": "true" }, Array.from({ length: TRACK }, () => h("i")));
export const voiceTrack = (bars, said, icon = "speech") => [h("span", { class: "vcell", "aria-hidden": "true" }, ic(icon)), bars, said];

/* The player of a voice framy made (owner, 14 December 2026): one line, Play, the bars to seek on, which turn
   white as far as it has played, and the time. With reduced motion nothing moves but that. */
export function voicePlayer(res, o = {}) {
  const a = h("audio", { src: res.url, preload: o.preload || "metadata" });
  const pp = h("button", { type: "button", class: "ib pp", onclick: (e) => { e.stopPropagation(); if (a.paused) { stopSample(); a.play().catch(() => {}); } else a.pause(); } });
  const bars = h("span", { class: "vwave", "aria-hidden": "true" }, waveBars(res.id ?? res.url, TRACK));
  const track = h("div", { class: "ptrack", role: "slider", tabindex: "0", "aria-label": t("player.seek"), "aria-valuemin": "0" }, bars);
  const time = h("span", { class: "ptime" });
  const el = h("div", { class: "vplayer" + (o.small ? " small" : ""), dir: "ltr" }, pp, track, h("span", { class: "pside" }, time, o.name ? h("small", { dir: "auto" }, o.name) : null), a);
  let dur = +res.seconds || 0, shown = -1, lit = 0, raf = 0, scrub = null;
  const paint = () => {
    const now = scrub ?? a.currentTime ?? 0, n = bars.children.length, to = dur > 0 ? Math.round(Math.min(1, now / dur) * n) : 0;
    for (; lit < to; lit++) bars.children[lit].classList.add("on");
    for (; lit > to; lit--) bars.children[lit - 1].classList.remove("on");
    const sec = Math.floor(now);
    if (sec !== shown) {
      shown = sec;
      time.textContent = dur ? fmtClock(now) + " / " + fmtClock(dur) : fmtClock(now);
      track.setAttribute("aria-valuenow", String(sec));
      track.setAttribute("aria-valuemax", String(Math.floor(dur)));
      track.setAttribute("aria-valuetext", t("view.of", { i: fmtClock(now), n: fmtClock(dur) }));
    }
  };
  const setPP = () => {
    const on = !a.paused, label = t(on ? "player.pause" : "player.play");
    pp.replaceChildren(ic(on ? "pause" : "play")); pp.setAttribute("aria-label", label); pp.title = label;
    el.classList.toggle("on", on);
  };
  const loop = () => { raf = 0; if (!el.isConnected) return; paint(); if (!a.paused) raf = requestAnimationFrame(loop); };
  a.addEventListener("loadedmetadata", () => { if (Number.isFinite(a.duration) && a.duration > 0) { dur = a.duration; shown = -1; paint(); o.onDuration?.(dur); } });
  a.addEventListener("play", () => { setPP(); if (!raf) raf = requestAnimationFrame(loop); });
  a.addEventListener("pause", () => { setPP(); paint(); });
  a.addEventListener("ended", () => { setPP(); paint(); });
  a.addEventListener("seeked", paint);
  const at = (x) => { const r = bars.getBoundingClientRect(); return Math.min(1, Math.max(0, (x - r.left) / (r.width || 1))) * dur; };
  track.addEventListener("pointerdown", (e) => { if (!dur || e.button > 0) return; e.preventDefault(); e.stopPropagation(); try { track.setPointerCapture(e.pointerId); } catch {} scrub = at(e.clientX); paint(); });
  track.addEventListener("pointermove", (e) => { if (scrub == null) return; scrub = at(e.clientX); paint(); });
  const drop = () => { if (scrub == null) return; a.currentTime = scrub; scrub = null; paint(); };
  track.addEventListener("pointerup", drop);
  track.addEventListener("pointercancel", drop);
  track.addEventListener("click", (e) => e.stopPropagation());
  track.addEventListener("keydown", (e) => {
    if (!dur) return;
    const now = a.currentTime || 0;
    const to = e.key === "ArrowRight" || e.key === "ArrowUp" ? now + 5 : e.key === "ArrowLeft" || e.key === "ArrowDown" ? now - 5 : e.key === "Home" ? 0 : e.key === "End" ? dur : null;
    if (to == null) return;
    e.preventDefault(); e.stopPropagation();
    a.currentTime = Math.min(dur, Math.max(0, to)); paint();
  });
  el.addEventListener("keydown", (e) => {
    if (e.metaKey || e.ctrlKey || e.altKey || !(e.key === " " || e.key === "k") || e.target.tagName === "BUTTON") return;
    e.preventDefault(); e.stopPropagation(); pp.click();
  });
  setPP(); paint();
  // The sound opens from its start: each bar grows out of the line a beat after the one before.
  if (motion()) {
    [...bars.children].forEach((b, i, all) => anim(b, [{ transform: "scaleY(.08)" }, { transform: "none" }], { duration: DUR.m, delay: DUR.s * i / all.length, fill: "backwards" }));
    anim(pp.firstChild, [{ opacity: 0, transform: "scale(.6)" }, { opacity: 1, transform: "none" }], { duration: DUR.m, easing: SPRING });
    anim(time, [{ opacity: 0 }, { opacity: 1 }], { duration: DUR.m, delay: DUR.s, fill: "backwards" });
  }
  return el;
}
