"""Generate original test modules and exercise browser playback on an isolated server."""
import json
import os
import pathlib
import secrets
import socket
import subprocess
import tempfile
import time
import urllib.request

repo = pathlib.Path(__file__).resolve().parents[2]
with tempfile.TemporaryDirectory(prefix="runeamp-tracker-test-") as directory:
    root = pathlib.Path(directory)
    music = root / "music"
    music.mkdir()
    subprocess.run(["node", "-e", "const f=require('./web/tests/tracker-fixture.cjs'),fs=require('fs');fs.writeFileSync(process.argv[1]+'/tone.mod',f.toneMOD());fs.writeFileSync(process.argv[1]+'/old.m15',f.toneMOD(true));", str(music)], cwd=repo, check=True)
    binary = root / "runeamp"
    subprocess.run([os.environ.get("GO", "go"), "build", "-o", str(binary), "./cmd/runeamp"], cwd=repo, check=True)
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        port = sock.getsockname()[1]
    env = dict(os.environ, RUNEAMP_LISTEN=f"127.0.0.1:{port}", RUNEAMP_MUSIC=str(music), RUNEAMP_DATA=str(root / "data"), RUNEAMP_UPLOADS=str(root / "uploads"), RUNEAMP_WEB=str(repo / "web/dist"), RUNEAMP_PASSWORD=secrets.token_hex(20))
    url = f"http://127.0.0.1:{port}"
    with subprocess.Popen([str(binary)], env=env) as server:
        try:
            for _ in range(100):
                try:
                    with urllib.request.urlopen(url + "/api/library", timeout=1) as response:
                        assert len(json.load(response)) == 2
                    break
                except OSError:
                    time.sleep(.1)
            else:
                raise RuntimeError("test server did not start")
            subprocess.run(["node", str(repo / "web/tests/tracker-playback.cjs"), url], cwd=repo, check=True)
        finally:
            server.terminate()
            server.wait(timeout=10)
