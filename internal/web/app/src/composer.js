// The composer: what to make, the model, how to pay, the settings, the price
// and the one button. Every change goes through act(), which lets the blocks
// glide from where they stood to where they stand now.
import { $, $$, h, ic, isPhone, inFlow, MAC, keepFocus } from "./dom.js";
import { anim, rise, spin, opt, placeSegs, placeSeg, fitSegs, snap, ticker, roll, follow, EASE, SPRING, OUT, motion, DUR } from "kit:motion.js";
import { t, fmtNum, fmtIn, fmtSecs, fmtList, fmtAny, spaced } from "./i18n.js";
import { C, PNAME, vname, homeOf, switchesOf, MODES, modesOf, inModes, modeName, toolName, famLogo, lg, provMark, pays, offerOf, badges, deprecation, fieldsOf, SECONDARY, SEARCH, SICON,
  label, show, ordered, ratioNum, ratioOfSize, sizeK as pictureK, resScore, needsVideo, needsImage, OPEN, SEED_MAX, GIF, gifFits, applies, waitsFor, needsOf, stillOf, gifSizes, frameK, VOICES, OPTIONAL, textless, hinted, stepOf, framesOf, makesGif, clipFormat, ownWay, ownValues, upscales } from "./catalog.js";
import { S, M, blocked, images, clip, going, payOf, usable, keyOk, connection, settings, route, runItem, altItem, next, sourceRatio, quoteNow,
  maxSecs, needsCut, contFits, slotOf, sources, inputsOf, placeFiles, refuses, refLengths, lengthWhy, editModel, clipModes, clipMode, filesFit, betterPays,
  FR, MAXFR, scopeFr, newFrame, common, wanted, setModelHere, setPayHere, setWantedHere, tidy, ownBits, hasOwn, plan, paidItems, cutLimits, cutNeeded, renewFiles, renewRefused,
  KINDS, SAID_MS, limitOf, textLen, keeps, mineOf, customOf, cloning, sourceSound, ownVoice, frt, picksVoice, textCap, voiceLang } from "./state.js";
import { priceEl, priceText, known, need, priced, onPrices, usd, needTotal, knownTotal } from "./price.js";
import { renderStage, stageFrom, refit, runOver, ratioOf, syncStrip } from "./stage.js";
import { openPicker } from "./picker.js";
import { openSheet, closeSheets, hint, sheetOpen, tips } from "./ui.js";
import { addFiles, removeFile, fitModel, looksLikePhoto } from "./files.js";
import { generate, signIn, closeMini, keepPrompt } from "./run.js";
import { openCut, thumbMedia, frameEl, looksLikeClip, looksLikeSound, fmtPart } from "./clips.js";
import { openPrefs } from "./prefs.js";
import { needSamples, voicesOf, nameOf, openVoices, voiceLike } from "./voice.js";
import { needMine, wordEl, openMine, dropMine } from "./mine.js";
import { rankyFact } from "./ranky.js";

const FORM = { rel: true, dur: DUR.m, after: 32,
  enter: (el, i, wait) => anim(el, [{ opacity: 0, transform: "translateY(6px)" }, { opacity: 1, transform: "none" }], { duration: DUR.s, delay: wait + Math.min(i * 12, 72), fill: "backwards" }),
  leave: (g) => anim(g, [{ opacity: 1 }, { opacity: 0 }], { duration: DUR.xs, easing: OUT, fill: "forwards" }) };
const FILES = { dur: DUR.m,
  enter: (el) => anim(el, [{ transform: "scale(.88)", opacity: 0 }, { transform: "none", opacity: 1 }], { duration: DUR.l, easing: SPRING }),
  leave: (g) => anim(g, [{ transform: "none", opacity: 1 }, { transform: "scale(.9)", opacity: 0 }], { duration: DUR.s, easing: OUT, fill: "forwards" }) };

// A HEIC is named by its extension too: a system that knows no type for it
// would grey it out in the file dialog.
const PICS = "image/png,image/jpeg,image/webp,image/gif,image/avif,image/heic,image/heif,.heic,.heif";
const CLIPS = "video/mp4,video/quicktime,video/webm,video/x-matroska,.mkv,.mov,.m4v";
const SOUNDS = "audio/mpeg,audio/wav,audio/ogg,audio/flac,audio/aac,audio/mp4,audio/x-m4a,.mp3,.wav,.ogg,.oga,.opus,.flac,.aac,.m4a";
// What the file chooser offers in each kind: a voice takes only a sound (the voice to clone, or what a tool works on),
// and a clip too where the model dubs one.
const ACCEPT = { image: PICS + "," + CLIPS + "," + SOUNDS, video: PICS + "," + CLIPS + "," + SOUNDS, speech: SOUNDS };
const acceptOf = (m, pay) => (S.kind === "speech" ? (inputsOf(m, pay).videos ? SOUNDS + "," + CLIPS : SOUNDS) : ACCEPT[S.kind] || ACCEPT.image);
// The files a voice model takes: a sound to clone or to work on, or a clip to dub.
const takesFiles = (m, pay) => { const i = inputsOf(m, pay); return !!(i.audio || i.videos); };

// The longest prompt of a picture or a video; a voice's text has its offer's own (limitOf).
const PROMPT_MAX = 4000;
let ACTING = 0;
// Every change of the composer: the form's blocks glide, new ones rise, gone ones fade; the frame on the stage refits.
export function act(fn, { switching = false } = {}) {
  keepFocus(() => {
    // A kind switch slides the entire form. Its old controls must not
    // fade back in as ghosts inside the incoming form.
    const how = switching ? null : $("#how"), host = $("#composer");
    const a = snap(how, FORM), b = snap($("#files"), FILES), c = follow(host), d = stageFrom();
    // A change after a result is the next run being set up: the stage shows its frame again.
    if (S.showJob && runOver(S.run)) S.showJob = false;
    ACTING++;
    try { fn(); renderStage(); } finally { ACTING--; }
    // All four read where things stand now before any of them moves one: one layout, not four.
    for (const move of [a, b, c, d].map((x) => x(true))) move();
  });
}

export function mountComposer() {
  // On a phone the kind and the tools share the row over the prompt, the kind first, as Tab goes.
  return h("section", { class: "composer", id: "composer", "aria-label": t("composer.label") },
    h("div", { class: "seg kind", role: "radiogroup", "aria-label": t("kind.label"), id: "kind", "data-seg": "kind", "data-dur": DUR.l }),
    // Three kinds do not fit the phone's square beside the model: there the kind is the system's own list, over the icon of the one chosen.
    h("label", { class: "kindpick", id: "kindpick", hidden: true }, h("span", { class: "kic", id: "kindic" }), ic("chevd"),
      h("select", { id: "kindsel", "aria-label": t("kind.label"), onchange: (e) => setKind(e.target.value) })),
    h("div", { class: "dtools", id: "dtools" }),
    h("div", { id: "pwrap" },
      h("label", { class: "sr", for: "prompt" }, t("prompt.label")),
      h("textarea", { id: "prompt", rows: 3, maxlength: PROMPT_MAX }),
      h("div", { id: "pneg", hidden: true }),
      h("div", { class: "pfoot", id: "pfoot" }, h("div", { class: "ptools", id: "ptools" }), h("div", { class: "pbits", id: "pbits" })),
      // A voice's text has a limit of its offer: the count says how much of it is used.
      h("span", { class: "pcount", id: "pcount", hidden: true, "aria-live": "off" })),
    h("div", { class: "files", id: "files" }),
    h("input", { type: "file", id: "file", multiple: true, accept: ACCEPT.image, hidden: true }),
    h("input", { type: "file", id: "slotfile", hidden: true }),
    h("div", { class: "how", id: "how" }),
    h("div", { class: "bar", id: "bar" },
      // The figure rolls for the eye; a screen reader reads the same price as plain text, and the
      // live region tells it when the price changes.
      h("div", { class: "price", "aria-live": "polite" },
        // What a discount takes off stands by the figure it is of, not by who is paid.
        h("div", { class: "pline" }, h("b", { class: "pnum", id: "pnum" }, h("span", { class: "odo", id: "podo", "aria-hidden": "true" }), h("span", { class: "sr", id: "psr" })), h("span", { id: "pwas" })),
        h("div", { class: "punder" }, h("div", { class: "pay", id: "pay", "aria-live": "off" }), h("span", { id: "pcap" }))),
      h("button", { type: "button", class: "go", id: "go" })));
}

export function wireComposer() {
  const p = $("#prompt");
  try { p.value = sessionStorage.getItem("framy.draft") || ""; } catch {}
  // What was typed when a Mini App whose session ended was closed comes back once, within a day.
  if (S.mini) try {
    const k = JSON.parse(localStorage.getItem("framy.kept") || "null");
    localStorage.removeItem("framy.kept");
    if (!p.value && k?.text && Date.now() - k.at < 864e5) p.value = k.text;
  } catch {}
  p.addEventListener("input", () => { fitPrompt(); countText(); renderBar(); sayLater(); try { sessionStorage.setItem("framy.draft", p.value); } catch {} if (S.expired) keepPrompt(); });
  // The whole box is the prompt's: a press between its buttons is a press on the words.
  $("#pwrap").addEventListener("click", (e) => { if (e.target.id === "pwrap" && !p.hidden) p.focus(); });
  $("#pwrap").addEventListener("keydown", (e) => {
    if (e.key !== "Enter" || !(e.metaKey || e.ctrlKey)) return;
    e.preventDefault();
    const b = $("#go");
    if (!b.disabled) b.click(); else anim(b, [{ transform: "none" }, { transform: "translateX(-4px)" }, { transform: "translateX(4px)" }, { transform: "none" }], { duration: DUR.s });
  });
  $("#file").addEventListener("change", (e) => { addFiles([...e.target.files]); e.target.value = ""; });
  $("#slotfile").addEventListener("change", (e) => { addFiles([...e.target.files], into); e.target.value = ""; });
  // Photos come in by drop or paste too, where the composer is in sight: on
  // its page, with no sheet, question or whole screen over it. Anywhere else
  // a drop is turned away, so the browser does not open the file in framy's
  // place either, and a paste is the field's.
  const comp = $("#composer");
  comp.dataset.drop = t("files.drop");
  const hasFiles = (e) => [...(e.dataTransfer?.types || [])].includes("Files");
  // A voice takes no file unless its model clones one or works on one: elsewhere a drop or a paste there is the browser's to refuse.
  const inSight = () => S.view === "create" && (S.kind !== "speech" || takesFiles(M(), payOf(M()))) && !sheetOpen() && $("#full").hidden && $("#ask").hidden;
  let depth = 0;
  document.addEventListener("dragenter", (e) => { if (!hasFiles(e) || !inSight()) return; depth++; comp.classList.add("drag"); });
  document.addEventListener("dragleave", () => { if (depth && --depth <= 0) { depth = 0; comp.classList.remove("drag"); } });
  document.addEventListener("dragover", (e) => { if (!hasFiles(e)) return; e.preventDefault(); if (!inSight()) e.dataTransfer.dropEffect = "none"; });
  document.addEventListener("drop", (e) => {
    depth = 0; comp.classList.remove("drag");
    const fs = [...(e.dataTransfer?.files || [])];
    if (!fs.length) return;
    e.preventDefault();
    // A slot the files were dropped on says what they are.
    if (inSight()) addFiles(fs, e.slot || "");
  });
  document.addEventListener("paste", (e) => {
    const field = e.target.closest?.("input, textarea, [contenteditable]");
    if (!inSight() || (field && field.id !== "prompt")) return;
    const fs = [...(e.clipboardData?.files || [])].filter((f) => looksLikePhoto(f) || looksLikeClip(f) || looksLikeSound(f));
    if (fs.length) { e.preventDefault(); addFiles(fs); }
  });
  // A price can make a row of tiles stack, and its marker has to follow.
  onPrices(() => {
    // A file framy no longer keeps goes up again, and the composer is priced without its id.
    if (renewRefused()) { render(); return; }
    renderBar(); for (const g of fitSegs($$("#how [data-seg]"))) placeSeg(g, false, true);
  });
  // A clip turned the composer to video: the form slides over as on a switch.
  tips($("#how")); tips($("#pay"));
  addEventListener("framy:kind", (e) => anim($("#how"), [{ opacity: 0, transform: `translateX(${e.detail === "video" ? 14 : -14}px)` }, { opacity: 1, transform: "none" }], { duration: DUR.m, easing: EASE }));
  // On a phone the composer is a dock: the page keeps room for it under the stage.
  addEventListener("resize", () => { if (howStale && howShown()) render(); });
  new ResizeObserver(() => { document.documentElement.style.setProperty("--dockh", comp.offsetHeight + "px"); if (isPhone()) refit(); }).observe(comp);
  watchFlow();
}

/* A window under 960 px wide and at most 560 high puts the composer in the page over the stage (inFlow):
   a dock there would cover most of the window, the stage and its result. On a touch screen it takes a
   screen held sideways: a phone held upright never takes it, however low its keyboard leaves the window.
   With a mouse there is no such keyboard, and a page zoomed in takes it on a screen either way up. The
   layout does not switch while a field is typed in: the field stays where it is. Once the field lets go,
   the check waits for the keyboard to close. */
const LOW = matchMedia("(max-width: 959px) and (max-height: 560px)"), MOUSE = matchMedia("(pointer: fine)");
const heldSideways = () => (screen.orientation?.type || (matchMedia("(orientation: landscape)").matches ? "landscape" : "portrait")).startsWith("landscape");
const typing = () => !!document.activeElement?.matches?.('textarea, input:not([type="range"], [type="checkbox"], [type="radio"], [type="file"], [type="button"])');
function watchFlow() {
  const check = () => {
    const on = LOW.matches && (MOUSE.matches || heldSideways());
    if (on === inFlow() || typing()) return;
    document.documentElement.classList.toggle("flow", on);
    refit();
  };
  check();
  LOW.addEventListener("change", check);
  MOUSE.addEventListener("change", check);
  screen.orientation?.addEventListener?.("change", check);
  document.addEventListener("focusout", (e) => {
    if ((LOW.matches || inFlow()) && e.target.matches("input,textarea")) setTimeout(check, 300);
  });
}
/* A voice's price follows its text: it is asked for once the typing pauses,
   and Create waits for it (next), so a run never starts at a price of fewer words. */
