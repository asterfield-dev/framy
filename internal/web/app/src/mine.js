// A voice of the person's (docs/design.md, Voice, Cloning): the voices they
// keep at AI Studio, SpaceXSI or ElevenLabs (GET /api/voices), a new one made or
// brought there, and their word that a voice is theirs or that they may use it. The
// word is given for one run at a time and never comes checked: the server
// sends the wording and its version, and a run sends the version back.
import { $, h, ic } from "./dom.js";
import { t, lang as uiLang } from "./i18n.js";
import { api } from "./api.js";
import { PNAME } from "./catalog.js";
import { S, connection } from "./state.js";
import { opt, placeSegs, DUR } from "kit:motion.js";
export { keeps, mineOf, customOf } from "./state.js";
import { openSheet, closeSheets, toast, ask } from "./ui.js";
import { readSound, soundTypeOk, takeClip } from "./clips.js";

// gemini.MinSourceSeconds and MaxSourceSeconds, gemini.MaxConsentSeconds.
const SRC = [10, 30], SAID_MAX = 30;
// media.DefaultMaxSeconds: the longest recording the server takes up, ElevenLabs' source included.
const UP_MAX = 60;

/* GET /api/voices: read once signed in, again after a change. S.mine is
   null before, {off: true} where framy keeps no voices or could not say,
   and a read that failed is asked again a minute later, not on every draw. */
let reading = null;
const RETRY_MS = 60e3;
export function needMine(then) {
  if (!S.signed || reading || S.mine && !(S.mine.until && Date.now() > S.mine.until)) return;
  reading = api("/api/voices").then((r) => {
    S.mine = { voices: r.voices || [], version: r.consent_version || "", text: r.consent_text || "", phrases: r.consent_phrases || [] };
    then?.();
  }, (e) => { S.mine = { off: true, voices: [], until: e.status === 503 ? 0 : Date.now() + RETRY_MS }; })
    .finally(() => { reading = null; });
}
export const forgetMine = () => { S.mine = null; S.myVoice = {}; S.word = false; };
// The wording and the version the server sent with a refusal (422 voice_consent) replace the ones read.
export function newWording(b) {
  if (!b?.consent_version) return;
  S.mine = { ...(S.mine || { voices: [], phrases: [] }), off: false, until: 0, version: b.consent_version, text: b.consent_text || S.mine?.text || "" };
}


/* The word: a box to check under the wording, unchecked until the person
   checks it, for the run about to go. */
export function wordEl(onChange) {
  const text = S.mine?.text || "";
  const b = h("button", { type: "button", class: "wordbox", role: "checkbox", "aria-checked": String(!!S.word), "aria-describedby": "wordT", disabled: !text,
    onclick: () => { S.word = !S.word; onChange(); } }, h("span", { class: "box", "aria-hidden": "true" }), h("span", {}, t("word.yes")));
  return h("div", { class: "word" + (S.word ? " on" : ""), "data-k": "h-word" },
    h("p", { id: "wordT", class: "wordt" }, text || t("word.reading")), b);
}

/* Deleting a kept voice: asked first, since one made at Google is deleted there too. */
export async function dropMine(v, done) {
  const yes = await ask({ title: t("mine.delete_q", { name: v.name || v.provider_voice_id }), text: t(v.provider === "gemini" ? "mine.delete_gemini" : v.provider === "elevenlabs" ? "mine.delete_elevenlabs" : "mine.delete_xai"), yes: t("mine.delete") });
  if (!yes) return;
  try {
    const r = await api(`/api/voices/${v.id}`, { method: "DELETE" });
    if (r?.message) toast(r.message, { ms: 8000 });
    else toast(t("mine.deleted"));
  } catch (e) {
    toast(e.code === "voice_in_use" ? t("mine.in_use") : e.code === "voice_not_found" ? t("mine.deleted") : mineError(e), { ms: 6000 });
    if (e.code !== "voice_not_found") return;
  }
  if (S.mine?.voices) S.mine.voices = S.mine.voices.filter((x) => x.id !== v.id);
  for (const k of Object.keys(S.myVoice)) if (S.myVoice[k] === v.id) delete S.myVoice[k];
  done();
}

