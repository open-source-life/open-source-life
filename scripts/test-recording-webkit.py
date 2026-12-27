#!/usr/bin/env python3
"""Exercise the actual recorder in macOS WebKit, then decode both tracks and tails.

Requires npm dependencies in web/, Xcode command line tools, and FFmpeg.
Synthetic media stays under dist/recording-verification; no devices/archive access.
"""
import array
import json
from pathlib import Path
import socket
import subprocess
import sys
import tempfile
import time
import urllib.request

ROOT = Path(__file__).resolve().parents[1]
OUTPUT = ROOT / "dist/recording-verification"


def check_media(row):
    path = str(OUTPUT / row["file"])
    probe = json.loads(subprocess.check_output([
        "ffprobe", "-v", "error", "-show_packets", "-show_streams", "-of", "json", path]))
    ends = {}
    for packet in probe["packets"]:
        index = packet["stream_index"]
        end = float(packet.get("pts_time", 0)) + float(packet.get("duration_time", 0))
        ends[index] = max(ends.get(index, 0), end)
    expected = row["durationMs"] / 1000
    for stream in probe["streams"]:
        kind = stream["codec_type"]
        duration = ends.get(stream["index"], 0)
        assert duration >= expected - 0.18, (row["name"], kind, duration, expected)
        row[kind + "EndSeconds"] = duration
    # Fully decode each track to raw output, failing on input errors. A null
    # re-encode can warn on timestamp rounding even when the input decodes.
    if row["mode"] == "video":
        pixels = subprocess.check_output(["ffmpeg", "-v", "error", "-xerror", "-i", path,
            "-map", "0:v:0", "-vf", "scale=1:1", "-fps_mode", "passthrough", "-pix_fmt", "rgb24", "-f", "rawvideo", "-"])
        red, green, blue = pixels[-3:]
        assert red > 200 and green < 40 and blue < 40, (row["name"], "missing red final frame", pixels[-3:])
    pcm = subprocess.check_output(["ffmpeg", "-v", "error", "-xerror", "-i", path,
        "-map", "0:a:0", "-ac", "1", "-ar", "8000", "-f", "f32le", "-"])
    samples = array.array("f")
    samples.frombytes(pcm)
    # The last 100 ms must contain the 880 Hz tail marker, not the earlier 440 Hz tone.
    tail = samples[-800:]
    hz = sum(a <= 0 < b for a, b in zip(tail, tail[1:])) * 8000 / len(tail)
    assert 800 <= hz <= 960, (row["name"], "missing audio tail", hz)
    row["tailToneHz"] = hz
    row["fullDecode"] = "passed"
    print(f"PASS {row['name']}: {expected:.3f}s, audio/video tails intact", flush=True)


def main():
    if sys.platform != "darwin":
        raise SystemExit("This test requires macOS WebKit.")
    OUTPUT.mkdir(parents=True, exist_ok=True)
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        port = sock.getsockname()[1]
    js = """
import {createServer} from 'vite';
import {svelte} from '@sveltejs/vite-plugin-svelte';
const server = await createServer({configFile:false,plugins:[svelte({configFile:false})],
    server:{host:'127.0.0.1',port:PORT,strictPort:true,hmr:false}});
await server.listen();
""".replace("PORT", str(port))
    with tempfile.TemporaryDirectory(prefix="osl-webkit-test-") as tmp:
        binary = str(Path(tmp) / "recording-webkit")
        subprocess.run(["clang", "-fblocks", "-framework", "Cocoa", "-framework", "WebKit",
            str(ROOT / "cmd/open-source-life-desktop/testdata/recording_webkit.m"), "-o", binary], check=True)
        with (OUTPUT / "vite.log").open("w") as log:
            server = subprocess.Popen(["node", "--input-type=module", "-e", js], cwd=ROOT / "web", stdout=log, stderr=log)
            try:
                url = f"http://127.0.0.1:{port}/tests/recording-webkit.html"
                for _ in range(100):
                    if server.poll() is not None:
                        raise RuntimeError("Vite exited; see dist/recording-verification/vite.log")
                    try:
                        with urllib.request.urlopen(url, timeout=1) as response:
                            if response.status == 200:
                                break
                    except OSError:
                        time.sleep(0.1)
                else:
                    raise TimeoutError("Test server did not start")
                subprocess.run([binary, url, str(OUTPUT)], check=True, timeout=90)
            finally:
                server.terminate()
                server.wait(timeout=10)
    rows = json.loads((OUTPUT / "results.json").read_text())
    assert len(rows) == 8, "Missing recording scenarios"
    for row in rows:
        check_media(row)
    (OUTPUT / "verified.json").write_text(json.dumps(rows, indent=2) + "\n")


if __name__ == "__main__":
    main()
