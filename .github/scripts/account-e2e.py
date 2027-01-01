#!/usr/bin/env python3
# SPDX-License-Identifier: Apache-2.0
# Walks framy and the Asterfield account together, as people do: the real
# framy and the real `account dev` with its made-up people, on ports of this
# machine, over HTTP as a browser and the framy CLI speak it (docs/design.md,
# Accounts). Who is in after what: signing in, by a press and by itself,
# another main Telegram, one browser signed out in the account, a way to sign in taken off, out
# everywhere, framy's own Sign out, made-up codes from many networks, an
# account joined, disconnected or deleted, an account that is down, and
# ASTERFIELD_ISSUER taken away and put back while events wait.
#
#   .github/scripts/account-e2e.py <framy> <account> [<word of a walk>...]
#
# Both are binaries built here: `go build -o <dir>/framy ./cmd/framy`, and the
# same of ./cmd/account in a clone of asterfield-dev/account. With words, only
# the walks whose name has one of them.
#
# Needs FRAMY_TEST_DATABASE_URL, a PostgreSQL 17 where it makes a database of
# its own, psql, and the PostgreSQL that `account dev` starts for itself. Needs
# no Docker, no secret and no network; ports are free ones, and the database,
# the processes and the files are gone on any exit. Takes about four minutes:
# the account repeats an event after one. CI does not run it, as it cannot
# read the account's repository: run it before a release that changes
# internal/auth, and when the account changes what it says to services. Run
# from the repository's root. The exit is 1 when a check failed, with the
# number of them.
import base64
import hashlib
import http.client
import json
import os
import re
import secrets
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import threading
import time
import urllib.parse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

# The people of `account dev`: their places in its lists, and their Telegrams.
MIRA, STUDIO, JONAS = 9_100_000_000_001, 9_100_000_000_002, 9_100_000_000_003
AS_MIRA, AS_STUDIO, AS_JONAS = 0, 1, 2
GOOGLE_OF_MIRA, GOOGLE_OF_JONAS = 0, 1

TOKEN = "777000111:AAE2E-not-a-real-token-0123456789abcdef"
SESSION = "__Host-framy_session"


def free_ports(count):
    """Free ports in a row: `account dev` takes the two after its own. Below
    those a system gives out by itself, so that nothing else gets them before
    they are used."""
    for _ in range(100):
        first = 20000 + secrets.randbelow(12000)
        held = []
        try:
            for port in range(first, first + count):
                held.append(socket.socket())
                held[-1].bind(("127.0.0.1", port))
            return first
        except OSError:
            continue
        finally:
            for s in held:
                s.close()
    sys.exit("no free ports")


PORTS = free_ports(5)
ACCOUNT = f"http://localhost:{PORTS}"
FRAMY = f"http://localhost:{PORTS + 3}"
METRICS_PORT = PORTS + 4


# Telegram and the storage.

closed_to_bot = set()  # whoever never opened a chat with the bot


class Quiet(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *args):
        pass

    def body(self):
        return self.rfile.read(int(self.headers.get("Content-Length") or 0))

    def give(self, status, kind, data):
        self.send_response(status)
        self.send_header("Content-Type", kind)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(data)


class Telegram(Quiet):
    """The Bot API, as far as framy's start and its question whether the bot
    may write to a person go (sendChatAction)."""

    def answer(self):
        raw = self.body()
        try:
            sent = json.loads(raw or b"{}")
        except ValueError:
            sent = dict(urllib.parse.parse_qsl(raw.decode("utf-8", "replace")))
        method = self.path.split("?", 1)[0].rstrip("/").rsplit("/", 1)[-1].lower()
        status, out = 200, {"ok": True, "result": True}
        if method == "getupdates":
            time.sleep(1)
            out["result"] = []
        elif method == "getwebhookinfo":
            out["result"] = {"url": ""}
        elif method == "getme":
            out["result"] = {"id": 777000111, "is_bot": True, "first_name": "framy", "username": "framy_e2e_bot",
                             "can_join_groups": True, "supports_inline_queries": True}
        elif method == "sendchataction" and int(sent.get("chat_id", 0)) in closed_to_bot:
            status, out = 403, {"ok": False, "error_code": 403,
                                "description": "Forbidden: bot can't initiate conversation with a user"}
        self.give(status, "application/json", json.dumps(out).encode())

    do_GET = do_POST = answer


