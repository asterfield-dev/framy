// The catalog as the composer sees it: GET /api/catalog grouped into
// families, what each model takes, and the settings
// a person can change. Prices are not here: they come from POST /api/quote.
import { h, ic } from "./dom.js";
import { t, has, fmtNum, fmtList, fmtIsoDay, lang } from "./i18n.js";
import LOGOS from "assets:logos";

export const C = { models: [], byId: {}, FAM: [], famOf: {}, varOf: {}, recommend: {}, src: null, flows: false };

// The providers as people see them, the same names the bot and the chat use
// (catalog.ProviderName): Google's is AI Studio, where its key is made.
export const PNAME = { openrouter: "OpenRouter", openai: "OpenAI", gemini: "AI Studio", xai: "SpaceXSI", alibaba: "Alibaba Token Plan", elevenlabs: "ElevenLabs", fal: "fal.ai" };

/* ElevenLabs makes pictures and videos through its Flows API, which a Pro plan
   or above opens, with the Image & Video permission on the key (the connection's
   capabilities.image_video). Until the person has such a key, those offers are
   not offered: a model whose only offers they are (Creatify Aurora) is not in
   the catalog the page shows at all. gateFlows tells the page the key is there
   or gone and builds the catalog again. */
const flowGated = (m, o) => o.provider === "elevenlabs" && (m.kind === "image" || m.kind === "video");
function gated(m, open) {
  if (open || !m.offers.some((o) => flowGated(m, o))) return m;
  const offers = m.offers.filter((o) => !flowGated(m, o));
  return offers.length ? { ...m, offers } : null;
}
export function gateFlows(open) {
  if (open === C.flows) return false;
  C.flows = open;
  if (C.src) loadCatalog(C.src);
  return true;
}

export function loadCatalog(cat) {
  C.src = cat;
  const models = (cat.models || []).map((m) => gated(m, C.flows)).filter(Boolean);
  Object.assign(C, { models, byId: {}, FAM: [], famOf: {}, varOf: {}, recommend: cat.recommend || {}, gifSheet: cat.gif_sheet || null });
  for (const m of models) C.byId[m.id] = m;
  const byKey = {};
  models.forEach((m, i) => {
    // A fast mode of a model is a switch in that model's settings, not a variant of its own.
    if (m.fast_of && C.byId[m.fast_of]) return;
    // So is an edit or an extend of a clip: the model runs it when a clip to work on is attached (clipRun).
    if ((m.edit_of && C.byId[m.edit_of]) || (m.extend_of && C.byId[m.extend_of])) return;
    const fm = m.family || {}, key = fm.id || m.id;
    let f = byKey[key];
    if (!f) { f = byKey[key] = { key, name: fm.name || m.name, order: i, vars: [] }; C.FAM.push(f); }
    // The note is a line of the interface, in the language the page speaks: the catalog's
    // is in the language the server guessed for the request, which can be another.
    f.vars.push({ id: m.id, m, gen: fm.gen || "", tier: fm.tier || "", label: fm.label || m.name,
      get note() { return has("note." + m.id) ? t("note." + m.id) : m.note || ""; },
      tool: fm.tool || "", rare: !!fm.rare, fmt: fm.format || "", of: fm.of || "", rank: fm.rank ?? 0, outBy: fm.outdated_by, isDef: !!fm.default });
  });
  C.FAM.forEach((f, i) => {
    f.idx = i;
    // The strongest on the left: rank 0 is the family's best.
    f.vars.sort((a, b) => a.rank - b.rank);
    for (const v of f.vars) { C.famOf[v.id] = f; C.varOf[v.id] = v; }
    for (const v of f.vars) v.by = v.outBy && C.varOf[v.outBy] ? C.varOf[v.outBy] : undefined;
    f.cur = f.vars.filter((v) => !v.by);
    f.old = f.vars.filter((v) => v.by);
    if (!f.cur.length) { f.cur = f.vars; f.old = []; }
    f.maker = f.vars[0].m.maker;
    f.kind = f.vars[0].m.kind;
    f.def = f.cur.find((v) => v.isDef) || f.cur[0];
    // A tool of one model of the row (Nano Banana 3 Upscale) is a switch of that model while the model is
    // current: v.base is the model. The rest (LTX 2.5 Upscale, of no version its maker names) are f.work,
    // switches of the row under the versions, f.vers.
    for (const v of f.vars) { const b = v.tool && C.varOf[v.of]; v.base = b && !b.by ? b : null; }
    // An image model whose edit of a photo is an endpoint of its own (Krea 3 and K3 Edit) is one model: it
    // runs its edit while a photo is attached (state.js, asRun). m.photo is the edit, m.words the model.
    for (const v of f.vars) if (v.base && v.tool === "edit" && v.m.kind === "image") { v.base.m.photo = v.m; v.m.words = v.base.m; }
    const own = f.cur.filter((v) => !v.tool);
    f.vers = own.length ? own : f.cur;
    f.work = own.length ? f.cur.filter((v) => v.tool && !v.base) : [];
    // A model that only works on a file of the person's and belongs to no model: in a group of its own.
    f.util = f.vars.every((v) => v.m.tool);
    // Videos made only from a clip or a sound of the person's (an upscale, a photo that speaks) come after the
    // models that start from words, in a maker's rows and in the order of prices, where theirs is of a second.
    f.fromFile = Number(f.kind === "video" && f.vers.every((v) => needsVideo(v.m) || needsSound(v.m)));
    f.title = f.vers.length > 1 || f.old.length ? f.name : f.vers[0].m.name;
  });
}

// The tools that are switches of a model, and the model a variant stands for in its row: a switch's is its model.
export const switchesOf = (id) => { const f = C.famOf[id]; return f ? f.cur.filter((v) => v.base?.id === id && !v.m.words) : []; };
export const homeOf = (id) => { const v = C.varOf[id]; return v?.base || v; };
// The switches that say how the model draws (Recraft's SVG, Utility and Styles) rather than what it does to a
// file of the person's: they stay on from one version of the row to the next. A variant can have two of them on
// (a style drawn as SVG). In the order of the card.
export const MODES = ["vector", "utility", "styles"];
export const modesOf = (v) => (v?.base && MODES.includes(v.tool) ? MODES.filter((k) => v.tool === k || (k === "vector" && v.fmt === "vector")) : []);
// The variant of a version with exactly these modes on, the version itself with none.
export const inModes = (base, ks) => (ks.length ? switchesOf(base.id).find((v) => modesOf(v).join() === ks.join()) : base);
// What a tool does, in the language of the page.
export const toolName = (v) => (has("tool." + v.tool) ? t("tool." + v.tool) : v.label);
export const modeName = (k) => t("tool." + k);

