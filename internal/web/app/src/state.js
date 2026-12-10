// What the composer holds and the rules that follow from it: which model and
// payment, the settings a run goes with, which files go, and what the one
// button does now.
import { C, freePlan, pays, offerOf, settings as settingsOf, photoLimit, needsImage, needsSound, needsVideo, takesVideo, takesAudio, framesOf, refsOf, refClipsOf, soundsOf, PNAME, textLimit, textless, takesSource, gateFlows, OPTIONAL } from "./catalog.js";
import { t, lang, fmtTime, fmtAt, fmtNum, fmtSecs } from "./i18n.js";
import { known, need, priced, knownTotal } from "./price.js";

export const S = {
  signed: false, me: null, mini: false, tg: null, online: navigator.onLine,
  // expired is why framy refused the Mini App's launch data (init_data_expired or
  // init_data_invalid): nobody is signed in until Telegram opens the Mini App anew.
  expired: "",
  // unsure: framy did not say who is here (a 5xx, the tunnel, the network),
  // which is not "nobody": until it does, nobody is asked to sign in again.
  unsure: false,
  // meV counts the person's changes to the account on this page, a sign-out
  // among them: a read of /api/me begun before one is older than what the page holds.
  meV: 0,
  kind: "image", model: { image: "", video: "", speech: "" }, pay: {}, wanted: {}, files: [],
  // said is the text of a voice as the price was last asked for: the price of a
  // voice follows its text, and is asked for once the typing pauses (SAID_MS).
  said: "",
  // cut is the part of the first clip a run takes ({start, seconds}); cont the
  // finished video a run goes on from ({job, model, pay, secs, url, poster}).
  cut: null, cont: null,
  more: false, allRatios: false,
  sort: "maker", info: null, hover: null, detVar: {}, lastVar: {},
  run: null, showJob: false, busy: false, closed: { image: 0, video: 0, speech: 0 }, closedWords: 0, pickedImage: false,
  // The view the page shows: "create" (the composer) or "library".
  view: "create",
  // A voice of the person's (mine.js): mine is GET /api/voices once read,
  // myVoice the kept voice chosen on each offer, word the person's word for
  // the next run that speaks with a voice of theirs, never checked for them.
  mine: null, myVoice: {}, word: false,
};

/* Frames (docs/design.md, Frames): one press of Create makes every frame of
   the kind. A frame keeps only what differs from the common model, payment
   and settings; one frame alone has nothing of its own. scope is the frame
   the composer changes now, null for all of them. */
let frameSeq = 0;
export const newFrame = (own) => ({ id: ++frameSeq, own: own ? structuredClone(own) : { wanted: {} } });
S.frames = { image: [newFrame()], video: [newFrame()], speech: [newFrame()] };
S.scope = { image: null, video: null, speech: null };
// A voice's frames are takes: the same text read by other voices or models, to compare.
export const MAXFR = { image: 6, video: 4, speech: 4 };
// The lines of frames, in a voice's words: "Take 2" rather than "Frame 2".
export const frt = (k, o, kind = S.kind) => t((kind === "speech" ? "take." : "fr.") + k, o);
// The kinds, in the order of the switch.
export const KINDS = ["image", "video", "speech"];
export const FR = () => S.frames[S.kind];
export const scopeFr = () => FR().find((f) => f.id === S.scope[S.kind]) || null;
export const common = () => C.byId[S.model[S.kind]];
export const frModel = (fr) => C.byId[fr.own.model] || common();
export const frPay = (fr) => { const m = frModel(fr); return holds(m, fr.own.pay) ? fr.own.pay : basePay(m); };
export const frWanted = (fr) => ({ ...S.wanted, ...fr.own.wanted });
// What the composer changes now: one frame's, or the common one of all.
export const wanted = () => { const fr = scopeFr(); return fr ? frWanted(fr) : S.wanted; };
export const M = () => { const fr = scopeFr(); return fr ? frModel(fr) : common(); };
export function setModelHere(id) {
  const fr = scopeFr();
  if (fr) { fr.own.model = id; delete fr.own.pay; } else { S.model[S.kind] = id; if (S.kind === "image") S.pickedImage = true; }
  const f = C.famOf[id];
  if (f) S.lastVar[f.idx] = id;
}
export function setPayHere(m, p) { const fr = scopeFr(); if (fr) fr.own.pay = p; else S.pay[m.id] = p; }
// A chosen setting also keeps the payment it was chosen under.
export function setWantedHere(name, x) {
  const fr = scopeFr();
  if (fr) { fr.own.pay ??= frPay(fr); fr.own.wanted[name] = x; return; }
  const m = M();
  S.pay[m.id] ??= payOf(m);
  S.wanted[name] = x;
}
// A frame keeps only what differs from the rest; a frame alone is the common setup.
export function tidy() {
  const frs = FR();
  if (frs.length === 1) {
    const o = frs[0].own;
    if (o.model && C.byId[o.model]) S.model[S.kind] = o.model;
    if (o.pay) S.pay[S.model[S.kind]] = o.pay;
    Object.assign(S.wanted, o.wanted);
    frs[0].own = { wanted: {} };
    S.scope[S.kind] = null;
    return;
  }
  for (const fr of frs) {
    const o = fr.own;
    if (o.model && (o.model === S.model[S.kind] || !C.byId[o.model])) delete o.model;
    const m = frModel(fr);
    if (o.pay && (o.pay === basePay(m) || !pays(m).includes(o.pay))) delete o.pay;
    const base = settingsOf(m, frPay(fr), S.wanted, sourceRatio());
    for (const [k, v] of Object.entries(o.wanted)) if (k in base && String(base[k]) === String(v)) delete o.wanted[k];
  }
  if (S.scope[S.kind] != null && !scopeFr()) S.scope[S.kind] = null;
}
// What a frame has of its own, for the marks on its frame and in the form.
export function ownBits(fr) {
  const o = fr.own, m = frModel(fr), pay = frPay(fr), bits = [];
  if (o.model) bits.push({ k: "model", m });
  if (o.pay) bits.push({ k: "pay", pay });
  if (pay !== "free") { const s = settings(m, pay, frWanted(fr)); for (const k of Object.keys(o.wanted)) if (k in s) bits.push({ k, v: s[k] }); }
  return bits;
}
export const hasOwn = (fr) => ownBits(fr).length > 0;
// The frames of one press: each with its model, payment and settings; a free
// frame past what is left of the allowance is short.
export function plan() {
  let free = S.signed ? freeLeft(S.kind) : Infinity;
  return FR().map((fr, i) => {
    const m = frModel(fr), pay = frPay(fr), set = settings(m, pay, frWanted(fr));
    return { fr, i, m, pay, set, short: pay === "free" && !unmetered(m) && free-- <= 0 };
  });
}
// The runs a press pays for: its frames that are not free, as POST /api/quote prices them.
export const paidItems = (P = plan()) => P.filter((it) => it.pay !== "free").map((it) => runItem(it.m, it.pay, it.set));
export const images = () => S.files.filter((f) => f.kind === "image");
export const clips = () => S.files.filter((f) => f.kind === "video");
export const clip = () => clips()[0];
export const sounds = () => S.files.filter((f) => f.kind === "audio");

