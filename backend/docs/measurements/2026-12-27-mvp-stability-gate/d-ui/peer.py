"""Controlled guest peer, stdlib only. Tokens and random device identity stay in memory.

Run `serve` in an interactive terminal (stdin must stay open), then send one JSON object per stdin line with action whoami,
add-friend/accept/list-friends, post-zone, or quit. Phone id is read from env
CUVARA_PHONE_USER_ID or the outside-repository CUVARA_PHONE_ID_FILE. Friends use
game-scoped friend_* RPCs; this server rejects the native Nakama friends API.
Deletion requires both the delete-self action and CUVARA_PEER_DELETE=1.
"""
import argparse
import base64
import hashlib
import json
import os
from pathlib import Path
import secrets
import socket
import ssl
import struct
import sys
import urllib.error
import urllib.parse
import urllib.request
import uuid
from common import OUT, RAW, utc, window_guard


def record(action, **result):
    row = dict(utc=utc(), action=action, peer="peer-1", **result)
    with (OUT / "peer-operations.jsonl").open("a", encoding="utf-8") as stream:
        stream.write(json.dumps(row) + "\n")
    print(json.dumps(row), flush=True)


class WebSocket:
    def __init__(self, base, token, context):
        url = urllib.parse.urlsplit(base)
        self.sock = context.wrap_socket(socket.create_connection((url.hostname, url.port or 443), timeout=25), server_hostname=url.hostname)
        key = base64.b64encode(secrets.token_bytes(16)).decode()
        target = url.path.rstrip("/") + "/ws?" + urllib.parse.urlencode(dict(lang="en", status="true", format="json", token=token))
        request = f"GET {target} HTTP/1.1\r\nHost: {url.netloc}\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: {key}\r\nSec-WebSocket-Version: 13\r\n\r\n"
        self.sock.sendall(request.encode())
        headers = bytearray()
        while not headers.endswith(b"\r\n\r\n"):
            headers.extend(self.exact(1))
            assert len(headers) < 16384, "WebSocket headers too large"
        assert bytes(headers).startswith(b"HTTP/1.1 101"), "WebSocket upgrade refused"
        magic = "258EAFA5-" + "E914-47DA-95CA-" + "C5AB0DC85B11"
        expected = base64.b64encode(hashlib.sha1((key + magic).encode()).digest())
        assert expected.lower() in bytes(headers).lower(), "WebSocket accept mismatch"
        self.counter = 0

    def exact(self, count):
        data = bytearray()
        while len(data) < count:
            part = self.sock.recv(count - len(data))
            if not part:
                raise ConnectionError("WebSocket closed")
            data.extend(part)
        return bytes(data)

    def send(self, data, opcode=1):
        mask = secrets.token_bytes(4)
        size = len(data)
        head = bytes([128 | opcode, 128 | (size if size < 126 else 126 if size < 65536 else 127)])
        if size >= 126:
            head += struct.pack("!H" if size < 65536 else "!Q", size)
        self.sock.sendall(head + mask + bytes(value ^ mask[n % 4] for n, value in enumerate(data)))

    def receive(self):
        while True:
            first, second = self.exact(2)
            size = second & 127
            if size in (126, 127):
                size = struct.unpack("!H" if size == 126 else "!Q", self.exact(2 if size == 126 else 8))[0]
            assert size < 1024 * 1024, "WebSocket frame too large"
            mask = self.exact(4) if second & 128 else None
            body = self.exact(size)
            if mask:
                body = bytes(value ^ mask[n % 4] for n, value in enumerate(body))
            opcode = first & 15
            if opcode == 9:
                self.send(body, 10)
            elif opcode == 8:
                raise ConnectionError("WebSocket close frame")
            elif opcode == 1:
                assert first & 128, "Fragmented response unsupported"
                return json.loads(body)

    def call(self, field, payload):
        self.counter += 1
        cid = str(self.counter)
        self.send(json.dumps(dict(cid=cid, **{field: payload})).encode())
        while True:
            response = self.receive()
            if response.get("cid") == cid:
                if "error" in response:
                    raise RuntimeError("Realtime refused code " + str(response["error"].get("code")))
                return response