// A label that begins the model's own name is that name (Veo 3.1 in the Gemini Omni row).
export const vname = (m) => { if (m.words) return vname(m.words); const f = C.famOf[m.id], l = f && C.varOf[m.id].label; return f && f.vars.length > 1 && !m.name.startsWith(l) ? `${f.name} ${l}` : m.name; };
export const famText = (f) => (f.name + " " + f.maker + " " + f.vars.map((v) => v.m.name + " " + v.label + (v.tool || v.m.tool ? " " + toolName({ ...v, tool: v.tool || v.m.tool }) : "")).join(" ")).toLowerCase();

/* Marks: a model's own where it has one, else its maker's, else a monogram. */
const MAKER_LOGO = { "Alibaba": "alibaba", "AssemblyAI": "assemblyai", "Baidu": "baidu", "Creatify": "creatify", "Kandinsky": "kandinsky", "Black Forest Labs": "bfl", "ByteDance": "bytedance", "Canopy Labs": "canopylabs", "Deepgram": "deepgram", "Descript": "descript", "ElevenLabs": "elevenlabs", "Fish Audio": "fishaudio",
  "Bria": "bria", "Google": "google", "HeyGen": "heygen", "Ideogram": "ideogram", "Inworld": "inworld", "Kling": "kling", "Krea": "krea", "Lightricks": "lightricks", "Meta": "meta", "Microsoft AI": "microsoft", "MiniMax": "minimax", "Mistral": "mistral", "OpenAI": "openai", "PixVerse": "pixverse",
  "Qwen": "qwen", "Recraft": "recraft", "Runway": "runway", "Sand AI": "sandai", "Sesame": "sesame", "Sourceful": "sourceful", "Speechify": "speechify", "StepFun": "stepfun", "TBC": "tbc", "Tencent": "tencent", "Topaz": "topaz", "Topaz Labs": "topaz", "VEED": "veed", "Vidu": "vidu", "SpaceXSI": "xai" };
const FAMILY_LOGO = { "nano-banana": "nanobanana", "flux": "flux", "grok-image": "grok", "grok-video": "grok", "hailuo": "hailuo", "happyhorse": "happyhorse", "qwen-image": "qwen", "gemini-omni": "gemini", "seedream": "doubao", "seedance": "jimeng" };
const PROVIDER_LOGO = { openrouter: "openrouter", openai: "openai", gemini: "aistudio", xai: "xai", alibaba: "alibaba", elevenlabs: "elevenlabs", fal: "fal" };
export function famLogo(f) {
  const id = f.vars[0].id;
  // The overlay's mark of the model comes first: Muse's own, or Hugging Face's for an open-weight model whose maker has none.
  const own = f.vars[0].m.mark || FAMILY_LOGO[f.key] || (/black-forest-labs\/flux/.test(id) ? "flux" : /tencent/.test(id) ? "hunyuan" : null);
  return [own, MAKER_LOGO[f.maker]].filter(Boolean);
}
// A maker's group is headed by the maker's mark where it has one, never by the mark of one of its models.
const monogram = (maker) => (maker || "?").split(/\s+/).map((w) => w[0]).join("").slice(0, 2).toUpperCase();
function maskOf(slug) { const i = h("i", { "aria-hidden": "true" }); i.style.setProperty("--m", `url("${LOGOS[slug]}")`); return i; }
export function lg(chain, maker, cls = "") {
  const slug = [].concat(chain).find((s) => LOGOS[s]);
  return h("span", { class: "lg " + cls, "aria-hidden": "true", title: maker }, slug ? maskOf(slug) : monogram(maker));
}
export function provMark(p) {
  const slug = PROVIDER_LOGO[p];
  if (!LOGOS[slug]) return ic("key");
  const i = maskOf(slug); i.className = "lgi"; return i;
}

/* Offers and payment. A payment is a provider whose key runs the offer: framy pays for no run. */
export const pays = (m) => m.offers.map((o) => o.provider);
export const offerOf = (m, pay) => m.offers.find((o) => o.provider === pay) || m.offers[0];

/* What a model takes, from offers[].inputs. */
const anyIn = (m, f) => m.offers.some((o) => f(o.inputs || {}));
// A model whose maker edits or extends a clip at another endpoint takes one too (state.js, clipModes).
export const takesVideo = (m) => anyIn(m, (i) => !!i.videos) || !!(m.edit && C.byId[m.edit]) || !!(m.extend && C.byId[m.extend]);
export const takesAudio = (m) => anyIn(m, (i) => !!i.audio);
export const refVideo = (m) => anyIn(m, (i) => i.videos?.role === "reference");
export const needsVideo = (m) => m.offers.every((o) => (o.inputs?.videos?.min || 0) >= 1);
export const needsImage = (m) => m.offers.every((o) => (o.inputs?.images?.min || 0) >= 1);
export const needsSound = (m) => m.offers.every((o) => (o.inputs?.audio?.min || 0) >= 1);
// A tool of sound that works on a file and takes no words: Voice Changer, Voice Isolator, Dubbing,
// and the lip-sync video that moves a photo to a sound. Its offer does not list text among what it takes.
export const textless = (m, pay) => {
  const i = offerOf(m, pay)?.input_modalities;
  return !!i?.length && !i.includes("text");
};
// A tool that works on the files alone and takes words only as a hint: what to keep of the background, which
// parts go to layers, who in a clip becomes whom. What its prompt asks for.
const HINTED = { background: "prompt.background", layerize: "prompt.layerize", cutout: "prompt.cutout", maps: "prompt.maps", recast: "prompt.recast", render: "prompt.render" };
export const hinted = (m, pay) => (m && needsImage(m) && !textless(m, pay) && HINTED[m.tool || C.varOf[m.id]?.tool]) || "";
// A voice tool that is given a sound, or a clip, to work on: no voice to read the words with.
export const takesSource = (m, pay) => m?.kind === "speech" && ["audio", "videos"].some((k) => offerOf(m, pay)?.inputs?.[k]);
const maxOf = (m, f) => Math.max(0, ...m.offers.map(f));
export const refsOf = (m) => maxOf(m.photo || m, (o) => o.inputs?.images?.refs || 0);
export const framesOf = (m) => maxOf(m, (o) => o.inputs?.images?.frames || 0);
export const refClipsOf = (m) => maxOf(m, (o) => (o.inputs?.videos?.role === "reference" ? o.inputs.videos.max : 0));
export const soundsOf = (m) => maxOf(m, (o) => o.inputs?.audio?.max || 0);
export const hasAudio = (m) => m.offers.some((o) => o.params.generate_audio);
const keepsLength = (m) => !!m.traits?.source_video?.keeps_length;
// How many photos go into one run of this model and payment, and as what.
export function photoLimit(m, pay) {
  if (m.photo) return photoLimit(m.photo, pay);
  const im = offerOf(m, pay)?.inputs?.images;
  return !im ? 0 : m.kind === "video" ? Math.max(im.frames || 0, im.refs || 0) : im.refs || im.max || 0;
}