let sayT = 0;
function sayLater() {
  if (S.kind !== "speech") return;
  clearTimeout(sayT);
  sayT = setTimeout(() => { const v = $("#prompt").value.trim(); if (v === S.said) return; S.said = v; renderBar(); quoteNow(); }, SAID_MS);
}
// How much of its limit a voice's text takes, and the limit it may not pass.
function countText() {
  const el = $("#pcount"), p = $("#prompt"), m = M();
  const voice = S.kind === "speech" && m?.kind === "speech" && !textless(m, payOf(m)), lim = voice ? textCap() : 0;
  p.maxLength = lim || PROMPT_MAX;
  el.hidden = !lim;
  if (!lim) return;
  const n = textLen(p.value.trim());
  el.textContent = fmtNum(n) + " / " + fmtNum(lim);
  el.classList.toggle("over", n > lim);
  el.classList.toggle("near", n <= lim && n > lim * 0.9);
}

// A dock is always in sight; in a low window the composer is brought into view for the next words.
export function toComposer() {
  if (inFlow()) $("#composer").scrollIntoView({ block: "start", behavior: motion() ? "smooth" : "auto" });
}

// Voice samples and the person's own voices can arrive in the same frame.
let voiceFrame = 0;
function refreshVoice() {
  if (voiceFrame) return;
  voiceFrame = requestAnimationFrame(() => {
    voiceFrame = 0;
    if (S.kind === "speech") render();
  });
}

// A choice made with the keyboard stays where it was made: the blocks are drawn anew, the focus comes back to the control.
export function render() { keepFocus(draw); }
function draw() {
  if (!M()) return;
  renewFiles();
  tidy();
  const m = M(), pay = payOf(m);
  // A part picked for a model that takes more than the next one does is picked again.
  if (S.cut && (!clip() || S.cut.seconds > cutLimits().max + 0.005)) S.cut = null;
  const kinds = KINDS.filter((k) => k !== "speech" || C.byId[S.model.speech]);
  const kind = $("#kind"), changedKind = kind._current !== S.kind || kind.childElementCount === 0;
  if (changedKind || kind._count !== kinds.length) {
    kind._current = S.kind; kind._count = kinds.length;
    kind.replaceChildren(...kinds.map((k) => [k, t("kind." + k)]).map(([k, l]) =>
      opt({ key: "kind", v: k, on: S.kind === k, title: l, pick: () => setKind(k) }, ic(k), h("span", { class: "t" }, l))));
    $("#kindpick").hidden = kinds.length < 3;
    if ($("#kindsel").options.length !== kinds.length) $("#kindsel").replaceChildren(...kinds.map((k) => h("option", { value: k }, t("kind." + k))));
    $("#kindsel").value = S.kind;
    $("#kindic").replaceChildren(ic(S.kind));
  }
  $("#file").accept = acceptOf(m, pay);
  const voice = m.kind === "speech";
  // A tool that works on a file takes no words: its prompt is not there.
  // Words go to a press unless every frame of it is a tool that takes none (next() asks the same).
  const runs = plan();
  $("#prompt").hidden = runs.every((it) => textless(it.m, it.pay));
  // The text of a voice is the run: what was typed is the price's as soon as the composer is drawn.
  if (voice) {
    S.said = $("#prompt").value.trim();
    needSamples(m.id, () => { if (M()?.id === m.id) refreshVoice(); });
    needMine(refreshVoice);
  }
  $("#prompt").placeholder = voice ? t(settings(m, pay).second_voice ? "prompt.script" : "prompt.speech") : contFits(m, pay) ? t("prompt.cont") : hinted(m, pay) ? t(hinted(m, pay)) : needsVideo(m) ? t("prompt.clip") : m.kind === "video" ? t("prompt.video") : images().length ? t("prompt.photo") : t("prompt.image");
  countText();
  renderBits(m, pay);
  renderTools(runs);
  renderFiles(m, pay);
  renderPay(m, pay);
  if (howShown()) { renderHow(m, pay); howStale = false; } else howStale = true;
  // The prompt's height is read once all of the form is in its place, not between its parts.
  fitPrompt();
  renderBar();
  if (!ACTING) renderStage();
  placeSegs($("#composer"));
  placeSegs($("#tune"));
  const tt = $("#tuneTitle");
  if (tt) tt.textContent = tuneTitle();
  quoteNow();
}

// Image, video and voice: the form slides over in the direction of the switch.
function setKind(k) {
  const dir = KINDS.indexOf(k) >= KINDS.indexOf(S.kind) ? 1 : -1;
  act(() => { S.kind = k; placeFiles(); fitModel(); render(); }, { switching: true });
  anim($("#how"), [{ opacity: 0, transform: `translateX(${dir * ahead() * 14}px)` }, { opacity: 1, transform: "none" }], { duration: DUR.m, easing: EASE });
}

/* Phone: the model and the settings sit in one row over the prompt; the settings open in a sheet.
   Files are added in the row under the prompt, in both kinds, as on the computer in video.
   The chip names the common model, and how many others the frames have; the settings, how many frames
   they are for. */
function renderTools(P) {
  const m = common(), f = C.famOf[m.id], more = new Set(P.map((it) => it.m.id).filter((id) => id !== m.id)).size;
  const box = $("#dtools"), key = [S.kind, m.id, more, P.length].join("|");
  if (box._key === key) return;
  box._key = key;
  box.replaceChildren(
    h("button", { type: "button", class: "chipbtn", id: "mchip", "aria-haspopup": "dialog", onclick: () => { if (S.scope[S.kind] != null) { S.scope[S.kind] = null; render(); } openPicker(); } },
      lg(famLogo(f), f.maker, "o"), h("span", { class: "nm" }, h("span", {}, vname(m))), more ? h("small", { class: "more" }, "+" + fmtNum(more)) : null, ic("chevd")),
    h("button", { type: "button", class: "chipbtn set", id: "tchip", onclick: () => openTune(null), "aria-label": P.length > 1 ? `${t("tune.title")}, ${frt("label")}: ${fmtNum(P.length)}` : t("tune.title") },
      ic("sliders"), h("span", {}, t("tune.short")), P.length > 1 ? h("b", { class: "cnt" }, "×" + fmtNum(P.length)) : null));
}
// On a phone the settings live in a sheet: they are built when it opens, not
// on every change behind it. A frame pressed on the stage opens it on that frame.
let howStale = false;
const howShown = () => !isPhone() || $("#how").parentElement !== $("#composer");
const tuneTitle = () => { const fr = scopeFr(); return fr ? frt("n", { n: FR().indexOf(fr) + 1 }) : FR().length > 1 ? frt("all_title") : t("tune.title"); };
export function openTune(id = null) {
  const body = $("#tuneBody");
  body.append($("#how"));
  if (S.scope[S.kind] !== id) { S.scope[S.kind] = id; howStale = true; render(); }
  if (howStale) { const m = M(); renderHow(m, payOf(m)); howStale = false; }
  $("#tuneTitle").textContent = tuneTitle();
  openSheet("#tune");
  body.scrollTop = 0;
  placeSegs($("#tune"));
}
// In the sheet a swipe to the side goes to the next frame, or back, in the order of the switch: All, 1, 2...
// The frames follow the finger, as the strip over the sheet does: right to
// left the next one stands to the left, and a swipe to the right brings it.
// What scrolls or slides sideways itself keeps its swipe.
export function wireTuneSwipe() {
  const body = $("#tuneBody");
  let x0 = 0, y0 = 0, t0 = 0, on = false;
  body.addEventListener("touchstart", (e) => {
    const tg = e.target, one = e.touches.length === 1;
    on = one && FR().length > 1 && !tg.closest("input, textarea, .ratios, .steps, .rng, .seg.wrapping") && !sideways(tg, body);
    if (on) { x0 = e.touches[0].clientX; y0 = e.touches[0].clientY; t0 = e.timeStamp; }
  }, { passive: true });
  body.addEventListener("touchend", (e) => {
    if (!on) return;
    on = false;
    const p = e.changedTouches[0], dx = p.clientX - x0, dy = p.clientY - y0;
    if (Math.abs(dx) < 56 || Math.abs(dx) < Math.abs(dy) * 1.6 || e.timeStamp - t0 > 700) return;
    stepScope((dx < 0) !== (document.dir === "rtl") ? 1 : -1);
  }, { passive: true });
}
function sideways(el, stop) {
  for (let a = el; a && a !== stop; a = a.parentElement) if (a.scrollWidth > a.clientWidth + 1 && /auto|scroll/.test(getComputedStyle(a).overflowX)) return true;
  return false;
}
// The side the next frame stands on: right, or left in a language read right to left.
const ahead = () => (document.dir === "rtl" ? -1 : 1);
function stepScope(dir) {
  const ids = [null, ...FR().map((f) => f.id)], i = ids.indexOf(S.scope[S.kind]), to = ids[i + dir];
  if (to === undefined) { anim($("#how"), [{ transform: "none" }, { transform: `translateX(${-dir * ahead() * 10}px)` }, { transform: "none" }], { duration: DUR.s }); return; }
  setScope(to, dir);
}
export function tuneClosed() { const how = $("#how"); if (how.parentElement !== $("#composer")) $("#composer").insertBefore(how, $("#bar")); placeSegs($("#composer")); }

/* Files: photos and clips stay in the browser until Create; the ones the model will not take stand apart.
   The tiles stand in a row of their own, which scrolls sideways on a phone; what is said about them
   stands beside the row while it fits there, and under it when not, never cut. */
