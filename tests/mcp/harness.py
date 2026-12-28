"""Run real, isolated Medusa campaigns and inspect their MCP results."""

import json
import os
import shutil
import socket
import subprocess
import time
from contextlib import contextmanager
from dataclasses import dataclass
from pathlib import Path
from tempfile import TemporaryDirectory

import httpx

SOURCE = Path(__file__).with_name("Counter.sol")
STEERING = Path(__file__).with_name("Steering.sol")
PROTOCOL = "2025-11-25"


@dataclass
class Campaign:
    port: int | None
    directory: Path
    proc: subprocess.Popen

    @property
    def url(self):
        return f"http://127.0.0.1:{self.port}/mcp"

    def output(self):
        return (self.directory / "medusa.log").read_text(errors="replace")


def free_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def rpc(c, method, params=None):
    headers = {"Accept": "application/json, text/event-stream"}
    if method != "initialize":
        headers["MCP-Protocol-Version"] = PROTOCOL
    response = httpx.post(
        c.url,
        headers=headers,
        json={"jsonrpc": "2.0", "id": 1, "method": method, "params": params or {}},
        timeout=5,
        trust_env=False,
    )
    response.raise_for_status()
    body = response.json()
    assert "error" not in body, body
    return body["result"]


def call(c, name, arguments=None):
    result = rpc(c, "tools/call", {"name": name, "arguments": arguments or {}})
    assert not result.get("isError"), result
    return result["structuredContent"]


def tool_error(c, name, arguments=None):
    result = rpc(c, "tools/call", {"name": name, "arguments": arguments or {}})
    assert result["isError"] is True, result
    assert result["content"][0]["type"] == "text", result
    return result["content"][0]["text"]


def poll(check, timeout=15):
    """Return the first truthy result. Propagate unexpected errors immediately."""
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if value := check():
            return value
        time.sleep(0.05)
    raise AssertionError(f"condition not met within {timeout}s")


def _initialize(c):
    assert c.proc.poll() is None, c.output()
    try:
        result = rpc(c, "initialize", {
            "protocolVersion": PROTOCOL,
            "capabilities": {},
            "clientInfo": {"name": "medusa-tests", "version": "1"},
        })
    except httpx.TransportError:
        return False
    assert result["protocolVersion"] == PROTOCOL, result
    return True


@contextmanager
def launch(
    *,
    port="auto",
    coverage=True,
    failing=False,
    ready=True,
    flags=(),
    steering=False,
    worker_reset_limit=None,
    fuzzing=None,
):
    """Start a passing campaign by default. Always reap the process, even on setup failure."""
    if port == "auto":
        port = free_port()
    args = [os.environ["MEDUSA_BIN"], "fuzz"]
    if port is not None:
        args.extend(["--mcp-port", str(port)])
    source = STEERING if steering else SOURCE
    config = {
        "compilation": {"platform": "solc", "platformConfig": {"target": source.name}},
        "slither": {"useSlither": False},
        "logging": {"noColor": True},
        "fuzzing": {
            "workers": 2,
            "callSequenceLength": 4,
            "targetContracts": [source.stem],
            "corpusDirectory": "corpus",
            "coverageEnabled": coverage,
            "testing": {
                "stopOnFailedTest": False,
                "testViewMethods": False,
                "propertyTesting": {"enabled": failing},
            },
        },
    }
    if worker_reset_limit is not None:
        config["fuzzing"]["workerResetLimit"] = worker_reset_limit
    if fuzzing:
        config["fuzzing"].update(fuzzing)
    with TemporaryDirectory(prefix="medusa-mcp-") as tmp:
        directory = Path(tmp)
        shutil.copyfile(source, directory / source.name)
        (directory / "medusa.json").write_text(json.dumps(config))
        with (directory / "medusa.log").open("wb") as log:
            proc = subprocess.Popen([*args, *flags], cwd=directory, stdout=log, stderr=subprocess.STDOUT)
            try:
                campaign = Campaign(port, directory, proc)
                if ready and port is not None:
                    poll(lambda: _initialize(campaign), timeout=30)
                yield campaign
            finally:
                if proc.poll() is None:
                    proc.terminate()
                    try:
                        proc.wait(timeout=5)
                    except subprocess.TimeoutExpired:
                        proc.kill()
                        proc.wait()
