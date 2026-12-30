"""Offline preview and shared-daemon status, using a disposable local MCP server."""
import json
import os
from pathlib import Path
import select
import socket
import urllib.request
import subprocess
import sys
import tempfile
import time


def mock(root):
    for line in sys.stdin:
        request = json.loads(line)
        if "id" not in request:
            continue
        method = request["method"]
        if method == "initialize":
            result = {"protocolVersion": "2025-06-18", "capabilities": {"tools": {}},
                      "serverInfo": {"name": "fixture", "version": "1"}}
        elif method == "tools/list":
            result = {"tools": [{"name": name, "description": "Smoke fixture",
                                 "inputSchema": {"type": "object"}} for name in ("ping", "delete")]}
        else:
            (root / "started").touch()
            deadline = time.monotonic() + 12
            while not (root / "release").exists() and time.monotonic() < deadline:
                time.sleep(.02)
            result = {"content": []}
        print(json.dumps({"jsonrpc": "2.0", "id": request["id"], "result": result}), flush=True)


def check_sessions(base, env):
    """Confirm web inspection sees the same live daemon as the CLI."""
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        addr = "127.0.0.1:" + str(sock.getsockname()[1])
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    with subprocess.Popen(base + ["web", "--addr", addr], env=dict(env, MCPMU_WEB_TOKEN=""),
                          stdout=subprocess.DEVNULL) as web:
        try:
            for route in ("/sessions", "/fragments/sessions"):
                deadline = time.monotonic() + 6
                while True:
                    try:
                        with opener.open("http://" + addr + route, timeout=3) as response:
                            page = response.read().decode()
                        break
                    except OSError:
                        if web.poll() is not None or time.monotonic() >= deadline:
                            raise
                        time.sleep(.05)
                assert "sensitive" not in page
                assert all(f">{name}</td>" in page for name in ("one", "two"))
                assert page.count(">Private</span>") == 2 and page.count(">Shared</span>") == 1
                assert "executable not found" in page
        finally:
            web.terminate()
            web.wait(timeout=8)


def run(binary, root):
    path = root / "config.json"
    env = dict(os.environ, HOME=str(root), XDG_RUNTIME_DIR=str(root), XDG_STATE_HOME=str(root / "state"))
    base = [binary, "--config", str(path)]
    fixture = {"command": sys.executable, "args": [str(Path(__file__).resolve()), "--mock", str(root)],
               "deniedTools": ["delete"]}
    config = {"schemaVersion": 1, "mcp_oauth_credentials_store": "file", "metrics": {"enabled": False},
              "servers": {"shared": fixture, "private": dict(fixture, shared=False),
                          "missing": {"command": str(root / "missing-sensitive-command")}},
              "namespaces": {"work": {"serverIds": ["shared", "private", "missing"]}}}
    valid = json.dumps(config)
    path.write_text(valid)

    def cli(*args, code=0):
        p = subprocess.run(base + list(args), env=env, text=True, capture_output=True, timeout=6)
        assert p.returncode == code, (args, p.returncode, p.stderr)
        assert "sensitive" not in p.stdout + p.stderr
        return json.loads(p.stdout)

    def read(proc):
        assert select.select([proc.stdout], [], [], 10)[0], "timed out waiting for response"
        return json.loads(proc.stdout.readline())

    def send(client, number, method, params):
        client.stdin.write(json.dumps({"jsonrpc": "2.0", "id": number, "method": method, "params": params}) + "\n")
        client.stdin.flush()

    def until(test, code=0):
        deadline = time.monotonic() + 10
        while time.monotonic() < deadline:
            report = cli("status", "--json", code=code)
            runtime = report["daemon"]["runtime"]
            if test(runtime):
                return runtime
            time.sleep(.08)
        raise AssertionError(report)

    preview = cli("namespace", "preview", "work", "--json")
    assert preview["partial"] and not preview["tools"]
    assert not list(root.rglob("toolcache.json")) and path.read_text() == valid
    clients = []
    try:
        for name in ("one", "two"):
            client = subprocess.Popen(base + ["serve", "--stdio"], stdin=subprocess.PIPE,
                                      stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, env=env, text=True)
            clients.append(client)
            send(client, 1, "initialize", {"protocolVersion": "2025-06-18", "capabilities": {},
                                          "clientInfo": {"name": name, "version": "1"}})
            assert "result" in read(client)
            send(client, 2, "tools/list", {})
            listing = read(client)["result"]
            issues = listing["_meta"]["mcpmu.bigsy.uk/discovery"]
            assert [i["server"] for i in issues] == ["missing"] and "sensitive" not in str(issues)
        preview = cli("namespace", "preview", "work", "--json")
        assert preview["tools"] == listing["tools"] and len(preview["denied"]) == 2, preview
        assert all("discoveredAt" in s for s in preview["servers"] if s["state"] == "cached")
        check_sessions(base, env)
        compressed = cli("ns", "preview", "work", "--compress", "medium", "--json")
        assert len(compressed["tools"]) == 3 and "delete" not in str(compressed["tools"])
        assert path.read_text() == valid
        send(client, 3, "tools/call", {"name": "shared.ping", "arguments": {"sensitive": "test"}})
        rt = until(lambda r: sum(c["activeCalls"] for c in r["clients"]) == 1)
        assert sorted(c["client"] for c in rt["clients"]) == ["one", "two"]
        assert len(rt["instances"]) == 3 and sum("session" in i for i in rt["instances"]) == 2
        assert rt["discovery"][0]["server"] == "missing"
        (root / "release").touch()
        assert "result" in read(client)
        path.write_text('{"sensitive":')
        failed = until(lambda r: "failedAt" in r["reload"], code=1)
        assert failed["reload"]["appliedAt"] == rt["reload"]["appliedAt"]
        with subprocess.Popen(base + ["status", "--watch", "--json"], env=env,
                              stdout=subprocess.PIPE, text=True) as watch:
            try:
                first = read(watch)
                assert not first["configValid"] and first["daemon"]["sessions"] == 2
                path.write_text(valid)
                recovered = until(lambda r: "failedAt" not in r["reload"])
                assert recovered["reload"]["appliedAt"] != rt["reload"]["appliedAt"]
                assert read(watch)["configValid"]
            finally:
                watch.terminate()
                watch.wait(timeout=5)
        print("Preview matches tools/list. Two clients, sharing, discovery, active calls and reload recovery verified.")
    finally:
        (root / "release").touch()
        for client in clients:
            client.stdin.close()
            client.wait(timeout=8)
        subprocess.run(base + ["daemon", "stop"], env=env, capture_output=True, timeout=8)


if __name__ == "__main__":
    if sys.argv[1] == "--mock":
        mock(Path(sys.argv[2]))
    else:
        with tempfile.TemporaryDirectory(prefix="mu-st-", dir="/tmp") as directory:
            run(str(Path(sys.argv[1]).resolve()), Path(directory))
