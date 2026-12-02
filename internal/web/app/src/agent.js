// Give to your agent: a button in the header and the small panel behind it with the prompt a person
// pastes into a coding agent. The words are the page's language; the commands in it are literal.
import { h, ic, $ } from "./dom.js";
import { t, plain } from "./i18n.js";
import { S } from "./state.js";
import { openSheet, toast } from "./ui.js";

// The site's own address, the one SITE_URL names: the page carries it (index.html). A server that has
// none leaves it to the address the page was opened at.
const site = () => (document.querySelector('meta[name="framy-site"]')?.content || location.origin).replace(/\/+$/, "");
const prompt = () => plain("agent.prompt", { site: site() });

// A command stands between backticks and reads left to right, in a line of Arabic as in any other.
const words = (text) => text.split("`").map((part, i) => (i % 2 ? h("code", { dir: "ltr" }, "`" + part + "`") : part));

// In the header. Its word shows on a wide screen only (app.css); elsewhere the icon is the whole button.
export function agentButton() {
  const label = t("agent.button");
  return h("button", { type: "button", class: "agentbtn", id: "agentBtn", "data-t": label, "aria-label": label, title: label, "aria-haspopup": "dialog", onclick: () => openAgent() }, ic("agent"));
}

// Copy. A frame that is not granted the clipboard (Telegram Web runs the Mini App in one) or a WebView that
// refuses it rejects the write: the words are selected and copied from the selection, as an old page would;
// only when that fails too the person is told to copy them, with the words already selected.
async function copy() {
  try { await navigator.clipboard.writeText(prompt()); toast(t("act.copied")); return; } catch {}
  getSelection().selectAllChildren($("#aprompt"));
  let ok = false;
  try { ok = document.execCommand("copy"); } catch {}
  toast(t(ok ? "act.copied" : "act.copy_failed"));
}

export function mountAgent() {
  const more = new URL("/agents", location.href).href;
  return h("section", { class: "sheet small", id: "agent", hidden: true, "aria-labelledby": "agentT", role: "dialog", "aria-modal": "true" },
    h("header", { role: "none" }, h("h3", { id: "agentT" }, t("agent.button")), h("button", { type: "button", class: "x", "data-close": "" }, t("pick.done"))),
    h("div", { class: "body", id: "agentBody" },
      h("p", { class: "aprompt", id: "aprompt" }, words(prompt())),
      h("button", { type: "button", class: "acopy", onclick: copy }, ic("copy"), t("act.copy")),
      // A new tab on the site, the browser in the Mini App.
      h("a", { class: "link", href: more, target: "_blank", rel: "noopener", onclick: (e) => { if (S.tg?.openLink) { e.preventDefault(); S.tg.openLink(more); } } },
        t("agent.more"), ic("out"))));
}

// back: the sheet this one was opened from (the settings), which opens again when it closes.
export function openAgent(back) { openSheet("#agent", { focus: ".acopy", back: typeof back === "function" ? back : null }); }