// What a refusal of the voice routes says to the person.
export function mineError(e) {
  const b = e.body || {}, P = PNAME[b.provider] || b.provider || "";
  switch (e.code) {
    case "voice_consent": return t("mine.need_word");
    case "voice_limit": return t("mine.limit", { n: b.limit || 50 });
    case "voice_paid_tier": return t(b.provider === "elevenlabs" ? "mine.el_paid_tier" : "mine.paid_tier");
    case "voice_unknown": return t(b.provider === "elevenlabs" ? "mine.el_unknown" : "mine.unknown");
    case "voice_refused": return b.said ? t("mine.refused_said", { provider: P, text: b.said }) : t("mine.refused", { provider: P });
    case "voice_in_use": return t("mine.in_use");
    case "voice_not_found": return t("mine.gone");
    case "video_too_long": return t("files.voice_long", { n: b.max_seconds || UP_MAX });
    case "no_connection": case "connection_invalid": return t("err.no_key", { provider: P });
    case "bad_request": {
      const el = b.provider === "elevenlabs" || F?.provider === "elevenlabs";
      return b.field === "name" ? t("mine.bad_name") : b.field === "voice_id" ? t(el ? "mine.el_bad_id" : "mine.bad_id")
        : b.field === "source" || b.field === "consent_recording" ? (el ? t("mine.el_bad_clip") : t("mine.bad_clip", { a: SRC[0], b: SRC[1] })) : t("err.generic", { code: e.code });
    }
    case "unavailable": return t("err.busy");
    case "network": return t("err.network");
    default: return t("err.generic", { code: e.code || e.status });
  }
}

/* The sheet a new voice is made (AI Studio, from two clips of the speaker;
   ElevenLabs, from one clip of it) or brought (SpaceXSI, a custom voice's id
   from its console; ElevenLabs, the id of a voice of its library) in. */
let F = null; // {provider, mode, name, id, source, said, phrase, busy, err, then}
// ElevenLabs' instant cloning is a plan's: a key that is known to lack it brings voices by their id alone.
const clones = () => connection("elevenlabs")?.capabilities?.ivc !== false;
export function mountMine() {
  return h("section", { class: "sheet half", id: "mine", hidden: true, role: "dialog", "aria-modal": "true", "aria-labelledby": "mineTitle", onclosed: () => { F = null; } },
    h("header", { role: "none" }, h("h3", { id: "mineTitle" }), h("button", { type: "button", class: "x", "data-close": "" }, t("cancel"))),
    h("div", { class: "body", id: "mineBody" }));
}
// o: {provider, back, then(voice)}
export function openMine(o) {
  F = { provider: o.provider, mode: o.provider === "elevenlabs" && !clones() ? "id" : "clone", name: "", id: "", source: null, said: null, phrase: "", busy: false, err: "", then: o.then };
  const ph = S.mine?.phrases || [], want = uiLang;
  F.phrase = (ph.find((p) => p.locale === want) || ph.find((p) => p.locale.split("-")[0] === want) || ph.find((p) => p.locale === "en-US") || ph[0])?.locale || "";
  $("#mineTitle").textContent = t(o.provider === "gemini" ? "mine.make_title" : o.provider === "elevenlabs" ? "mine.el_title" : "mine.bring_title");
  drawMine();
  openSheet("#mine", { back: o.back, focus: "#mineName" });
  placeSegs($("#mine"));
}
function drawMine() {
  if (!F) return;
  const g = F.provider === "gemini", el = F.provider === "elevenlabs", cl = el && F.mode === "clone", body = $("#mineBody");
  const field = (id, lab, input, note) => h("div", { class: "mfield" }, h("label", { for: id }, lab), input, note ? h("p", { class: "snote" }, note) : null);
  const text = (id, key, o = {}) => h("input", { id, type: "text", autocomplete: "off", spellcheck: "false", value: F[key], maxlength: o.max || 64, dir: o.dir || null, placeholder: o.ph || null,
    oninput: (e) => { F[key] = e.target.value; F.err = ""; paintGo(); } });
  const clipField = (key, lab, note) => {
    const f = F[key], input = h("input", { type: "file", accept: "audio/*,.mp3,.wav,.ogg,.oga,.opus,.flac,.aac,.m4a", hidden: true, onchange: (e) => pickClip(key, e.target.files[0]) });
    return h("div", { class: "mfield" }, h("span", { class: "ml" }, lab),
      h("button", { type: "button", class: "mclip" + (f ? " on" : ""), onclick: () => input.click() }, ic("audio"),
        h("span", { class: "vn" }, h("bdi", {}, f ? f.name : t("mine.choose_clip"))), f?.secs ? h("small", {}, t("unit.s", { n: Math.round(f.secs) })) : null), input,
      note ? h("p", { class: "snote" }, note) : null);
  };
  const out = [];
  // ElevenLabs: a voice made from a clip, or one of its library by its id.
  if (el && clones()) out.push(h("div", { class: "mfield" }, h("div", { class: "seg", role: "radiogroup", "aria-label": t("mine.el_title"), "data-seg": "minemode", "data-dur": DUR.m },
    [["clone", t("mine.el_clone_tab")], ["id", t("mine.el_id_tab")]].map(([k, l]) => opt({ key: "minemode", v: k, on: F.mode === k, pick: () => { F.mode = k; F.err = ""; drawMine(); } }, l)))));
  else if (el) out.push(h("p", { class: "snote" }, t("mine.el_no_clone")));
  out.push(field("mineName", t(g || cl ? "mine.name" : "mine.name_opt"), text("mineName", "name")));
  if (cl) out.push(clipField("source", t("mine.source"), t("mine.el_source_note", { n: UP_MAX })));
  else if (g) {
    out.push(clipField("source", t("mine.source"), t("mine.source_note", { a: SRC[0], b: SRC[1] })));
    const ph = S.mine?.phrases || [], cur = ph.find((p) => p.locale === F.phrase);
    const sel = h("select", { id: "minePhrase", "aria-label": t("mine.phrase_lang"), onchange: (e) => { F.phrase = e.target.value; drawMine(); } },
      ph.map((p) => h("option", { value: p.locale }, p.locale)));
    sel.value = F.phrase;
    out.push(h("div", { class: "mfield" }, h("label", { for: "minePhrase" }, t("mine.phrase")), h("div", { class: "sfield" }, sel, ic("chevd")),
      cur ? h("blockquote", { class: "mphrase", lang: cur.locale }, cur.text) : null));
    out.push(clipField("said", t("mine.said"), t("mine.said_note", { n: SAID_MAX })));
  } else {
    out.push(field("mineId", t("mine.voice_id"), text("mineId", "id", { max: 64, dir: "ltr", ph: el ? "21m00Tcm4TlvDq8ikWAM" : "abcd1234" }), t(el ? "mine.el_id_note" : "mine.voice_id_note")));
  }
  out.push(wordEl(() => { F.err = ""; drawMine(); }));
  if (F.err) out.push(h("p", { class: "lerr", role: "alert" }, ic("warn"), h("span", {}, F.err)));
  out.push(h("button", { type: "button", class: "go mgo", id: "mineGo", onclick: save }, F.busy ? t("mine.saving") : t(g || cl ? "mine.make" : "mine.bring")));
  body.replaceChildren(...out);
  paintGo();
  placeSegs($("#mine"));
}
const ready = () => !!F && !F.busy && S.word && !!S.mine?.version && (F.provider === "gemini" ? F.name.trim() && F.source && F.said
  : F.provider === "elevenlabs" && F.mode === "clone" ? F.name.trim() && F.source : F.id.trim());