class Storage(Quiet):
    """An R2 with nothing in it: without a storage framy has no CLI."""

    def answer(self):
        self.body()
        self.give(200, "application/xml",
                  b'<?xml version="1.0" encoding="UTF-8"?><ListBucketResult><Name>framy</Name>'
                  b"<KeyCount>0</KeyCount><IsTruncated>false</IsTruncated></ListBucketResult>")

    do_GET = do_HEAD = do_PUT = do_POST = do_DELETE = answer


class Server(ThreadingHTTPServer):
    def handle_error(self, request, address):
        pass  # framy hangs up on a long poll when it stops


def serve(handler):
    server = Server(("127.0.0.1", 0), handler)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    return "http://127.0.0.1:%d" % server.server_address[1]


# The browser.

class Browser:
    """Cookies and redirects. The ports of localhost share their cookies, as
    in a real browser, so those of framy and of the account lie in one jar."""

    def __init__(self, address=None):
        self.jar = {}
        self.address = address

    def send(self, method, url, body=None, headers=None, origin=None):
        # The limits for one address are not what is looked at here: framy
        # sees another address each time, and the account is asked again. It
        # sends a sign-in that is one too many back to framy.
        for _ in range(20):
            answer = self.once(method, url, body, headers, origin)
            if answer[0] != 429 and "error=temporarily_unavailable" not in answer[1].get("location", ""):
                break
            time.sleep(1.5)
        return answer

    def once(self, method, url, body, headers, origin):
        at = urllib.parse.urlsplit(url)
        site = f"{at.scheme}://{at.netloc}"
        h = {"User-Agent": "Mozilla/5.0 (Macintosh) Chrome/143.0", "Accept": "text/html",
             "Sec-Fetch-Site": "same-origin" if origin in (None, site) else "cross-site"}
        if origin:
            h["Origin"] = origin
        if site == FRAMY:
            h["CF-Connecting-IP"] = self.address or "198.51.100.%d" % secrets.randbelow(250)
        if self.jar:
            h["Cookie"] = "; ".join(f"{k}={v}" for k, v in self.jar.items())
        if body is not None:
            h["Content-Type"], body = "application/json", json.dumps(body)
        h.update(headers or {})
        c = http.client.HTTPConnection(at.hostname, at.port, timeout=30)
        try:
            c.request(method, at.path + ("?" + at.query if at.query else ""), body, h)
            r = c.getresponse()
            data = r.read().decode("utf-8", "replace")
        finally:
            c.close()
        for k, v in r.getheaders():
            if k.lower() == "set-cookie":
                name, value = v.split(";")[0].split("=", 1)
                if "max-age=0" in v.lower() or value == "":
                    self.jar.pop(name, None)
                else:
                    self.jar[name] = value
        return r.status, {k.lower(): v for k, v in r.getheaders()}, data

    def go(self, url, stop=None):
        """Opens an address and follows it to a page: (address, page)."""
        for _ in range(20):
            status, headers, page = self.send("GET", url)
            if status not in (301, 302, 303, 307):
                return url, page
            url = urllib.parse.urljoin(url, headers["location"])
            if stop and stop(url):
                return url, page
        raise RuntimeError("a loop at " + url.split("?")[0])

    def api(self, method, path, body=None, site=None):
        site = site or ACCOUNT
        if body is None and method in ("POST", "DELETE"):
            body = {}
        status, _, data = self.send(method, site + path, body, origin=site)
        return status, json.loads(data) if data[:1] in ("{", "[") else data

    # In framy.

    def me(self):
        """Whom framy takes this browser for, or the status."""
        status, me = self.api("GET", "/api/me", site=FRAMY)
        return me["user_id"] if status == 200 else status

    def begin(self, to="/"):
        """Presses Sign in and stops at the account's page: (address, id of the
        request), the id None when the account asked nothing."""
        url, _ = self.go(FRAMY + "/auth/login?" + urllib.parse.urlencode({"return_to": to}))
        if url.startswith(FRAMY):
            return url, None
        return url, urllib.parse.parse_qs(urllib.parse.urlsplit(url).query)["request"][0]

    def sign_in(self, who=None, provider="telegram", to="/", stay=False):
        """Signs in to framy and says where the browser lands there, or what
        the account answered. who picks a person when the account asks for one;
        with stay, the way back to framy is given and not gone."""
        url, request = self.begin(to)
        if request is None:
            return url[len(FRAMY):]
        if "/sign-in" in url:
            url = self.account(provider, who, to="/connect?request=" + request)
        if url.startswith(ACCOUNT):
            status, answer = self.api("POST", "/api/request/" + request)
            if status != 200:
                return status, answer
            url = answer["to"]
        if stay:
            return url
        return self.land(url)

    def land(self, url):
        url, _ = self.go(url)
        assert url.startswith(FRAMY), url.split("?")[0]
        return url[len(FRAMY):]

    def by_itself(self, to="/"):
        """What the page does by itself when the account has somebody in this
        browser and framy nobody: where the browser lands in framy. A page of
        the account on the way is a mistake."""
        return self.land(FRAMY + "/auth/login?" + urllib.parse.urlencode({"silent": "1", "return_to": to}))

    def sign_out(self):
        """framy's own Sign out: what it answers."""
        return self.api("POST", "/auth/logout", site=FRAMY)

    # In the account.

    def account(self, provider, who, to="/account", link=False):
        """Goes in at the account by a made-up provider, or connects one more."""
        ask = {"to": to, **({"link": "1"} if link else {})}
        url, page = self.go(f"{ACCOUNT}/auth/{provider}/start?" + urllib.parse.urlencode(ask))
        people = re.findall(r'href="([^"]*auth/pick[^"]*)"', page)
        assert people, "the provider names nobody at " + url.split("?")[0]
        url, _ = self.go(people[who].replace("&amp;", "&"), stop=lambda u: u.startswith(FRAMY + "/auth/"))
        return url

    def ways(self, provider):
        return [i for i in self.api("GET", "/api/me")[1].get("identities", []) if i["provider"] == provider]

    def in_account(self):
        return bool(self.api("GET", "/api/me")[1].get("account"))

    def make_main(self, other):
        """Makes the main Telegram the one that is (not) the studio's."""
        way = [i for i in self.ways("telegram") if ("studio" in json.dumps(i).lower()) == (other == STUDIO)][0]
        return self.api("POST", f"/api/identities/{way['id']}/main")[0]