/* The slots of a video (docs/design.md, Video): a picture is its start
   frame, its end frame or a reference, and a clip is a reference when it was
   put there, else whatever the model takes a clip as: the video it edits or a
   reference. The mode follows from what is in them; frames go alone. A
   picture of the image tab has no slot. */
export const slotOf = (f) => (f.kind === "image" ? f.slot || "ref" : f.kind === "audio" || f.slot === "ref" ? "ref" : "source");
export const sources = () => S.files.filter((f) => f.kind === "video" && f.slot !== "ref");
export const inSlot = (s) => S.files.filter((f) => S.kind === "video" && slotOf(f) === s);
export const framed = () => inSlot("start").length + inSlot("end").length > 0;
const SLOTS = { start: 0, end: 1 };
// Pictures put in the video without a slot: one or two are its frames, more
// are references, and so are all of them once references are there. When
// they do not fit in the free frames, the frames become references too.
export function placeFiles() {
  if (S.kind !== "video") return;
  const loose = S.files.filter((f) => f.kind === "image" && !f.slot);
  if (!loose.length) return;
  // A model with no frames (Creatify Aurora) takes a photo as a reference, never as a start frame.
  const m = common(), noFrames = !!m && m.kind === "video" && framesOf(m) < 1 && refsOf(m) > 0;
  const refs = noFrames || S.files.some((f) => f.slot === "ref") || clips().length > 0, free = ["start", "end"].filter((s) => !inSlot(s).length);
  if (!refs && loose.length <= free.length) { loose.forEach((f, i) => { f.slot = free[i]; }); return; }
  for (const f of S.files) if (f.kind === "image") f.slot = "ref";
}
// An end frame with no start frame becomes the start.
export function settleSlots() {
  if (!inSlot("start").length) for (const f of inSlot("end").slice(0, 1)) f.slot = "start";
  followPhotos();
}
// A video model that cannot take what is in the slots is not offered.
export function refuses(m) {
  if (m.kind !== "video" || S.kind !== "video") return false;
  const st = inSlot("start").length, en = inSlot("end").length, ri = S.files.filter((f) => f.kind === "image" && slotOf(f) === "ref").length;
  const rc = S.files.filter((f) => f.kind === "video" && f.slot === "ref").length;
  if (en && framesOf(m) < 2) return true;
  if (st && framesOf(m) < 1) return true;
  if (ri > refsOf(m)) return true;
  if (rc > refClipsOf(m)) return true;
  if (sounds().length > soundsOf(m)) return true;
  return sources().length > 0 && !takesVideo(m);
}

