"""Run an isolated RuneAmp server with synthetic WAV fixtures and a test station."""
import http.cookiejar
import json
import math
import os
import pathlib
import secrets
import socket
import struct
import subprocess
import sys
import tempfile
import time
import urllib.request
import wave

repo = pathlib.Path(__file__).resolve().parents[2]
with tempfile.TemporaryDirectory(prefix="runeamp-station-test-") as directory:
    root = pathlib.Path(directory)
    music = root / "music"
    music.mkdir()
    for i in range(3):
        with wave.open(str(music / f"tone-{i}.wav"), "wb") as track:
            track.setparams((1, 2, 16000, 0, "NONE", "not compressed"))
            track.writeframes(b"".join(struct.pack("<h", int(2000 * math.sin(2 * math.pi * (220 + i * 110) * n / 16000))) for n in range(32000)))
    binary = root / "runeamp"
    subprocess.run([os.environ.get("GO", "go"), "build", "-o", str(binary), "./cmd/runeamp"], cwd=repo, check=True)
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        port = sock.getsockname()[1]
    password = secrets.token_hex(20)
    env = dict(os.environ, RUNEAMP_LISTEN=f"127.0.0.1:{port}", RUNEAMP_MUSIC=str(music), RUNEAMP_DATA=str(root / "data"), RUNEAMP_UPLOADS=str(root / "uploads"), RUNEAMP_WEB=str(repo / "web/dist"), RUNEAMP_PASSWORD=password)
    base = f"http://127.0.0.1:{port}"
    with subprocess.Popen([str(binary)], env=env) as server:
        try:
            for _ in range(100):
                try:
                    with urllib.request.urlopen(base + "/api/library", timeout=1) as response:
                        assert len(json.load(response)) == 3
                    break
                except OSError:
                    time.sleep(.1)
            else:
                raise RuntimeError("test server did not start")
            opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
            def call(path, method, data):
                req = urllib.request.Request(base + "/api/" + path, data=json.dumps(data).encode(), headers={"X-RuneAmp-Request": "1", "Content-Type": "application/json"}, method=method)
                with opener.open(req, timeout=5) as response:
                    return json.load(response)
            call("login", "POST", {"name": "admin", "password": password})
            station = call("admin/stations", "PUT", dict(id="", name="Station test", description="Test", public=True, query="", folder="", formats=["wav"], author="", platform="", chip="", group="", year="", profile="balanced"))
            assert station["id"]
            subprocess.run(["node", str(repo / "web/tests/station-playback.cjs"), base], cwd=repo, check=True)
        finally:
            server.terminate()
            server.wait(timeout=10)
