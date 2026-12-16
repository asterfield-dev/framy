// Prices. Every figure on the page comes from POST /api/quote; the composer
// asks for what it shows, many runs in one request, and keeps the answers.
// A price element names its run (data-q) and is filled in place when the
// answer comes, so a new price never rebuilds the form around it.
import { h } from "./dom.js";
import { t, fmtNum, lang } from "./i18n.js";
import { api } from "./api.js";

const cache = new Map(); // key -> {estimate, refusal, settings}
const waiting = new Map(); // key -> item
const later = new Set(); // keys asked again once their wait is over
const failed = new Map(); // key -> {n, at}: how often its price did not come, and when to ask again
const listeners = new Set();
// Clearing prices (currency, account or a changed estimate) also invalidates
// answers already in flight, even if the new question has the same key.
let timer = 0, generation = 0;
const inflight = new Set();

// The page keeps the latest answers, not every one: a session that walks the picker and the settings
// for hours would otherwise grow without end. A Map keeps the order of its keys, so reading an
// answer moves it to the back, and what is on screen (painted again with every batch) stays.
export const CACHE_MAX = 1000;
const remember = (map, k, v) => { map.delete(k); map.set(k, v); if (map.size > CACHE_MAX) map.delete(map.keys().next().value); };
const recall = (map, k) => { const v = map.get(k); if (v !== undefined) { map.delete(k); map.set(k, v); } return v; };

// Everything the server prices by is in the key: a price for a run without its
// files must not stand for one with them (files framy keeps go as inputs).
// A seed or what to leave out (catalog.js, OPEN) changes nothing in the price, so typing
// them asks for none. Named here: the price's tests bundle this file without the catalog.
const NO_PRICE = new Set(["seed", "negative_prompt", "negativePrompt"]);
const priceSettings = (s = {}) => Object.fromEntries(Object.entries(s).filter(([k]) => !NO_PRICE.has(k)));
// A voice is priced by its words (bytes for Fish, a Han character as two for
// Qwen), so its text is in the key as a short hash of it with its length.
const hashOf = (s) => { let x = 0x811c9dc5; for (let i = 0; i < s.length; i++) x = Math.imul(x ^ s.charCodeAt(i), 0x01000193); return (x >>> 0).toString(36) + ":" + s.length; };
export const keyOf = (it) => JSON.stringify([it.offer, it.pay || "", priceSettings(it.settings), it.files || [], it.inputs || [], it.continues || 0, it.prompt ? hashOf(it.prompt) : 0, it.per || 0, it.min || 0]);
export const known = (it) => recall(cache, keyOf(it));
// What a run on a key costs: its own answer, else that of the same run with no
// payer named, which the prices beside a choice ask for. The server prices the
// two alike, so the price of the tile just picked shows on the bar at once;
// what may refuse the run on the key comes with its own answer.
export const priced = (it) => known(it) || (it.pay === "key" ? known({ ...it, pay: "" }) : undefined);
export const onPrices = (fn) => listeners.add(fn);
export function clearPrices() {
  generation++;
  cache.clear(); totals.clear(); failed.clear(); failedT.clear();
  waiting.clear(); later.clear(); inflight.clear(); askedT.clear();
}

// need() returns what is known now and asks for the rest, in one request a moment later.
// A price that did not come is asked again once its wait is over, not at once;
// one framy refused is not asked again by itself: the same question gets the
// same answer, and the next change asks another.
export function need(it) {
  const k = keyOf(it), got = recall(cache, k);
  if (got) return got;
  if (waiting.has(k) || inflight.has(k) || later.has(k)) return null;
  const f = failed.get(k);
  if (f?.refused) return null;
  const due = (f?.at || 0) - Date.now();
  if (due > 0) {
    const gen = generation;
    later.add(k);
    setTimeout(() => { if (generation === gen && later.delete(k)) ask(k, it); }, due);
    return null;
  }
  ask(k, it);
  return null;
}
function ask(k, it) {
  if (cache.has(k) || waiting.has(k) || inflight.has(k)) return;
  waiting.set(k, it);
  if (!timer) timer = setTimeout(flush, 40);
}
// The wait before a price that did not come is asked again: 1 s, then twice as long each time, at most 30 s.
const backoff = (n) => Math.min(30000, 1000 * 2 ** (n - 1));
// The network or a busy server: worth asking again. Anything else framy said is its answer.
const passing = (e) => e?.code === "network" || e?.status === 429 || e?.status >= 500;
// Back online, the prices that did not come are asked at once, not after their wait.
addEventListener("online", () => {
  later.clear();
  for (const f of failed.values()) f.at = 0;
  for (const f of failedT.values()) f.at = 0;
  for (const el of document.querySelectorAll("[data-q]")) if (el._it) need(el._it);
  for (const fn of listeners) fn();
});

