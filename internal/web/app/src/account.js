// The Asterfield account, where framy signs people in when it is configured (docs/design.md, Accounts).
// The page carries its address; without one the site signs in with Telegram Login and nothing here shows.
import { h, ic } from "./dom.js";
import { t } from "./i18n.js";
import { S } from "./state.js";
import { ask, toast } from "./ui.js";

const ACCOUNT = document.querySelector('meta[name="framy-account"]')?.content || "";
// The Mini App signs in with Telegram either way.
export const account = () => (S.mini ? "" : ACCOUNT);
export const signinMark = () => ic(account() ? "user" : "send");
export const signinText = () => t(account() ? "auth.signin_short" : "auth.signin");

// framy's answer to a sign-out says what is left to do about the account, when the session came of it
// (auth.SignedOut): the way through the account, which signs out there and comes back to framy, or that it did not
// answer and is open in this browser still, for whoever sits down next. The page that comes back says the rest.
export const outQuestion = () => (account() ? t("auth.signout_account") : undefined);
const OUT = "framy.out";
export async function leaveAccount(r) {
  if (r?.account) {
    try { sessionStorage.setItem(OUT, "1"); } catch {}
    location.assign(r.account);
  } else if (r?.account_open) {
    await ask({ title: t("auth.account_open_title"), text: t("auth.account_open_text", { site: new URL(account()).host }), yes: t("prefs.got_it"), one: true });
  } else toast(t("auth.signed_out"));
}
export function backFromAccount() {
  try { if (sessionStorage.getItem(OUT)) { sessionStorage.removeItem(OUT); if (!S.signed) toast(t("auth.signed_out")); } } catch {}
}

// Telegram Login asks a person to let the bot write to them, the account does not. Until they start the
// bot, what they make does not come to the chat: the page says no such thing, and links to the bot.
export const botClosed = () => !S.mini && !!S.me?.open_bot && S.me.deliver_to_telegram !== false;
export const botLink = (label) => h("a", { href: S.me.open_bot, target: "_blank", rel: "noopener" }, ic("send"), h("span", { class: "t" }, t(label)));
// The same for a run of the site: pressing Start there brings the results of the last hour. A picture is ready
// before anyone leaves for the bot, so only a video offers it while it is being made (stage.js).
const HOUR = 3600e3;
export const toTelegram = (j) => (botClosed() && j?.surface === "site" && j.kind !== "speech" && (!j.finished_at || Date.now() - Date.parse(j.finished_at) < HOUR)
  ? botLink("act.to_telegram") : null);