def connect_cli(browser):
    """`framy login`, let in by the person in this browser: its token."""
    status, asked = Browser().api("POST", "/auth/device", {"client": "framy-cli/0.1.0", "label": "e2e"}, site=FRAMY)
    assert status == 200, (status, asked)
    status, answer = browser.api("POST", f"/api/device/{asked['user_code'].replace('-', '')}/approve", site=FRAMY)
    assert status == 204, (status, answer)
    status, got = Browser().api("POST", "/auth/device/token", {"device_code": asked["device_code"]}, site=FRAMY)
    assert status == 200, status
    return got["token"]


def cli(token):
    return Browser().send("GET", FRAMY + "/api/agent/v1/status", headers={"Authorization": "Bearer " + token})[0]


# The database.

class Database:
    def __init__(self, url):
        self.name = "framy_account_e2e_%d" % os.getpid()
        self.test_url = url
        self.url = url.replace("/framy_test?", f"/{self.name}?")
        if self.url == url:
            sys.exit("FRAMY_TEST_DATABASE_URL does not name the database framy_test")

    def psql(self, url, *args):
        r = subprocess.run(["psql", "-XAtq", "-v", "ON_ERROR_STOP=1", *args, url], capture_output=True, text=True)
        if r.returncode:
            raise RuntimeError(r.stderr)
        return r.stdout.strip()

    def make(self):
        self.psql(self.test_url, "-c", f"CREATE DATABASE {self.name}")
        self.psql(self.url, "-f", "deploy/core-init.sql")

    def drop(self):
        self.psql(self.test_url, "-c", f"DROP DATABASE IF EXISTS {self.name} WITH (FORCE)")

    def sql(self, statement):
        return self.psql(self.url, "-c", statement)

    def old_session(self, person):
        """A browser signed in before there was an account, by Telegram Login."""
        secret = base64.urlsafe_b64encode(secrets.token_bytes(32)).decode().rstrip("=")
        self.sql(f"SELECT core.touch('framy', {person})")
        self.sql("INSERT INTO framy.session (token_hash, user_id, kind, created_at, expires_at) VALUES "
                 f"('\\x{hashlib.sha256(secret.encode()).hexdigest()}', {person}, 'site', "
                 "now() - interval '2 days', now() + interval '28 days')")
        b = Browser()
        b.jar[SESSION] = secret
        return b


# The two services.