function renderFiles(m, pay) {
  const box = $("#files");
  const empty = !S.files.length && !S.cont ? [S.kind, m.id, pay].join("|") : null;
  if (empty && box._empty === empty) return;
  box._empty = empty;
  const R = route(m, pay), c = clip(), tiles = h("div", { class: "ftiles" });
  // The model takes the files, but not at this provider, and no key of the person's runs it at one that does.
  const via = filesFit(m, pay) ? [] : betterPays(m, pay), viaT = via.length ? viaText(via) : "";
  box.replaceChildren();
  // A voice is read from its text alone, unless its model clones a voice
  // from a clip (docs/design.md, Cloning): only then does it offer files.
  if (S.kind === "speech" && !takesFiles(m, pay)) {
    box.classList.add("nofiles");
    box.hidden = true;
    $("#pwrap").classList.remove("tools");
    $("#ptools").replaceChildren();
    return;
  }
  box.hidden = false;
  // A voice shows only its own files (route: hide).
  const shown = (i) => !R[i]?.hide;
  const thumb = (f, r) => h("div", { class: "thumb" + (r.go ? "" : " off") + (f.kind === "video" ? " clip" : ""), title: f.name + (r.why ? ": " + (viaT || r.why) : ""), "data-k": "f" + f.id },
    thumbMedia(f),
    f.kind !== "image" ? h("span", { class: "tag" }, ic(f.kind === "audio" ? "audio" : "film"), r.go && r.tag ? r.tag : f.secs ? fmtSecs(f.secs) : "") : f.frameOf ? h("span", { class: "tag" }, ic("next")) : null,
    h("button", { type: "button", class: "rm", "aria-label": f.name ? t("files.remove_named", { name: f.name }) : t("files.remove"), onclick: () => act(() => { removeFile(f); render(); }) }, ic("close")));
  const cont = contEl(m, pay), slots = slotted(m, pay);
  if (cont) box.append(cont);
  if (slots) tiles.append(...slotGroups(R, thumb, m));
  else {
    const go = [], off = [];
    S.files.forEach((f, i) => { if (shown(i)) (R[i].go ? go : off).push(thumb(f, R[i])); });
    const max = R.filter((r) => r.go).length;
    if (!off.length) tiles.append(...go);
    else {
      if (go.length) tiles.append(h("div", { class: "fgroup", "data-k": "g-go" }, h("span", { class: "gl" }, t("files.going", { n: max })), h("div", { class: "gt" }, go)));
      tiles.append(h("div", { class: "fgroup out", "data-k": "g-off" }, h("span", { class: "gl" }, t("files.off")), h("div", { class: "gt" }, off)));
    }
    tiles.append(h("button", { type: "button", class: "addfile", "data-k": "f-add", "aria-label": t("files.add_named"), onclick: () => $("#file").click() }, ic("plus"), t("files.add")));
  }
  box.append(tiles);
  const why = [...new Set(R.filter((r) => !r.go && !r.hide).map((r) => r.why))];
  // The first clip's part: the one picked, or a button to pick it.
  const ci = c ? S.files.indexOf(c) : -1, cutting = S.kind !== "speech" && ci >= 0 && R[ci].go && c.secs > 0;
  if (cutting) {
    const need = cutNeeded(), mx = cutLimits().max;
    const what = S.cut ? t("files.cut_taken", { a: fmtPart(S.cut.start), b: fmtPart(S.cut.start + S.cut.seconds) })
      : need ? t("files.clip_len", { len: fmtSecs(c.secs), n: fmtNum(mx) }) : "";
    box.append(h("p", { class: "fhint cut", "data-k": "f-cut" }, what ? h("span", {}, what + " ") : null,
      h("button", { type: "button", class: "link-t", onclick: openCut }, t(S.cut ? "act.change_part" : "act.pick_part"))));
  }
  const seen = S.files.filter((f, i) => shown(i)).length;
  // What is asked of a tool that works on a file, before it has one.
  const ask = textless(m, pay) || hinted(m, pay) ? t(m.kind === "image" ? "files.photo_hint" : m.kind === "video" ? (!needsVideo(m) ? "files.lip_hint" : needsImage(m) ? "files.clip_photo_hint" : "files.clip_hint") : inputsOf(m, pay).videos ? "files.dub_hint" : offerOf(m, pay)?.params?.voice ? "files.source_voice_changer" : "files.source_hint") : "";
  const note = viaT ? viaT : why.length ? why.join(" ") : seen ? (cutting ? "" : t("files.kept")) : ask ? ask : cont || slots ? "" : t(S.kind === "speech" ? "files.voice_hint" : "files.hint");
  if (note) box.append(h("p", { class: "fhint" + (why.length || viaT ? "" : " quiet"), "data-k": "f-hint" }, viaT ? [h("span", {}, note + " "),
    h("button", { type: "button", class: "link-t", onclick: () => openPrefs(via[0]) }, t("go.connect", { provider: PNAME[via[0]] || via[0] }))] : note));
  // A tool without a prompt keeps its files in sight: the file is all it has to start from.
  const none = !seen && !cont && !slots && !textless(m, pay) && !hinted(m, pay);
  box.classList.toggle("nofiles", none);
  $("#pwrap").classList.toggle("tools", none);
  $("#ptools").replaceChildren(...(none ? [h("button", { type: "button", class: "pattach", "aria-label": t("files.add_named"), onclick: () => $("#file").click() }, ic("plus"), h("span", {}, t("files.add")))] : []));
}
// A video is made from what is in its slots: Start, then End, or References.
// A clip the model edits, and an editor with nothing yet, keep the plain row.
function slotted(m, pay) {
  if (S.kind !== "video" || m.kind !== "video") return false;
  if (sources().length && inputsOf(m, pay).videos?.role === "source") return false;
  return !(needsVideo(m) && !S.files.length);
}
const SLOT = { start: "slot.start", end: "slot.end", ref: "slot.refs" };
// Frames go alone: Start and End while a frame is there, References while a
// reference is, and Start beside References while both are empty.
function slotGroups(R, thumb, m) {
  const at = (s) => S.files.map((f, i) => [f, R[i]]).filter(([f]) => (s === "ref" ? f.kind === "video" || slotOf(f) === "ref" : f.kind === "image" && slotOf(f) === s));
  const st = at("start"), en = at("end"), rf = at("ref"), frames = st.length + en.length > 0;
  const shown = [];
  // A model with no frames (Creatify Aurora: a photo and a sound) has References alone.
  if (framesOf(m) < 1 && !frames) shown.push(["ref", rf]);
  else {
    if (st.length || !rf.length) shown.push(["start", st]);
    if (frames) shown.push(["end", en]);
    if (rf.length || !frames) shown.push(["ref", rf]);
  }
  // Start and References while both are empty are a choice, not a start and an end.
  const or = shown.length === 2 && shown[0][0] === "start" && shown[1][0] === "ref" && !st.length && !rf.length;
  return shown.flatMap(([s, list], i) => {
    const kids = list.map(([f, r]) => thumb(f, r));
    if (s === "ref" || !list.length) kids.push(h("button", { type: "button", class: "addfile slotadd", "data-k": "s-add-" + s, "aria-label": t(SLOT[s] + "_add"), title: t(SLOT[s] + "_add"), onclick: () => pickInto(s) }, ic("plus")));
    const g = h("div", { class: "fgroup slot" + (list.length && list.every(([, r]) => !r.go) ? " out" : "") + (list.length ? "" : " empty"), "data-k": "g-" + s,
      ondragover: (e) => { if ([...(e.dataTransfer?.types || [])].includes("Files")) { e.preventDefault(); g.classList.add("over"); } },
      ondragleave: (e) => { if (!g.contains(e.relatedTarget)) g.classList.remove("over"); },
      ondrop: (e) => { g.classList.remove("over"); e.slot = s; } },
      h("span", { class: "gl" }, t(SLOT[s])), h("div", { class: "gt" }, kids));
    return or && i === 1 ? [h("span", { class: "slotor", "data-k": "s-or" }, t("slot.or")), g] : [g];
  });
}
// A press on an empty slot picks its files: one picture for a frame, pictures, clips and sounds for References.
let into = "";
function pickInto(s) {
  const el = $("#slotfile");
  into = s;
  el.accept = s === "ref" ? PICS + "," + CLIPS + "," + SOUNDS : PICS;
  el.multiple = s === "ref";
  el.click();
}
// The video a run goes on from: its last frame as a still, and why it does
// not go when the model or the payment is another.
function contEl(m, pay) {
  const c = S.cont;
  if (!c || m.kind !== "video") return null;
  const fits = contFits(m, pay), other = C.byId[c.model];
  return h("div", { class: "fgroup cont" + (fits ? "" : " out"), "data-k": "g-cont" }, h("span", { class: "gl" }, t("cont.label")),
    h("div", { class: "gt" }, h("div", { class: "thumb clip" + (fits ? "" : " off"), "data-k": "f-cont" }, frameEl(c.url, Math.max(0, (c.secs || 0) - 0.05)),
      h("span", { class: "tag" }, ic("next"), c.secs ? fmtSecs(c.secs) : ""),
      h("button", { type: "button", class: "rm", "aria-label": t("files.remove"), onclick: () => act(() => { S.cont = null; render(); }) }, ic("close"))),
      h("p", { class: "fhint quiet" }, fits ? t("cont.hint") : t("cont.only", { model: other ? vname(other) : "" }))));
}
// The prompt is as tall as its text.
function fitPrompt() { for (const p of [$("#prompt"), $("#pneg textarea")]) fitWords(p); }
function fitWords(p) {
  if (!p?.getClientRects().length) return;
  p.style.height = "auto";
  p.style.height = p.scrollHeight + "px";
}

/* What goes with the words (owner, 12 December 2026): what to leave out and the seed stand at the foot of
   the prompt, each a button until it is wanted. What to leave out opens a second line under the words, and
   the seed's button turns into its field. Only a model that takes one has its button; what was typed stays
   for the next model that does. How a voice reads the text has that second line too, always open (owner,
   14 December 2026), and so have the names a dubbing keeps and the standing rules of a picture: no model takes two of them. A tool that takes no
   words has the same lines under its file, which stands where the words would. */
const NORM = "apply_text_normalization";
const ASIDE = new Set(["negative_prompt", "negativePrompt", "seed", "instructions", "keyterms", "system_prompt", NORM]);
const SAID = new Set(["instructions", "keyterms", "system_prompt"]); // a line always open
// One frame's sheet on a phone covers the prompt, so there they are among the settings.
const inSettings = () => isPhone() && !!scopeFr();
const opened = new Set();
// Veo writes negativePrompt and the others negative_prompt: the words are the same ones for both.
const twins = (name) => (/^negative/.test(name) ? ["negative_prompt", "negativePrompt"] : [name]);
let bitsAre = "";
function renderBits(m, pay) {
  const o = offerOf(m, pay), s = settings(m, pay), fr = scopeFr();
  const names = fieldsOf(o).filter((x) => ASIDE.has(x));
  const norm = names.includes(NORM), normOn = norm && opened.has("norm");
  if (!norm) opened.delete("norm");
  const neg = names.find((x) => x !== "seed" && x !== NORM), seed = names.includes("seed");
  const say = SAID.has(neg), negOn = say || !!neg && (s[neg] !== undefined || opened.has("neg")), seedOn = seed && (s.seed !== undefined || opened.has("seed"));
  // This frame's own, where the others have another.
  const own = (name) => !!fr && name in fr.own.wanted && String(fr.own.wanted[name] ?? "") !== String(S.wanted[name] ?? "");
  const is = JSON.stringify([neg, negOn, neg && own(neg), seed, seedOn, seed && own("seed"), norm && s[NORM], normOn, norm && own(NORM), fr?.id]);
  // Drawn anew only when it changes, so a field being typed in keeps its caret.
  if (is !== bitsAre) {
    bitsAre = is;
    const back = (name) => (own(name) ? ownMark(fr, () => { for (const x of twins(name)) delete fr.own.wanted[x]; }) : null);
    const cross = (name, key) => h("button", { type: "button", class: "bx", "aria-label": t("files.remove_named", { name: label(name) }), onclick: () => {
      opened.delete(key);
      act(() => { for (const x of twins(name)) setWanted(x, null); render(); });
      $(`#pbits [data-b="${key}"]`)?.focus({ preventScroll: true });
    } }, ic("close"));
    const open = (name, key) => h("button", { type: "button", class: "pattach", "data-b": key, "aria-label": label(name), onclick: () => {
      opened.add(key);
      act(() => render());
      $(key === "seed" ? "#pbits input" : "#pneg textarea")?.focus({ preventScroll: true });
    } }, ic(SICON[name]), h("span", {}, label(name)));
    $("#pneg").hidden = !negOn;
    $("#pneg").replaceChildren(...(negOn ? [ic(SICON[neg]), h("span", { class: "pl", "aria-hidden": "true" }, label(neg)), bitField(neg, "neg"), back(neg), say ? null : cross(neg, "neg")].filter(Boolean) : []));
    $("#pbits").replaceChildren(...[neg && !negOn ? open(neg, "neg") : null, neg && !negOn ? back(neg) : null,
      seedOn ? h("span", { class: "pseed" }, ic(SICON.seed), bitField("seed", "seed"), cross("seed", "seed")) : seed ? open("seed", "seed") : null,
      seed ? back("seed") : null, norm ? normBit(o, s[NORM], normOn) : null, norm ? back(NORM) : null].filter(Boolean));
  }
  for (const [el, v] of [[$("#pneg textarea"), neg && s[neg]], [$("#pbits input"), s.seed]])
    if (el && el !== document.activeElement && el.value !== String(v ?? "")) el.value = v ?? "";
  $("#pwrap").classList.toggle("bits", names.length > 0 && !say);
  $("#pwrap").classList.toggle("say", say);
  $("#pwrap").classList.toggle("foot", say && (seed || norm));
  // On a phone a seed alone, not set, is an icon in the corner and takes no row of its own.
  const box = $("#pwrap"), wordless = $("#prompt").hidden;
  box.classList.toggle("lone", seed && !neg && !norm && !seedOn && !own("seed") && !wordless);
  // With no words to write, or only a hint, the file comes first, and what goes with it under it.
  const fileFirst = plan().every((it) => textless(it.m, it.pay) || hinted(it.m, it.pay));
  box.hidden = wordless && !names.length;
  if (fileFirst) { if (box.previousElementSibling !== $("#files")) $("#files").after(box); } else if (box.nextElementSibling !== $("#files")) $("#files").before(box);
  $("#prompt").rows = names.length ? 2 : 3;
}
// How numbers and short forms are read out belongs to the words too (owner, 14 December 2026): a button
// with what is chosen, and its choices roll out from under its icon until one is pressed.
function normBit(o, v, on) {
  if (!on) return h("button", { type: "button", class: "pattach pnb" + (v === o.params[NORM].default ? "" : " set"), "data-b": "norm", "aria-expanded": "false", "aria-label": `${label(NORM)}: ${show(NORM, v)}`, onclick: openNorm },
    ic(SICON[NORM]), h("span", { class: "pnl" }, label(NORM)), h("span", { class: "pnv" }, show(NORM, v)));
  const key = "set-" + NORM;
  const seg = h("div", { class: "seg", role: "radiogroup", "aria-label": label(NORM), "data-seg": key }, o.params[NORM].values.map((x) => opt({ key, v: x, on: x === v, pick: () => {
    act(() => { setWanted(NORM, x); render(); });
    // Chosen with the arrows, it stays until the focus leaves; pressed, it is done once the block has come.
    if (!normKeys) setTimeout(closeNorm, DUR.l);
  } }, show(NORM, x))));
  return h("span", { class: "pnorm", onfocusout: () => setTimeout(() => { if (document.hasFocus() && !document.activeElement?.closest(".pnorm")) closeNorm(); }, 200),
    onpointerdown: () => { normKeys = false; },
    onkeydown: (e) => { normKeys = true; if (e.key === "Escape" || e.key === "Enter" && e.target.getAttribute("aria-checked") === "true") { e.preventDefault(); e.stopPropagation(); closeNorm(true); } } },
    h("span", { class: "pni", "aria-hidden": "true" }, ic(SICON[NORM])), h("span", { class: "pnc" }, seg));
}
let normKeys = false; // the choice is being walked with the keyboard
const aside = () => (document.documentElement.dir === "rtl" ? "translateX(100%)" : "translateX(-100%)");
const awayNorm = (e) => { if (!e.target.closest?.(".pnorm")) closeNorm(); };
function openNorm() {
  opened.add("norm");
  normKeys = false;
  act(() => render());
  document.addEventListener("pointerdown", awayNorm);
  const c = $("#pbits .pnc"), seg = c?.firstChild;
  if (!seg) return;
  const a = anim(seg, [{ transform: aside() }, { transform: "none" }], { duration: DUR.l });
  if (a) { c.classList.add("roll"); a.onfinish = a.oncancel = () => c.classList.remove("roll"); }
  seg.querySelector('[aria-checked="true"]')?.focus({ preventScroll: true });
}
function closeNorm(back) {
  const c = $("#pbits .pnc");
  document.removeEventListener("pointerdown", awayNorm);
  if (!c || c._going) return;
  c._going = true;
  const done = () => {
    opened.delete("norm");
    act(() => render());
    const b = $("#pbits .pnb");
    if (back) b?.focus({ preventScroll: true });
    for (const x of b?.querySelectorAll("span") || []) anim(x, [{ opacity: 0, transform: "translateX(-6px)" }, { opacity: 1, transform: "none" }]);
  };
  c.classList.add("roll");
  const a = anim(c.firstChild, [{ transform: "none" }, { transform: aside() }], { duration: DUR.s, easing: OUT, fill: "forwards" });
  if (a) a.onfinish = done; else done();
}
function bitField(name, key) {
  const el = key === "seed"
    ? h("input", { type: "text", inputmode: "numeric", autocomplete: "off", maxlength: 10, placeholder: t("set.seed_any"), "aria-label": label(name) })
    : h("textarea", { rows: 1, maxlength: wordsOf(name).max, placeholder: t(wordsOf(name).hint), "aria-label": label(name), spellcheck: "true" });
  el.addEventListener("input", () => { const x = typed(el, key === "seed"); for (const n of twins(name)) setWanted(n, x); if (key !== "seed") fitWords(el); });
  el.addEventListener("change", () => act(() => render()));
  // Left empty, it is a button again: a moment later, so the press that left it lands where it was aimed.
  el.addEventListener("blur", () => setTimeout(() => {
    if (!el.isConnected || el.value.trim() || document.activeElement === el) return;
    opened.delete(key);
    act(() => render());
  }, 200));
  return el;
}
// What a field says to the settings: a seed is digits only, and nothing typed is no setting.
function typed(el, seed) {
  if (seed) { const d = el.value.replace(/\D+/g, ""); if (d !== el.value) el.value = d; return d === "" ? null : Math.min(+d, SEED_MAX); }
  return el.value.trim() ? el.value : null;
}
// Where a screen has no room for the picker's card, the model's place on ranky stands in the composer's (app.css, .how .dl).
function rankyLine(m) {
  const place = rankyFact(m.words || m);
  return place && h("div", { class: "dl", "data-k": "h-ranky" }, h("div", {}, place.map((x) => h("span", {}, x))));
}
/* The frames (on a phone), the model card, the settings. */
function renderHow(m, pay) {
  const f = C.famOf[m.id], fr = scopeFr();
  const head = h("button", { type: "button", class: "mhead", id: "mhead", "aria-haspopup": "dialog", onclick: openPicker },
    lg(famLogo(f), f.maker),
    // What it takes and gives, in the badges of the model list; the whole words are in their hints.
    h("span", { class: "mt" }, h("span", { class: "mname" }, h("span", {}, vname(m))), badges(m, pay, true)), ic("chev"));
  // The card speaks for itself; a line over it comes only to say the model is this frame's own.
  const lab = fr?.own.model ? h("span", { class: "lab" }, ic("spark"), h("span", { class: "lt" }, t("fr.model")), h("span", { class: "labr" }, ownMark(fr, () => { delete fr.own.model; delete fr.own.pay; }))) : null;
  const lead = isPhone() && MAXFR[S.kind] > 1 ? framesSec() : null;
  $("#how").replaceChildren(...[lead, h("div", { class: "sec", "data-k": "h-model" }, lab, h("div", { class: "mcard" }, head, variantBlock(m, pay), rankyLine(m))), clipModeBlock(m, pay), settingsBlock(editModel(m, pay), pay)].filter(Boolean));
}

