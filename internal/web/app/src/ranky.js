// What ranky, Asterfield's board of AI benchmarks, says of a model: where it
// stands there, a place for each field, which the catalog brings (docs/design.md,
// Model picker). It is ranky's word and not framy's, so ranky's name stands
// beside it as a link, and a model ranky says nothing of has no place.
import { h } from "./dom.js";
import { t, has, fmtNum, ordinal, byName } from "./i18n.js";
import { outLink, withLinks } from "./ui.js";

// The word for a place, by the language's ordinals: "ranky.place_one" for the 1st.
const nth = (key, n) => { const k = `ranky.${key}_${ordinal(n)}`; return has(k) ? k : `ranky.${key}_other`; };
// A field framy has no words for goes by its English name.
const fieldName = (id, name) => (has("ranky.field_" + id) ? t("ranky.field_" + id) : name);
// "2nd of 24 in Photo editing".
export const placeText = (p) => t(nth("place", p.place), { n: fmtNum(p.place), of: fmtNum(p.of), field: fieldName(p.field, p.name) });
// "2nd" on a row and "of 24" over the column, where the field is said above.
export const placeShort = (p) => t(nth("nth", p.place), { n: fmtNum(p.place) });
export const placeOf = (p) => t("ranky.of", { n: fmtNum(p.of) });

const ranky = (url) => outLink(url, "ranky", { class: "link-t", rel: "noopener", title: t("ranky.what") });

// The line as a fact of the model's card, its name and its best place or two; null without a place.
export function rankyFact(m) {
  const r = m.ranky;
  if (!r?.url || !r.places?.length) return null;
  return [ranky(r.url), r.places.slice(0, 2).map((p) => h("span", {}, placeText(p)))];
}

/* The picker's order by strength (owner, 23 December 2026). */
// Which field speaks for a kind, and which for a draft with a file to work on, since the person asks who is best at
// what they are about to do: a video made from a clip goes by the editing of videos, a video with a photo by the
// making of videos from photos, a picture with a photo by the editing of photos.
const FIELD = { image: "image", video: "video", speech: "voice" };
const FROM_PHOTO = { image: "edit", video: "i2v" };
const FROM_CLIP = { video: "vedit" };
// The fields a list of models may go by, the closest to the draft first and the kind's own last.
export const fieldsOf = (kind, { photo, clip } = {}) => [clip && FROM_CLIP[kind], photo && FROM_PHOTO[kind], FIELD[kind]].filter(Boolean);
// Fewer ranked rows than this are no order.
export const ENOUGH = 3;
export const placeIn = (m, field) => m.ranky?.places?.find((p) => p.field === field) || null;

// Rows {name, p, usd} by their places. Equal places keep one number: between them the cheaper goes first once the
// price of each is known, and until then they go by name, since a row does not move when its price comes.
export function byPlace(rows) {
  const priced = (n) => rows.every((r) => r.p.place !== n || Number.isFinite(r.usd));
  return [...rows].sort((a, b) => a.p.place - b.p.place || (priced(a.p.place) ? a.usd - b.usd : 0) || byName(a.name, b.name));
}

// "Best in Photo editing, by ranky", with the link to the list the places are of.
export const bestTitle = (p, m) => withLinks("ranky.best", { field: fieldName(p.field, p.name) }, { ranky: ranky(p.url || m.ranky.url) });
export const noPlace = (id) => t("ranky.none", { field: fieldName(id, id) });