// The model of an image from words while its free variant is open
// (docs/design.md, Free tier): the catalog lists the plan only then.
const wordsModel = () => C.models.find((m) => m.kind === "image" && C.famOf[m.id] && freePlan(m)?.unmetered)?.id || "";
// framy's own choice for a kind: for an image without photos the free model
// from words, else the first recommended model the picker shows.
export function autoModel(k) {
  if (k === "image" && !images().length) { const w = wordsModel(); if (w) return w; }
  return recModel(k);
}
function recModel(k) {
  const recs = (C.recommend[k] || []).filter((id) => C.byId[id] && C.famOf[id]);
  // Without a suggestion, a current model its maker is not closing, else any.
  const cur = (m) => m.kind === k && C.famOf[m.id] && !m.deprecated && !C.varOf[m.id]?.by;
  if (k === "speech") {
    // A voice opens on the first suggestion that speaks the person's language
    // (or names no languages), else on any current voice that lists it, else on
    // the first suggestion.
    const l = voiceLang(), langs = (m) => m?.traits?.speaking?.languages, speaks = (m) => !!langs(m)?.includes(l);
    const id = recs.find((x) => !langs(C.byId[x])?.length || speaks(C.byId[x])) || C.models.find((m) => cur(m) && speaks(m))?.id;
    if (id) return id;
  }
  return recs[0] || C.models.find(cur)?.id || C.models.find((m) => m.kind === k && C.famOf[m.id])?.id || "";
}
// The language a voice is for: the one chosen in the composer, else the page's,
// as a primary subtag (pt-BR is pt).
export const voiceLang = () => {
  const w = S.wanted.language;
  return String(typeof w === "string" && w && w !== "auto" ? w : lang).split("-")[0].toLowerCase();
};
// After the page's language changed, a voice framy chose follows it; one the
// person picked stays. was is framy's choice before the change.
export function followLanguage(was) {
  if (S.model.speech === was) S.model.speech = recModel("speech");
}
// The image model the page chose follows the photos: the free model from
// words goes to framy's choice when a photo comes, and back when the last
// one leaves. A model the person picked, or made their default, stays.
function followPhotos() {
  if (S.pickedImage || ownDefault("image")) return;
  const w = wordsModel(), cur = S.model.image;
  if (!w) return;
  if (images().length && cur === w) S.model.image = recModel("image");
  else if (!images().length && cur === recModel("image")) S.model.image = w;
}
export function initModels() {
  for (const k of KINDS) S.model[k] = autoModel(k);
}
// The person's default models, where they are still in the catalog; one that
// left it gives way to framy's choice, and so does a model the free allowance
// ran before (MAI-Image 2.6 Flash), which was the free one when it was set.
export const ownDefault = (k) => { const id = S.me?.default_models?.[k]; return id && C.byId[id] && C.famOf[id] && !C.free?.former?.includes(id) ? id : ""; };
export function useDefaults() {
  for (const k of ["image", "video"]) { const id = ownDefault(k); if (id) S.model[k] = id; }
}

/* The free allowance, from /api/me. */
const meter = (kind) => S.me?.free?.[kind === "video" ? "videos" : "images"];
const allowance = (kind) => C.free?.[kind === "video" ? "videos" : "images"];
export function freeLeft(kind) {
  if (S.closed[kind] > Date.now()) return 0;
  const m = meter(kind);
  return m ? m.left : allowance(kind)?.limit ?? 0;
}
export const freeLimit = (kind) => meter(kind)?.limit ?? allowance(kind)?.limit ?? 0;
export const freesAt = (kind) => { const at = meter(kind)?.frees_at; return at ? Date.parse(at) : 0; };
// What free is for a model: so many runs a day, or not counted.
export const freeTerms = (m) => (freePlan(m)?.unmetered ? t("pay.unmetered") : freePer(m.kind));
export function freePer(kind) {
  const w = (meter(kind) || allowance(kind))?.window_seconds || 86400, n = freeLimit(kind);
  return t(w >= 604800 ? "free.per_week" : "free.per_day", { n });
}

/* Keys: a connection to the provider that is not known to be broken. */
const BROKEN = new Set(["invalid", "needs_billing", "needs_verification", "no_credits"]);
export const connection = (p) => S.me?.connections?.find((c) => c.provider === p);
export const keyOk = (p) => { const c = connection(p); return !!c && !BROKEN.has(c.status); };
// ElevenLabs' Image & Video opens with a Pro plan and the Image & Video permission on the key: the connection says so.
export const flowsOpen = () => !!S.signed && !!connection("elevenlabs")?.capabilities?.image_video;
// The catalog follows the keys: when Flows open or close, its models come or go, and what was chosen among them gives way.
export function syncFlows() {
  if (!gateFlows(flowsOpen())) return false;
  S.lastVar = {}; S.detVar = {}; S.hover = null; S.info = null;
  for (const k of KINDS) {
    if (!C.byId[S.model[k]] || !C.famOf[S.model[k]]) S.model[k] = autoModel(k);
    for (const fr of S.frames[k]) if (fr.own.model && !C.byId[fr.own.model]) { delete fr.own.model; delete fr.own.pay; }
  }
  return true;
}

// A free plan takes photos, or one clip for an edit; never both.
const freeTakes = (p) => (p.start_frame ? 1 : p.max_inputs ?? 0);
export const fitsFree = (m) => {
  const p = freePlan(m);
  if (!p) return false;
  const edit = needsVideo(m), n = edit ? clips().length : images().length;
  if (edit ? images().length : clips().length) return false;
  // A free run takes no sound.
  if (sounds().length) return false;
  // A free video from a picture takes it as the start frame only.
  if (p.start_frame && S.kind === "video" && images().some((f) => slotOf(f) !== "start")) return false;
  return n <= freeTakes(p) && n >= (p.min_inputs || 0) && !(S.cont && S.cont.model === m.id);
};
// The free allowance can pay now: for anyone signed out, and for a person
// while runs are left and the tier is open.
export const freeNow = (kind) => !S.signed || freeLeft(kind) > 0;
// A plan without a count (a free variant of the model, docs/design.md, Free
// tier) takes no run of the allowance: it pays while OpenRouter's daily
// requests for free models last, whatever the allowance has left.
export const unmetered = (m) => !!freePlan(m)?.unmetered && !(S.closedWords > Date.now());
const freeCan = (m) => (freePlan(m)?.unmetered ? unmetered(m) : freeNow(m.kind));
// The key to connect for a model when none of its keys works: the one its free
// runs go through (framy's OpenRouter key pays for them), else its first.
export const keyToConnect = (m) => freePlan(m)?.offer.provider || m.offers[0].provider;
// A payment chosen for a model still holds: free only while it can pay, since
// a choice made then (or a run brought back) must not leave the button dead.
const holds = (m, p) => !!p && pays(m).includes(p) && (p !== "free" || freeCan(m));
// The payment of a model: the frame's own, else the one chosen, else free while it lasts, else a working key, else what the model has.
export function payOf(m) {
  const fr = scopeFr();
  if (m && fr?.own.pay && frModel(fr) === m && holds(m, fr.own.pay)) return fr.own.pay;
  return basePay(m);
}
function basePay(m) {
  if (!m) return "";
  const want = S.pay[m.id];
  if (holds(m, want)) return want;
  if (freePlan(m) && fitsFree(m) && freeCan(m)) return "free";
  const keyed = m.offers.map((o) => o.provider).filter(keyOk);
  if (keyed.length) return keyed[0];
  // Free that cannot pay now leaves the run on the key the button connects, at its price there.
  return freePlan(m) && freeCan(m) ? "free" : keyToConnect(m);
}
export const usable = (m, pay) => (pay === "free" ? freeCan(m) : !S.signed || keyOk(pay));