/* Frames: one press makes each of them. All changes what they share; a frame changes only itself. */
// "Only frame 2": the value is this frame's own; the cross gives it the common one back.
function ownMark(fr, reset) {
  return h("button", { type: "button", class: "ownmark", title: t("fr.back_all"), onclick: () => act(() => { reset(); render(); }) }, frt("only", { n: FR().indexOf(fr) + 1 }), ic("close"));
}
export const miniShape = (r, k = 18) => h("span", { class: "shp", style: { width: Math.max(4, r >= 1 ? k : k * r) + "px", height: Math.max(4, r >= 1 ? k / r : k) + "px" } });
const bitText = (b, set) => (b.k === "model" ? vname(b.m) : b.k === "pay" ? PNAME[b.pay] || b.pay : show(b.k, b.v, set));
function framesSec() {
  const P = plan(), sel = S.scope[S.kind], n = P.length, max = MAXFR[S.kind];
  const lab = h("span", { class: "lab" }, ic("stack"), h("span", { class: "lt" }, frt("label")), h("span", { class: "labr" }, h("span", { class: "right fcount" }, framesCount(P))));
  if (n < 2) return h("div", { class: "sec", "data-k": "h-frames" },
    h("button", { type: "button", class: "addfr wide", title: t("fr.add_sub"), onclick: () => addFrame() }, ic("plus"), frt("add_wide")));
  const seg = h("div", { class: "seg fseg", role: "radiogroup", "aria-label": t("fr.scope"), "data-seg": "scope", "data-dur": DUR.m },
    opt({ key: "scope", v: "all", on: sel == null, cls: "all", pick: () => setScope(null) }, frt("all")),
    P.map((it) => opt({ key: "scope", v: it.fr.id, on: sel === it.fr.id, title: frt("n", { n: it.i + 1 }), pick: () => setScope(it.fr.id) },
      miniShape(ratioOf(it.set, it.m)), String(it.i + 1), hasOwn(it.fr) ? h("span", { class: "dot" }) : null)));
  const add = h("button", { type: "button", class: "addfr", disabled: n >= max, "aria-label": frt("add"), title: n >= max ? t("fr.max", { n: max }) : frt("add"), onclick: () => addFrame() }, ic("plus"));
  return h("div", { class: "sec", "data-k": "h-frames" }, lab, h("div", { class: "frames" }, seg, add), framesNote(P, true));
}
// How many models, and once framy has said it, how many requests the press is,
// as framy groups the frames.
function framesCount(P = plan()) {
  if (P.length < 2) return "";
  const models = new Set(P.map((it) => it.m.id)).size, kt = knownTotal(paidItems(P));
  const jobs = kt ? kt.jobs.length : 0;
  return [models > 1 ? t("fr.models", { n: fmtNum(models) }) : "", jobs ? t("fr.requests", { n: fmtNum(jobs) }) : ""].filter(Boolean).join(" · ");
}
// What the frames have of their own, and the way back to one setup for all.
// The phone's sheet also says what a frame without its own values does, and removes it.
export function framesNote(P = plan(), phone = isPhone()) {
  const fr = scopeFr();
  if (fr) {
    const bits = ownBits(fr);
    if (!bits.length && !phone) return null;
    return h("p", { class: "fnote", "data-k": "h-fnote" }, (bits.length ? t("fr.own", { what: bits.map((b) => bitText(b, wanted())).join(" · ") }) : frt("own_none")) + " ",
      bits.length ? h("button", { type: "button", class: "link-t", onclick: () => act(() => { fr.own = { wanted: {} }; render(); }) }, frt("same")) : null,
      bits.length && phone ? " · " : null,
      phone ? h("button", { type: "button", class: "link-t", onclick: () => removeFrame(fr) }, frt("remove")) : null);
  }
  const owned = P.filter((it) => hasOwn(it.fr));
  if (!owned.length) return null;
  return h("p", { class: "fnote", "data-k": "h-fnote" }, frt("owned", { list: fmtList(owned.map((it) => it.i + 1)) }) + " ",
    h("button", { type: "button", class: "link-t", onclick: () => act(() => { owned.forEach((it) => (it.fr.own = { wanted: {} })); render(); }) }, frt("make_same")));
}
// Another frame: the form slides to it, its frame on the stage answers, the card's name rolls.
export function setScope(id, dir = 0) {
  const name = () => $$("#how .mname, #dtools .chipbtn .nm").find((el) => el.offsetParent);
  const old = vname(M());
  act(() => { S.scope[S.kind] = id; render(); });
  if (vname(M()) !== old) ticker(name(), old, dir || 1);
  // The next frame's settings come in from its side, with the finger.
  if (dir) anim($("#how"), [{ opacity: 0, transform: `translateX(${dir * ahead() * 28}px)` }, { opacity: 1, transform: "none" }], { duration: DUR.m, easing: EASE });
  if (id != null) anim($(`#stage [data-k="pv-${id}"]`), [{ transform: "scale(.96)" }, { transform: "none" }], { duration: DUR.m, easing: SPRING });
  syncStrip(id);
}
// A new frame starts as the one being set up (or as the common setup), and the others make room.
export function addFrame() {
  if (FR().length >= MAXFR[S.kind]) return;
  const fr = newFrame(scopeFr()?.own);
  act(() => { FR().push(fr); render(); });
  syncStrip(fr.id);
}
export function removeFrame(fr) {
  act(() => { S.frames[S.kind] = FR().filter((x) => x !== fr); if (S.scope[S.kind] === fr.id) S.scope[S.kind] = null; render(); });
}

// The price beside a choice: the quote on the key it would go on.
function priceNow(m) {
  const p = payOf(m);
  return priceEl(altItem(m, p, settings(m, p)));
}

/* Versions in the card: a row of them with their prices, and what the chosen one does besides, as switches. */
function variantBlock(m, pay) {
  const f = C.famOf[m.id], v = homeOf(m.id), work = f.work.length > 0, gif = gifSwitch(m, pay);
  if (f.vars.length < 2 && !gif) return null;
  // A version that cannot take what is attached is not offered, as in the picker; in a row with tools it stays,
  // saying why, so the way back from a tool is in sight. One version alone is no choice.
  // A switch of how the model draws stays on from version to version: the row is priced with it, and a version
  // that has none says so (Recraft V4.1 Flash, with SVG on).
  const modes = modesOf(C.varOf[m.id]), same = (x) => inModes(x, modes);
  const cur = f.vers.filter((x) => x === v || work || !refuses((same(x) || x).m));
  const kids = [];
  const row = (xs, key, name, text) => h("div", { class: "seg" + (xs.length > 3 ? " wrapping" : ""), role: "radiogroup", "aria-label": name, "data-seg": key, "data-dur": DUR.l },
    xs.map((x) => { const to = f.vers.includes(x) ? same(x) : x, why = x === v ? "" : to ? blocked(to.m) : t("var.without", { name: modeName(modes.find((k) => !inModes(x, [k])) || modes[0]) });
      return opt({ key, v: x.id, on: x === v, disabled: !!why, cls: why ? "gap" : null, title: x.note ? `${x.label}: ${x.note}` : x.label, pick: () => pickVar(to) }, h("bdi", {}, text(x)), h("small", {}, why || priceNow((to || x).m))); }));
  if (cur.length > 1) kids.push(row(cur, "var", t("var.label"), (x) => x.label));
  const dep = deprecation(m);
  if (dep) kids.push(h("p", { class: "mnote" }, ic("clock"), h("span", {}, dep.to ? [spaced(dep.when), h("button", { type: "button", onclick: () => pickVar(C.varOf[dep.to.id] || { id: dep.to.id }) }, t("var.take", { name: dep.toName }))] : dep.text)));
  else if (v.by) kids.push(h("p", { class: "mnote" }, ic("clock"), h("span", {}, spaced(t("var.outdated", { v: v.by.label })), h("button", { type: "button", onclick: () => pickVar(v.by) }, t("var.take", { name: v.by.label })))));
  // A switch that is on says what it does itself.
  // What a version is like is in its hint and in the picker, not a line of the form (owner, 14 December 2026).
  else if (v.note && v.id === m.id && !f.work.includes(v) && v.tool) kids.push(h("p", { class: "mnote info tool" }, ic("info"), h("span", {}, h("bdi", {}, v.note))));
  // A tool of a version its maker does not name is off to the version it was turned on from; while it is on, none is chosen.
  if (f.vers.includes(v)) f.last = v;
  const own = [...switchesOf(v.id).filter((x) => !modesOf(x).length), ...f.work], away = own.filter((x) => x.rare && (S.moreTools || x.id !== m.id));
  const tool = (x) => (f.work.includes(x) ? toolSwitch(x, f.last || f.def, x === v) : toolSwitch(x, v, x.id === m.id));
  const sw = [gif, ...modeRows(f, v, modes), ...own.filter((x) => !away.includes(x)).map(tool)].filter(Boolean);
  // A tool few need (Nano Banana 3's maps) is folded away, and in sight while it is on.
  if (away.length) {
    sw.push(h("button", { type: "button", class: "morebtn", "data-k": "sw-more", "aria-expanded": String(!!S.moreTools), onclick: () => act(() => { S.moreTools = !S.moreTools; render(); }) },
      ic("plus"), t("var.more_tools"), ic("chevd", "chev" + (S.moreTools ? " flip" : ""))));
    if (S.moreTools) sw.push(...away.map(tool));
  }
  if (sw.length) kids.push(h("div", { class: "swrows" }, sw));
  return kids.length ? h("div", { class: "mvars" }, kids) : null;
}
/* What else this very model does, each a switch across the card (Nano Banana 3's Upscale, GPT Image's GIF):
   what it does, its price and the knob, or why it cannot go now. */