class Stand:
    def __init__(self, framy, account, db, folder):
        self.binaries = {"framy": framy, "account": account}
        self.db, self.folder = db, folder
        self.running = {}
        os.makedirs(f"{folder}/files/{TOKEN}")
        self.env = {"PATH": os.environ["PATH"], "HOME": folder, "TMPDIR": folder, "LC_ALL": "en_US.UTF-8",
                    "GOMAXPROCS": os.environ.get("GOMAXPROCS", "4")}
        self.framy_env = dict(
            self.env, DATABASE_URL=db.url, SITE_URL=FRAMY, HTTP_ADDR=FRAMY[len("http://"):].replace("localhost", "127.0.0.1"),
            METRICS_ADDR=f"127.0.0.1:{METRICS_PORT}", TRUSTED_PROXIES="127.0.0.0/8", TELEGRAM_BOT_TOKEN=TOKEN,
            TELEGRAM_API_BASE=serve(Telegram), BOT_API_FILES_DIR=f"{folder}/files",
            TELEGRAM_LOGIN_CLIENT_ID="777000111", TELEGRAM_LOGIN_CLIENT_SECRET="made-up-login-secret",
            R2_ENDPOINT=serve(Storage), R2_ACCESS_KEY_ID="made-up", R2_SECRET_ACCESS_KEY="made-up",
            CATALOG_SYNC_INTERVAL="off", FX_SYNC="off", RANKY_PLACES_URL="off", JOBS_STOP_GRACE="1s")

    def log(self, name):
        return f"{self.folder}/{name}.log"

    def start(self, name, command, env, ready):
        with open(self.log(name), "a") as log:
            p = subprocess.Popen(command, env=env, stdout=log, stderr=log)
        self.running[name] = p
        for _ in range(300):
            if p.poll() is not None:
                break
            try:
                if Browser().send("GET", ready)[0] < 500:
                    return
            except OSError:
                pass
            time.sleep(0.3)
        raise RuntimeError(f"{name} did not start")

    def start_account(self):
        self.start("account", [self.binaries["account"], "dev", "--listen", ACCOUNT[len("http://"):],
                               "--service", "framy=" + FRAMY], self.env, ACCOUNT + "/healthz")

    def start_framy(self, account=True):
        env = dict(self.framy_env)
        if account:
            env.update(ASTERFIELD_ISSUER=ACCOUNT, ASTERFIELD_CLIENT_ID="framy",
                       ASTERFIELD_CLIENT_SECRET="dev-secret-of-framy")
        self.start("framy", [self.binaries["framy"]], env, FRAMY + "/")

    def stop(self, name):
        p = self.running.pop(name, None)
        if p and p.poll() is None:
            p.send_signal(signal.SIGINT)
            try:
                p.wait(40)
            except subprocess.TimeoutExpired:
                p.kill()
                p.wait()


# The checks.

failed = 0


def check(what, got, want):
    global failed
    ok = want(got) if callable(want) else got == want
    failed += not ok
    print(("ok    " if ok else "FAIL  ") + what + ("" if ok else f": {got!r}" + ("" if callable(want) else f", not {want!r}")),
          flush=True)


def until(ask, want, seconds=10):
    """Asks until the answer is the wanted one: an event takes a moment."""
    end = time.time() + seconds
    while True:
        got = ask()
        if got == want or time.time() > end:
            return got
        time.sleep(0.2)


def out(ask, seconds=10):
    return until(ask, 401, seconds)


def next_second():
    """Tokens and events carry whole seconds, and what began in the second of a
    sign-out is out with it."""
    time.sleep(1.1)


HOME = ("/", "/?sign_in=other")  # other: the page says once that the Telegram is another one


def home(where):
    return where in HOME