export function sourceRatio() { const i = images()[0] || clip(); return i && i.w && i.h ? i.w / i.h : null; }
export const settings = (m, pay, w = wanted()) => withRefLengths(m, pay, withFrames(m, pay, settingsOf(m, pay, w, sourceRatio())));
// The Fast switch is the site's own, never a setting the server sees: on, the
// run goes to the model's fast mode (Wan 3.0 Prime for Wan 3.0) with the
// settings that fit it.
export function fastOf(m0, pay, set0) {
  // A clip to edit or extend runs the model's edit or extend first (clipRun), and its Fast after.
  const c = clipRun(m0, pay), task = c.task ? { task: c.task } : {};
  let m = m0, set = set0;
  if (c.m !== m0) { const { fast, ...rest } = set0; m = c.m; set = settings(m, pay, { ...wanted(), ...rest }); }
  if (!("fast" in set)) return { m, set: { ...set, ...task } };
  const { fast, ...rest } = set, f = fast ? C.byId[m.fast] : null;
  return f ? { m: f, set: { ...settings(f, pay, { ...wanted(), ...rest }), ...task } } : { m, set: { ...rest, ...task } };
}

/* One model, one place in the picker (owner, 10 December 2026). A clip
   attached to a video model as the one to work on, not among the references,
   is edited or extended by that model, as the person picks, edit by default:
   at the maker's own endpoint where it has one (Kling 4.0 Video Edit,
   HappyWan Extend: edit_of and extend_of in the overlay), else as the task
   of the model's own offer (HappyWan and Gemini Omni on OpenRouter). Those
   endpoints are the model's own, so the picker never shows them. */
const CLIP_MODES = ["edit", "extend"];
export function clipModes(m, pay) {
  if (!m || m.kind !== "video" || S.kind !== "video") return [];
  // A task goes only where the offer takes a clip at all.
  const o = offerOf(m, pay), tasks = o?.inputs?.videos ? o.params.task?.values || [] : [], out = [];
  for (const k of CLIP_MODES) {
    const e = m[k] && C.byId[m[k]];
    if (e && offerOf(e, pay)) out.push({ k, m: e });
    else if (tasks.includes(k)) out.push({ k, m, task: k });
  }
  return out;
}
export const clipMode = (m, pay) => { const ms = clipModes(m, pay); return ms.find((x) => x.k === wanted().clip_mode) || ms[0] || null; };
export function clipRun(m, pay) {
  const c = sources().length ? clipMode(m, pay) : null;
  return c ? { m: c.m, task: c.task || "" } : { m, task: "" };
}
export const editModel = (m, pay) => clipRun(m, pay).m;

/* Clips. */
export const inputsOf = (m, pay) => offerOf(m, pay)?.inputs || {};
// The longest clip the model takes on this payment: the most of one clip and
// of all clips together, and the free plan's own limit where it names one.
export function maxSecs(m0, pay) {
  const m = editModel(m0, pay);
  const v = inputsOf(m, pay).videos, plan = pay === "free" ? freePlan(m) : null;
  const mx = Math.min(v?.secs?.max || m.traits?.source_video?.max_seconds || Infinity, v?.total_secs || Infinity);
  return plan?.max_source_seconds ? Math.min(mx, plan.max_source_seconds) : mx;
}
export const minSecs = (m0, pay) => { const m = editModel(m0, pay); return inputsOf(m, pay).videos?.secs?.min || m.traits?.source_video?.min_seconds || 0; };
// framy checks a clip against the model's limits to the millisecond, so only
// rounding is let through here.
const SLACK = 0.005;
// media.DefaultMaxSeconds: the longest clip the server takes up whole.
export const UPLOAD_MAX_S = 60;
const lenOf = (f) => (f === clip() && S.cut ? S.cut.seconds : f.secs);
// The frames that take the first clip: the shortest of them sets how long its part is, the longest-minded how short.
function clipTakers() {
  const c = clip(), i = c ? S.files.indexOf(c) : -1;
  return i < 0 ? [] : plan().filter((it) => route(it.m, it.pay)[i]?.go);
}
export function cutLimits() {
  const ts = clipTakers();
  if (!ts.length) { const m = M(), pay = payOf(m); return { max: maxSecs(m, pay), min: minSecs(m, pay) }; }
  return { max: Math.min(...ts.map((it) => maxSecs(it.m, it.pay))), min: Math.max(...ts.map((it) => minSecs(it.m, it.pay))) };
}
// The part of the first clip a press needs picked: the shortest any of its frames takes.
export function cutNeeded() {
  const cs = clipTakers().map((it) => needsCut(it.m, it.pay)).filter(Boolean);
  return cs.length ? Math.min(...cs) : 0;
}
// The first clip is longer than the model takes, and no part of it is chosen yet.
export function needsCut(m = M(), pay = payOf(m)) {
  const c = clip();
  if (!c || !c.secs || !route(m, pay)[S.files.indexOf(c)]?.go) return 0;
  const mx = maxSecs(m, pay);
  if (S.cut && S.cut.seconds <= mx + SLACK) return 0;
  return c.secs > mx + SLACK ? mx : 0;
}

