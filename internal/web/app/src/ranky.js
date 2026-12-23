// What ranky, Asterfield's board of AI benchmarks, says of a model: its best
// place or two there, which the catalog brings (docs/design.md, Model
// picker). It is ranky's word and not framy's, so ranky's name stands before
// it and leads to the model's page there, and a model ranky says nothing of
// has no such line.
import { h } from "./dom.js";
import { t, has, fmtNum, ordinal } from "./i18n.js";
import { outLink } from "./ui.js";

// "2nd of 24 in Photo editing". A field framy has no words for goes by its English name.
function placeText(p) {
  const key = "ranky.place_" + ordinal(p.place), name = "ranky.field_" + p.field;
  return t(has(key) ? key : "ranky.place_other", { n: fmtNum(p.place), of: fmtNum(p.of), field: has(name) ? t(name) : p.name });
}

// The line as a fact of the model's card, its name and what it says; null without a place.
export function rankyFact(m) {
  const r = m.ranky;
  if (!r?.url || !r.places?.length) return null;
  return [outLink(r.url, "ranky", { class: "link-t", rel: "noopener", title: t("ranky.what") }), r.places.map((p) => h("span", {}, placeText(p)))];
}