def walk_sign_in(stand):
    page = Browser().send("GET", FRAMY + "/")[2]
    check("the page names the account", f'<meta name="framy-account" content="{ACCOUNT}">' in page, True)
    old = stand.db.old_session(MIRA)
    check("who was in before the account is in", old.me(), MIRA)
    closed_to_bot.add(MIRA)
    m = Browser()
    check("Mira signs in and is back where she was", m.sign_in(AS_MIRA, to="/library"), "/library")
    check("  as the person she was", m.me(), MIRA)
    chat = "https://t.me/framy_e2e_bot?start=dm"
    check("  framy finds that its bot may not write to her",
          until(lambda: m.api("GET", "/api/me", site=FRAMY)[1].get("open_bot"), chat), chat)
    closed_to_bot.discard(MIRA)
    check("the next browser has to pick nobody new", Browser().sign_in(AS_MIRA), "/")

    n = Browser()
    _, request = n.begin(to="/library")
    status, answer = n.api("DELETE", "/api/request/" + request)
    check("no on the account's page", (status, "error=access_denied" in answer["to"]), (200, True))
    check("  framy says that it was called off", n.land(answer["to"]), lambda v: "sign_in=cancelled" in v)
    check("  and nobody is in", n.me(), 401)
    check("  the same way back again opens nothing", (n.land(answer["to"]), n.me()),
          lambda v: "sign_in=" in v[0] and v[1] == 401)
    check("  the next try works", n.sign_in(AS_MIRA), "/")

    back = Browser()
    url = back.sign_in(AS_MIRA, stay=True)
    check("the way back with a code opens framy once", (back.land(url), back.me()), ("/", MIRA))
    back.jar.pop(SESSION)
    check("  and no second time", (back.land(url), back.me()), lambda v: "sign_in=" in v[0] and v[1] == 401)

    g = Browser()
    check("an account with no Telegram is let in by nobody", g.sign_in(GOOGLE_OF_JONAS, provider="google"),
          lambda v: v[0] == 409)
    check("  nobody is in", g.me(), 401)

    stand.db.sql(f"SELECT core.touch('framy', {STUDIO})")
    stand.db.sql("INSERT INTO framy.connection (id, user_id, provider, ciphertext, wrapped_dek, kek_version, last4, status) "
                 f"VALUES (gen_random_uuid(), {STUDIO}, 'openai', 'c', 'd', 1, 'WXYZ', 'valid')")


def walk_main_telegram(stand):
    old = stand.db.old_session(MIRA)
    m, b = Browser(), Browser()
    m.sign_in(AS_MIRA), b.sign_in(AS_MIRA)
    token, old_token = connect_cli(m), connect_cli(old)
    check("the CLI works", (cli(token), cli(old_token)), (200, 200))
    check("Mira connects her second Telegram", m.account("telegram", AS_STUDIO, link=True), ACCOUNT + "/account")
    next_second()
    check("  and stays in framy as she was", m.me(), MIRA)
    check("  makes it the main one", m.make_main(STUDIO), 204)
    check("  framy ends what was of the old number", (out(m.me), out(b.me), out(lambda: cli(token))), (401, 401, 401))
    check("  not what is from before the account", (old.me(), cli(old_token)), (MIRA, 200))
    next_second()
    check("  the next sign-in says so and keeps its way", m.sign_in(to="/link?c=KXWP-RTMB"),
          lambda v: v.startswith("/link?") and "sign_in=other" in v and "c=KXWP-RTMB" in v)
    check("  as the other Telegram", m.me(), STUDIO)
    check("  said once", m.sign_in(), "/")
    check("  back to the first one", (m.make_main(MIRA), out(m.me)), (204, 401))
    next_second()
    check("  said again", (m.sign_in(), m.me()), ("/?sign_in=other", MIRA))


def walk_one_browser(stand):
    m, b = Browser(), Browser()
    m.sign_in(AS_MIRA)
    b.sign_in(AS_MIRA)
    there = [s["id"] for s in b.api("GET", "/api/sessions")[1] if s["this"]]
    token, b_token = connect_cli(m), connect_cli(b)
    check("one browser signed out from the account's list", m.api("DELETE", "/api/sessions/" + there[0])[0], 204)
    check("  ends it in framy, with the CLI it let in", (out(b.me), out(lambda: cli(b_token))), (401, 401))
    check("  and no other", (m.me(), cli(token)), (MIRA, 200))
    b = Browser()
    b.sign_in(AS_MIRA)
    b_token = connect_cli(b)
    check("signed out in the account in the browser itself", b.api("POST", "/auth/logout")[0], 204)
    check("  ends it in framy", out(b.me), 401)
    check("  not the CLI it let in, nor another browser", (cli(b_token), m.me(), cli(token)), (200, MIRA, 200))


def walk_framys_sign_out(stand):
    m, b = Browser(), Browser()
    m.sign_in(AS_MIRA)
    b.sign_in(AS_MIRA)
    token, b_token = connect_cli(m), connect_cli(b)
    status, answer = m.sign_out()
    check("Sign out in framy names the way through the account", (status, answer),
          lambda v: v[0] == 200 and v[1].get("account", "").startswith(ACCOUNT + "/oauth/end_session?"))
    check("  out of framy at once", m.me(), 401)
    check("  the account is still open until the browser goes there", m.in_account(), True)
    check("  it comes back to framy", m.go(answer["account"])[0].rstrip("/"), FRAMY)
    check("  and is out of the account", m.in_account(), False)
    time.sleep(2)  # for the event
    check("  the CLI let in from there works on", cli(token), 200)
    check("  the other browser is in, in both", (b.me(), cli(b_token), b.in_account()), (MIRA, 200, True))
    check("  whoever is next at this computer is asked who it is", (m.sign_in(AS_JONAS), m.me()),
          lambda v: home(v[0]) and v[1] == JONAS)
    check("  out everywhere ends the CLI as well", b.api("POST", "/api/sessions/end")[0], 204)
    check("    whose browser is long gone", out(lambda: cli(token)), 401)