// Which attached files go into the run, and why the others stay out.
export function route(m, pay) {
  const max = photoLimit(m, pay), plan = pay === "free" ? freePlan(m) : null, i = inputsOf(m, pay), vi = i.videos, cap = i.files || Infinity;
  // In a video the pictures go by their slots, and frames go alone.
  const vid = m.kind === "video" && S.kind === "video";
  const nf = plan ? (plan.start_frame ? 1 : 0) : i.images?.frames || 0, frames = vid && nf > 0 && framed();
  const nr = plan ? (plan.start_frame ? 0 : Math.min(i.images?.refs || 0, plan.max_inputs ?? Infinity)) : i.images?.refs || 0;
  const keyRefs = !!offerOf(m, "openrouter")?.inputs?.images?.refs;
  let n = 0, nv = 0, all = 0, secs = 0, na = 0, asecs = 0;
  return S.files.map((f) => {
    // A voice takes only the files put to it in its own composer, the voice
    // to clone; the photos and sounds of the other kinds wait there, unseen.
    if (m.kind === "speech" && !f.voice) return { hide: true };
    // A sound is a reference, within the model's count, length and size;
    // framy takes one up to a minute where the model names no length.
    if (f.kind === "audio") {
      const ai = i.audio, mx = ai?.secs?.max || 60;
      if (frames) return { why: t("why.frames_alone") };
      if (!ai) return { why: plan && offerOf(m, "openrouter")?.inputs?.audio ? t("why.free_no_sounds") : t("why.no_sounds") };
      if (plan) return { why: t("why.free_no_sounds") };
      if (na >= ai.max) return { why: t("why.max_sounds", { n: ai.max }), more: true };
      if (f.secs && f.secs > mx + SLACK) return { why: t("why.clip_long", { n: fmtNum(mx) }) };
      if (f.secs && ai.secs?.min && f.secs < ai.secs.min - SLACK) return { why: t("why.clip_short", { n: fmtNum(ai.secs.min) }) };
      if (f.secs && ai.total_secs && asecs + f.secs > ai.total_secs + SLACK) return { why: t("why.clips_total", { n: fmtNum(ai.total_secs) }) };
      if (ai.max_bytes && f.bytes > ai.max_bytes) return { why: t("why.sound_big", { n: fmtNum(Math.floor(ai.max_bytes / 1e6)) }) };
      if (all >= cap) return { why: t("why.max_files", { n: cap }) };
      na++; all++; asecs += f.secs || 0;
      return { go: true, tag: f.secs ? fmtSecs(f.secs) : "" };
    }
    if (vid && f.kind === "image") {
      const s = slotOf(f);
      if (s === "ref" && frames) return { why: t("why.frames_alone") };
      if (all >= cap) return { why: t("why.max_files", { n: cap }) };
      if (s === "start" && !nf) return { why: plan ? t("why.free_no_photos") : t("why.no_frames") };
      if (s === "end" && nf < 2) return { why: t("why.no_end") };
      if (s === "ref" && !nr) return { why: plan && keyRefs ? t(plan.start_frame ? "why.free_start" : "why.free_no_photos") : t("why.no_refs") };
      if (s === "ref" && n >= nr) return { why: t("why.max_photos", { n: nr }), more: true };
      if (s === "ref") n++;
      all++;
      return { go: true };
    }
    if (f.kind === "video") {
      if (frames) return { why: t("why.frames_alone") };
      if (vid && f.slot === "ref" && vi?.role !== "reference") return { why: t("why.no_ref_clips") };
      if (!vi) return { why: t("why.no_clips") };
      if (plan && !needsVideo(m)) return { why: t("why.free_no_clips") };
      if (nv >= vi.max) return { why: vi.max > 1 ? t("why.max_clips", { n: vi.max }) : t("why.one_clip"), more: true };
      // A voice tool's clip (Dubbing's) goes whole, within the minute the server takes up: no part is picked.
      const len = lenOf(f), mx = m.kind === "speech" ? Math.min(maxSecs(m, pay), UPLOAD_MAX_S) : maxSecs(m, pay);
      // The first clip of a video can be cut to fit; the others go as they are.
      if (f.secs && len > mx + SLACK && (f !== clip() || m.kind === "speech")) return { why: t("why.clip_long", { n: fmtNum(mx) }) };
      if (f.secs && vi.secs?.min && Math.min(len, mx) < vi.secs.min - SLACK) return { why: t("why.clip_short", { n: fmtNum(vi.secs.min) }) };
      if (f.secs && vi.total_secs && secs + Math.min(len, mx) > vi.total_secs + SLACK) return { why: t("why.clips_total", { n: fmtNum(vi.total_secs) }) };
      if (all >= cap) return { why: t("why.max_files", { n: cap }) };
      nv++; all++; secs += Math.min(len || 0, mx);
      return { go: true, tag: f.secs ? fmtSecs(Math.min(len, mx)) : "" };
    }
    if (!max) return { why: plan && offerOf(m, "openrouter")?.inputs?.images ? t("why.free_no_photos") : t("why.no_photos") };
    if (n >= max) return { why: t("why.max_photos", { n: max }), more: true };
    if (all >= cap) return { why: t("why.max_files", { n: cap }) };
    n++; all++;
    return { go: true };
  });
}
// The files of a run in the order they go: the frames first, as frame_images names them.
const rank = (f) => (S.kind === "video" && f.kind === "image" ? SLOTS[f.slot] ?? 2 : 2);
export const going = (m, pay) => { const r = route(m, pay); return S.files.filter((f, i) => r[i]?.go).sort((a, b) => rank(a) - rank(b)); };
// Which of a video's first pictures are frames: frame_images, sent as the
// slots say. A free run's plan sets it on the server.
function withFrames(m, pay, set) {
  if (pay === "free" || m.kind !== "video" || S.kind !== "video" || !offerOf(m, pay)?.params?.frame_images) return set;
  const r = route(m, pay), on = (s) => S.files.some((f, i) => r[i]?.go && f.kind === "image" && slotOf(f) === s);
  const list = on("start") ? (on("end") ? ["first_frame", "last_frame"] : ["first_frame"]) : [];
  return list.length ? { ...set, frame_images: list } : set;
}

