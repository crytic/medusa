"""Exercise CLI startup and ordinary campaign completion in separate processes."""

import socket
from contextlib import suppress
from pathlib import Path

import pytest

from harness import call, launch, poll, rpc


def _startup_error(port):
    with launch(port=port, ready=False) as c:
        assert c.proc.wait(timeout=10) == 1, c.output()
        output = c.output()
        assert "--mcp-port" in output and str(port) in output
        assert "Compiling targets" not in output
        assert "Fuzzing with " not in output
        assert "MCP server listening" not in output
        assert not (c.directory / "corpus").exists()
        return output


@pytest.mark.parametrize("port", [-1, 0, 65536, 99999, "bad"])
def test_invalid_port(port):
    error = _startup_error(port)
    if port == "bad":
        assert "invalid argument" in error
    else:
        assert "between 1 and 65535" in error


def test_occupied_port():
    with socket.socket() as busy:
        busy.bind(("127.0.0.1", 0))
        busy.listen()
        port = busy.getsockname()[1]
        error = _startup_error(port)
        assert f"127.0.0.1:{port}" in error and "bind" in error


def test_progress_without_coverage():
    with launch(coverage=False) as c:
        before = call(c, "status")
        for tool in ("show_coverage", "dump_lcov"):
            result = rpc(c, "tools/call", {"name": tool, "arguments": {}})
            assert result["isError"] is True
            assert result["content"][0]["type"] == "text"
            assert "coverage is disabled" in result["content"][0]["text"]

        def progress():
            status = call(c, "status")
            if all(
                status[k] > before[k] for k in ("elapsedSeconds", "calls", "sequences")
            ):
                return status

        after = poll(progress)
        assert before["coverageEnabled"] is after["coverageEnabled"] is False
        assert before["branchesHit"] == after["branchesHit"] == 0


def _check_no_listener(pid):
    # Linux exposes TCP state for the network namespace. Match only this child's sockets.
    proc = Path("/proc") / str(pid)
    if not (proc / "net/tcp").exists():
        return
    descriptors = set()
    for fd in (proc / "fd").iterdir():
        with suppress(FileNotFoundError):  # Closed during enumeration.
            descriptors.add(str(fd.readlink()))
    for table in (proc / "net").glob("tcp*"):
        for row in table.read_text().splitlines()[1:]:
            fields = row.split()
            if fields[3] == "0A":  # TCP_LISTEN
                assert f"socket:[{fields[9]}]" not in descriptors, row


def test_fuzz_without_mcp():
    with launch(port=None, flags=("--timeout", "2")) as c:
        poll(
            lambda: "Fuzzing with 2 workers" in c.output() or c.proc.poll() is not None
        )
        assert c.proc.poll() is None, c.output()
        _check_no_listener(c.proc.pid)
        assert c.proc.wait(timeout=15) == 0, c.output()
        output = c.output()
        assert "MCP server listening" not in output
        assert "[PASSED] Assertion Test: Counter.set(uint256)" in output
        assert (c.directory / "corpus/coverage/lcov.info").is_file()