def walk_crowd(stand):
    """Strangers in 90 networks bring codes nobody gave them, each within its
    own limit, while people sign in."""
    stop, sent = threading.Event(), []

    def stranger(network):
        # An address may make ten of these requests at once and one more every
        # three seconds: a code in three seconds for half a minute. All of
        # them together are thirty a second.
        b = Browser(address=f"2001:db8:bbbb:{network:x}::1")
        stop.wait(3 * network / 90)
        while not stop.is_set():
            _, headers, _ = b.once("GET", FRAMY + "/auth/login", None, None, None)
            state = urllib.parse.parse_qs(urllib.parse.urlsplit(headers["location"]).query).get("state")
            if state:
                b.once("GET", FRAMY + "/auth/asterfield/callback?" + urllib.parse.urlencode(
                    {"code": secrets.token_urlsafe(32), "state": state[0], "iss": ACCOUNT}), None, None, None)
                sent.append(network)
            stop.wait(3)

    next_second()  # the walk before signed her out everywhere
    crowd = [threading.Thread(target=stranger, args=(n,), daemon=True) for n in range(90)]
    for t in crowd:
        t.start()
    landed, end = [], time.time() + 25
    while time.time() < end and len(landed) < 45:  # an account has 50 sessions at most
        b = Browser()
        landed.append((b.sign_in(AS_MIRA), b.me()))
        time.sleep(0.5)
    stop.set()
    for t in crowd:
        t.join()
    print(f"      {len(landed)} sign-ins among {len(sent)} made-up codes")
    check("made-up codes come in from 90 networks", len(sent), lambda n: n > 500)
    check("  and everybody else signs in", [v for v in landed if not home(v[0]) or v[1] != MIRA], [])


def walk_way_in(stand):
    """The thief: Mira's Google is somebody else's now, and she takes it off."""
    old = stand.db.old_session(MIRA)
    m, thief, late = Browser(), Browser(), Browser()
    m.sign_in(AS_MIRA)
    check("the thief comes in with her Google", (thief.sign_in(GOOGLE_OF_MIRA, provider="google"), thief.me()),
          lambda v: home(v[0]) and v[1] == MIRA)
    thief_token, token, old_token = connect_cli(thief), connect_cli(m), connect_cli(old)
    check("  and connects a CLI", cli(thief_token), 200)
    begun = late.sign_in(GOOGLE_OF_MIRA, provider="google", stay=True)
    google = m.ways("google")[0]
    check("Mira takes her Google off", m.api("DELETE", "/api/identities/" + google["id"])[0], 204)
    check("  the thief is out, the CLI too", (out(thief.me), out(lambda: cli(thief_token))), (401, 401))
    check("  and so is every session of hers", (out(m.me), out(old.me)), (401, 401))
    check("  and every CLI", (out(lambda: cli(token)), out(lambda: cli(old_token))), (401, 401))
    check("  a sign-in the thief had begun opens nothing", (late.land(begun), late.me()),
          lambda v: "sign_in=" in v[0] and v[1] == 401)
    check("  the thief has no way back to her", (thief.sign_in(GOOGLE_OF_MIRA, provider="google"), thief.me()),
          lambda v: v[0][0] == 409 and v[1] == 401)
    next_second()
    check("  Mira comes back with no question", (m.sign_in(), m.me()), ("/", MIRA))


def walk_everywhere(stand):
    old = stand.db.old_session(MIRA)
    m, b = Browser(), Browser()
    m.sign_in(AS_MIRA)
    b.sign_in(AS_MIRA)
    tokens = [connect_cli(x) for x in (m, b, old)]
    next_second()
    check("out everywhere in the account", m.api("POST", "/api/sessions/end")[0], 204)
    check("  ends every session in framy, those from before it too", [out(x.me) for x in (m, b, old)], [401] * 3)
    check("  and every CLI", [out(lambda t=t: cli(t)) for t in tokens], [401] * 3)
    next_second()
    check("  the browser that stayed in the account comes back with no question", (m.sign_in(), m.me()), ("/", MIRA))
    check("  the other one is asked who it is", "/sign-in" in b.begin()[0], True)