function flip(button, change) {
  const name = button.getAttribute("aria-label"), before = button.getAttribute("aria-checked");
  const from = motion() ? getComputedStyle(button.querySelector(".knob"), "::after").transform : null;
  change();
  if (!from) return;
  const next = $$('#how [role="switch"]').find((b) => b.getAttribute("aria-label") === name);
  if (next && next.getAttribute("aria-checked") !== before)
    anim(next.querySelector(".knob"), [{ transform: from }, {}], { pseudoElement: "::after" });
}
function switchRow({ k, icon, name, note, price, why, on, press }) {
  return h("button", { type: "button", class: "swrow" + (why ? " gap" : ""), role: "switch", "data-k": "sw-" + k, "aria-label": name, title: note, "aria-checked": String(on), disabled: !!why,
    onclick: (e) => flip(e.currentTarget, press) },
  ic(icon), h("span", { class: "swt" }, h("b", {}, name), h("small", {}, why || note)), why ? null : h("span", { class: "swp" }, price), h("span", { class: "knob" }));
}
// A tool of the model: on, the run goes to it, with its own settings; off, back to the model. One at a time.
const toolSwitch = (x, base, on) => switchRow({ k: x.tool, icon: TOOL_IC[x.tool], name: toolName(x), note: x.note, price: priceNow(x.m), why: on ? "" : blocked(x.m), on, press: () => pickVar(on ? base : x) });
// How the model draws: the same rows for every version of the row, so one without a mode says which have it.
// Two go together only where a variant has both: a style drawn as SVG.
function modeRows(f, v, ks) {
  if (!f.vers.includes(v)) return [];
  return MODES.filter((k) => f.vers.some((x) => inModes(x, [k]))).map((k) => {
    const on = ks.includes(k), name = modeName(k), has = f.vers.filter((x) => inModes(x, [k])), one = inModes(has.includes(v) ? v : has[0], [k]);
    const to = inModes(v, MODES.filter((x) => ks.includes(x) !== (x === k)));
    const why = on ? "" : !has.includes(v) ? t("set.only_in", { v: name, list: fmtList(has.map((x) => x.label)) })
      : !to ? t("var.not_both", { name: modeName(ks.find((x) => !inModes(v, MODES.filter((y) => y === x || y === k))) || ks[0]) }) : blocked(to.m);
    return switchRow({ k, icon: TOOL_IC[k], name, note: one.note, price: priceNow((on ? inModes(v, ks) : to || one).m), why, on, press: () => pickVar(to || v) });
  });
}
const TOOL_IC = { vector: "vector", utility: "target", styles: "spark", upscale: "res", bit_depth: "bars", svg: "vector", layerize: "layers", cutout: "without", maps: "image", recast: "again", composite: "layers", render: "film", lip_sync: "speech", stems: "bars", camera: "film", relight: "spark", edit: "edit", extend: "expand", reframe: "ratio", background: "checker", vectorize: "vector", dub: "speech", dub_clip: "film", voice_change: "again", denoise: "spark" };
// The model of what is being set up: the frame's own, or the common one.
export const setModel = setModelHere;
// A variant: the block slides, the name rolls in the direction of the move.
function pickVar(x) {
  const m0 = M(), f = C.famOf[x.id], old = vname(m0);
  const row = f.cur.includes(C.varOf[x.id]) && f.cur.includes(C.varOf[m0.id]) ? f.cur : f.vars;
  const dir = row.indexOf(C.varOf[x.id]) >= row.indexOf(C.varOf[m0.id]) ? 1 : -1;
  act(() => { setModel(x.id); render(); });
  ticker($("#how .mname"), old, dir);
}

// Whose key pays, under the price beside the button: the chosen provider by name, the others by their marks.
// What each would cost, and whether it has a key, is in its hint and its name for a screen reader.
const viaText = (ps) => t("files.via", { list: fmtAny(ps.map((p) => PNAME[p] || p)) });
function renderPay(m, pay) {
  const ps = pays(m), fr = scopeFr(), one = ps.length < 2;
  // A provider that takes no file of a kind attached is turned off beside one that does, and says who takes it.
  const takes = filesFit(m, pay) ? ps.filter((p) => filesFit(m, p)) : ps, off = (p) => (takes.includes(p) ? "" : viaText(takes));
  const key = (p) => (off(p) || (!S.signed ? t("bar.own_key") : keyOk(p) ? t("pay.your_key", { last4: connection(p).last4 }) : connection(p) ? t("pay.key_bad") : t("pay.key_needed")));
  const chip = (p) => [provMark(p), h("span", { class: pay === p ? "" : "sr" }, PNAME[p] || p), h("span", { class: "sr" }, " ", one || off(p) ? null : [priceEl(altItem(m, p, settings(m, p))), " "], key(p))];
  const row = one ? h("span", { class: "pay1" + (usable(m, ps[0]) ? "" : " off") }, chip(ps[0]))
    : h("div", { class: "seg pays", role: "radiogroup", "aria-label": t("pay.label"), "data-seg": "pay", "data-dur": DUR.m }, ps.map((p) =>
      opt({ key: "pay", v: p, on: pay === p, cls: usable(m, p) && !off(p) ? "" : "off", disabled: !!off(p), title: off(p) || null, pick: () => act(() => { setPayHere(m, p); render(); }) }, chip(p))));
  // The hint is read when it is asked for: a price comes after the row.
  for (const el of one ? [row] : row.children) { el.dataset.tip = ""; el.addEventListener("pointerenter", () => { el.dataset.tip = [...el.querySelectorAll("span")].filter((x) => !x.closest(".usd, .lgi")).map((x) => x.textContent.trim()).filter(Boolean).join(": "); }); }
  $("#pay").replaceChildren(row, ...(fr?.own.pay ? [ownMark(fr, () => delete fr.own.pay)] : []), ...formatPick(m, pay, fr));
}
// The file a voice or a video comes as is chosen last, so it stands by the button that makes it (owner,
// 14 December 2026): a small list beside who is paid. On a phone, where that line has no room, it is in
// the settings. A picture's GIF is a switch by the model's versions (gifSwitch), not a format here.
const fmtInBar = (o, name) => !isPhone() && (name === "response_format" ? (o.params[name]?.values || []).length > 1 : name === "output_format" && clipFormat(o));
function formatPick(m, pay, fr) {
  const o = offerOf(m, pay), name = ["response_format", "output_format"].find((x) => fmtInBar(o, x));
  if (!name) return [];
  const vals = o.params[name].values, v = settings(m, pay)[name];
  const sel = h("select", { "aria-label": label(name), onchange: (e) => act(() => { setWanted(name, vals.find((x) => String(x) === e.target.value)); render(); }) },
    vals.map((x) => h("option", { value: String(x) }, show(name, x))));
  sel.value = String(v);
  return [h("span", { class: "pfmt", "data-tip": label(name) }, sel, ic("chevd")), ...(fr && name in fr.own.wanted ? [ownMark(fr, () => delete fr.own.wanted[name])] : [])];
}

// What the model does with the clip attached to work on: edit it, the default, or go on from it.
// Shown only where the model does both on this payment (state.js, clipModes).
function clipModeBlock(m, pay) {
  const ms = sources().length ? clipModes(m, pay) : [];
  if (ms.length < 2) return null;
  const cur = clipMode(m, pay).k, key = "set-clip_mode";
  const control = h("div", { class: "seg", role: "radiogroup", "aria-label": t("set.clip_mode"), "data-seg": key },
    ms.map((x) => opt({ key, v: x.k, on: x.k === cur, pick: () => act(() => { setWanted("clip_mode", x.k); render(); }) }, t("val.clip_" + x.k))));
  return h("div", { class: "sets", "data-k": "h-clip" }, fieldSec("clip_mode", t("set.clip_mode"), "film", [], control));
}

/* Settings: the ones a person decides, each as the control that fits it. */
// Settings whose price usually depends on the value carry the price of each value; the rest do not.
const PRICED = new Set(["resolution", "quality", "duration", "size", "generate_audio", "thinking_level", "thinking_mode", "google_search", "image_search", "upscale_factor", "creativity", "fast",
  "hdr", "reasoning_level", "num_inference_steps"]);
// Long lists of a provider's own names (languages, sounds, camera moves, styles, an upscaler's models) are picked from the system's list.
const LISTED = new Set(["language", "audio_filter", "audio_space", "audio_bg", "camera_motion", "art_style", "enhance_model", "target_accent"]);
const unpriced = new Map(); // offer id -> Set of names found not to change the price
function settingsBlock(m, pay) {
  const o = offerOf(m, pay), s = settings(m, pay), box = h("div", { class: "sets", "data-k": "h-sets" });
  // A setting that goes only with another stays in sight while it does not, saying with what
  // (waitWhy). A GIF's frames are the GIF's own form, which its switch in the card opens.
  // Speech and singing are two forms of the voice changer: each shows its own settings only, and so do a
  // GIF and a picture, which alone has a background (owner, 14 December 2026).
  // A voice cloned from a clip names no voice of the model's.
  const clones = cloning(m, pay), hasImg = images().length > 0, waits = (x) => !GIF_FORM.has(x) && !byMode(o, x) && !notInGif(o, s, x) && !!waitWhy(m, pay, o, s, x);
  const names = [...fieldsOf(o).filter((x) => (applies(o, x, s) || waits(x)) && (!ASIDE.has(x) || inSettings()) && !(x === "output_format" && makesGif(o))), ...("fast" in s || waits("fast") ? ["fast"] : [])]
    // A voice's one format, a single resolution or a single length is no choice: the card says the length.
    .filter((x) => (x !== "response_format" && x !== "resolution" && !(x === "duration" && o.params[x].type === "enum")) || (o.params[x].values || []).length > 1)
    .filter((x) => !fmtInBar(o, x))
    // Edit precision applies only when editing an attached picture.
    .filter((x) => x !== "edit_precision" || hasImg)
    // Kling keep_audio applies only when a clip is attached.
    .filter((x) => !((o.id === "fal:kling/v4" || o.id === "fal:kling/v4/flash") && x === "keep_audio" && !clip()))
    // FIBO 2.0 edit takes neither art_style nor resolution.
    .filter((x) => !(o.id === "fal:bria/fibo-2" && hasImg && (x === "art_style" || x === "resolution")))
    .filter((x) => !(clones && VOICES.has(x)))
    // A model with no voice to choose has no voice field: it speaks with its one.
    // A second voice is added from the line of the first (voiceField).
    .filter((x) => !VOICES.has(x) || picksVoice(o, x) && x !== "second_voice");
  if (clones) box.append(h("p", { class: "snote clone", "data-k": "h-clone" }, ic("audio"), h("span", {}, t("voice.from_clip"))));
  const prim = names.filter((x) => !SECONDARY.has(x)), sec = names.filter((x) => SECONDARY.has(x));
  // A model that picks the length itself says so where the length would be; one whose length is always
  // the same (Kandinsky 6.0 Pro's 5 s) has it on its card only.
  let picks = m.kind === "video" && !o.params.duration ? m.traits?.picks_length : null;
  if (picks && picks.min === picks.max) picks = null;
  const picksRow = (p) => fieldSec("duration", label("duration"), "clock", [], h("span", { class: "picks" }, t("set.picks_length", { a: fmtNum(p.min), b: fmtNum(p.max) })));
  // The switches go last, under everything set by a list, a slider or words.
  const rows = (ns) => { const fs = ns.map((name) => [].concat(settingField(m, pay, o, s, name))), sw = (f) => f.some((el) => el?.querySelector?.(".tog")); return [fs.filter((f) => !sw(f)).flat(), fs.filter(sw).flat()]; };
  const [first, flips] = rows(isPhone() ? prim : [...prim, ...sec]);
  box.append(...first, ...(picks ? [picksRow(picks)] : []), ...flips);
  if (sec.length && isPhone()) {
    box.append(h("button", { type: "button", class: "morebtn", "data-k": "h-more", "aria-expanded": String(S.more), onclick: toggleMore },
      ic("sliders"), S.more ? t("set.less") : t("set.more", { n: sec.length }), ic("chevd", "chev" + (S.more ? " flip" : ""))));
    if (S.more) box.append(h("div", { class: "secondary", "data-k": "h-sec" }, rows(sec).flat()));
  }
  // A voice of the person's goes with their word, asked for each run.
  if (ownVoice(m, pay)) box.append(wordEl(() => act(() => render())));
  return box;
}
function toggleMore() {
  const was = S.more;
  act(() => { S.more = !was; render(); });
  spin($("#how .morebtn .chev"), was ? 180 : 0, was ? 0 : 180);
}
const setWanted = setWantedHere;
const GIF_FORM = new Set(["frame_count", "frame_duration_ms"]);
const notInGif = (o, s, name) => makesGif(o) && s.output_format === GIF && !!o.params[name]?.only?.output_format;
const byMode = (o, name) => !!o.params[name]?.only?.voice_changer_mode;
// Why a setting waits for another, in a few words, else null: it goes only with some
// values of another (Param.Only), Ideogram's precise edit keeps the photo's shape and
// background (the adapter leaves both out), a voice of the person's speaks alone, and Fast
// is some providers' only.
function waitWhy(m, pay, o, s, name) {
  if (name === "fast") {
    if ("fast" in s || !m.fast) return null;
    const ps = pays(m).filter((p) => C.byId[m.fast]?.offers.some((x) => x.provider === p));
    return ps.length ? t("set.only_at", { v: label("fast"), list: fmtList(ps.map((p) => PNAME[p] || p)) }) : null;
  }
  if (o.id === "fal:ideogram/v4.6" && images().length && s.edit_precision === "high" && (name === "aspect_ratio" || name === "background"))
    return t("set.only_regular", { v: label(name) });
  if (name === "second_voice" && customOf(o)) return t("set.alone_own");
  const w = waitsFor(o, name, s);
  return w ? onlyWith(label(name), w) : null;
}
// "HDR only with 1080p and 4K"; where any value of the other but None goes, "Reverb only when Space is set".
function onlyWith(v, conds) {
  const [c] = conds;
  if (conds.length === 1 && c.rest.length === 1 && c.rest[0] === "none") return t("set.only_set", { v, k: label(c.k) });
  return t("set.only_at", { v, list: conds.map(({ k, vals }) => fmtList(ordered(vals).map((x) => show(k, x)))).join(", ") });
}
// A setting that waits: in sight, off and not to be pressed, saying for what. A switch keeps its look.
function waitField(o, name, why) {
  const control = name === "fast" || o.params[name]?.type === "boolean" ? toggle(name, false, null, h("small", {}, why)) : h("span", { class: "picks waits" }, why);
  return fieldSec(name, label(name), SICON[name], [], control);
}
// The values of a list that cannot go now, under it: "4 s and 6 s not with references".
function offNote(name, vals, off) {
  const groups = new Map();
  for (const x of ordered(vals)) { const w = off(x); if (w) { if (!groups.has(w.g)) groups.set(w.g, { say: w.say, vals: [] }); groups.get(w.g).vals.push(x); } }
  return [...groups.values()].map((g, i) => h("p", { class: "snote", "data-k": `h-off-${name}-${i}` }, g.say(fmtList(g.vals.map((x) => show(name, x))))));
}
function settingField(m, pay, o, s, name) {
  const why = GIF_FORM.has(name) ? null : waitWhy(m, pay, o, s, name);
  if (why) return waitField(o, name, why);
  if (VOICES.has(name)) return voiceField(m, o, s, name);
  if (name === "size") return sizeFields(m, pay, o, s);
  if (name === "frame_count") return framesField(o, s);
  if (name === "frame_duration_ms") return frameLenField(o, s);
  if (name === "source_language" && o.params.language?.values) return sourceField(o, s[name]);
  if (OPEN.has(name)) return openField(name, s[name]);
  // A voice's language is a word of its own: a list where the model names its languages, else a code to type.
  if (name === "language" && o.params.language?.type === "text") return languageField(m, s);
  // With reference images, frames or a clip some models make fewer lengths, and a value can go only
  // with some values of other settings (Param.Needs): the rest stay in sight, not to be pressed, and
  // the line under the list says why (owner, 10 December 2026). A value the form cannot give is not shown.
  const all = o.params[name] || { type: "boolean" }, lens = name === "duration" ? refLengths(m, pay) : null;
  const byLens = !!lens && all.type === "enum" && all.values.some((x) => lens.some((y) => +y === +x));
  let p = lens && !byLens ? { type: "enum", values: lens } : all;
  // How far an upscaler enlarges is a slider of steps, each with its price: some bill by what comes out.
  if (name === "upscale_factor" && p.type === "range") p = { type: "enum", values: upscales(p, s[name]) };
  if (p.type === "enum" && p.needs) p = { ...p, values: p.values.filter((x) => needsOf(o, name, x, s) !== "never") };
  const offOf = (x) => {
    const f = byLens && lengthWhy(m, pay, x);
    if (f) return { g: f, say: (v) => t("set.not_" + f, { v }) };
    const w = p.needs ? needsOf(o, name, x, s) : null;
    // Topaz's Gaia 2 and Proteus Natural enlarge twice and no other: the other steps wait for another model.
    const by = name === "upscale_factor" && s.enhance_model != null ? needsOf(o, "enhance_model", s.enhance_model, { ...s, [name]: x }) : null;
    if (by && by !== "never") return { g: "model", say: () => onlyWith(show("enhance_model", s.enhance_model), by) };
    return w ? { g: JSON.stringify(w), say: (v) => onlyWith(v, w) } : null;
  };
  const offs = new Map(p.type === "enum" ? p.values.map((x) => [String(x), offOf(x)]).filter(([, w]) => w) : []);
  if (p.type === "enum" && offs.size === p.values.length) offs.clear();
  const off = (x) => offs.get(String(x)) || null, v = s[name], key = "set-" + name;
  const set = (x) => act(() => { setWanted(name, x); render(); });
  const priced = PRICED.has(name) && !unpriced.get(o.id)?.has(name);
  const values = p.type === "enum" ? p.values : p.type === "boolean" ? [false, true] : null;
  // Whether the values change the price is learnt from all of them, not from the few references leave.
  // A value that cannot go now is never quoted.
  if (priced && values && !lens) learnPriced(m, pay, o, s, name, values.filter((x) => !off(x)));
  // Five prices under a slider say "per second" once, beside the setting's name.
  const once = name === "upscale_factor" && !!runItem(m, pay, s).per;
  const priceWith = (x) => (priced && !off(x) ? h("small", {}, priceEl(altItem(m, pay, { ...s, [name]: x }), once ? { text: (q) => priceText({ ...q.estimate, per_s: false }) } : {})) : null);
  const src = sourceRatio();
  let control;
  // A clear background is a switch (owner, 10 December 2026): on is transparent, off the
  // model's own (auto where it has one, else opaque). Waiting for PNG or WebP, it is off and says so.
  const clear = clearBg(name, p);
  if (clear) {
    const w = off("transparent");
    control = w ? toggle(name, false, null, h("small", {}, w.say(show(name, "transparent"))))
      : toggle(name, v === "transparent", (x) => set(x ? "transparent" : clear), priceWith(v === "transparent" ? clear : "transparent"));
    control.setAttribute("aria-label", t("fact.transparent"));
  } else if (name === "aspect_ratio") control = ratioControl(name, p, v, set, src);
  else if (!lens && ownWay(o, name)) control = ownControl(name, p, v, set);
  else if (LISTED.has(name) && p.type === "enum" && p.values.length > 4) control = selectControl(name, p, v, set, off);
  else if (p.type === "enum" && (name === "quality" || name === "thinking_level" || name === "resolution" || name === "upscale_factor") && p.values.length >= 3)
    control = stepSlider(name, ordered(p.values), v, (x) => setWanted(name, x), priceWith, (x) => off(x)?.say(show(name, x)) || null, off,
      // Five words under a slider leave the last one room for a short form.
      (x) => (x === "max" && p.values.length > 4 ? t("val.max_short") : show(name, x)));
  // Sound is a switch, as Fast is (owner, 10 December 2026).
  else if (p.type === "boolean") control = toggle(name, !!v, set, name === "multi_clip" ? h("small", { class: "says" }, t("set.multi_clip_sub")) : priceWith(!v));
  else if (p.type === "enum" && p.values.length <= 5) control = h("div", { class: "seg" + (p.values.length > 4 ? " wrapping" : ""), role: "radiogroup", "aria-label": label(name), "data-seg": key },
    ordered(p.values).map((x) => opt({ key, v: x, on: String(v) === String(x), cls: off(x) ? "gap" : null, disabled: !!off(x), title: off(x)?.say(show(name, x)), pick: () => set(x) }, show(name, x), priceWith(x))));
  else control = rangeControl(name, p, v, off);
  // Dubbing's language is the one it dubs into.
  const sec = fieldSec(name, clear ? t("fact.transparent") : name === "language" && textless(m, pay) ? t("set.dub_into") : label(name), SICON[name], [...fieldBits(name, v, src), ...(once && priced ? [h("span", { class: "right" }, t("set.price_per_s"))] : [])], control);
  // Under the last search switch, while one is on: Google bills searches past its monthly allowance.
  if (SEARCH.includes(name) && name === fieldsOf(o).filter((x) => SEARCH.includes(x)).at(-1) && SEARCH.some((x) => s[x]))
    return [sec, h("p", { class: "snote", "data-k": "h-snote" }, t("set.search_note"))];
  return offs.size && !clear ? [sec, ...offNote(name, p.values, off)] : sec;
}
// The background a clear-background switch goes back to when off, or "" where the
// list is not one of auto, opaque and transparent with transparent among them.
function clearBg(name, p) {
  const vs = p.type === "enum" ? p.values.map(String) : [];
  if (name !== "background" || !vs.includes("transparent") || vs.length < 2 || !vs.every((x) => ["auto", "opaque", "transparent"].includes(x))) return "";
  return p.default && p.default !== "transparent" ? String(p.default) : vs.includes("auto") ? "auto" : "opaque";
}
/* The voice, and the second one where the offer takes two (owner, 14 December 2026): a plus at the
   end of the first voice's line opens the sheet for another, which stands beside it with a cross to
   take it away. With two the text is a script, its lines named by who speaks, as the empty prompt says. */