/* Settings. Only the ones a person decides go on the form; the rest keep the offer's default. */
export const SHOWN = ["output_format", "frame_count", "frame_duration_ms", "aspect_ratio", "size", "resolution", "quality", "duration", "generate_audio", "thinking_level", "thinking_mode", "complexity", "background", "google_search", "image_search", "creativity", "upscale_factor",
  "negative_prompt", "negativePrompt", "seed",
  // A voice's (docs/design.md, Voice): who reads, a second reader for a script, the language, the format, the pace and the direction in words.
  "voice", "second_voice", "language", "response_format", "speed", "pitch", "volume", "instructions",
  // ElevenLabs' voice: how steady, how close to the voice, how much style, the text's numbers and the sound around the voice.
  "stability", "similarity_boost", "style", "use_speaker_boost", "apply_text_normalization", "audio_filter", "audio_bg", "audio_space", "audio_reverb", "audio_distance", "audio_pan",
  // Voice Changer's noise, Dubbing's source language, how close the voices stay, and the names it should get right.
  "remove_background_noise", "source_language", "cloning_strength", "keyterms",
  // Voice Changer v2's: speech or singing, the sung pitch, the accent, the melody and the pace it takes from the new voice.
  "voice_changer_mode", "pitch_shift_semitones", "target_accent", "accent_strength", "melody_strength", "cadence_strength",
  // Creatify Aurora's: how closely the face follows the photo and the sound.
  "guidance_scale", "audio_guidance_scale",
  // fal.ai's: how hard a model thinks, the picture of the video (HDR, frames a second, the camera, a style),
  // the file it is kept in, what an edit keeps, and an upscaler's model and how far it invents.
  "reasoning_level", "hdr", "fps", "camera_motion", "art_style", "enable_thinking", "auto_fix", "codec", "bitrate_mode", "keep_audio",
  "edit_precision", "effect_strength", "system_prompt",
  "multi_clip", "extend_output", "num_inference_steps", "image_creativity", "shape_stacking", "preserve_alpha", "input_sharpness",
  "max_layers", "map_kind", "keep_outfit", "enhance_model", "face_enhancement", "subject_detection", "expressiveness_boost"];
export const SECONDARY = new Set(["background", "thinking_level", "thinking_mode", "complexity", "google_search", "image_search", "creativity", "negative_prompt", "negativePrompt", "seed",
  "response_format", "speed", "instructions",
  "stability", "similarity_boost", "style", "use_speaker_boost", "apply_text_normalization", "audio_filter", "audio_bg", "audio_space", "audio_reverb", "audio_distance", "audio_pan",
  "remove_background_noise", "source_language", "cloning_strength", "keyterms", "guidance_scale", "audio_guidance_scale",
  "pitch_shift_semitones", "target_accent", "accent_strength", "melody_strength", "cadence_strength",
  // A camera move stays in sight: on Hailuo's camera controls it is what the model is for.
  "reasoning_level", "hdr", "fps", "art_style", "enable_thinking", "auto_fix", "codec", "bitrate_mode", "keep_audio",
  "edit_precision", "effect_strength", "system_prompt",
  "multi_clip", "extend_output", "num_inference_steps", "image_creativity", "shape_stacking", "preserve_alpha", "input_sharpness",
  "max_layers", "enhance_model", "face_enhancement", "subject_detection", "pitch", "volume", "expressiveness_boost"]);
// Set by the person or not at all, with nothing to choose from: what a video should leave out, in
// words (Veo calls it negativePrompt, Kling and Wan negative_prompt), and a seed, a whole number.
// Left empty they are not sent, and the model goes as it would. Dubbing's source language (a code,
// else the model listens for it) and its key terms are such words too, and so is the system
// prompt of a picture model on fal.ai (Nano Banana's), which steers it across the request.
export const OPEN = new Set(["negative_prompt", "negativePrompt", "seed", "instructions", "source_language", "keyterms", "system_prompt"]);
// A voice's settings that go only when chosen: a second voice makes the text a script of two.
export const OPTIONAL = new Set(["second_voice"]);
// fal.ai's presets a model goes without unless one is chosen, where the catalog states no default:
// a style (Bria, PixVerse), an upscaled clip's frames a second (it keeps
// the source's), and a camera move where the model can also hold still (LTX). A model made for camera
// moves (Hailuo's camera controls) has no still among them, and its first move is its default.
const OWN = new Set(["art_style", "fps", "camera_motion"]);
export const ownWay = (o, name) => {
  const p = o?.params[name];
  return !!p && OWN.has(name) && p.default === undefined && o.defaults?.[name] === undefined
    && (name !== "camera_motion" || (p.values || []).includes("static"));
};
// The choices of such a setting: an enum's own, a range's usual frame rates within it.
const RATES = [24, 25, 30, 50, 60];
export const ownValues = (name, p) => (p.type === "enum" ? p.values : name === "fps" ? RATES.filter((x) => x >= p.min && x <= p.max) : []);
// The steps of an upscaler that takes any factor, with the one a run brought back. framy's CLI takes the rest.
const FACTORS = [1, 1.5, 2, 3, 4];
export const upscales = (p, v) => [...new Set([...FACTORS.filter((x) => x >= p.min && x <= p.max), ...(v == null ? [] : [+v])])].sort((a, b) => a - b);
// The voices are picked in a sheet of their own, after hearing them.
export const VOICES = new Set(["voice", "second_voice"]);
// Whose library each voice chosen here is of, by the maker in the model's id. A voice that is free text has
// no list to be missing from, so a voice of Fish's would go to ElevenLabs as a code nobody there knows:
// it goes to its own maker's models only, and is there again on the way back.
export const voiceMaker = new Map();
const makerId = (id) => String(id).split("/")[0];
export function noteVoices(id, set) { for (const k of VOICES) if (typeof set?.[k] === "string" && set[k]) voiceMaker.set(set[k], makerId(id)); }
const strange = (m, name, v) => VOICES.has(name) && voiceMaker.has(v) && voiceMaker.get(v) !== makerId(m.id);
export const SEED_MAX = 2147483647;
const openVal = (name, v) => (name === "seed" ? (Number.isInteger(v) && v >= 0 && v <= SEED_MAX ? v : undefined) : typeof v === "string" && v.trim() ? v : undefined);
const NEG = (name) => (name === "negativePrompt" ? "negative_prompt" : name);
export const SEARCH = ["google_search", "image_search"];
export const SICON = { output_format: "loop", frame_count: "frames", frame_duration_ms: "clock", aspect_ratio: "ratio", size: "ratio", resolution: "res", quality: "bars", thinking_level: "bars", thinking_mode: "bars", background: "checker", duration: "clock",
  generate_audio: "audio", fast: "bolt", google_search: "search", image_search: "image", upscale_factor: "res", creativity: "spark", complexity: "layers",
  negative_prompt: "without", negativePrompt: "without", seed: "dice",
  voice: "speech", second_voice: "speech", language: "globe", response_format: "audio", speed: "bolt", instructions: "edit",
  stability: "bars", similarity_boost: "layers", style: "spark", use_speaker_boost: "bolt", apply_text_normalization: "edit",
  audio_filter: "sliders", audio_space: "expand", audio_reverb: "loop", audio_bg: "grid", audio_distance: "shrink", audio_pan: "frames",
  remove_background_noise: "mute", source_language: "globe", cloning_strength: "speech", keyterms: "search",
  voice_changer_mode: "speech", pitch_shift_semitones: "audio", target_accent: "globe", accent_strength: "bars", melody_strength: "sliders", cadence_strength: "clock",
  guidance_scale: "bars", audio_guidance_scale: "audio",
  reasoning_level: "bars", hdr: "res", fps: "frames", camera_motion: "film", art_style: "spark", enable_thinking: "spark", auto_fix: "edit",
  codec: "sliders", bitrate_mode: "bars", keep_audio: "audio", edit_precision: "sliders", effect_strength: "sliders", system_prompt: "edit",
  multi_clip: "frames",
  extend_output: "expand", num_inference_steps: "bars", image_creativity: "spark", shape_stacking: "vector",
  preserve_alpha: "checker", input_sharpness: "sliders", max_layers: "layers", map_kind: "layers", keep_outfit: "checker", enhance_model: "res", face_enhancement: "spark",
  subject_detection: "search", pitch: "audio", volume: "audio", expressiveness_boost: "spark" };