def walk_disconnect(stand):
    old = stand.db.old_session(MIRA)
    m = Browser()
    m.sign_in(AS_MIRA)
    token = connect_cli(m)
    check("framy disconnected in the account", m.api("DELETE", "/api/services/framy")[0], 204)
    check("  ends every session and CLI", (out(m.me), out(old.me), out(lambda: cli(token))), (401, 401, 401))
    next_second()
    check("  connected again, she is who she was", (m.sign_in(), m.me()), lambda v: home(v[0]) and v[1] == MIRA)


def walk_by_itself(stand):
    """In the account and not in framy: the page goes round by itself, and
    lands where it was whatever comes of it."""
    at = "/library?kind=image"
    m, b = Browser(), Browser()
    m.sign_in(AS_MIRA)
    check("with nobody in the account the page stays where it was", (b.by_itself(at), b.me()), (at, 401))
    b.account("telegram", AS_MIRA)
    check("signed in in the account alone: the browser has the mark", (b.jar.get("asterfield"), b.me()), ("1", 401))
    check("  and is in framy with no press", (b.by_itself(at), b.me()), (at, MIRA))
    check("  once more changes nothing", (b.by_itself(at), b.me()), (at, MIRA))
    b.sign_out()  # and the page is closed before it goes through the account
    check("Sign out in framy lasts, though the account is open", (b.by_itself(at), b.me(), b.in_account()), (at, 401, True))
    check("  a press lets them in", (b.sign_in(AS_MIRA), b.me()), lambda v: home(v[0]) and v[1] == MIRA)

    check("out everywhere in framy, from another browser", m.api("POST", "/auth/logout/all", site=FRAMY)[0], 200)
    check("  lasts in this one too, though the account is open",
          (out(b.me), b.by_itself(at), b.me(), b.in_account()), (401, at, 401, True))
    next_second()
    check("  a press lets them in", (b.sign_in(AS_MIRA), b.me()), lambda v: home(v[0]) and v[1] == MIRA)
    check("    and the other one", (m.sign_in(AS_MIRA), m.me()), lambda v: home(v[0]) and v[1] == MIRA)

    next_second()
    check("out everywhere in the account", m.api("POST", "/api/sessions/end")[0], 204)
    check("  the browser it ended stays out and loses the mark",
          (out(b.me), b.by_itself(at), b.me(), b.jar.get("asterfield")), (401, at, 401, None))
    check("  the one that stayed in the account is out of framy", out(m.me), 401)
    next_second()
    check("    and back by itself", (m.by_itself(at), m.me()), (at, MIRA))

    next_second()
    check("framy disconnected in the account", m.api("DELETE", "/api/services/framy")[0], 204)
    check("  lasts, though the account is open", (out(m.me), m.by_itself(at), m.me(), m.in_account()), (401, at, 401, True))
    next_second()
    check("  a press asks and lets them in", (m.sign_in(), m.me()), lambda v: home(v[0]) and v[1] == MIRA)


def walk_rollback(stand):
    """ASTERFIELD_ISSUER taken away for a while (docs/releases.md)."""
    old = stand.db.old_session(MIRA)
    m, b = Browser(), Browser()
    m.sign_in(AS_MIRA)
    b.sign_in(AS_MIRA)
    token = connect_cli(b)
    stand.stop("framy")
    stand.start_framy(account=False)
    check("without the variable everybody is still in", (m.me(), b.me(), old.me(), cli(token)), (MIRA, MIRA, MIRA, 200))
    page = Browser().send("GET", FRAMY + "/")[2]
    check("  the page names no account", '<meta name="framy-account" content="">' in page, True)
    check("  the addresses of the account are not there",
          (Browser().send("GET", FRAMY + "/auth/asterfield/callback")[0],
           Browser().send("POST", FRAMY + "/auth/asterfield/events", {})[0]),
          lambda v: v[0] == 404 and v[1] in (404, 405))
    check("out everywhere meanwhile", m.api("POST", "/api/sessions/end")[0], 204)
    time.sleep(3)
    check("  does not reach framy", (b.me(), old.me(), cli(token)), (MIRA, MIRA, 200))
    stand.stop("framy")
    stand.start_framy()
    check("the variable is back, and Mira signs in anew", (m.sign_in(), m.me()), ("/", MIRA))
    check("  the account repeats the event, and what began before it ends",
          (out(b.me, 100), out(old.me), out(lambda: cli(token))), (401, 401, 401))
    check("  what began after it goes on", m.me(), MIRA)


