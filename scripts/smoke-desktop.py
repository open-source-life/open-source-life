#!/usr/bin/env python3
"""Exercise the bundled Mac service with isolated synthetic data.

Run after packaging. The graphical launcher manages the real LaunchAgent, so this test starts the bundled service directly.
    python3 scripts/smoke-desktop.py
"""
import hashlib
import http.cookiejar
import io
import json
import os
from pathlib import Path
import subprocess
import tempfile
import time
import urllib.error
import urllib.request
import uuid
import zipfile

BINARY = Path(__file__).resolve().parents[1] / "dist/Open Source Life.app/Contents/MacOS/open-source-life"


def start(data_dir, log):
    env = {key: value for key, value in os.environ.items() if not key.startswith("OSL_")}
    url_path = data_dir / "service-url"
    url_path.unlink(missing_ok=True)
    proc = subprocess.Popen(
        [str(BINARY), "serve", "--workers=false", "--listen", "127.0.0.1:0", "--data-dir", str(data_dir)],
        env=env, stdout=log, stderr=log,
    )
    for _ in range(150):
        if proc.poll() is not None:
            raise RuntimeError(f"Bundled service exited during startup ({proc.returncode})")
        try:
            origin = url_path.read_text().strip()
            if origin.startswith("http://127.0.0.1:"):
                with urllib.request.urlopen(origin + "/api/v1/bootstrap", timeout=1) as response:
                    if json.load(response)["mode"] == "local":
                        return proc, origin
        except (OSError, ValueError, KeyError):
            pass
        time.sleep(0.2)
    proc.kill()
    proc.wait(timeout=10)
    raise RuntimeError("Bundled loopback service did not become ready")



class Client:
    def __init__(self, origin, data_dir):
        self.origin = origin
        self.opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
        capability = (data_dir / "private/local-capability").read_text().strip()
        with self.opener.open(origin + "/auth/local?capability=" + capability, timeout=5) as response:
            response.read()
        self.csrf = self.json("GET", "/api/v1/bootstrap")["csrf_token"]

    def request(self, method, path, body=None, headers=None):
        headers = {"X-CSRF-Token": getattr(self, "csrf", ""), **(headers or {})}
        if isinstance(body, dict):
            body = json.dumps(body).encode()
            headers["Content-Type"] = "application/json"
        request = urllib.request.Request(self.origin + path, body, headers, method=method)
        return self.opener.open(request, timeout=10)

    def json(self, method, path, body=None, headers=None):
        with self.request(method, path, body, headers) as response:
            return json.load(response)


def main():
    if not BINARY.is_file():
        raise SystemExit("Run scripts/package-macos.sh first")
    with tempfile.TemporaryDirectory(prefix="osl-native-smoke-") as tmp:
        directory = Path(tmp)
        with (directory / "native.log").open("wb") as log:
            proc, origin = start(directory, log)
            try:
                c = Client(origin, directory)
                op = {"id": str(uuid.uuid4()), "device_id": "native-smoke", "kind": "item.create",
                      "item_id": "native-offline-hyp", "base_revision": "", "schema_version": 1,
                      "edited_at": "2026-11-24T00:00:00Z", "dependencies": [],
                      "payload": {"stream_id": "hypotheses", "definition_version": 1,
                                  "fields": {"title": "Offline native smoke test", "status": "Draft"},
                                  "body": "# Saved offline\n\nPreserve [[reference#heading]] and ^block."}}
                saved = c.json("POST", "/api/v1/operations", op)
                assert saved["status"] == "accepted", saved
                assert c.json("POST", "/api/v1/operations", op) == saved
                with c.request("GET", "/api/v1/events") as events:
                    stream = b""
                    while b"event: invalidate" not in stream:
                        line = events.readline()
                        assert line, "Event stream closed before invalidation"
                        stream += line
                        assert len(stream) < 65536
                content = b"0123456789abcdef" * 128
                wiki_file = "/api/v1/wiki/file?path=media/original.mp4"
                c.json("PUT", wiki_file, content, {"Content-Type": "video/mp4"})
                # Kill after acknowledged commits: the restart must preserve local
                # content, operation receipt, history, and wiki files.
                proc.kill()
                proc.wait(timeout=10)
                proc, origin = start(directory, log)
                c = Client(origin, directory)
                current = c.json("GET", "/api/v1/items/native-offline-hyp")
                assert current["body"] == op["payload"]["body"]
                assert current["revision"] == saved["item"]["revision"]
                assert c.json("POST", "/api/v1/operations", op) == saved
                with c.request("GET", wiki_file, headers={"Range": "bytes=8-23"}) as response:
                    assert response.status == 206
                    assert response.read() == content[8:24]
                export = c.json("POST", "/api/v1/exports", {})
                for _ in range(100):
                    export = c.json("GET", "/api/v1/exports/" + export["id"])
                    if export["status"] in ("ready", "failed"):
                        break
                    time.sleep(0.1)
                assert export["status"] == "ready", export
                with c.request("GET", export["download_url"]) as response:
                    frozen = zipfile.ZipFile(io.BytesIO(response.read()))
                manifest = json.loads(frozen.read("manifest.json"))
                for name, expected in manifest["files"].items():
                    assert hashlib.sha256(frozen.read(name)).hexdigest() == expected
                assert manifest["pending_local_changes"] == 0
                assert not any("session" in name or "credential" in name for name in frozen.namelist())
                print("PASS: native HTTP startup, owner session, Markdown save, retry, SSE, crash/restart, resumed media, byte range, frozen export checksums")
            finally:
                if proc.poll() is None:
                    proc.terminate()
                    try:
                        proc.wait(timeout=10)
                    except subprocess.TimeoutExpired:
                        proc.kill()
                        proc.wait(timeout=10)


if __name__ == "__main__":
    main()