// How far a slider moves at a step: a share from 0 to 1 by a twentieth, a pan by a tenth, a guidance by a half,
// how close the dubbed voices stay by a whole number. fal.ai's: a picture's sharpness and a voice's
// expressiveness by a twentieth, an edit's strength and a volume by a tenth, and the counts (steps, layers,
// frames a second, semitones, how far an upscaler invents) by one. Elsewhere by span: a half over three, else a tenth.
const STEPS = { stability: 0.05, similarity_boost: 0.05, style: 0.05, audio_distance: 0.05, audio_reverb: 0.05, audio_pan: 0.1, guidance_scale: 0.5, audio_guidance_scale: 0.5, cloning_strength: 1,
  input_sharpness: 0.05, expressiveness_boost: 0.05, effect_strength: 0.1, volume: 0.1, num_inference_steps: 1, image_creativity: 1, max_layers: 1, fps: 1, pitch: 1,
  pitch_shift_semitones: 1, accent_strength: 0.05, melody_strength: 0.05, cadence_strength: 0.05 };
const SHARES = new Set(["stability", "similarity_boost", "style", "audio_distance", "audio_reverb", "input_sharpness", "expressiveness_boost",
  "accent_strength", "melody_strength", "cadence_strength"]);
// Switches that read as on or off.
const ONOFF = new Set(["use_speaker_boost", "remove_background_noise", "hdr", "enable_thinking", "auto_fix", "keep_audio",
  "multi_clip", "preserve_alpha", "face_enhancement", "keep_outfit"]);
// A provider's presets, named in its own words: a value without a line of its own reads as its id in words
// ("dolly_in" as "Dolly in"), an upscaler's model as its name ("dione_dv" as "Dione DV").
const PRESETS = new Set(["camera_motion", "art_style", "enhance_model", "shape_stacking", "extend_output", "subject_detection", "edit_precision", "bitrate_mode"]);
const UPPER = new Set(["3d", "cg", "cgi", "dv", "hq", "tv"]);
const presetName = (name, v) => String(v).split("_").filter(Boolean)
  .map((w, i) => (UPPER.has(w) || /^v\d+$/.test(w) ? w.toUpperCase() : i === 0 || name === "enhance_model" ? w[0].toLocaleUpperCase() + w.slice(1) : w)).join(" ");
export const stepOf = (name, p) => (name === "duration" ? 1 : (STEPS[name] ?? (p.type === "range" ? (p.max - p.min > 3 ? 0.5 : 0.1) : 1)));
// The fields of an offer in the form's order. "size" is a choice only where
// it is the one way to set the shape and the resolution, as on GPT Image: a
// video model lists it beside its own aspect_ratio and resolution, and a
// boolean "size" is a switch of the provider's.
const sizeOnly = (o) => o.params.size.type === "enum" && !o.params.aspect_ratio && !o.params.resolution;
// The format is a choice of a picture or a GIF, on a model that makes GIFs (GPT Image 2.6);
// elsewhere it stays the provider's.
export const GIF = "gif";
export const makesGif = (o) => o?.params.output_format?.type === "enum" && o.params.output_format.values.includes(GIF);
// A video's file (Seedance's MP4 or MOV) is a choice of its own.
const CLIPS = ["mp4", "mov", "webm"];
export const clipFormat = (o) => o?.params.output_format?.type === "enum" && o.params.output_format.values.length > 1 && o.params.output_format.values.every((x) => CLIPS.includes(x));
export const fieldsOf = (o) => SHOWN.filter((n) => o.params[n] && (n !== "size" || sizeOnly(o)) && (n !== "output_format" || makesGif(o) || clipFormat(o)));

/* Voices. A voice's language, where its id says it: a MAI voice starts with
   its locale (en-US-Harper:MAI-Voice-2), a Deepgram one ends with it
   (aura-2-thalia-en), a Kokoro one's first letter is it (af_heart), a
   Voxtral preset starts with it (en_paul_neutral), and a Qwen-Audio voice of
   one language ends with it, a region after it where there is one
   (qwen-audio-3.1-tts-flash-veter_ru, brisa_es_mx). */