function voiceField(m, o, s, name) {
  const two = "second_voice", takes = !!o.params[two] && picksVoice(o, two), v2 = takes ? s[two] : null;
  const why = takes ? waitWhy(m, payOf(m), o, s, two) : null, first = voiceLine(m, o, s, name), lab = voiceLabel(m, name);
  if (!takes) return [fieldSec(name, lab, SICON[name], fieldBits(name, s[name], null), first.el)];
  const second = voiceLine(m, o, s, two), on = v2 != null && !why;
  if (on) {
    second.el.classList.add("two");
    const drop = `${t("files.remove")}: ${second.name}`;
    second.el.append(h("button", { type: "button", class: "vbtn", "aria-label": drop, "data-tip": drop, onclick: () => {
      act(() => { setWanted(two, null); render(); });
      $("#v2add")?.focus({ preventScroll: true });
    } }, ic("close")));
  } else {
    // What it waits for is said on a press too, so it takes one: a finger has no hover.
    const add = h("button", { type: "button", class: "vbtn" + (why ? " gap" : ""), id: "v2add", "aria-label": label(two), "aria-disabled": why ? "true" : null, "data-tip": why ? null : label(two), onclick: () => { if (!why) second.choose(); } }, ic("plus"));
    if (why) hint(add, why);
    first.el.append(add);
  }
  const row = fieldSec(name, lab, SICON[name], [...fieldBits(name, s[name], null), ...fieldBits(two, v2, null)], h("div", { class: "vfields" + (on ? " pair" : "") }, first.el, on ? second.el : null));
  // Two voices share the line, with no name of the setting before them: it is said to a screen reader.
  if (on) { row.classList.add("pair"); row.querySelector(".lt").classList.add("sr"); }
  return [row];
}
// Voice Changer: the voice picked is the one the recording is turned into.
const voiceLabel = (m, name) => (name === "voice" && sourceSound(m, payOf(m)) ? t("set.voice_target") : label(name));
/* A voice's line: its name, what it is like, and the sheet of every voice, where each is heard
   (owner, 14 December 2026: not in the form). A voice that is free text (Fish's library) can be the model's own. */
function voiceLine(m, o, s, name) {
  const v = s[name], p = o.params[name], optional = OPTIONAL.has(name), lab = voiceLabel(m, name);
  // A voice the person keeps at the offer's provider (mine.js) stands in for the model's.
  const own = name === "voice" && keeps(o) && S.signed, mv = own ? customOf(o) : null;
  const cur = mv ? { id: mv.provider_voice_id, name: mv.name || mv.provider_voice_id, mine: true } : v == null ? null : voicesOf(m, o, name).find((x) => x.id === String(v)) || { id: String(v), name: nameOf(m, v) };
  const pick = (id) => {
    act(() => { if (own) delete S.myVoice[o.id]; setWanted(name, id); render(); });
    if (optional && v == null) anim($("#how .vfield.two"), [{ opacity: 0, transform: "translateY(-8px)" }, { opacity: 1, transform: "none" }], { duration: DUR.m });
  };
  // On a phone the sheet of voices opens over the settings' and goes back to them.
  const back = isPhone() ? ((id) => () => openTune(id))(S.scope[S.kind]) : null;
  const mine = own ? {
    list: () => mineOf(o), cur: mv?.id || 0, provider: o.provider,
    pick: (id) => act(() => { S.myVoice[o.id] = id; render(); }),
    add: () => openMine({ provider: o.provider, back, then: (x) => act(() => { S.myVoice[o.id] = x.id; render(); }) }),
    drop: (x, done) => dropMine(x, () => { act(() => render()); done(); }),
  } : null;
  const choose = () => openVoices({ m, o, name, cur: mv ? undefined : v ?? null, chosen: wanted()[name] === v, want: voiceLang(), pick, none: !optional && p.type === "text" ? "voice.default" : null, back, mine });
  const el = h("div", { class: "vfield" },
    h("button", { type: "button", class: "vchoose", "aria-haspopup": "dialog", "aria-label": `${lab}: ${cur ? cur.name : t("voice.default")}`, onclick: choose },
      h("span", { class: "vt" }, h("span", { class: "vn" }, h("bdi", {}, cur ? cur.name : t("voice.default"))),
        cur?.mine ? h("small", {}, t("mine.yours")) : cur && voiceLike(cur) ? h("small", { title: voiceLike(cur) }, voiceLike(cur)) : null), ic("chev")));
  return { el, choose, name: cur?.name || "" };
}
// A long list of values (the languages of SpaceXSI's voice) is the system's own list to pick from.
function selectControl(name, p, v, set, off = () => null) {
  // "auto" and "none" stay at the top: the rest follow in the order of their names.
  const top = (x) => x === "auto" || x === "none", first = p.values.filter(top), rest = p.values.filter((x) => !top(x)).sort((a, b) => show(name, a).localeCompare(show(name, b)));
  const sel = h("select", { "aria-label": label(name), onchange: (e) => set([...first, ...rest].find((x) => String(x) === e.target.value)) },
    [...first, ...rest].map((x) => h("option", { value: String(x), disabled: !!off(x) }, show(name, x))));
  sel.value = String(v);
  return h("div", { class: "sfield" }, sel, ic("chevd"));
}
// A setting the model has its own way for until one is chosen (catalog.ownWay): its first choice
// leaves it to the model, and the rest are the offer's, as a list where they are many.
function ownControl(name, p, v, set) {
  // A clip's frame rate is a slider, from the clip's own up (owner, 13 December 2026). Its steps say
  // the number alone, and the first what the attached clip has.
  if (name === "fps") {
    const rates = ownValues(name, p), has = clip()?.fps;
    if (v != null && !rates.includes(v)) rates.push(v), rates.sort((a, b) => a - b);
    return stepSlider(name, [null, ...rates], v ?? null, (x) => setWanted(name, x), (x) => (x === null && has ? h("small", {}, fmtNum(Math.round(has * 100) / 100)) : null),
      undefined, undefined, (x) => (x === null ? t("set.fps_source") : fmtNum(x)));
  }
  const vals = ownValues(name, p), none = t(name === "art_style" ? "set.no_style" : "set.model_default"), key = "set-" + name;
  if (vals.length > 5) {
    const rest = vals.slice().sort((a, b) => show(name, a).localeCompare(show(name, b)));
    const sel = h("select", { "aria-label": label(name), onchange: (e) => set(e.target.value === "" ? null : rest.find((x) => String(x) === e.target.value)) },
      h("option", { value: "" }, none), rest.map((x) => h("option", { value: String(x) }, show(name, x))));
    sel.value = v == null ? "" : String(v);
    return h("div", { class: "sfield" }, sel, ic("chevd"));
  }
  return h("div", { class: "seg" + (vals.length > 3 ? " wrapping" : ""), role: "radiogroup", "aria-label": label(name), "data-seg": key },
    [null, ...vals].map((x) => opt({ key, v: x, on: x === null ? v == null : String(v) === String(x), pick: () => set(x) }, x === null ? none : show(name, x))));
}
function languageField(m, s) {
  const langs = m.traits?.speaking?.languages || [];
  if (langs.length < 2) return openField("language", s.language);
  const v = typeof s.language === "string" && langs.includes(s.language) ? s.language : "auto", name = "language";
  return fieldSec(name, label(name), SICON[name], fieldBits(name, v, null), selectControl(name, { values: ["auto", ...langs] }, v, (x) => act(() => { setWanted(name, x); render(); })));
}
// The language a recording is in: the model hears it itself, or it is one of those it dubs into, without their countries.
function sourceField(o, v) {
  const name = "source_language", langs = o.params.language.values.filter((x) => !x.includes("-"));
  if (v && !langs.includes(v)) langs.push(v);
  return fieldSec(name, label(name), SICON[name], [], selectControl(name, { values: ["auto", ...langs] }, v || "auto", (x) => act(() => { setWanted(name, x === "auto" ? null : x); render(); })));
}
// A seed or what to leave out: typed, kept as it is typed, and the page drawn again only when
// the field is left, so the field keeps the caret. Neither changes the price.
// What each free-text setting says in its empty field, how long it may be, and whether it is one line (a code) or a few.
const WORDS = { instructions: { hint: "set.instructions_hint", max: 500 }, keyterms: { hint: "set.keyterms_hint", max: 500 },
  language: { hint: "set.language_hint", max: 12, line: true },
  system_prompt: { hint: "set.system_prompt_hint", max: 2000 } };