// The lengths a video can have with the files going into it, where the
// model makes fewer with them than it lists: Veo 3.1 from reference images
// at 8 s only, Omni 1.2 from frames, on a clip or going on from its own
// video at 3 to 10 s. null when any listed length goes. A free run goes as
// its plan says.
export function refLengths(m, pay) {
  const all = lengthLists(m, pay).map((l) => l.d);
  return all.length ? all.reduce((a, d) => a.filter((x) => d.some((y) => +y === +x))) : null;
}
// Which files keep a length out: "refs", "frames" or "clip", else null.
export const lengthWhy = (m, pay, x) => lengthLists(m, pay).find((l) => !l.d.some((y) => +y === +x))?.why || null;
function lengthLists(m, pay) {
  if (pay === "free" || m.kind !== "video" || S.kind !== "video") return [];
  const ins = inputsOf(m, pay), r = route(m, pay), has = new Set();
  S.files.forEach((f, i) => { if (r[i]?.go) has.add(f.kind + ":" + slotOf(f)); });
  const lists = [];
  if (has.has("image:ref")) lists.push({ why: "refs", d: ins.images?.ref_durations });
  if (has.has("image:start") || has.has("image:end")) lists.push({ why: "frames", d: ins.images?.frame_durations });
  if ((has.has("video:source") || contFits(m, pay)) && ins.videos?.role === "source") lists.push({ why: "clip", d: ins.videos?.durations });
  return lists.filter((l) => l.d?.length);
}
// The length goes as chosen while the files allow it, else as the nearest
// they do; the choice is kept for when they are gone.
function withRefLengths(m, pay, set) {
  const d = "duration" in set ? refLengths(m, pay) : null;
  if (!d?.length || d.some((x) => +x === +set.duration)) return set;
  const near = d.reduce((a, x) => (Math.abs(x - set.duration) < Math.abs(a - set.duration) ? x : a));
  const v = offerOf(m, pay)?.params?.duration?.values?.find((x) => +x === +near);
  return { ...set, duration: v ?? near };
}

// A continuation fits the model that made the video, through the same provider, on a key.
export const contFits = (m, pay) => !!S.cont && m.kind === "video" && m.id === S.cont.model && pay === S.cont.pay;

// What the composer quotes for the run: the run as POST /api/jobs would get it.
// A file framy keeps goes by its id; one still in the browser, or a clip to be
// cut, by what the browser read of it.
export function runItem(m0 = M(), pay = payOf(m0), set0 = settings(m0, pay)) {
  const { m, set } = fastOf(m0, pay, set0), files = [], inputs = [];
  // A voice is priced by its text: the one typed, or before there is one, a
  // thousand characters, which the bar and the picker say.
  const voice = m.kind === "speech";
  for (const f of going(m, pay)) {
    const cut = f === clip() && S.cut;
    if (f.upload && !cut) inputs.push(f.upload);
    else files.push(cut ? { ...f.meta, seconds: S.cut.seconds } : f.meta);
  }
  const o = offerOf(m, pay), it = { offer: o.id, pay: S.signed ? (pay === "free" ? "free" : "key") : "", settings: set, files };
  if (inputs.length) it.inputs = inputs;
  if (contFits(m, pay)) it.continues = S.cont.job;
  // A voice's clip, the voice of the person's to clone, goes into its quote as any reference does.
  // A textless audio tool (Voice Changer, Isolator, Dubbing) is priced per minute before a file is attached.
  if (voice) {
    const tool = textless(m, pay);
    it.pay = S.signed ? "key" : "";
    it.prompt = tool ? "" : S.said || SAMPLE;
    if (tool && !files.length && !inputs.length) files.push(SAMPLE_AUDIO);
  }
  return it;
}
// The same model and payment with other settings, for the prices beside a choice.
export const altItem = (m, pay, set) => ({ ...runItem(m, pay, set), pay: "" });

/* A voice of the person's (mine.js): the voices kept at the offer's
   provider, the one chosen on the offer while it is still kept, and whether
   the run speaks with one, kept or cloned from a clip going with it. */