const KOKORO = { a: "en", b: "en", e: "es", f: "fr", h: "hi", i: "it", j: "ja", p: "pt", z: "zh" };
const QWEN_OWN = /^qwen-audio-[\d.]+-tts-[a-z]+-([a-z]+)_([a-z]{2,3})(?:_[a-z]{2})?$/;
// Alibaba's Norwegian and Filipino voices end with nn and tl; framy writes nb and fil.
const QWEN_CODES = { nn: "nb", tl: "fil" };
export function voiceLang(m, id) {
  const s = String(id), langs = m?.traits?.speaking?.languages || [];
  let x;
  if ((x = s.match(/^([a-z]{2,3})-[A-Z]{2}-/))) return x[1];
  if ((x = s.match(QWEN_OWN))) return QWEN_CODES[x[2]] || x[2];
  if ((x = s.match(/-([a-z]{2,3})$/)) && langs.includes(x[1])) return x[1];
  if (/kokoro/.test(m?.id || "") && (x = s.match(/^([a-z])[fm]_/))) return KOKORO[x[1]] || "";
  if ((x = s.match(/^([a-z]{2,3})_/)) && langs.includes(x[1])) return x[1];
  return "";
}
// A voice as people read it: the name a sample gives, else the name in its id
// without the model's prefixes, its locale and its version (Emily_v3.1).
const cap = (w) => (w ? w[0].toLocaleUpperCase() + w.slice(1) : w);
export function voiceName(m, id, given = "") {
  if (given) return given;
  const s = String(id ?? "");
  let x;
  if (s === "none") return t("voice.default"); // CSM's word for no voice of its list
  if ((x = s.match(/^[a-z]{2,3}-[A-Z]{2}-([^:]+)/))) return x[1];
  if ((x = s.match(/^aai-([a-z]+)$/))) return cap(x[1]);
  if ((x = s.match(/^(?:aura-\d+|flux)-([a-z]+)-[a-z]{2,3}$/))) return cap(x[1]);
  if ((x = s.match(/^[a-z][fm]_([a-z]+)$/)) && /kokoro/.test(m?.id || "")) return cap(x[1]);
  if ((x = s.match(/^(?:multi|zh|en|ja|es|id|pt|de|fr)_(?:male|female)_(.+?)_(?:v\d|mars|moon|uranus|jupiter).*$/))) return cap(x[1].replace(/_/g, " "));
  if ((x = s.match(QWEN_OWN))) return cap(x[1]);
  if ((x = s.match(/^([A-Za-z]+)_v\d+(?:\.\d+)*$/))) return cap(x[1]);
  if (/^[a-z]+$/.test(s)) return cap(s);
  if (/^[a-z]+(_[a-z]+)+$/.test(s)) return s.split("_").map(cap).join(" ");
  return s;
}
// A language in the page's language: "en" as "English", "pt-BR" as "Brazilian Portuguese".
let langNames = null;
export function langName(code) {
  try { langNames ||= new Intl.DisplayNames([document.documentElement.lang || "en"], { type: "language" }); return langNames.of(code) || code; } catch { return code; }
}
// The longest text a voice run of the offer takes (catalog.TextLimit).
export const textLimit = (o) => o?.text_limit || 0;
// The format a voice is kept in: MP3 where the model makes it, then WAV, so it plays in a browser.
const soundOf = (p) => ["mp3", "wav"].find((x) => p.values.includes(x)) ?? p.values[0];
// A setting that goes only with another (catalog.Param.Only): a GIF's frames with a GIF, a
// background with a picture. The other's value is the one chosen, else its default.
export const applies = (o, name, s) => Object.entries(o.params[name]?.only || {})
  .every(([k, vals]) => vals.some((x) => String(x) === String(s[k] ?? defOf(o, k))));
// What the composer offers of a setting another waits for: the form's own two
// formats where it is Image or GIF, nothing where the setting is not on the form.
const choosable = (o, k) => {
  const p = o.params[k];
  if (k === "upscale_factor" && p?.type === "range") return upscales(p);
  if (p?.type !== "enum" || !fieldsOf(o).includes(k)) return [];
  return k === "output_format" && makesGif(o) ? [stillOf(o), GIF] : p.values;
};
// The settings a setting or a value waits for (conds: Param.Only, or a value's
// Param.Needs) that the run does not meet now, each with the values of it the
// composer offers; null when it is met, and "never" when the form cannot meet it.
function unmet(o, conds, s) {
  const out = [];
  for (const [k, vals] of Object.entries(conds || {})) {
    if (vals.some((x) => String(x) === String(s[k] ?? defOf(o, k)))) continue;
    const can = choosable(o, k).filter((x) => vals.some((y) => String(y) === String(x)));
    if (!can.length) return "never";
    out.push({ k, vals: can, rest: choosable(o, k).filter((x) => !can.includes(x)) });
  }
  return out.length ? out : null;
}
// A setting that goes only with another (Kling's HDR at 1080p and 4K, Reverb
// with a Space) stays in sight while it does not, turned off and not to be
// pressed, saying with what (owner, 10 December 2026). What it waits for, else null.
export function waitsFor(o, name, s) {
  if (applies(o, name, s)) return null;
  const w = unmet(o, o.params[name]?.only, s);
  return w === "never" ? null : w;
}
// The same for one value of a setting (Param.Needs): a transparent background
// waits for PNG or WebP. "never" for a value the form cannot give.
export const needsOf = (o, name, v, s) => unmet(o, o.params[name]?.needs?.[String(v)], s);
// A value that goes only with another setting (catalog.Param.Needs): LTX 2.5 Fast past 10 s needs <= 1080p and <= 25 fps.
export const allows = (o, name, v, s) => Object.entries(o.params[name]?.needs?.[String(v)] || {})
  .every(([k, vals]) => vals.some((x) => String(x) === String(s[k] ?? defOf(o, k))));
// The picture a GIF switch goes back to: the format a picture has without a choice.
export const stillOf = (o) => { const p = o.params.output_format; return p.default !== undefined && p.default !== GIF ? p.default : p.values.find((x) => x !== GIF); };

export const gcd = (a, b) => (b ? gcd(b, a % b) : a);
export const ratioOfSize = (s) => { const [w, hh] = String(s).split("x").map(Number); const g = gcd(w, hh) || 1; return `${w / g}:${hh / g}`; };
// A size's resolution as the composer's row names it; a GIF's frame by its long side in pixels
// (frameK), since 1K is a picture's 1024 and a 960 px frame is not one.
export const sizeK = (s) => { const m = Math.max(...String(s).split("x").map(Number)); return m >= 3800 ? "4K" : m >= 2000 ? "2K" : m >= 1500 ? "1.5K" : m >= 900 ? "1K" : m + " px"; };
export const frameK = (s) => Math.max(...String(s).split("x").map(Number)) + " px";
export const ratioNum = (r) => { const [a, b] = String(r).split(/[:x]/).map(Number); return a && b ? a / b : 1; };
export const resScore = (v) => { const s = String(v); let m;
  if ((m = s.match(/^([\d.]+)k$/i))) return +m[1] * 1000; if ((m = s.match(/^(\d+)p$/i))) return +m[1]; if ((m = s.match(/^(\d+) px$/))) return +m[1];
  if ((m = s.match(/^(\d+)x(\d+)$/))) return Math.max(+m[1], +m[2]) / 1.024; return +s || 0; };
