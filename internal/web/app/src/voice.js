// Voices (docs/design.md, Voice): the names and languages of a model's
// voices, their samples, the sheet a voice is picked in after hearing it, and
// the player of a voice framy made. A sample plays from framy's own address,
// which sends the browser on to the file in R2; one plays at a time.
import { $, h, ic, keepFocus } from "./dom.js";
import { anim, rise, motion, DUR, LOOP, EASE } from "./motion.js";
import { t, fmtNum, byName } from "./i18n.js";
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
export const samplesOf = (model) => samples.get(model) || null;
export function needSamples(model, then) {
  if (!model || samples.has(model)) return samples.get(model) || null;
  if (Date.now() < (failed.get(model) || 0)) return null;
  if (!reading.has(model)) {
    reading.set(model, api("/api/voice-samples?model=" + encodeURIComponent(model)).then((r) => {
      const list = Array.isArray(r?.samples) ? r.samples : [];
      samples.set(model, { list, by: new Map(list.map((s) => [s.voice, s])) });
      failed.delete(model);
    }, () => { failed.set(model, Date.now() + SAMPLES_RETRY_MS); }).finally(() => { reading.delete(model); for (const fn of waiters.splice(0)) fn(); }));
  }
  if (then) waiters.push(then);
  return null;
}
const waiters = [];

// A voice by its name: the sample's own where framy has one (Fish's library).
export const nameOf = (m, id) => voiceName(m, id, samplesOf(m?.id)?.by.get(String(id))?.name || "");

// Fish's library names a voice by a code of 32 digits, which says nothing to a person: only the search reads it.
export const coded = (id) => /^[0-9a-f]{32}$/.test(String(id));

/* The voices of an offer, in order: the setting's own values, or, where the
   voice is free text (Fish), the voices framy has samples of, the maker's
   own first. */
export function voicesOf(m, o, name = "voice") {
  const p = o?.params?.[name];
  if (!p) return [];
  const smp = samplesOf(m.id);
  const ids = p.type === "enum" ? p.values.map(String) : (smp?.list || []).map((s) => s.voice);
  return ids.map((id) => {
    const s = smp?.by.get(id);
    return { id, name: voiceName(m, id, s?.name || ""), lang: voiceLang(m, id), group: s?.group || "", desc: s?.description || "", sample: s || null };
  });
}

/* Playing a sample: one element for the page, and the button that started it
   says Stop until it ends. A second press, or another sample, stops it. */
let audio = null, playing = null;
function stopSample() {
  if (!audio) return;
  audio.pause();
  const b = playing;
  playing = null;
  if (b) paintPlay(b, false);
}
function paintPlay(b, on) {
  const label = t(on ? "voice.stop" : "voice.play", { name: b._name });
  b.replaceChildren(ic(on ? "stop" : "play"));
  b.setAttribute("aria-label", label); b.title = label;
  b.setAttribute("aria-pressed", String(on));
  b.classList.toggle("on", on);
}
function toggleSample(b, s) {
  if (playing === b) { stopSample(); return; }
  stopSample();
  if (!audio) {
    audio = new Audio();
    audio.preload = "none";
    audio.addEventListener("ended", stopSample);
    audio.addEventListener("error", () => { const p = playing; stopSample(); if (p) { p.disabled = true; p.title = t("voice.no_sample"); } });
  }
  audio.src = s.url;
  playing = b;
  paintPlay(b, true);
  audio.play().catch(() => stopSample());
}
// The button that plays a voice's sample, or nothing where framy has none.
export function sampleBtn(m, v, cls = "") {
  const s = v.sample || samplesOf(m.id)?.by.get(v.id);
  if (!s) return null;
  const b = h("button", { type: "button", class: "vplay" + (cls ? " " + cls : ""), onclick: (e) => { e.stopPropagation(); toggleSample(b, s); } });
  b._name = v.name;
  paintPlay(b, false);
  return b;
}
export const stopSamples = stopSample;

