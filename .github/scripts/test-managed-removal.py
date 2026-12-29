import errno
import json
import os
from pathlib import Path
import re
import shutil
import socket
import subprocess
import sys
import tempfile
import time
import uuid


def systemctl(*args, check=True):
    return subprocess.run(["systemctl", *args], check=check, timeout=30)


def bind(kind, port=0):
    sock = socket.socket(socket.AF_INET, kind)
    try:
        sock.bind(("0.0.0.0", port))
    except OSError:
        sock.close()
        raise
    return sock


def assert_occupied(kind, port):
    try:
        with bind(kind, port):
            raise AssertionError(f"Expected port {port} to be in use")
    except OSError as error:
        if error.errno != errno.EADDRINUSE:
            raise


def main(binary):
    state_root = Path("/etc/revlink-v42")
    state_root.mkdir(exist_ok=True)
    unit_root = Path("/etc/systemd/system")
    suffix = uuid.uuid4().hex[:11]
    names = [f"revlink-v42-bridge-{i}{suffix}" for i in range(2)]
    removed, retained = (name + ".service" for name in names)
    with tempfile.TemporaryDirectory() as temp:
        fixture = Path(temp, "fixture.py")
        fixture.write_text(
            "import signal, socket, sys\n"
            "from pathlib import Path\n"
            "tcp = socket.socket()\n"
            "tcp.bind(('0.0.0.0', 0))\n"
            "tcp.listen()\n"
            "udp = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)\n"
            "udp.bind(('0.0.0.0', 0))\n"
            "Path(sys.argv[1]).write_text(f'{tcp.getsockname()[1]} {udp.getsockname()[1]}\\n')\n"
            "signal.pause()\n"
        )
        try:
            for name in names:
                state = state_root / name
                state.mkdir()
                (unit_root / f"{name}.service").write_text(
                    "[Service]\n"
                    f"ExecStart=/usr/bin/python3 {fixture} {state / 'ready'}\n"
                    "[Install]\nWantedBy=multi-user.target\n"
                )
            systemctl("daemon-reload")
            systemctl("enable", "--now", removed, retained)
            for name in names:
                state = state_root / name
                deadline = time.monotonic() + 10
                ready = state / "ready"
                while not ready.exists() or not ready.read_text().endswith("\n"):
                    if time.monotonic() >= deadline:
                        raise TimeoutError(f"{name} did not create its listeners")
                    time.sleep(0.05)
                tcp, udp = map(int, ready.read_text().split())
                assert_occupied(socket.SOCK_STREAM, tcp)
                assert_occupied(socket.SOCK_DGRAM, udp)
                (state / "meta.json").write_text(json.dumps({
                    "Name": name, "Role": "Iran", "Kind": "direct", "Transport": "tcp",
                    "Endpoint": f"127.0.0.1:{tcp}", "Wire": str(tcp), "Entry": True,
                }))
            removed_tcp, removed_udp = map(int, (state_root / names[0] / "ready").read_text().split())
            retained_tcp, retained_udp = map(int, (state_root / names[1] / "ready").read_text().split())
            run = subprocess.run(
                [str(binary.resolve()), "menu"], input="1\nx\ndelete\nq\n",
                text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
                env={**os.environ, "TERM": "dumb"}, timeout=30,
            )
            print(run.stdout)
            before, after = run.stdout.split(f"Removed: {removed}", 1)
            assert run.returncode == 0
            assert re.search(rf"\[1\].*127\.0\.0\.1:{removed_tcp}\b", before)
            assert re.search(rf"\[2\].*127\.0\.0\.1:{retained_tcp}\b", before)
            assert f"127.0.0.1:{removed_tcp}" not in after
            assert re.search(rf"\[1\].*127\.0\.0\.1:{retained_tcp}\b", after)
            assert not (state_root / names[0]).exists()
            assert not (unit_root / removed).exists()
            assert not (unit_root / "multi-user.target.wants" / removed).is_symlink()
            with bind(socket.SOCK_STREAM, removed_tcp) as tcp, bind(socket.SOCK_DGRAM, removed_udp):
                tcp.listen()
            systemctl("is-active", "--quiet", retained)
            assert_occupied(socket.SOCK_STREAM, retained_tcp)
            assert_occupied(socket.SOCK_DGRAM, retained_udp)
            print("Deleted TCP and UDP ports rebound. Other tunnel and dashboard entry retained.")
        finally:
            systemctl("disable", "--now", removed, retained, check=False)
            for name in names:
                (unit_root / f"{name}.service").unlink(missing_ok=True)
                shutil.rmtree(state_root / name, ignore_errors=True)
            systemctl("daemon-reload")


if __name__ == "__main__":
    main(Path(sys.argv[1]))