const STEP_ORDER = ["minimal", "low", "medium", "standard", "high", "hd", "xhigh", "max"];
const rankOf = (x) => { const s = String(x), i = STEP_ORDER.indexOf(s); return i >= 0 ? i : /^(\d+(\.\d+)?k|\d+p|\d+(x\d+)?)$/i.test(s) ? resScore(s) : NaN; };
// The smaller, weaker or shorter on the left; a list with no such order keeps the model's.
export const ordered = (v) => (v.some((x) => isNaN(rankOf(x))) ? v.slice() : v.slice().sort((a, b) => rankOf(a) - rankOf(b)));

export function label(name) { return t("set." + NEG(name)); }
// set is the run's settings, where the value's words depend on them: a GIF's size is a frame's.
export function show(name, v, set) {
  if (name === "seed") return t("val.seed", { n: String(v) });
  if (VOICES.has(name)) return voiceName(null, v);
  if (name === "instructions") { const x = String(v).trim().replace(/\s+/g, " "); return t("val.direction", { text: x.length > 40 ? x.slice(0, 39).trimEnd() + "…" : x }); }
  if (name === "language") return v === "auto" ? t("val.auto") : langName(String(v));
  if (name === "source_language") return v === "auto" ? t("val.auto") : langName(String(v).trim());
  if (name === "keyterms" || name === "system_prompt") { const x = String(v).trim().replace(/\s+/g, " "); return x.length > 40 ? x.slice(0, 39).trimEnd() + "…" : x; }
  if (name === "response_format") return String(v).toUpperCase();
  if (name === "speed" || name === "volume") return "×" + fmtNum(+v);
  if (name === "pitch" || name === "pitch_shift_semitones") return fmtNum(+v, { signDisplay: "exceptZero" });
  if (name === "fps") return t("unit.fps", { n: fmtNum(+v) });
  // A share from 0 to 1 reads as a percentage; a pan as the side and how far from the middle.
  if (SHARES.has(name)) return fmtNum(Math.round(+v * 100)) + "%";
  if (name === "audio_pan") { const n = Math.round(Math.abs(+v) * 100); return n ? (+v < 0 ? "L " : "R ") + fmtNum(n) + "%" : "0"; }
  if (name in STEPS) return fmtNum(+v, { maximumFractionDigits: 2 });
  if (ONOFF.has(name)) return t(v ? "val.on" : "val.off");
  if (name === "codec") return v === "auto" ? t("val.auto") : String(v).replace(/^h(\d+)$/i, "H.$1");
  // What to leave out, as far as a line of the summary holds it.
  if (OPEN.has(name)) { const x = String(v).trim().replace(/\s+/g, " "); return t("val.leave_out", { text: x.length > 40 ? x.slice(0, 39).trimEnd() + "…" : x }); }
  if (name === "duration") return t("unit.s", { n: fmtNum(+v) });
  if (name === "generate_audio") return t(v ? "val.with_sound" : "val.no_sound");
  if (name === "fast") return t(v ? "val.on" : "val.off");
  if (SEARCH.includes(name)) return t(v ? "val.search" : "val.no");
  if (name === "upscale_factor") return "×" + fmtNum(+v);
  if (name === "creativity") return t(+v ? "val.creative" : "val.faithful");
  if (name === "size") return ratioOfSize(v) + " · " + (set?.output_format === GIF ? frameK(v) : sizeK(v));
  if (name === "output_format") return v === GIF ? t("val.gif") : CLIPS.includes(v) ? String(v).toUpperCase() : t("val.image");
  if (name === "frame_count") return t("unit.frames", { n: fmtNum(+v) });
  if (name === "frame_duration_ms") return t("unit.ms", { n: fmtNum(+v, { useGrouping: false }) });
  if (name === "resolution" || name === "aspect_ratio") return v === "auto" ? t("val.auto") : String(v);
  const k = "val." + v, s = t(k);
  return s !== k ? s : PRESETS.has(name) ? presetName(name, v) : String(v);
}