// The server writes the amounts. Signed out, it knows the browser's language only, and the page can be in
// another: "0,25 $" stood beside the page's own "0.11 $".
const inWords = () => ({ "Accept-Language": lang });
// What framy is asked of a run: per and min are the page's own, how its answer is shown (perSecond, perMinute),
// and framy refuses a request, with every price in it, for a field it does not know.
const asked = ({ per, min, ...it }) => it;
async function flush() {
  timer = 0;
  const batch = [...waiting.entries()].slice(0, 200);
  for (const [k] of batch) waiting.delete(k);
  if (waiting.size) timer = setTimeout(flush, 0);
  if (!batch.length) return;
  const gen = generation;
  for (const [k] of batch) inflight.add(k);
  let ok = false;
  try {
    const r = await api("/api/quote", { method: "POST", headers: inWords(), body: { items: batch.map(([, it]) => asked(it)) } });
    if (gen !== generation) return;
    (r.items || []).forEach((x, i) => { const k = batch[i]?.[0]; if (k) { remember(cache, k, answer(batch[i][1], x)); failed.delete(k); } });
    ok = true;
  } catch (e) {
    if (gen !== generation) return;
    // A price that did not come waits a little and is asked again while the
    // page still shows it: the bar keeps its "…" and Create waits for it.
    const now = Date.now(), refused = !passing(e);
    for (const [k] of batch) { const n = (failed.get(k)?.n || 0) + 1; failed.set(k, { n, at: now + backoff(n), refused }); }
  } finally {
    if (gen === generation) for (const [k] of batch) inflight.delete(k);
  }
  // One pass over the page, not one search per run: a batch can hold 200.
  const fresh = new Set(batch.map(([k]) => k));
  for (const el of document.querySelectorAll("[data-q]")) {
    if (!fresh.has(el.dataset.q)) continue;
    paint(el, recall(cache, el.dataset.q));
    if (!ok && el._it) need(el._it);
  }
  for (const fn of listeners) fn();
}