/* The sheet of voices: a search, the languages where the voices have their
   own, and a row for each voice with its sample. A model with Fish's library
   shows the maker's own voices apart from the community's. */
let SEL = null; // {m, o, name, cur, pick, none, back, mine}
let q = "", lang = "", more = false;
const STEP = 120; // rows drawn at once; the rest come with "more"
export function mountVoices() {
  return h("section", { class: "sheet", id: "voices", hidden: true, role: "dialog", "aria-modal": "true", "aria-labelledby": "voicesTitle", onclosed: () => { stopSample(); SEL = null; } },
    h("header", { role: "none" }, h("h3", { id: "voicesTitle" }), h("button", { type: "button", class: "x", "data-close": "" }, t("pick.done"))),
    h("div", { class: "body" },
      h("div", { class: "vtools" },
        h("input", { class: "search", id: "vsearch", type: "search", placeholder: t("voice.search"), "aria-label": t("voice.search"), autocomplete: "off", "data-first": "",
          oninput: (e) => { q = e.target.value; more = false; keepFocus(drawVoices); } }),
        h("label", { class: "vlang", id: "vlangbox" }, ic("globe"), h("span", { class: "sr" }, t("voice.language")),
          h("select", { id: "vlang", "aria-label": t("voice.language"), onchange: (e) => { lang = e.target.value; more = false; keepFocus(drawVoices); } }))),
      h("p", { class: "vnote", id: "vnote" }),
      h("div", { class: "vrows", id: "vrows", role: "radiogroup" })));
}
// o: {m, o (the offer), name, cur, pick(id), none (a choice of no voice), back,
// mine: the voices the person keeps at the offer's provider, {list(), cur, provider, pick(id), add(), drop(voice, done)}}
export function openVoices(o) {
  SEL = o; q = ""; lang = ""; more = false;
  $("#vsearch").value = "";
  $("#voicesTitle").textContent = t(o.name === "second_voice" ? "voice.title_second" : "voice.title");
  const sp = o.m.traits?.speaking || {}, vs = voicesOf(o.m, o.o, o.name);
  const own = [...new Set(vs.map((v) => v.lang).filter(Boolean))].sort((a, b) => byName(langName(a), langName(b)));
  // The languages filter where the voices speak their own; elsewhere the model reads any of its languages with any voice.
  const sel = $("#vlang"), byVoice = sp.language_from === "voice" && own.length > 1;
  sel.replaceChildren(h("option", { value: "" }, t("voice.all_langs")), ...own.map((c) => h("option", { value: c }, langName(c))));
  sel.value = "";
  $("#vlangbox").hidden = !byVoice;
  const n = (sp.languages || []).length;
  $("#vnote").textContent = sp.language_from === "voice" ? "" : n ? t("voice.any_lang", { n: fmtNum(n) }) : t("voice.lang_text");
  $("#vnote").hidden = !$("#vnote").textContent;
  drawVoices();
  openSheet("#voices", { back: o.back, focus: matchMedia("(pointer: fine)").matches ? "#vsearch" : null });
  $("#voices .body").scrollTop = 0;
  rise([...$("#vrows").children].slice(0, 12), { y: 8, step: 20, delay: 60 });
  needSamples(o.m.id, () => { if (SEL === o) keepFocus(drawVoices); });
}
function drawVoices() {
  if (!SEL) return;
  const { m, o, name, none, mine } = SEL, ql = q.trim().toLocaleLowerCase(), cur = mine?.cur ? undefined : SEL.cur;
  const all = voicesOf(m, o, name), list = all.filter((v) => (!lang || v.lang === lang) && (!ql || (v.name + " " + v.id).toLocaleLowerCase().includes(ql)));
  const rows = [], row = (v) => {
    const on = !mine?.cur && String(cur ?? "") === v.id;
    return h("div", { class: "vrow" + (on ? " on" : ""), "data-k": "v-" + v.id },
      h("button", { type: "button", role: "radio", class: "vpick", "aria-checked": String(on), title: v.desc ? (v.desc.length > 300 ? v.desc.slice(0, 299).trimEnd() + "…" : v.desc) : null, onclick: () => choose(v.id) },
        h("span", { class: "vn" }, h("bdi", {}, v.name)), v.name !== v.id && !coded(v.id) ? h("small", {}, h("bdi", {}, v.id)) : null,
        v.lang && !lang ? h("span", { class: "vl2" }, langName(v.lang)) : null),
      sampleBtn(m, v) || h("span", { class: "vplay none", title: t("voice.no_sample") }, ic("mute")));
  };
  // The person's own voices first: the ones kept at this provider, and a new one.
  if (mine && !lang) rows.push(...mineRows(mine, ql));
  if (none && !ql) rows.push(h("div", { class: "vrow" + (cur == null && !mine?.cur ? " on" : ""), "data-k": "v-none" },
    h("button", { type: "button", role: "radio", class: "vpick", "aria-checked": String(cur == null && !mine?.cur), onclick: () => choose(null) }, h("span", { class: "vn" }, t(none)))));
  // Fish's library: the maker's own voices apart from the ones people uploaded. Every sample has a group, so a maker with no community shows none.
  const groups = all.some((v) => v.group === "community") ? [["official", t("voice.official")], ["community", t("voice.community")], ["", t("voice.other")]] : [["", ""]];
  let shown = 0;
  for (const [g, title] of groups) {
    const gs = list.filter((v) => (groups.length > 1 ? (g ? v.group === g : v.group !== "official" && v.group !== "community") : true));
    if (!gs.length) continue;
    if (title) rows.push(h("div", { class: "ghead", "data-k": "vg-" + (g || "x") }, ic(g === "official" ? "spark" : "speech"), title, h("span", { class: "cnt" }, fmtNum(gs.length))));
    for (const v of gs) { if (!more && shown >= STEP) break; rows.push(row(v)); shown++; }
  }
  if (!more && list.length > STEP) rows.push(h("button", { type: "button", class: "morebtn", "data-k": "v-more", onclick: () => { more = true; keepFocus(drawVoices); } }, ic("plus"), t("voice.more", { n: fmtNum(list.length - STEP) })));
  if (!list.length) rows.push(h("p", { class: "vnote", "data-k": "v-empty" }, all.length ? t("voice.nothing") : t("voice.none_listed")));
  $("#vrows").setAttribute("aria-label", $("#voicesTitle").textContent);
  $("#vrows").replaceChildren(...rows);
}
function mineRows(mine, ql) {
  const list = mine.list().filter((v) => !ql || (v.name + " " + v.provider_voice_id).toLocaleLowerCase().includes(ql));
  const out = [h("div", { class: "ghead", "data-k": "vg-mine" }, ic("speech"), t("mine.title"), h("span", { class: "cnt" }, fmtNum(list.length)))];
  for (const v of list) {
    const on = mine.cur === v.id, nm = v.name || v.provider_voice_id;
    out.push(h("div", { class: "vrow mine" + (on ? " on" : ""), "data-k": "vm-" + v.id },
      h("button", { type: "button", role: "radio", class: "vpick", "aria-checked": String(on), onclick: () => { const s = SEL; stopSample(); closeSheets(); s?.mine.pick(v.id); } },
        h("span", { class: "vn" }, h("bdi", {}, nm)), v.name ? h("small", {}, h("bdi", {}, v.provider_voice_id)) : null),
      h("button", { type: "button", class: "vplay vdrop", "aria-label": t("mine.delete_named", { name: nm }), title: t("mine.delete_named", { name: nm }),
        onclick: (e) => { e.stopPropagation(); mine.drop(v, () => keepFocus(drawVoices)); } }, ic("trash"))));
  }
  if (!ql) out.push(h("button", { type: "button", class: "morebtn vadd", "data-k": "vm-add", onclick: () => { stopSample(); mine.add(); } },
    ic("plus"), t(mine.provider === "gemini" ? "mine.add_gemini" : mine.provider === "elevenlabs" ? "mine.add_elevenlabs" : "mine.add_xai")));
  out.push(h("div", { class: "ghead", "data-k": "vg-model" }, ic("spark"), t("mine.model_voices")));
  return out;
}
function choose(id) {
  const s = SEL;
  if (!s) return;
  stopSample();
  closeSheets();
  s.pick(id);
}