def walk_merge(stand):
    j, x = Browser(), Browser()
    j.sign_in(AS_JONAS)
    x.sign_in(AS_MIRA)
    token = connect_cli(j)
    check("Jonas and Mira, two accounts", (j.me(), x.me()), (JONAS, MIRA))
    url = x.account("telegram", AS_JONAS, link=True)
    ticket = urllib.parse.parse_qs(urllib.parse.urlsplit(url).query).get("merge", [""])[0]
    check("  the account knows that both were in framy", x.api("GET", "/api/merge/" + ticket)[1].get("both"), ["framy"])
    check("  joined into one", x.api("POST", "/api/merge/" + ticket)[0], 204)
    check("  every session of both is out", (out(j.me), out(x.me), out(lambda: cli(token))), (401, 401, 401))
    next_second()
    check("  who joined them comes back with no question, and hears once that there are two Telegrams",
          (x.sign_in(), x.me(), x.sign_in()), ("/?sign_in=other", MIRA, "/"))
    check("  his next sign-in is as the main Telegram", (j.sign_in(AS_JONAS), j.me()),
          lambda v: home(v[0]) and v[1] == MIRA)


def walk_deleted(stand):
    old = stand.db.old_session(MIRA)
    x = Browser()
    x.sign_in(AS_MIRA)
    token = connect_cli(x)
    check("the account deleted", x.api("DELETE", "/api/account")[0], 204)
    check("  what came of it is out", (out(x.me), out(lambda: cli(token))), (401, 401))
    check("  framy's own session from before it goes on", old.me(), MIRA)
    next_second()
    check("  she may come back to the same works", (x.sign_in(AS_MIRA), x.me()), lambda v: home(v[0]) and v[1] == MIRA)


def walk_down(stand):
    m, b, c = Browser(), Browser(), Browser()
    m.sign_in(AS_MIRA)
    b.sign_in(AS_MIRA)
    c.account("telegram", AS_MIRA)
    stand.stop("account")
    check("the account is down: whoever is in works on", (m.me(), b.me()), (MIRA, MIRA))
    began = time.time()
    check("  whoever is in the account alone finds framy open, with nobody in", (c.by_itself("/library"), c.me()), ("/library", 401))
    check("    within three seconds", time.time() - began < 3, True)
    check("  Sign out is out of framy and says that the account is open", m.sign_out(), (200, {"account_open": True}))
    check("  out", (m.me(), b.me()), (401, MIRA))
    time.sleep(31)  # framy asks an account it has just spoken to after 30 s
    began = time.time()
    check("  a sign-in says so", Browser().sign_in(AS_MIRA), "/?sign_in=unavailable")
    check("  within six seconds", time.time() - began < 6, True)


# In this order: another main Telegram needs the library that the first walk
# leaves, and the last one ends the account.
WALKS = [walk_sign_in, walk_main_telegram, walk_one_browser, walk_framys_sign_out, walk_crowd, walk_way_in,
         walk_everywhere, walk_disconnect, walk_by_itself, walk_rollback, walk_merge, walk_deleted, walk_down]


def main():
    if len(sys.argv) < 3:
        sys.exit("usage: account-e2e.py <framy> <account> [<word of a walk>...]")
    url = os.environ.get("FRAMY_TEST_DATABASE_URL") or sys.exit("FRAMY_TEST_DATABASE_URL must name a test database")
    words = sys.argv[3:]
    db = Database(url)
    # Short: the PostgreSQL of `account dev` has its socket in here.
    folder = tempfile.mkdtemp(prefix="framy-e2e-", dir="/tmp")
    stand = None
    try:
        db.make()
        stand = Stand(os.path.abspath(sys.argv[1]), os.path.abspath(sys.argv[2]), db, folder)
        stand.start_account()
        stand.start_framy()
        for walk in WALKS:
            name = walk.__name__[len("walk_"):]
            if words and not any(w in name for w in words):
                continue
            print("--- " + name.replace("_", " "), flush=True)
            walk(stand)
    except BaseException:
        for name in ("account", "framy"):
            if stand and os.path.exists(stand.log(name)):
                with open(stand.log(name), errors="replace") as log:
                    print(f"--- the last lines of {name}", *log.read().splitlines()[-15:], sep="\n", file=sys.stderr)
        raise
    finally:
        if stand:
            stand.stop("framy")
            stand.stop("account")
        db.drop()
        shutil.rmtree(folder, ignore_errors=True)
    print(f"{failed} FAILED" if failed else "all ok")
    sys.exit(1 if failed else 0)


if __name__ == "__main__":
    main()