function paintGo() { const b = $("#mineGo"); if (b) b.disabled = !ready(); }
async function pickClip(key, file) {
  if (!F || !file) return;
  if (!soundTypeOk(file)) { F.err = t("files.sound_type"); drawMine(); return; }
  const f = await readSound(file);
  if (!F) return;
  // ElevenLabs takes a source of up to a minute; the server would refuse a longer one after the upload.
  if (F.provider === "elevenlabs" && f.secs > UP_MAX + 0.005) { F.err = t("files.voice_long", { n: UP_MAX }); drawMine(); return; }
  F[key] = f; F.err = "";
  drawMine();
}
async function save() {
  if (!ready()) return;
  const f = F;
  f.busy = true; f.err = ""; drawMine();
  const body = { provider: f.provider, name: f.name.trim(), consent: S.mine.version };
  try {
    if (f.provider === "gemini") {
      const step = () => {};
      body.source = await takeClip(f.source, null, { step });
      body.consent_recording = await takeClip(f.said, null, { step });
    } else if (f.provider === "elevenlabs" && f.mode === "clone") body.source = await takeClip(f.source, null, { step: () => {} });
    else body.voice_id = f.id.trim();
    const v = await api("/api/voices", { method: "POST", body });
    // The word went with this voice; the next run asks again.
    S.word = false;
    S.mine.voices = [v, ...(S.mine.voices || []).filter((x) => x.id !== v.id)];
    if (F === f) { closeSheets(true); f.then?.(v); }
  } catch (e) {
    if (e.code === "voice_consent") { newWording(e.body); S.word = false; }
    if (F !== f) return;
    f.busy = false; f.err = mineError(e);
    drawMine();
  }
}