export function pickVal(p, v) {
  if (v === undefined || v === null || !p) return undefined;
  if (p.type === "enum") return p.values.find((x) => String(x) === String(v));
  if (p.type === "range") return typeof v === "number" && v >= p.min && v <= p.max ? v : undefined;
  if (p.type === "boolean") return typeof v === "boolean" ? v : undefined;
}
function nearestRatio(values, r) { let best = null, d = Infinity; for (const v of values) { if (v === "auto") continue; const x = Math.abs(Math.log(ratioNum(v) / r)); if (x < d) { d = x; best = v; } } return best; }
function nearestSize(values, r, def) {
  const area = (s) => String(s).split("x").reduce((a, b) => a * b, 1);
  let best = def, d = Infinity;
  for (const v of values) { const x = Math.abs(Math.log(ratioNum(v) / r)) + 0.15 * Math.abs(Math.log(area(v) / area(def || v))); if (x < d) { d = x; best = v; } }
  return best;
}
// The language of the page among a list of language tags: the same tag, else the same primary tag, else English, else the first.
function tongueOf(values) {
  const tag = (x) => String(x).toLowerCase(), pri = (x) => tag(x).split("-")[0], want = tag(lang);
  return values.find((x) => tag(x) === want) ?? values.find((x) => pri(x) === pri(want)) ?? values.find((x) => pri(x) === "en") ?? values[0];
}
// The default voice in the page's language where voices carry a language tag, else English, else the first.
function voiceDefault(o, values) {
  const m = C.models?.find((x) => x.offers.includes(o));
  if (!m) return values[0];
  const want = String(lang).toLowerCase().split("-")[0];
  return values.find((x) => voiceLang(m, x) === want) ?? values.find((x) => voiceLang(m, x) === "en") ?? values[0];
}
// The default of a field, the photo's shape where the field is a shape.
export function defOf(o, name, src) {
  const p = o.params[name], d = o.defaults?.[name];
  if (name === "aspect_ratio" && o.id === "fal:lightricks/ltx-2.5/reframe" && p.type === "enum") {
    const want = src && src < 1 ? "16:9" : "9:16";
    if (p.values.includes(want)) return want;
  }
  if (src && name === "aspect_ratio" && o.id !== "openrouter:runway/aleph-2" && p.type === "enum") return p.values.includes("auto") ? "auto" : nearestRatio(p.values, src);
  if (src && name === "size" && p.type === "enum") return nearestSize(p.values, src, d);
  if (d !== undefined) return d;
  if (p.type === "enum" && p.default !== undefined && p.values.some((x) => String(x) === String(p.default))) return p.values.find((x) => String(x) === String(p.default));
  if (p.type === "enum" && name === "response_format") return soundOf(p);
  // A language the catalog does not default (Dubbing's) is the page's, else English: never the first of an alphabetical list. A list that opens on "auto" keeps it.
  if (p.type === "enum" && name === "language" && p.values[0] !== "auto") return tongueOf(p.values);
  if (p.type === "enum" && name === "voice") return voiceDefault(o, p.values);
  if (p.type === "enum") return p.values[0];
  if (p.type === "boolean") return p.default === true;
  // A voice reads at its own pace unless told otherwise.
  if (p.type === "range" && name === "speed" && !(typeof p.default === "number") && p.min <= 1 && p.max >= 1) return 1;
  if (p.type === "range") return typeof p.default === "number" && p.default >= p.min && p.default <= p.max ? p.default : p.min;
}
// A GIF of GPT Image 2.6 is drawn as one sheet of its frames, ⌈√F⌉ to a row, with the limits of one
// picture the catalog sends (gif_sheet, catalog.GIFFits): it takes the frame sizes of gif_values whose
// sheet fits its frames.
const sides = (s) => String(s).split("x").map(Number);
export const gifFits = (size, frames) => {
  const L = C.gifSheet;
  if (!L) return true;
  const [w, hh] = sides(size), c = Math.ceil(Math.sqrt(frames) - 1e-9), W = c * w, H = Math.ceil(frames / c) * hh;
  return W * H >= L.min_pixels && W * H <= L.max_pixels && W <= L.max_side && H <= L.max_side && Math.max(W, H) <= L.max_ratio * Math.min(W, H);
};
export const gifSizes = (o, frames) => (o.params.size?.gif_values || []).filter((v) => gifFits(v, frames));
// The frame size for a GIF asked at want (catalog.FitGIF): the largest of its shape that is not
// larger, else the smallest of its shape, else the largest of the nearest shape.
function gifSizeFor(list, want) {
  if (!list.length) return want;
  const area = (x) => sides(x).reduce((a, b) => a * b, 1), r = ratioOfSize(want), same = list.filter((x) => ratioOfSize(x) === r);
  if (same.length) {
    const fit = same.filter((x) => area(x) <= area(want)).sort((a, b) => area(b) - area(a));
    return fit[0] ?? same.slice().sort((a, b) => area(a) - area(b))[0];
  }
  const d = (x) => Math.abs(Math.log(ratioNum(ratioOfSize(x)) / ratioNum(r)));
  return list.slice().sort((a, b) => d(a) - d(b) || area(b) - area(a))[0];
}
// The size a run takes with its format and frames: on a GIF a frame size whose sheet fits them, the
// one asked for where it does; on a picture a picture's size, the shape of a GIF's frame kept.
function fitSize(o, out, src, want) {
  const p = o.params.size, has = (list) => list.some((x) => String(x) === String(want));
  if (out.output_format !== GIF) return want !== undefined && !has(p.values) && has(p.gif_values) ? nearestSize(p.values, ratioNum(ratioOfSize(want)), o.defaults?.size) : out.size;
  const list = gifSizes(o, out.frame_count ?? defOf(o, "frame_count", src));
  if (want !== undefined && has(list)) return list.find((x) => String(x) === String(want));
  return gifSizeFor(list, want !== undefined && (has(p.values) || has(p.gif_values)) ? want : out.size);
}
// The settings a run goes with: what the person chose where the offer has it, else the default.
export function settings(m, pay, wanted, src) {
  const o = offerOf(m, pay), out = {};
  if (!o) return out;
  for (const name of fieldsOf(o)) {
    if (OPEN.has(name)) { const v = openVal(name, wanted[name]); if (v !== undefined) out[name] = v; continue; }
    // A second voice that is free text is read below, as the first is.
    if (o.params[name].type !== "text" && (OPTIONAL.has(name) || ownWay(o, name))) { const v = pickVal(o.params[name], wanted[name]); if (v !== undefined) out[name] = v; continue; }
    // A voice that is free text (Fish's library) goes as chosen, and without a choice the model reads with its own.
    // The language of a voice that reads any is its own to hear unless the person names one.
    if (o.params[name].type === "text") { if (typeof wanted[name] === "string" && wanted[name] && !strange(m, name, wanted[name]) && !(name === "language" && wanted[name] === "auto")) out[name] = wanted[name]; continue; }
    const w = pickVal(o.params[name], wanted[name]);
    out[name] = w !== undefined ? w : defOf(o, name, src);
  }
  if ("size" in out && o.params.size.gif_values) out.size = fitSize(o, out, src, wanted.size);
  // What goes only with another goes while it does: a GIF has no background, a picture no frames.
  for (const name of Object.keys(out)) if (!applies(o, name, out)) delete out[name];
  for (const name of Object.keys(out)) {
    const p = o.params[name];
    if (p?.type === "enum" && p.needs && !allows(o, name, out[name], out)) {
      const valid = p.values.filter((x) => allows(o, name, x, out));
      if (valid.length) {
        const curNum = Number(out[name]);
        out[name] = Number.isFinite(curNum) && valid.every((x) => Number.isFinite(Number(x)))
          ? valid.reduce((a, b) => (Math.abs(Number(b) - curNum) < Math.abs(Number(a) - curNum) ? b : a))
          : valid[0];
      }
    }
  }
  if (m.fast && C.byId[m.fast]?.offers.some((x) => x.provider === pay)) out.fast = wanted.fast === true;
  return out;
}

function unionOf(offers, name) { const all = []; for (const o of offers) for (const v of o.params[name]?.values || []) if (!all.some((x) => String(x) === String(v))) all.push(v); return all; }
export const union = (m, name) => unionOf(m.offers, name);
export function resRangeOf(offers) {
  let v = unionOf(offers, "resolution").filter((x) => x !== "auto");
  if (!v.length) v = unionOf(offers, "size").map((s) => sizeK(s));
  if (!v.length) return null;
  v.sort((a, b) => resScore(a) - resScore(b));
  return [String(v[0]), String(v[v.length - 1])];
}
export function durRangeOf(ms) {
  const d = ms.flatMap((m) => m.offers).flatMap((o) => { const p = o.params.duration; return !p ? [] : p.values || [p.min, p.max]; }).map(Number).filter((x) => x > 0);
  if (d.length) return [Math.min(...d), Math.max(...d)];
  const p = ms.map((m) => m.traits?.picks_length).filter(Boolean);
  return p.length ? [Math.min(...p.map((x) => x.min)), Math.max(...p.map((x) => x.max))] : null;
}
/* What a model takes and what it gives, through the provider that would run it: {k, icon, short, say}. A
   badge of a list is the icon, or the short word where the value speaks for itself (8K, 30 s, SVG), never
   both; say is the whole of it, beside the icon in a card and over the badge under the mouse. One with
   neither icon nor short is said in the cards alone. */