/* How a price reads: the server's label in the person's currency, with its kind. */
export function priceText(e) {
  if (!e || e.kind === "unknown") return t("price.unknown");
  const l = e.label || usd(e.usd), p = e.per_s ? t("price.per_s", { p: l }) : e.per_min ? t("price.per_min", { p: l }) : l;
  return e.kind === "about" ? t("price.about", { p }) : e.kind === "up_to" ? t("price.up_to", { p }) : e.kind === "from" ? t("price.from", { p }) : p;
}
// A video as long as the clip or the sound it is made from is priced, before one is attached, per
// second of it: the run is asked for with a sample of it.per seconds (state.js, perFile), and
// its answer divided by them here, never rounded down. Ten seconds, not one, so a charge per run
// (Topaz's) does not read as the price of every second.
function perSecond(x, n) {
  const e = x?.estimate;
  if (!e || e.kind === "unknown") return x;
  const f = { ...e, usd: e.usd / n, max_usd: e.max_usd / n, amount: e.amount / n, max_amount: e.max_amount / n, per_s: true };
  for (const k of ["discount", "list_usd", "list_amount", "list_label"]) delete f[k];
  const up = e.kind === "up_to", mine = e.amount != null && e.label && /\d/.test(e.label);
  f.label = mine ? e.label.replace(NUM, () => local(up ? f.max_amount : f.amount)) : usd(up ? f.max_usd : f.usd);
  if (!mine) f.currency = "USD";
  return { ...x, estimate: f };
}
// A sound is priced by the minute the same way (it.min, how many the run was asked for): a tool of a recording
// before it has one, and a model that picks the length, whose "up to" over its longest is its rate.
function perMinute(x, n) {
  const r = perSecond(x, n);
  if (r === x || !r) return r;
  const { per_s, ...e } = r.estimate, up = e.kind === "up_to";
  return { ...r, estimate: { ...e, ...(up ? { kind: "exact", usd: e.max_usd, amount: e.max_amount } : {}), per_min: true } };
}
const answer = (it, x) => (it.per ? perSecond(x, it.per) : it.min ? perMinute(x, it.min) : x);
// Dollars, never rounded down (as fx.Format, which browser_money_test.go holds this to): the hint
// when the person's currency is another. Nothing, a negative, NaN and infinity are all "0".
function num(a) {
  if (!(a > 0) || !Number.isFinite(a)) return "0";
  let d = 2;
  if (a < 1) d = Math.min(4, Math.max(2, 1 - Math.floor(Math.log10(a))));
  const p = 10 ** d;
  let s = (Math.ceil(a * p - 1e-9) / p).toFixed(d);
  if (d > 2) { s = s.replace(/0+$/, ""); const i = s.indexOf("."); while (s.length - i - 1 < 2) s += "0"; }
  return s;
}
// "$1,234.57": dollars as fx.Format writes them in English, the thousands grouped.
export const usd = (u) => "$" + num(u).replace(/^\d+/, (i) => i.replace(/\B(?=(\d{3})+$)/g, ","));
// A label's number, with the marks and spaces a language writes in one ("1 234,50").
const NUM = /\d(?:[\d.,\u00a0\u202f]*\d)?/;
// An amount in the page's language as fx.Format writes it: never rounded down, the thousands grouped.
function local(a) {
  const s = num(a), d = (s.split(".")[1] || "").length;
  return fmtNum(+s, { minimumFractionDigits: d, maximumFractionDigits: d, numberingSystem: "latn" });
}
// The price of several runs at once: the sum of each, read the loosest way any
// of them reads (from, then up to, then about). One price that is not known
// makes the sum unknown. The label is the first one's, with the sum in it.
const RANK = { exact: 0, about: 1, up_to: 2, from: 3 };
export function sumOf(es) {
  if (es.length === 1) return es[0];
  if (!es.length || es.some((e) => !e || e.kind === "unknown")) return { kind: "unknown" };
  const kind = es.reduce((k, e) => (RANK[e.kind] > RANK[k] ? e.kind : k), "exact");
  const add = (f) => es.reduce((a, e) => a + (f(e) || 0), 0), top = (e) => (e.kind === "up_to" ? e.max_usd ?? e.usd : e.usd);
  const out = { kind, usd: add((e) => e.usd), max_usd: add(top), currency: es[0].currency };
  const cur = es.every((e) => e.currency === out.currency && e.amount != null);
  if (cur) { out.amount = add((e) => e.amount); out.max_amount = add((e) => (e.kind === "up_to" ? e.max_amount ?? e.amount : e.amount)); }
  if (kind === "up_to") out.usd = out.max_usd;
  const shown = kind === "up_to" ? out.max_amount : out.amount, lab = es.find((e) => e.label)?.label;
  out.label = cur && lab && /\d/.test(lab) ? lab.replace(NUM, () => local(shown)) : usd(out.usd);
  if (!cur) out.currency = "USD";
  return out;
}
const hint = (e) => {
  const d = e && e.currency && e.currency !== "USD" && e.kind !== "unknown" ? usd(e.kind === "up_to" ? e.max_usd : e.usd) : null;
  return d && e.per_s ? t("price.per_s", { p: d }) : d && e.per_min ? t("price.per_min", { p: d }) : d;
};