class Peer:
    def __init__(self):
        window_guard()
        secrets_dir = Path.home() / ".cuvara-s38-peer"
        os.environ["CUVARA_PEER_BASE_URL"] = (secrets_dir / "nakama_url").read_text().strip()
        os.environ["CUVARA_PEER_SERVER_KEY_FILE"] = str(secrets_dir / "nakama_server_key")
        os.environ["CUVARA_PEER_CA_FILE"] = str(secrets_dir / "tls.crt")
        os.environ["CUVARA_PHONE_ID_FILE"] = str(RAW / "phone-id")
        os.environ["CUVARA_PEER_ID_FILE"] = str(RAW / "peer-id")
        self.base = os.environ["CUVARA_PEER_BASE_URL"].rstrip("/")
        assert urllib.parse.urlsplit(self.base).scheme == "https"
        self.context = ssl.create_default_context(cafile=os.environ.get("CUVARA_PEER_CA_FILE"))
        if os.environ.get("CUVARA_PEER_SERVER_KEY_FILE"):
            os.environ["CUVARA_PEER_SERVER_KEY"] = Path(os.environ["CUVARA_PEER_SERVER_KEY_FILE"]).read_text().strip()
        key = os.environ["CUVARA_PEER_SERVER_KEY"]
        self.token = None
        auth = self.request("POST", "/v2/account/authenticate/device?create=true", dict(id=uuid.uuid4().hex), "Basic " + base64.b64encode((key + ":").encode()).decode())
        self.token = auth["token"]
        claims = json.loads(base64.urlsafe_b64decode(self.token.split(".")[1] + "=="))
        self.user_id = claims["uid"]
        # Outside-repository identifier bridge, never the random device id or token.
        if os.environ.get("CUVARA_PEER_ID_FILE"):
            Path(os.environ["CUVARA_PEER_ID_FILE"]).write_text(self.user_id)
        self.posted = False
        record("authenticate", created=auth.get("created"), user_ref="peer-1", tls_verified=True)

    def request(self, method, path, data=None, authorization=None):
        window_guard()
        headers = {"Authorization": authorization or "Bearer " + self.token, "Content-Type": "application/json"}
        request = urllib.request.Request(self.base + path, data=json.dumps(data).encode() if data is not None else None, headers=headers, method=method)
        try:
            with urllib.request.urlopen(request, context=self.context, timeout=25) as response:
                body = response.read()
                return json.loads(body) if body else {}
        except urllib.error.HTTPError as exc:
            raise RuntimeError("Nakama HTTP " + str(exc.code)) from None

    def execute(self, action):
        window_guard()
        if action == "whoami":
            self.request("GET", "/v2/account")
            record(action, user_ref="peer-1")
        elif action in ("add-friend", "accept"):
            phone = os.environ.get("CUVARA_PHONE_USER_ID") or Path(os.environ["CUVARA_PHONE_ID_FILE"]).read_text().strip()
            assert phone != self.user_id
            self.rpc("friend_add" if action == "add-friend" else "friend_accept", dict(user_id=phone))
            record(action, target="phone-1")
        elif action == "list-friends":
            friends = self.rpc("friend_list", dict(limit=100)).get("friends", [])
            record(action, count=len(friends), states=[row["state"] for row in friends])
        elif action == "post-zone":
            assert not self.posted, "Only one TEST zone message allowed"
            ws = WebSocket(self.base, self.token, self.context)
            try:
                channel = ws.call("channel_join", dict(target="zone.cuvara.map_01", type=1, persistence=True, hidden=False))["channel"]["id"]
                ws.call("channel_message_send", dict(channel_id=channel, content=json.dumps(dict(text="TEST controlled peer UI report check"))))
                self.posted = True
                record(action, messages=1, text="TEST controlled peer UI report check")
            finally:
                ws.sock.close()
        elif action == "delete-self":
            assert os.environ.get("CUVARA_PEER_DELETE") == "1", "Parent deletion approval required"
            self.request("DELETE", "/v2/account")
            record(action, deleted=True)
        else:
            raise ValueError("Unknown peer action")

    def rpc(self, name, payload):
        response = self.request("POST", "/v2/rpc/" + name, json.dumps(payload))
        return json.loads(response.get("payload", "{}"))


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("action", choices=["serve", "whoami", "add-friend", "accept", "list-friends", "post-zone", "delete-self"])
    args = parser.parse_args()
    try:
        peer = Peer()
        if args.action == "serve":
            for line in sys.stdin:
                action = json.loads(line)["action"]
                if action == "quit":
                    record("quit", account_left=True)
                    break
                try:
                    peer.execute(action)
                except Exception as exc:
                    record(action, failed=True, error_type=type(exc).__name__)
        else:
            peer.execute(args.action)
    except Exception as exc:
        # Never include exception strings that might contain request URLs or credentials.
        record("peer-error", failed=True, error_type=type(exc).__name__)
        raise SystemExit(1) from None


if __name__ == "__main__":
    main()
