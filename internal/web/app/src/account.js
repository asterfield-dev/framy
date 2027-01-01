// The Asterfield account, where framy signs people in when it is configured (docs/design.md, Accounts).
// The page carries its address; without one the site signs in with Telegram Login and nothing here shows.
import { h, ic } from "./dom.js";
import { t } from "./i18n.js";
import { S } from "./state.js";

const ACCOUNT = document.querySelector('meta[name="framy-account"]')?.content || "";
// The Mini App signs in with Telegram either way.
export const account = () => (S.mini ? "" : ACCOUNT);
export const signinMark = () => ic(account() ? "user" : "send");
export const signinText = () => t(account() ? "auth.signin_short" : "auth.signin");

// Telegram Login asks a person to let the bot write to them, the account does not. Until they start the
// bot, what they make does not come to the chat: the page says no such thing, and links to the bot.
export const botClosed = () => !S.mini && !!S.me?.open_bot && S.me.deliver_to_telegram !== false;
export const botLink = (label) => h("a", { href: S.me.open_bot, target: "_blank", rel: "noopener" }, ic("send"), h("span", { class: "t" }, t(label)));
// The same for a run of the site: pressing Start there brings the results of the last hour. A picture is ready
// before anyone leaves for the bot, so only a video offers it while it is being made (stage.js).
const HOUR = 3600e3;
export const toTelegram = (j) => (botClosed() && j?.surface === "site" && j.kind !== "speech" && (!j.finished_at || Date.now() - Date.parse(j.finished_at) < HOUR)
  ? botLink("act.to_telegram") : null);