// Still bars of a voice's own height, the same for the same run each time.
export function waveBars(seed, n) {
  let k = 0;
  for (const c of String(seed ?? "")) k = (k * 31 + c.codePointAt(0)) % 9973;
  return Array.from({ length: n }, (_, i) => { const b = h("i"); b.style.setProperty("--k", (0.3 + 0.7 * Math.abs(Math.sin(i * 1.7 + k))).toFixed(3)); return b; });
}

/* A voice being made: the bars of a player with a wave running along them,
   in place of a picture's frame and dots, since what comes is a sound. One
   element serves every render of the run, so the wave never restarts; with
   reduced motion the bars stand still. */
export function voiceWait(seed, n = 28) {
  const bars = h("span", { class: "vwave going", "aria-hidden": "true" }, waveBars(seed, n));
  if (motion()) [...bars.children].forEach((b, i) => b.animate([{ transform: "scaleY(.3)" }, { transform: "scaleY(1)" }, { transform: "scaleY(.3)" }],
    { duration: LOOP, easing: EASE, iterations: Infinity, delay: -LOOP * (n - i) / n }));
  return bars;
}

/* The player of a voice framy made: play, a bar to seek on and the time, in
   the look of the video's. With reduced motion nothing moves but the bar. */
export function voicePlayer(res, o = {}) {
  const a = h("audio", { src: res.url, preload: o.preload || "metadata" });
  const pp = h("button", { type: "button", class: "ib pp", onclick: (e) => { e.stopPropagation(); if (a.paused) { stopSample(); a.play().catch(() => {}); } else a.pause(); } });
  const fill = h("i"), track = h("div", { class: "ptrack", role: "slider", tabindex: "0", "aria-label": t("player.seek"), "aria-valuemin": "0" }, h("span", { class: "pseg" }, fill));
  const time = h("span", { class: "ptime" });
  const bars = h("div", { class: "vwave", "aria-hidden": "true" }, waveBars(res.id ?? res.url, 28));
  const el = h("div", { class: "vplayer" + (o.small ? " small" : "") }, bars, h("div", { class: "pbar", dir: "ltr" }, pp, track, time), a);
  let dur = +res.seconds || 0, shown = -1, raf = 0, scrub = null;
  const paint = () => {
    const now = scrub ?? a.currentTime ?? 0, k = dur > 0 ? Math.min(1, now / dur) : 0;
    fill.style.transform = `scaleX(${k})`;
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
    if (on && motion()) for (const b of bars.children) b.animate([{ transform: "scaleY(1)" }, { transform: "scaleY(.35)" }, { transform: "scaleY(1)" }], { duration: LOOP, iterations: Infinity, delay: -Math.random() * LOOP });
    else for (const b of bars.children) for (const x of b.getAnimations()) x.cancel();
  };
  const loop = () => { raf = 0; if (!el.isConnected) return; paint(); if (!a.paused) raf = requestAnimationFrame(loop); };
  a.addEventListener("loadedmetadata", () => { if (Number.isFinite(a.duration) && a.duration > 0) { dur = a.duration; shown = -1; paint(); o.onDuration?.(dur); } });
  a.addEventListener("play", () => { setPP(); if (!raf) raf = requestAnimationFrame(loop); });
  a.addEventListener("pause", () => { setPP(); paint(); });
  a.addEventListener("ended", () => { setPP(); paint(); });
  a.addEventListener("seeked", paint);
  const at = (x) => { const r = track.getBoundingClientRect(); return Math.min(1, Math.max(0, (x - r.left) / (r.width || 1))) * dur; };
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
  if (motion()) anim(bars, [{ opacity: 0 }, { opacity: 1 }], { duration: DUR.m });
  return el;
}
