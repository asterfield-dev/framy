#!/usr/bin/env python3
# SPDX-License-Identifier: Apache-2.0
# A stand-in for the Bot API, enough for framy to start without Telegram or
# a secret: getMe names a bot, getUpdates gives nothing after a second, and
# any other method is refused with 400, which the preflight reads as "the
# method exists" and the bot logs and goes past. For cli-smoke.sh.
#
#   python3 .github/scripts/fake-bot-api.py <port>
import json
import sys
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer


class BotAPI(BaseHTTPRequestHandler):
    def answer(self):
        length = int(self.headers.get("Content-Length") or 0)
        if length:
            self.rfile.read(length)
        method = self.path.split("?", 1)[0].rstrip("/").rsplit("/", 1)[-1]
        if method == "getMe":
            status, body = 200, {"ok": True, "result": {
                "id": 1, "is_bot": True, "first_name": "framy smoke", "username": "framy_smoke_bot"}}
        elif method == "getUpdates":
            time.sleep(1)
            status, body = 200, {"ok": True, "result": []}
        else:
            status, body = 400, {"ok": False, "error_code": 400,
                                 "description": "Bad Request: the smoke test's stand-in answers nothing else"}
        data = json.dumps(body).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    do_GET = answer
    do_POST = answer

    def log_message(self, *args):
        pass


ThreadingHTTPServer(("127.0.0.1", int(sys.argv[1])), BotAPI).serve_forever()
