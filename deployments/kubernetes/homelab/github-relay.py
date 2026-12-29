#!/usr/bin/env python3
"""Use the operator's GitHub CLI identity for two exact scratch PR routes."""

import argparse
import hmac
import http.server
import json
import os
from pathlib import Path
import re
import ssl
import subprocess
import urllib.error
import urllib.request


REPOSITORY = "/repos/bdobrica/thinkpixel-tg-demo-scratch-20261229"
PULL = REPOSITORY + "/pulls/1"
COMMENT = REPOSITORY + "/issues/1/comments"
BODY = "ThinkPixel suite homelab demo canary."
MAX_RESPONSE = 64 * 1024


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *_args, **_kwargs):
        return None


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--port", type=int, default=54466)
    parser.add_argument("--cert", required=True)
    parser.add_argument("--key", required=True)
    parser.add_argument("--token-file", type=Path, required=True)
    parser.add_argument("--write-marker", type=Path,
                        help="enable the one canary POST and reserve it at this protected path")
    args = parser.parse_args()
    token = args.token_file.read_text(encoding="ascii").strip()
    if len(token) != 43 or not token.isascii():
        parser.error("expected a short-lived relay bearer")
    github_token = subprocess.run(
        ["gh", "auth", "token", "--hostname", "github.com"], capture_output=True,
        check=True, timeout=5, text=True,
    ).stdout.strip()
    if not github_token:
        parser.error("GitHub CLI authentication is required")
    client = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect())

    class Relay(http.server.BaseHTTPRequestHandler):
        def log_message(self, *_args):
            pass

        def setup(self):
            self.request.settimeout(4)
            super().setup()

        def do_GET(self):
            self.invoke()

        def do_POST(self):
            self.invoke()

        def invoke(self):
            auth = self.headers.get_all("Authorization", [])
            if len(auth) != 1 or not hmac.compare_digest(auth[0].encode("latin-1"), b"Bearer " + token.encode("ascii")):
                self.send_error(401)
                return
            data = None
            if self.command == "POST" and self.path == COMMENT and args.write_marker:
                lengths = self.headers.get_all("Content-Length", [])
                if self.headers.get("Transfer-Encoding") is not None or len(lengths) != 1 or not lengths[0].isdigit():
                    self.send_error(400)
                    return
                size = int(lengths[0])
                if not 1 <= size <= 1024:
                    self.send_error(400)
                    return
                try:
                    document = json.loads(self.rfile.read(size))
                except (ValueError, OSError):
                    self.send_error(400)
                    return
                if document != {"body": BODY}:
                    self.send_error(403)
                    return
                try:
                    with args.write_marker.open("xb") as marker:
                        marker.write(b"One GitHub POST reserved. Inspect the scratch PR before any new attempt.\n")
                except FileExistsError:
                    self.send_error(409)
                    return
                data = json.dumps(document, separators=(",", ":")).encode()
            elif self.command != "GET" or self.path != PULL:
                self.send_error(403)
                return
            request = urllib.request.Request(
                "https://api.github.com" + self.path, data=data, method=self.command,
                headers={"Authorization": "Bearer " + github_token, "Accept": "application/vnd.github+json",
                         "Content-Type": "application/json", "User-Agent": "ThinkPixelTG-homelab-relay"},
            )
            try:
                try:
                    result = client.open(request, timeout=3)
                except urllib.error.HTTPError as error:
                    result = error
                with result:
                    response = result.read(MAX_RESPONSE + 1)
                    code = result.code
                    request_id = result.headers.get("X-GitHub-Request-Id")
                    limited = result.headers.get("X-RateLimit-Remaining")
            except OSError:
                self.send_error(502)
                return
            if len(response) > MAX_RESPONSE or 300 <= code < 400:
                self.send_error(502)
                return
            if code in {200, 201} and request_id and re.fullmatch(r"[a-zA-Z0-9:-]{1,128}", request_id):
                try:
                    object_id = json.loads(response).get("id")
                except (AttributeError, ValueError):
                    object_id = None
                if type(object_id) is int and object_id > 0:
                    print(f"GitHub {self.command} HTTP {code} request {request_id} object {object_id}", flush=True)
            self.send_response(code)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(response)))
            if request_id:
                self.send_header("X-GitHub-Request-Id", request_id)
            if limited:
                self.send_header("X-RateLimit-Remaining", limited)
            self.end_headers()
            self.wfile.write(response)

    context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    context.minimum_version = ssl.TLSVersion.TLSv1_2
    context.load_cert_chain(args.cert, args.key)

    class TLSServer(http.server.HTTPServer):
        def get_request(self):
            stream, address = super().get_request()
            stream.settimeout(4)
            try:
                return context.wrap_socket(stream, server_side=True), address
            except OSError:
                stream.close()
                raise

        def handle_error(self, *_args):
            pass

    os.umask(0o077)
    with TLSServer(("127.0.0.1", args.port), Relay) as server:
        print("Scratch GitHub relay ready", flush=True)
        server.serve_forever()


if __name__ == "__main__":
    main()