const wordsOf = (name) => WORDS[name] || { hint: "set.leave_out_hint", max: 330 };
function openField(name, v) {
  const seed = name === "seed", w = wordsOf(name);
  const el = seed
    ? h("input", { type: "text", inputmode: "numeric", autocomplete: "off", maxlength: 10, value: v ?? "", placeholder: t("set.seed_any"), "aria-label": label(name) })
    : w.line ? h("input", { type: "text", autocomplete: "off", autocapitalize: "off", spellcheck: "false", dir: "ltr", maxlength: w.max, value: v ?? "", placeholder: t(w.hint), "aria-label": label(name) })
      : h("textarea", { rows: 2, maxlength: w.max, value: v ?? "", placeholder: t(w.hint), "aria-label": label(name), spellcheck: "true" });
  if (!seed) el.value = v ?? "";
  el.addEventListener("input", () => { const x = typed(el, seed); for (const n of ASIDE.has(name) ? twins(name) : [name]) setWanted(n, x); });
  el.addEventListener("change", () => act(() => render()));
  return fieldSec(name, label(name), SICON[name], [], h("div", { class: "ofield" + (seed ? " seed" : "") }, el));
}
// Once the prices of every value are known and all are the same, the setting stops showing them.
function learnPriced(m, pay, o, s, name, values) {
  const items = values.map((x) => altItem(m, pay, { ...s, [name]: x }));
  const check = () => {
    const got = items.map(known);
    if (got.some((g) => !g)) return false;
    const us = got.map((g) => (g.estimate?.kind === "unknown" ? NaN : g.estimate?.usd));
    if (us.every((u) => Math.abs(u - us[0]) < 1e-9)) {
      if (!unpriced.has(o.id)) unpriced.set(o.id, new Set());
      unpriced.get(o.id).add(name);
      if (M() === m) act(() => render());
    }
    return true;
  };
  const k = o.id + "|" + name + "|" + JSON.stringify(s);
  if (!pending.has(k) && !check()) {
    pending.set(k, check);
    // A price that never comes (the network was down) must not keep its question for good.
    if (pending.size > 200) pending.delete(pending.keys().next().value);
  }
}
const pending = new Map();
onPrices(() => { for (const [k, c] of [...pending]) if (c()) pending.delete(k); });

// A switch with no set waits for another setting: it is there, off, and not to be pressed.
function toggle(name, v, set, sub) {
  return h("button", { type: "button", class: "tog", role: "switch", "aria-checked": String(v), "aria-label": label(name), disabled: !set,
    onclick: (e) => flip(e.currentTarget, () => set(!v)) },
    h("span", { class: "knob" }), h("span", { class: "tt" }, t(v ? "val.on" : "val.off")), sub);
}
// The place of the value nearest the i-th that can go now: a slider passes over the rest.
const nearestOk = (vals, i, off) => { let k = null; vals.forEach((x, j) => { if (!off(x) && (k === null || Math.abs(j - i) < Math.abs(k - i))) k = j; }); return k ?? i; };
// A slider over a long list goes by the value's place in it: a screen reader
// is told the value ("6 s"), not the place ("4").
function rangeControl(name, p, v, off = () => null) {
  const vals = p.type === "enum" ? ordered(p.values) : null;
  const step = stepOf(name, p);
  const r = vals ? h("input", { type: "range", min: 0, max: vals.length - 1, step: 1, value: Math.max(0, vals.findIndex((x) => String(x) === String(v))), "aria-label": label(name) })
    : h("input", { type: "range", min: p.min, max: p.max, step, value: v, "aria-label": label(name) });
  const val = () => (vals ? vals[+r.value] : +r.value);
  const cur = h("b", {}, show(name, v));
  r.setAttribute("aria-valuetext", cur.textContent);
  // The values at the end that cannot go now are a dashed track the thumb does not reach.
  const k = vals ? vals.findIndex((x) => off(x)) : -1;
  if (k > 0 && vals.slice(k).every((x) => off(x))) { r.classList.add("cut"); r.style.setProperty("--cut", (k - 0.5) / (vals.length - 1)); }
  fillRange(r);
  r.addEventListener("input", () => {
    if (vals && off(val())) r.value = nearestOk(vals, +r.value, off);
    setWanted(name, val()); cur.textContent = show(name, val()); r.setAttribute("aria-valuetext", cur.textContent); fillRange(r); renderBar();
  });
  r.addEventListener("change", () => act(() => render()));
  return h("div", { class: "rng" }, h("div", { class: "rline" }, r, cur),
    h("div", { class: "rends", "aria-hidden": "true" }, h("span", {}, show(name, vals ? vals[0] : p.min)), h("span", {}, show(name, vals ? vals[vals.length - 1] : p.max))));
}
// A setting is a line of the form. Tiles are cells of the line, and named steps take more than its height.
const LINE = { seg: " cells", ratios: " cells", steps: " stepped" };
const fieldSec = (name, lab, icon, bits, control) => h("div", { class: "sec row" + (LINE[control.classList[0]] || ""), "data-k": "h-f-" + name },
  h("span", { class: "lab" }, ic(icon || "sliders"), h("span", { class: "lt" }, lab), bits.length ? h("span", { class: "labr" }, bits) : null), control);
const fillRange = (r) => r.style.setProperty("--f", (+r.value - +r.min) / (+r.max - +r.min || 1));
// Weak to strong as a slider with named steps: the chosen one in bold, the price under each.
// A step that cannot go now (off) is in sight and not to be pressed; the slider passes over it.
// A tick reads as say has it, where the value's own words are too long for one.
function stepSlider(name, vals, v, store, sub, gapOf = () => null, off = () => null, say = (x) => show(name, x)) {
  const aloud = (x) => (x === null ? say(x) : show(name, x));
  const i0 = Math.max(0, vals.findIndex((x) => String(x) === String(v)));
  const r = h("input", { type: "range", min: 0, max: vals.length - 1, step: 1, value: i0, "aria-label": label(name), "aria-valuetext": aloud(vals[i0]) });
  const ticks = h("div", { class: "ticks", "aria-hidden": "true" }, vals.map((x, i) =>
    h("button", { type: "button", tabindex: -1, disabled: !!off(x), class: (i === i0 ? "on" : "") + (gapOf(x) ? " gap" : ""), title: gapOf(x) || null, onclick: () => act(() => { store(x); render(); }) },
      h("span", {}, say(x)), sub(x))));
  [...ticks.children].forEach((b, i) => b.style.setProperty("--i", i));
  const mark = (i) => { [...ticks.children].forEach((b, k) => b.classList.toggle("on", k === i)); fitTicks(ticks); };
  // Its prices come later than its names, so each step is watched with the row.
  for (const x of [ticks, ...ticks.children]) ticksSeen.observe(x);
  fillRange(r);
  r.addEventListener("input", () => { if (off(vals[+r.value])) r.value = nearestOk(vals, +r.value, off); const x = vals[+r.value]; store(x); mark(+r.value); fillRange(r); r.setAttribute("aria-valuetext", aloud(x)); renderBar(); });
  r.addEventListener("change", () => act(() => render()));
  const box = h("div", { class: "steps" + (ticks.querySelector("small") ? "" : " plain") }, r, ticks);
  box.style.setProperty("--n", vals.length);
  return box;
}
// Names under a slider never run into each other: where one line has no room for them all, a name of two
// words breaks into two lines. Whether it does is measured with no step chosen, so the row keeps its height
// as the thumb moves. Short of room even then, a step gives up its price and only after it its name, for a
// dot under its place: the chosen one, the first and the last come before the rest.
function fitTicks(box) {
  const bs = [...box.children], on = bs.findIndex((b) => b.classList.contains("on"));
  const over = (els, order, gap) => {
    const at = els.map((b) => b.getBoundingClientRect()), kept = [];
    return order.filter((i) => {
      if (!kept.every((k) => at[i].right + gap <= at[k].left || at[i].left >= at[k].right + gap)) return true;
      kept.push(i);
      return false;
    });
  };
  for (const b of bs) b.classList.remove("hush", "bare", "on");
  box.classList.remove("two");
  if (bs.some((b) => / /.test(b.firstElementChild.textContent.trim())) && over(bs, [...bs.keys()], 8).length) box.classList.add("two");
  bs[on]?.classList.add("on");
  const order = [...new Set([Math.max(0, on), 0, bs.length - 1, ...bs.keys()])];
  for (const i of over(bs, order, 2)) bs[i].classList.add("bare");
  for (const i of over(bs.map((b) => b.firstElementChild), order, 3)) bs[i].classList.add("hush");
}
// The fit changes the sizes it watches, so it waits for the next frame.
const ticksSeen = new ResizeObserver((es) => {
  const rows = new Set(es.map((e) => e.target.closest(".ticks")));
  requestAnimationFrame(() => { for (const x of rows) if (x?.isConnected) fitTicks(x); });
});
// What the label says on its right: the value is this frame's own, which frames
// have their own, how the shape follows the photo.
function fieldBits(name, v, src) {
  const bits = [], fr = scopeFr(), right = (x) => h("span", { class: "right" }, x);
  if (fr && name in fr.own.wanted) bits.push(ownMark(fr, () => delete fr.own.wanted[name]));
  else if (!fr && FR().length > 1) {
    const by = plan().filter((it) => name in it.fr.own.wanted && name in it.set).map((it) => it.i + 1);
    if (by.length) bits.push(right(t("fr.differ", { list: fmtList(by) })));
  }
  if (!src) return bits;
  // The shape follows the first photo, else the clip.
  const of = images().length ? "photo" : "clip";
  if (name === "aspect_ratio" && v === "auto") bits.push(right(t("set.as_" + of)));
  else if ((name === "aspect_ratio" || name === "size") && wanted()[name] === undefined) bits.push(right(t("set.near_" + of)));
  return bits;
}
/* A GIF (GPT Image 2.6) is a switch of the model's card. On, it turns the form into one at once: its frames
   and how long each shows come first, with the loop they make, the background goes, and the size is a
   frame's whose sheet of frames fits OpenAI's limits, its shape kept (settings). A photo given is what the
   GIF brings to life. At a provider that makes none it waits, saying who does. */