export function abilities(m, pay) {
  const o = offerOf(m, pay), p = o.params, inp = offerOf(m.photo || m, pay).inputs || {}, takes = [], gives = [];
  const one = { ...m, offers: [o] }, src = m.traits?.source_video || {};
  const take = (k, icon, say) => takes.push({ k, icon, say }), give = (k, short, say, icon) => gives.push({ k, short, say, icon });
  const im = inp.images, refs = im?.refs || 0, frames = im?.frames || 0;
  if (refs || frames) take("photos", "image", refs > 1 ? t("fact.photos", { n: refs }) : frames ? t(frames > 1 ? "det.frames" : "fact.frame_start") : im.min && !m.words ? t("misfit.needs_photo") : t("fact.photo_one"));
  const v = inp.videos;
  if (v) {
    const top = v.role === "source" && (src.max_seconds || v.secs?.max);
    take("clips", "film", top ? t("fact.clip_up_to", { n: fmtNum(top) }) : v.max > 1 ? t("fact.clips_n", { n: v.max }) : t("fact.clip_one"));
  } else if (m.kind === "video" && takesVideo(m)) take("clips", "film", t("fact.clip_one"));
  const a = inp.audio;
  if (a) take("sounds", m.kind === "speech" ? "mic" : "audio", a.role === "source" && a.secs?.max ? t("fact.sound_up_to", { n: fmtNum(a.secs.max) }) : m.kind === "speech" ? t("fact.voice_rec") : a.max > 1 ? t("fact.sounds_n", { n: a.max }) : t("fact.sound_one"));
  if (m.kind === "speech") {
    const langs = m.traits?.speaking?.languages || [], voices = p.voice?.values?.length || 0;
    if (langs.length > 1) give("langs", t("fact.langs", { n: fmtNum(langs.length) }), t("fact.langs", { n: fmtNum(langs.length) }));
    else if (langs.length) give("langs", langName(langs[0]), langName(langs[0]));
    if (voices > 1) give("voices", t("fact.voices", { n: fmtNum(voices) }), t("fact.voices", { n: fmtNum(voices) }));
    if (p.second_voice) give("dialogue", t("fact.dialogue"), t("fact.two_voices"));
    if (!textless(m, pay) && textLimit(o)) takes.push({ k: "text", say: t("fact.chars", { n: fmtNum(textLimit(o)) }) });
    return { takes, gives };
  }
  if (m.family?.format === "vector") give("vector", "SVG", "SVG");
  const r = resRangeOf([o]);
  if (r) give("res", r[1], r[0] === r[1] ? r[1] : t("fact.up_to", { v: r[1] }));
  if (m.kind === "video") {
    const d = durRangeOf([one]);
    if (d) give("length", t("unit.s", { n: d[1] }), d[0] === d[1] ? t("unit.s", { n: d[0] }) : t("fact.len", { a: d[0], b: d[1] }));
    else if (keepsLength(m)) give("length", "", t("fact.len_as_clip"));
    if (p.generate_audio) give("sound", "", t("fact.sound"));
    return { takes, gives };
  }
  if (p.n?.max > 1) give("n", "\u200e×" + p.n.max, t("fact.at_once", { n: p.n.max }));
  if (p.background?.values?.includes("transparent")) give("clear", "", t("fact.transparent"), "checker");
  if (makesGif(o)) give("gif", t("val.gif"), t("val.gif"));
  return { takes, gives };
}
// What else it can do: its tools, and the settings few models have. A tool that is a version of its row
// (LTX 2.5 Upscale) is left out where the row lists it itself.
const RARE = ["multi_clip", "art_style", "camera_motion", "hdr", "google_search"];
export function extras(m, pay, listed) {
  const f = C.famOf[m.id], o = offerOf(m, pay), v = C.varOf[m.id];
  return [...new Set(switchesOf(m.id).map(toolName)), ...(f && !listed && !v?.tool ? f.work.map(toolName) : []), ...RARE.filter((n) => o.params[n]).map(label)];
}
// A model made for one thing says it in words: what it makes of what is brought.
export function purpose(m) {
  if (m.kind === "speech") return "";
  if (m.kind === "image") return needsImage(m) && !m.words ? t("fact.from_photo") : "";
  return needsVideo(m) ? t("fact.edits_clip") : needsSound(m) && needsImage(m) ? t("fact.photo_sound") : "";
}
// The badges of a list: made once each and copied, since a list opens with hundreds of them.
const made = new Map();
function badge(x) {
  const k = (x.icon || x.short) + "|" + x.say;
  if (!made.has(k)) made.set(k, h("span", { class: "cap" + (x.icon ? " i" : ""), role: "img", "aria-label": x.say, "data-tip": x.say }, x.icon ? ic(x.icon) : x.short));
  return made.get(k).cloneNode(true);
}
// In the composer's card (card) the rest, a GIF and the tools, has its switches right below.
export function badges(m, pay, card = false) {
  const { takes, gives: all } = abilities(m, pay), more = card ? [] : extras(m, pay), gives = card ? all.filter((x) => x.k !== "gif") : all, seen = (xs) => xs.filter((x) => x.icon || x.short).map(badge);
  const a = seen(takes), b = [...seen(gives), ...(more.length ? [badge({ short: "\u200e+" + more.length, say: fmtList(more) })] : [])];
  return a.length + b.length ? h("span", { class: "caps" }, a.length ? h("span", {}, a) : null, b.length ? h("span", {}, b) : null) : null;
}
export const said = (xs) => xs.map((x) => h("span", { class: "fact", "data-k": "fa-" + x.k }, x.icon ? ic(x.icon) : null, x.say));

export const factEl = ([icon, text, cls]) => h("span", { class: "fact" + (cls ? " " + cls : "") }, ic(icon), text);

// A model the maker closes: the day if named, and what replaces it. when and
// text are whole sentences, their full stop the language's own ("。" in
// Chinese and Japanese): when says that it closes, text also what replaces it.
export function deprecation(m) {
  if (!m.deprecated) return null;
  const to = m.successor && C.byId[m.successor];
  const toName = to ? (C.famOf[to.id] === C.famOf[m.id] ? C.varOf[to.id].label : vname(to)) : "";
  const v = { date: m.shuts_down ? fmtIsoDay(m.shuts_down) : "", maker: m.maker, name: toName }, day = v.date ? "shuts" : "closing";
  // A date that ends in a full stop of its own ("1 февраля 2027 г.") ends the
  // sentence with it, not with two.
  const say = (k) => { const s = t(k, v); return v.date.endsWith(".") ? s.replace(`${v.date}.`, v.date) : s; };
  return { to, toName, when: say("dep." + day), text: say("dep." + day + (toName ? "_to" : "")) };
}