// A price element for one run: filled now if known, else when the answer comes.
export function priceEl(it, o = {}) {
  const k = keyOf(it), el = h("span", { class: "usd q" + (o.cls ? " " + o.cls : ""), "data-q": k });
  need(it);
  paint(el, recall(cache, k), o);
  el._o = o; el._it = it;
  return el;
}
function paint(el, got, o = el._o || {}) {
  if (!got) { el.textContent = o.wait ?? "…"; el.classList.add("wait"); return; }
  el.classList.remove("wait");
  const e = got.estimate;
  el.textContent = o.text ? o.text(got) : priceText(e);
  const tip = hint(e);
  if (tip) el.title = tip; else el.removeAttribute("title");
}
export const busy = () => inflight.size > 0 || waiting.size > 0;

/* The price of a press of several frames: the server sums its frames
   ("batch": true) and says which of them go as one job. */
const totals = new Map(); // key -> {total, jobs}
const askedT = new Set();
const failedT = new Map(); // key -> {n, at}, as failed
const totalKey = (items) => items.map(keyOf).join("\n");
export const knownTotal = (items) => recall(totals, totalKey(items));
export function needTotal(items) {
  const k = totalKey(items), got = recall(totals, k);
  if (got || askedT.has(k) || !items.length) return got || null;
  // One that did not come is asked again when the page looks for it after its wait.
  if ((failedT.get(k)?.at || 0) > Date.now()) return null;
  const gen = generation;
  askedT.add(k);
  api("/api/quote", { method: "POST", headers: inWords(), body: { items: items.map(asked), batch: true } }).then((r) => {
    if (generation !== gen) return;
    // A sum with a run priced per second (perSecond) is no sum of what the press costs.
    remember(totals, k, { total: items.some((it) => it.per || it.min) ? null : r.total || null, jobs: r.jobs || [] });
    failedT.delete(k);
    (r.items || []).forEach((x, i) => { if (items[i]) remember(cache, keyOf(items[i]), answer(items[i], x)); });
    for (const fn of listeners) fn();
  }, () => {
    if (generation !== gen) return;
    const n = (failedT.get(k)?.n || 0) + 1, ms = backoff(n);
    failedT.set(k, { n, at: Date.now() + ms });
    setTimeout(() => { if (generation === gen) for (const fn of listeners) fn(); }, ms);
  }).finally(() => { if (gen === generation) askedT.delete(k); });
  return null;
}

// The lowest of several runs (a family's variants, a model's offers), as "from" when they differ.
// "From" is the least any of them costs. That of an "up to" is its usd, while its label is the
// most it can cost, so the label is written again from its least.
export function lowest(items) {
  const got = items.map((it) => recall(cache, keyOf(it)));
  if (got.some((g) => !g)) return null;
  const es = got.map((g) => g.estimate).filter((e) => e && e.kind !== "unknown");
  if (!es.length) return { kind: "unknown" };
  const lo = es.reduce((a, b) => (a.usd <= b.usd ? a : b));
  if (!es.some((e) => Math.abs(e.usd - lo.usd) > 1e-9)) return lo;
  if (lo.kind !== "up_to") return { ...lo, kind: "from" };
  const mine = lo.amount != null && lo.label && /\d/.test(lo.label);
  return { ...lo, kind: "from", max_usd: lo.usd, max_amount: lo.amount, label: mine ? lo.label.replace(NUM, () => local(lo.amount)) : usd(lo.usd), currency: mine ? lo.currency : "USD" };
}
export function minEl(items, o = {}) {
  const el = h("span", { class: "usd q" + (o.cls ? " " + o.cls : "") });
  el._items = items; el._o = o;
  paintMin(el);
  el.dataset.min = "";
  return el;
}
function paintMin(el) {
  const e = lowest(el._items), o = el._o;
  if (!e) { el.textContent = o.wait ?? "…"; el.classList.add("wait"); el._items.forEach(need); return; }
  el.classList.remove("wait");
  el.textContent = o.text ? o.text(e, el) : priceText(e);
  const tip = hint(e);
  if (tip) el.title = tip; else el.removeAttribute("title");
}
// A search can discard hundreds of rows between two quotes. Only the DOM
// owns the price nodes, including when every answer is already cached.
listeners.add(() => {
  for (const el of document.querySelectorAll("[data-min].wait")) if (el._items) paintMin(el);
});