export const KEEPS = new Set(["gemini", "xai", "elevenlabs"]);
export const keeps = (o) => !!o && KEEPS.has(o.provider) && !S.mine?.off;
export const mineOf = (o) => (keeps(o) ? (S.mine?.voices || []).filter((v) => v.provider === o.provider) : []);
export const customOf = (o) => { const id = S.myVoice[o?.id]; return id ? mineOf(o).find((v) => v.id === id) || null : null; };
// Whether a voice field has anything to choose: more than one of the model's
// voices (or one, beside none, for a second voice), a voice typed in (Fish's
// library), or a voice the person keeps at the provider. Without, it is not shown.
export function picksVoice(o, name = "voice") {
  const p = o?.params?.[name];
  if (name === "voice" && keeps(o) && S.signed) return true;
  return !!p && (p.type === "text" || (p.values || []).length > (OPTIONAL.has(name) ? 0 : 1));
}
// A sound that is the source of a tool (Voice Changer, Voice Isolator, Dubbing) is the sound to work on, not a voice to clone.
export const sourceSound = (m, pay) => m?.kind === "speech" && (inputsOf(m, pay).audio?.role === "source" || !!inputsOf(m, pay).videos);
export const cloning = (m, pay) => m?.kind === "speech" && !sourceSound(m, pay) && going(m, pay).some((f) => f.kind === "audio");
export const ownVoice = (m, pay) => m?.kind === "speech" && (!!customOf(offerOf(m, pay)) || going(m, pay).some((f) => f.kind === "audio" || f.kind === "video"));

// The text a voice is priced by before there is one: a thousand characters of English.
export const SAMPLE = "The quick brown fox jumps over the lazy dog. ".repeat(23).slice(0, 1000);
// The recording length an audio tool is priced by before one is attached: one minute.
export const SAMPLE_AUDIO = { content_type: "audio/mpeg", seconds: 60 };
// How long the typing pauses before a voice's price is asked for its text.
export const SAID_MS = 350;
// The longest text the voice of a model and payment takes.
export const limitOf = (m, pay = payOf(m)) => textLimit(offerOf(m, pay));
export const textLen = (s) => [...s].length;
// Every take of a voice reads the same text: the shortest limit among them holds.
export const textCap = (P = plan()) => { const l = Math.min(...P.map((it) => limitOf(it.m, it.pay) || Infinity)); return l < Infinity ? l : 0; };

// A model that cannot take what is attached says why, quietly.
export function misfit(m) {
  const n = images().length, c = clips().length;
  if (needsVideo(m) && !c) return t("misfit.needs_clip");
  if (c && !takesVideo(m)) return t("misfit.no_clips");
  if (!n && needsImage(m)) return t("misfit.needs_photo");
  const lim = Math.max(...pays(m).map((p) => photoLimit(m, p)));
  if (n > lim) return lim ? t("misfit.max_photos", { n: lim }) : t("misfit.no_photos");
  return "";
}
export const famMisfit = (f) => (f.cur.every((v) => misfit(v.m)) ? misfit(f.def.m) : "");

/* The blob: links the person's files show by. A file keeps its link while
   the composer or the run on the stage holds it, since Edit the prompt and
   Again bring a run's files back with their pictures. Once neither does,
   nothing can show it again: the link goes, and the browser lets go of the
   file, a clip of hundreds of MB among them. */
const linked = new Set();
export const holdLinks = (fs) => { for (const f of fs) if (f.file && f.url?.startsWith("blob:")) linked.add(f); };
export function freeLinks() {
  const held = new Set([...S.files, ...(S.run?.files || [])]);
  for (const f of linked) if (!held.has(f)) { URL.revokeObjectURL(f.url); linked.delete(f); }
}

/* Uploads. framy keeps one an hour for a job to take it (storage.UploadTTL),
   and the composer holds one by its id for at most RENEW (upAt: when the
   oldest of the file's ids that no job took went up). Past that, or when
   framy says it no longer has one (unknown_input), a file the browser still
   has goes up again with the next press, a part of a clip is cut again and a
   clip's last frame is taken from it again; the prices go meanwhile by what
   the browser read of it. An id a job took (held) lives as long as that job,
   so time alone does not send it again: an Again an hour later does not
   upload the clip twice. A file of a run framy made stays with that run. */
const RENEW = 50 * 60e3;
// What the page can send again: a file still in the browser, or a clip's last frame.
const renewable = (f) => !!(f.file || f.frameOf?.result);
export function renewFiles(fs = S.files, all = false) {
  let any = false;
  for (const f of fs) {
    if (!renewable(f) || (!all && !(f.upAt && Date.now() - f.upAt >= RENEW))) continue;
    const keep = (id) => !all && !!f.held?.includes(id);
    for (const [k, id] of Object.entries(f.cuts || {})) if (!keep(id)) { delete f.cuts[k]; any = true; }
    if (f.upload && !keep(f.upload)) { f.upload = 0; f.token = ""; any = true; }
    delete f.upAt;
    if (all) delete f.held;
  }
  return any;
}
// A job took these files, ids[i] of fs[i]: framy keeps them with it.
export function holdFiles(fs, ids) {
  fs.forEach((f, i) => {
    if (!ids[i] || !renewable(f)) return;
    f.held = [...new Set([...(f.held || []), ids[i]])];
    if ([f.upload, ...Object.values(f.cuts || {})].every((id) => !id || f.held.includes(id))) delete f.upAt;
  });
}
// The prices found a file framy no longer keeps among the composer's: they go up again.
export function renewRefused() {
  // Only a file the site sent and can send again can be one framy swept; without one there is nothing to look for.
  if (!M() || !S.signed || !S.files.some((f) => renewable(f) && (f.upload || Object.keys(f.cuts || {}).length))) return false;
  return plan().some((it) => known(runItem(it.m, it.pay, it.set))?.refusal?.error === "unknown_input") && renewFiles(S.files, true);
}