function gifSwitch(m, pay) {
  const ps = pays(m).filter((p) => makesGif(offerOf(m, p)));
  if (!ps.length) return null;
  const o = offerOf(m, pay), here = makesGif(o), on = here && settings(m, pay).output_format === GIF, p = (here ? o : offerOf(m, ps[0])).params.frame_count;
  return switchRow({ k: "gif", icon: "loop", name: t("val.gif"), on, why: here ? "" : t("set.only_at", { v: t("val.gif"), list: fmtList(ps.map((x) => PNAME[x] || x)) }),
    note: images().length ? t("gif.animate_photo") : t("gif.note", { a: fmtNum(p.min), b: fmtNum(p.max) }),
    // Priced as the press makes it: what the person chose, as a GIF.
    price: here ? priceEl(altItem(m, pay, settings(m, pay, { ...wanted(), output_format: GIF }))) : null,
    press: () => act(() => { setWanted("output_format", on ? stillOf(o) : GIF); render(); }) });
}
// The frames: a row of cells, as many as a GIF takes, the ones it has filled. They are the slider
// itself, and play the loop: each is lit in turn for as long as a frame shows. With reduced motion
// they stand still.
function framesField(o, s) {
  const p = o.params.frame_count, v = s.frame_count;
  // From 1, so that a press on a cell gives as many frames; fewer than a GIF takes go back to its least.
  const r = h("input", { type: "range", min: 1, max: p.max, step: 1, value: v, "aria-label": label("frame_count"), "aria-valuemin": p.min, "aria-valuetext": show("frame_count", v) });
  const cur = h("b", {}, fmtNum(v)), strip = h("span", { class: "gloop", "aria-hidden": "true" }, Array.from({ length: p.max }, () => h("i")));
  loopStrip(strip, v, s.frame_duration_ms);
  r.addEventListener("input", () => {
    const n = Math.max(p.min, +r.value);
    r.value = n;
    setWanted("frame_count", n);
    cur.textContent = fmtNum(n);
    r.setAttribute("aria-valuetext", show("frame_count", n));
    loopStrip(strip, n, s.frame_duration_ms);
    const gl = $("#how [data-gl]");
    if (gl) gl.textContent = loopText(n, s.frame_duration_ms);
    renderBar();
  });
  r.addEventListener("change", () => act(() => render()));
  return fieldSec("frame_count", label("frame_count"), SICON.frame_count, fieldBits("frame_count", v, null),
    h("div", { class: "rng" }, h("div", { class: "rline" }, h("span", { class: "gpick" }, strip, r), cur)));
}
// How long a frame shows, in named steps around OpenAI's 200 ms, and on the right the loop's length.
const FRAME_MS = [50, 100, 200, 300, 500, 1000];
function frameLenField(o, s) {
  const p = o.params.frame_duration_ms, v = s.frame_duration_ms;
  const vals = FRAME_MS.filter((x) => x >= p.min && x <= p.max);
  if (!vals.includes(v)) vals.push(v), vals.sort((a, b) => a - b);
  const loop = h("span", { class: "right", "data-gl": "" }, loopText(s.frame_count, v));
  // The loop's length and the strip's pace follow the slider as it moves, before any render.
  const store = (x) => {
    setWanted("frame_duration_ms", x);
    loop.textContent = loopText(s.frame_count, x);
    const strip = $("#how .gloop");
    if (strip) loopStrip(strip, s.frame_count, x);
  };
  return fieldSec("frame_duration_ms", label("frame_duration_ms"), SICON.frame_duration_ms, [...fieldBits("frame_duration_ms", v, null), loop],
    // Only the chosen length says its unit: six of them leave no room for it on each.
    stepSlider("frame_duration_ms", vals, v, store, () => null, undefined, undefined, (x) => {
      const n = fmtNum(x, { useGrouping: false }), [a, b = ""] = show("frame_duration_ms", x).split(n);
      return [a && h("span", { class: "un" }, a), n, b && h("span", { class: "un" }, b)].filter(Boolean);
    }));
}
const loopText = (n, ms) => t("gif.loop", { s: fmtSecs((n * ms) / 1000) });
function loopStrip(strip, n, ms) {
  [...strip.children].forEach((c, i) => {
    c.classList.toggle("in", i < n);
    for (const a of c.getAnimations()) a.cancel();
    if (i < n && motion()) c.animate([{ opacity: 0.4, offset: 0 }, { opacity: 0.4, offset: i / n }, { opacity: 1, offset: i / n },
      { opacity: 1, offset: (i + 1) / n }, { opacity: 0.4, offset: (i + 1) / n }, { opacity: 0.4, offset: 1 }], { duration: n * ms, iterations: Infinity });
  });
}
/* GPT Image's one "size" is both the shape and the resolution; here they are two rows like everywhere else.
   A GIF's are the frame sizes whose sheet fits its frames (settings, fitSize): any shape can be chosen, and
   the resolutions are that shape's, two or three of them, one too large for so many frames saying how many it takes. */
function sizeFields(m, pay, o, s) {
  const gif = s.output_format === GIF && o.params.size.gif_values;
  const all = (gif ? gifSizes(o, s.frame_count) : o.params.size.values).map(String), v = String(s.size), src = sourceRatio(), sizeK = gif ? frameK : pictureK;
  const R = [...new Set(all.map(ratioOfSize))], K = [...new Set(all.map(sizeK))].sort((a, b) => resScore(a) - resScore(b));
  const cr = ratioOfSize(v), ck = sizeK(v), find = (r, k) => all.find((x) => ratioOfSize(x) === r && sizeK(x) === k);
  const set = (x) => act(() => { setWanted("size", x); render(); });
  const byK = (r) => all.filter((x) => ratioOfSize(x) === r).sort((a, b) => Math.abs(resScore(sizeK(a)) - resScore(ck)) - Math.abs(resScore(sizeK(b)) - resScore(ck)))[0];
  const byR = (k) => all.filter((x) => sizeK(x) === k).sort((a, b) => Math.abs(Math.log(ratioNum(ratioOfSize(a)) / ratioNum(cr))) - Math.abs(Math.log(ratioNum(ratioOfSize(b)) / ratioNum(cr))))[0];
  const shapes = ratioControl("size-r", { values: R }, cr, (r) => set(find(r, ck) || byK(r)), null,
    (r) => (gif || find(r, ck) ? null : t("set.only_in", { v: r, list: fmtList(K.filter((k) => find(r, k))) })));
  const shape = fieldSec("size", label("aspect_ratio"), "ratio", fieldBits("size", v, src), shapes);
  if (gif) {
    const p = o.params.frame_count;
    // The most frames, of no more than there are, that a size goes with.
    const most = (x) => { let n = s.frame_count; while (n >= p.min && !gifFits(x, n)) n--; return n; };
    const cells = gif.map(String).filter((x) => ratioOfSize(x) === cr && (gifFits(x, s.frame_count) || most(x) >= p.min)).sort((a, b) => resScore(a) - resScore(b));
    return [shape, fieldSec("size-k", label("resolution"), "res", [], h("div", { class: "seg stack", role: "radiogroup", "aria-label": label("resolution"), "data-seg": "set-size-k" }, cells.map((x) => {
      const fits = gifFits(x, s.frame_count);
      return opt({ key: "set-size-k", v: x, on: x === v, cls: fits ? null : "gap", disabled: !fits, pick: () => set(x) }, frameK(x),
        h("small", {}, fits ? priceEl(altItem(m, pay, { ...s, size: x })) : t("gif.up_to", { n: fmtNum(most(x)) })));
    })))];
  }
  const has = (k) => R.filter((r) => find(r, k));
  // Under a step there is room for two shapes: the rest are in its hint.
  const few = (k) => (has(k).length > 2 ? has(k).slice(0, 2).join(", ") + "…" : fmtList(has(k)));
  const kseg = stepSlider("resolution", K, ck, (k) => setWanted("size", find(cr, k) || byR(k)),
    (k) => h("small", {}, find(cr, k) ? priceEl(altItem(m, pay, { ...s, size: find(cr, k) })) : few(k)),
    (k) => (find(cr, k) ? null : t("set.only_at", { v: k, list: fmtList(has(k)) })));
  return [shape, fieldSec("size-k", label("resolution"), "res", [], kseg)];
}
function ratioControl(name, p, v, set, src, gapOf = () => null) {
  const COMMON = ["auto", "1:1", "4:3", "3:4", "3:2", "2:3", "16:9", "9:16"];
  let list = S.allRatios || p.values.length <= 8 ? p.values.slice() : p.values.filter((x) => COMMON.includes(String(x)));
  if (!list.some((x) => String(x) === String(v))) list.push(v);
  const rank = (x) => { const i = COMMON.indexOf(String(x)); return i >= 0 ? i : 100 - ratioNum(x); };
  list.sort((a, b) => rank(a) - rank(b));
  const key = "set-" + name;
  const shape = (r, auto) => { const k = 24, w = r >= 1 ? k : k * r, hh = r >= 1 ? k / r : k; return h("span", { class: "shp" + (auto ? " auto" : ""), style: { width: Math.max(6, w) + "px", height: Math.max(6, hh) + "px" } }); };
  const tiles = list.map((x) => {
    const auto = x === "auto", r = auto ? src || 1 : ratioNum(x), gap = gapOf(x);
    const b = opt({ key, v: x, on: String(x) === String(v), cls: "rt" + (gap ? " gap" : ""), title: gap || (auto ? t(src ? "set.as_photo" : "val.auto") : String(x)), pick: () => set(x) },
      shape(r, auto), auto ? h("span", { class: "rl" }, t(src ? "val.photo" : "val.auto")) : String(x));
    b.dataset.k = `h-rt-${name}-${x}`; b.dataset.km = "stay";
    return b;
  });
  // The ratios beyond the common ones open with "+3" and close with "−3": figures fit a tile in any language.
  const hidden = p.values.length - list.length;
  const few = p.values.filter((x) => COMMON.includes(String(x))), back = p.values.length - few.length - (few.some((x) => String(x) === String(v)) ? 0 : 1);
  if (hidden > 0) tiles.push(h("button", { type: "button", class: "rt more", "data-k": `h-rt-${name}-more`, "data-km": "stay", onclick: () => act(() => { S.allRatios = true; render(); }) }, "+" + hidden));
  else if (S.allRatios && p.values.length > 8 && back > 0) tiles.push(h("button", { type: "button", class: "rt more", "data-k": `h-rt-${name}-more`, "data-km": "stay", title: t("set.fewer"), "aria-label": t("set.fewer"), onclick: () => act(() => { S.allRatios = false; render(); }) }, "−" + back));
  // "As photo" is a word among figures: its column takes the word's width, and the ratios share the rest.
  // On a phone eight of them, the word first, would be narrower than a finger: they take two rows.
  const most = isPhone() && String(list[0]) === "auto" ? 7 : 8;
  const n = Math.ceil(tiles.length / Math.ceil(tiles.length / most)), lead = String(list[0]) === "auto" && n > 1;
  const box = h("div", { class: "ratios one" + (lead ? " lead" : ""), role: "radiogroup", "aria-label": label("aspect_ratio"), "data-seg": key, "data-dur": DUR.m }, tiles);
  box.style.setProperty("--n", n);
  // The last tile takes what is left of its row, so the block has no hole at its end.
  const left = (n - tiles.length % n) % n;
  if (left) tiles.at(-1).style.gridColumn = `span ${left + 1}`;
  if (lead) box.style.setProperty("--m", n - 1);
  return box;
}

/* The bar: the price of the press, every frame of it, and the one button. */
let lastVal = null;
export function renderBar() {
  const m = M();
  if (!m) return;
  const nx = next($("#prompt").value), kind = m.kind;
  // One frame is its run's price; several are the server's sum of them.
  const P = plan(), paid = paidItems(P), one = P.length < 2, qs = one ? paid.map((it) => need(it) || priced(it)) : [];
  const tot = one ? null : needTotal(paid);
  const ready = one ? qs.every(Boolean) : !!tot, e = !ready ? null : one ? qs[0].estimate : tot.total;
  const unknown = !e || e.kind === "unknown";
  const text = !ready ? "…" : unknown ? t("price.unknown") : priceText(e);
  const val = unknown ? 1e9 : e.usd;
  const el = $("#pnum");
  // A price in another currency keeps its dollars behind it, for a mouse, a finger and the keyboard alike.
  hint(el, !unknown && e.currency && e.currency !== "USD" ? usd(e.kind === "up_to" ? e.max_usd : e.usd) : "");
  const odo = $("#podo");
  if (odo.dataset.t !== text) roll(odo, text, lastVal == null ? 1 : val >= lastVal ? 1 : -1);
  // A price on its way is no price: a screen reader hears the next one, not "…" or the last model's.
  const said = ready ? text : "", sr = $("#psr");
  if (sr.textContent !== said) sr.textContent = said;
  lastVal = val;
  const list = $("#pwas"), before = e?.discount && e.list_label ? priceText({ ...e, label: e.list_label }) : "";
  const off = before ? "−" + fmtNum(Math.round(e.discount * 100)) + "%" : "";
  if (list.textContent !== (before ? before + " " + off : "")) list.replaceChildren(...(before ? [h("s", {}, before), " ", h("b", {}, off)] : []));
  const cap = $("#pcap"), was = cap.textContent;
  let parts;
  if (nx.why) parts = [nx.why];
  // Before a voice has its text, the bar's price is of a thousand characters, and says so;
  // an audio tool without a file is priced per minute.
  else if (kind === "speech" && textless(m, payOf(m)) && !going(m, payOf(m)).length) parts = [runItem(m).min ? "" : t("bar.per_min")];
  else if (kind === "speech" && !S.said && !textless(m, payOf(m)) && !runItem(m).min && !m.traits?.speaking?.model_picks_length) parts = [t("bar.per_1k")];
  else if (unknown && ready) parts = [t("bar.unknown")];
  // Signed out, the line says who pays: framy pays for no run.
  else if (!S.signed) parts = [t("bar.own_key")];
  else parts = [""];
  if (was !== parts[0]) cap.replaceChildren(...parts);
  // The button is as tall as the price and the line of who is paid: where "On your own key" has no room
  // on that line, it is left to the name and the hint of each choice rather than start a third.
  cap.hidden = false;
  if (!S.signed && !nx.why && pays(m).length > 1 && parts[0] === t("bar.own_key")) cap.hidden = cap.getBoundingClientRect().top >= $("#pay").getBoundingClientRect().bottom;
  if (was !== cap.textContent && !cap.getAnimations().length) anim(cap, [{ opacity: 0 }, { opacity: 1 }], { duration: DUR.s, delay: 40, fill: "backwards" });
  const fc = $("#how .fcount");
  if (fc) fc.textContent = framesCount(P);
  const btn = $("#go");
  btn.parentElement.classList.toggle("says", !!nx.why);
  // The keys that press it, as the keyboard prints them (Strg on a German one); a screen reader hears them as the shortcut.
  const keys = MAC ? "⌘↵" : t("kbd.ctrl") + " ↵";
  // The moment a run is being sent the button says so in the width it had, rather than narrow to
  // "Starting…" and widen again when the word comes back.
  const key = JSON.stringify([nx.busy, nx.on, nx.label, nx.icon, nx.act]);
  if (btn._key !== key) {
    btn._key = key;
    btn.style.minWidth = nx.busy ? getComputedStyle(btn).width : "";
    btn.replaceChildren(nx.icon ? ic(nx.icon) : "", nx.label, nx.on ? h("small", { class: "kbd", "aria-hidden": "true" }, keys) : "");
    btn.disabled = !nx.on;
    if (nx.on) btn.setAttribute("aria-keyshortcuts", MAC ? "Meta+Enter" : "Control+Enter"); else btn.removeAttribute("aria-keyshortcuts");
  }
  btn.onclick = nx.act === "create" ? generate : nx.act === "signin" ? signIn : nx.act === "cut" ? openCut : nx.act === "key" ? () => openPrefs(nx.provider) : nx.act === "close" ? closeMini : null;
  btn.title = nx.on ? `${nx.label} (${keys})` : "";
  window.dispatchEvent(new CustomEvent("framy:button", { detail: nx }));
}
