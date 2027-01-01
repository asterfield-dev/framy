// The first script of the page, inline: it starts everything the composer
// waits for at once, while the skeleton paints and app.js downloads. The
// catalog, the person, the lines of their language and the stylesheet come in
// parallel; app.js picks the promises up from window.framy.
// TEXTS (language -> URL of its lines) is filled in by the build.
(() => {
  const langs = TEXTS;
  // In the Mini App Telegram hands the signed launch data in the fragment. It
  // is believed only inside Telegram: a link carrying someone else's launch
  // data, opened in a browser, would sign that browser into their account,
  // and a key pasted there would be saved to it. A native client gives the
  // page its bridge before any script runs (TelegramWebviewProxy, or
  // external.notify on old Windows ones); Telegram Web shows it in a frame,
  // and the CSP (frame-ancestors) lets nobody else frame the site. localhost
  // is a developer's own machine, where the fragment alone emulates it.
  const inside = !!window.TelegramWebviewProxy || !!(window.external && "notify" in window.external) || window.parent !== window;
  const inTelegram = inside || location.hostname === "localhost";
  // framy answers under the address it had before for a while (docs/releases.md,
  // Moving to asterfield.dev), and a browser goes on from there to the site's
  // own. A Mini App stays: Telegram takes its methods only from the origin the
  // Mini App was opened at, so one that moved would have no buttons.
  const site = document.querySelector('meta[name="framy-site"]').content;
  const moves = site && site !== location.origin && !inTelegram;
  if (moves) location.replace(site + location.href.slice(location.origin.length));
  const frag = new URLSearchParams(location.hash.slice(1));
  let initData = inTelegram ? frag.get("tgWebAppData") || "" : "";
  try {
    if (initData) sessionStorage.setItem("framy.init", initData);
    else if (inTelegram) initData = sessionStorage.getItem("framy.init") || "";
  } catch {}
  const mini = !!initData;
  let tgUser = null;
  try { tgUser = JSON.parse(new URLSearchParams(initData).get("user") || "null"); } catch {}

  // The language: the account's, as framy said it the last time someone was
  // signed in here, or the one a visitor picked before signing in, else
  // Telegram's, else the browser's. A guess is never kept, so it follows a
  // browser or a Telegram set to another language.
  // (framy.lang, which kept the guesses too, is no longer read.)
  const pick = (code) => { code = String(code || "").toLowerCase().split(/[-_]/)[0]; return langs[code] ? code : ""; };
  let saved = "";
  try { saved = localStorage.getItem("framy.language") || ""; } catch {}
  const lang = pick(saved) || (tgUser && pick(tgUser.language_code)) || (navigator.languages || [navigator.language]).map(pick).find(Boolean) || "en";
  document.documentElement.lang = lang;
  if (lang === "ar") document.documentElement.dir = "rtl";

  const json = (r) => (r.ok ? r.json() : Promise.reject(r));
  const texts = fetch(langs[lang]).then(json);
  const catalog = fetch("/api/catalog").then(json);

  // The site signs in with a cookie; the Mini App trades its launch data for a
  // short bearer token first.
  const auth = mini
    ? fetch("/auth/miniapp", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ init_data: initData }) })
        .then((r) => (r.ok ? r.json() : r.json().then((e) => Promise.reject({ status: r.status, error: e.error }), () => Promise.reject({ status: r.status }))))
    : Promise.resolve(null);
  const asked = auth.then((a) => fetch("/api/me", { headers: a ? { Authorization: "Bearer " + a.token } : {} }))
    .then((r) => (r.status === 401 ? null : json(r)));
  // Whoever is signed in to another site of Asterfield is signed in here by
  // itself (docs/design.md, Accounts, Signing in by itself). The account
  // leaves a mark in the browser for its sites: that somebody is in, not who.
  // With it, and nobody in here, the page goes round through the account
  // before it shows anything. Everybody else waits for nothing more.
  const marked = !moves && !inside && !mini && document.querySelector('meta[name="framy-account"]').content && /(^|; )asterfield=1(;|$)/.test(document.cookie);
  const me = marked ? asked.then(byItself) : asked;
  // app.js waits for the answer and takes the kept composer (draft.js) only
  // after it, so the one that goes round leaves it for the one that comes
  // back. The address keeps its query in return_to, and a browser carries the
  // fragment through redirects that have none. The server holds return_to to
  // the same length and signs: an address it would not take stays.
  function byItself(person) {
    const WENT = "framy.silent", here = location.pathname + location.search;
    try {
      // In again: should they sign out and in elsewhere within the hour, this may go again.
      if (person) { localStorage.removeItem(WENT); return person; }
      // A press that has just ended has its word to say, and letting a terminal in begins with one.
      if (/[?&]sign_in=/.test(here) || location.pathname === "/link" || !/^[!-[\]-~]{1,512}$/.test(here)) return null;
      if (Math.abs(Date.now() - localStorage.getItem(WENT)) < 3600e3) return null;
    } catch { return null; }
    return new Promise((done) => {
      const go = () => {
        // Once an hour, and never where that cannot be remembered: so it cannot go round and round.
        try { localStorage.setItem(WENT, Date.now()); if (!localStorage.getItem(WENT)) return done(null); } catch { return done(null); }
        location.replace("/auth/login?silent=1&return_to=" + encodeURIComponent(here) + location.hash);
        // An account that takes the browser and says nothing: framy opens without it. A load, since
        // the scripts of a page that is being left may not run any more.
        setTimeout(() => location.reload(), 8000);
      };
      // A page Chrome draws ahead of a visit that may never come.
      if (document.prerendering) document.addEventListener("prerenderingchange", go, { once: true }); else go();
    });
  }

  // The stylesheet downloads without blocking the skeleton and applies once it is here.
  const css = new Promise((done) => {
    const l = document.getElementById("css");
    const on = () => { l.media = "all"; done(); };
    if (l.sheet) on(); else { l.addEventListener("load", on); l.addEventListener("error", on); }
  });

  // Telegram's own script only where it is needed: inside Telegram.
  const tg = mini ? new Promise((done) => {
    const s = document.createElement("script");
    s.src = "https://telegram.org/js/telegram-web-app.js";
    s.onload = s.onerror = () => done(window.Telegram && window.Telegram.WebApp);
    document.head.append(s);
  }) : Promise.resolve(null);

  for (const p of [texts, catalog, auth, me]) p.catch(() => {});
  window.framy = { lang, langs, mini, initData, texts, catalog, auth, me, css, tg };
})();