/* What the one button does now: it always names the next step, for every frame of the press. */
export function next(prompt) {
  if (!M()) return { label: t("go.create"), on: false };
  const voice = S.kind === "speech", items = plan(), cont = items.some((it) => contFits(it.m, it.pay));
  // A tool that works on a file takes no words: the file is what it waits for (Voice Changer, Dubbing, Aurora).
  const wordless = items.every((it) => textless(it.m, it.pay)), empty = !wordless && !prompt.trim() && (voice || !S.files.length) && !cont;
  if (!S.signed && S.mini && S.expired) return { label: t("go.close"), act: "close", on: true, why: reopenText() };
  if (!S.signed && S.unsure) return { label: t("go.offline"), on: false };
  // Signing in needs no prompt: the button goes at once, and what is typed meanwhile waits for the return.
  if (!S.signed) return { label: t(S.mini ? "go.create" : "go.signin"), act: "signin", on: true };
  if (!S.online) return { label: t("go.offline"), on: false };
  if (S.busy) return { label: t("go.starting"), on: false, busy: true };
  // A free frame is there only while free can pay (holds, basePay); one past what is left is short.
  const fi = items.find((it) => it.pay === "free"), k = fi?.m.kind;
  if (fi && items.some((it) => it.short)) return { label: t("go.free_only", { n: freeLeft(k) }), on: false, why: freesAt(k) ? t("bar.free_back", { at: fmtAt(freesAt(k)) }) : "" };
  const nokey = items.find((it) => it.pay !== "free" && !keyOk(it.pay));
  if (nokey) return keyStep(nokey.pay, nokey.m);
  for (const it of items) {
    const r = route(it.m, it.pay);
    if (needsVideo(it.m) && !contFits(it.m, it.pay) && !S.files.some((f, i) => f.kind === "video" && r[i]?.go)) return { label: t("go.need_clip"), on: false };
    if (!images().length && needsImage(it.m)) return { label: t("go.add_photo"), on: false };
    if (needsSound(it.m) && !going(it.m, it.pay).some((f) => f.kind === "audio")) return { label: t("go.add_sound"), on: false };
    if (it.m.kind === "speech" && textless(it.m, it.pay) && !going(it.m, it.pay).length) return { label: t(takesVideo(it.m) ? "go.add_source" : "go.add_sound"), on: false };
  }
  const cut = voice ? 0 : cutNeeded();
  if (cut) return { label: t("go.pick_part", { n: fmtNum(cut) }), icon: "film", act: "cut", on: true };
  if (voice && !wordless) {
    const lim = textCap(items), n = textLen(prompt.trim());
    if (lim && n > lim) return { label: t("go.text_long"), on: false, why: t("bar.text_long", { n: fmtNum(lim) }) };
    // The price on the bar is of the text as it was when the typing paused: Create waits for it.
    if (prompt.trim() !== S.said) return { label: t("go.create"), icon: "spark", act: "create", on: false };
  }
  // A voice of the person's goes with their word for this run, given in the settings.
  if (voice && items.some((it) => ownVoice(it.m, it.pay)) && !(S.word && S.mine?.version)) return { label: t("go.word"), on: false, why: t("bar.word") };
  for (const it of items) {
    const q = known(runItem(it.m, it.pay, it.set));
    if (q?.refusal?.error === "no_connection" || q?.refusal?.error === "connection_invalid") return keyStep(offerOf(it.m, it.pay).provider, it.m);
    if (q?.refusal) return { label: refusalLabel(q.refusal, it.m), on: false };
  }
  // A run on a key starts at the price the bar shows, so not before the bar shows one.
  const paid = paidItems(items);
  if (paid.length && !(items.length < 2 ? priced(paid[0]) : knownTotal(paid)?.total)) return { label: t("go.create"), icon: "spark", act: "create", on: false };
  return { label: t("go.create"), icon: "spark", act: "create", on: !empty };
}
// Why the Mini App has to be opened again, and that it has to.
export const reopenText = () => t(S.expired === "init_data_expired" ? "auth.mini_expired" : "auth.mini_failed");
// A key is missing or stopped working: the button opens the settings at it.
// When it is there because free cannot pay now, the line under the price
// says when free is back.
const keyStep = (p, m) => ({ label: t(connection(p) ? "go.rekey" : "go.connect", { provider: PNAME[p] || p }), icon: "key", act: "key", provider: p, on: true, why: freeBack(m) });
function freeBack(m) {
  if (!S.signed || !m || !freePlan(m) || !fitsFree(m) || freeCan(m)) return "";
  const k = m.kind;
  if (freePlan(m).unmetered) return S.closedWords > Date.now() ? t("go.free_closed", { time: fmtTime(S.closedWords) }) : "";
  if (S.closed[k] > Date.now()) return t("go.free_closed", { time: fmtTime(S.closed[k]) });
  return freesAt(k) ? t("bar.free_back", { at: fmtAt(freesAt(k)) }) : "";
}
export function refusalLabel(r, m) {
  switch (r.error) {
    case "free_limit": return t("go.free_out");
    case "free_closed": return t("go.free_closed", { time: fmtTime(Date.parse(r.until) || Date.now()) });
    case "no_connection": case "connection_invalid": return t("go.connect", { provider: PNAME[offerOf(m, payOf(m)).provider] || "" });
    case "wrong_inputs": case "unknown_input": return t("go.files_dont_fit");
    case "not_free": return t("go.not_free");
    case "cannot_continue": return t("go.cannot_continue");
    default: return t("go.cant");
  }
}
// Asks for the prices the composer shows now: of every frame.
export const quoteNow = () => { if (M()) for (const it of plan()) need(runItem(it.m, it.pay, it.set)); };
export { takesVideo, takesAudio, textless, takesSource };
