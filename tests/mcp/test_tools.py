"""Exercise the tools against a running campaign and stop an isolated one."""

import socket
from concurrent.futures import ThreadPoolExecutor
from threading import Barrier

import pytest

from harness import SOURCE, call, launch, poll, rpc, tool_error

READ_TOOLS = ("status", "tests", "target", "show_coverage", "dump_lcov")
CONTROL_TOOLS = (
    "stop",
    "sample",
    "inject_fuzz_transactions",
    "clear_fuzz_priorities",
    "reload_corpus",
)


def test_tool_list(campaign):
    result = rpc(campaign, "tools/list")
    tools = result["tools"]
    assert not result.get("nextCursor")
    expected = (*READ_TOOLS, "execute_sequence", *CONTROL_TOOLS)
    assert sorted(tool["name"] for tool in tools) == sorted(expected)
    for tool in tools:
        assert tool["description"].strip()
        assert tool["annotations"]["readOnlyHint"] is (tool["name"] not in CONTROL_TOOLS)
        if tool["name"] == "stop":
            assert tool["annotations"]["destructiveHint"] is True


def test_status_advances(campaign):
    before = call(campaign, "status")

    def progress():
        status = call(campaign, "status")
        if (
            status["calls"] > before["calls"]
            and status["sequences"] > before["sequences"]
            and status["branchesHit"] > 0
        ):
            return status

    status = poll(progress)
    assert status["elapsedSeconds"] > before["elapsedSeconds"] >= 0
    assert status["calls"] >= status["sequences"] > 0
    assert status["coverageEnabled"] is True
    assert status["workers"] == 2
    assert status["testLimit"] == 0
    assert status["priorityActive"] is False
    assert status["prioritySelections"] == 0
    assert status["samples"] == []


def test_registered_tests_and_confirmed_failure(campaign):
    poll(lambda: call(campaign, "status")["failedTests"] > 0)
    tests = call(campaign, "tests")["tests"]
    assert [test["id"] for test in tests] == [
        "ASSERTION-Counter-set(uint256)",
        "PROPERTY-Counter-property-false()",
        "PROPERTY-Counter-property-true()",
    ]
    assert [(test["name"], test["failed"]) for test in tests] == [
        ("Assertion Test: Counter.set(uint256)", False),
        ("Property Test: Counter.property_false()", True),
        ("Property Test: Counter.property_true()", False),
    ]
    status = call(campaign, "status")
    assert status["registeredTests"] == len(tests)
    assert status["failedTests"] == 1


def test_target_includes_excluded_methods(campaign):
    (target,) = call(campaign, "target")["targets"]
    assert target["name"] == "Counter"
    assert target["signatures"] == [
        "property_false()",
        "property_true()",
        "set(uint256)",
        "untouched()",
    ]


def test_source_lines_and_live_lcov(campaign):
    lines = [line.strip() for line in SOURCE.read_text().splitlines()]
    setter = lines.index("value = next;") + 1
    untouched = lines.index("return value + 1;") + 1

    def reached_setter():
        (file,) = call(campaign, "show_coverage")["files"]
        if setter in file["coveredLines"]:
            return file

    file = poll(reached_setter)
    assert file["path"] == SOURCE.name
    covered, uncovered = file["coveredLines"], file["uncoveredLines"]
    assert untouched in uncovered
    assert covered == sorted(set(covered))
    assert uncovered == sorted(set(uncovered))
    assert set(covered).isdisjoint(uncovered)
    assert all(1 <= line <= len(lines) for line in covered + uncovered)
    assert call(campaign, "show_coverage", {"file": file["path"]})["files"] == [file]

    def lcov_hits():
        report = call(campaign, "dump_lcov")["lcov"].splitlines()
        assert report[:2] == ["TN:", f"SF:{file['path']}"]
        assert report[-1] == "end_of_record"
        hits = {}
        for row in report:
            if row.startswith("DA:"):
                line, count = map(int, row[3:].split(","))
                hits[line] = count
        assert hits.keys() == set(covered + uncovered)
        assert hits[untouched] == 0
        return hits[setter]

    initial = lcov_hits()
    assert initial > 0
    poll(lambda: lcov_hits() > initial)


@pytest.mark.parametrize(
    "tool, arguments, message",
    [
        ("show_coverage", {"file": f"./{SOURCE.name}"}, "unknown coverage file"),
        ("show_coverage", {"file": 42}, "file"),
        ("status", {"extra": True}, "extra"),
    ],
)
def test_tool_errors(campaign, tool, arguments, message):
    assert message in tool_error(campaign, tool, arguments)


def test_concurrent_reads_during_fuzzing(campaign):
    start = Barrier(len(READ_TOOLS), timeout=5)

    def read(name):
        start.wait()
        return call(campaign, name)

    with ThreadPoolExecutor(max_workers=len(READ_TOOLS)) as pool:

        def read_batch():
            results = dict(zip(READ_TOOLS, pool.map(read, READ_TOOLS)))
            status = results["status"]
            assert status["registeredTests"] == len(results["tests"]["tests"])
            assert results["target"]["targets"][0]["name"] == "Counter"
            path = results["show_coverage"]["files"][0]["path"]
            assert f"SF:{path}" in results["dump_lcov"]["lcov"].splitlines()
            return status["calls"]

        before = read_batch()
        poll(lambda: read_batch() > before)


def test_stop_acknowledged_and_listener_closed():
    with launch() as isolated:
        invalid = {"name": "stop", "arguments": {"force": True}}
        assert rpc(isolated, "tools/call", invalid)["isError"] is True
        before = call(isolated, "status")["calls"]
        poll(lambda: call(isolated, "status")["calls"] > before)
        assert call(isolated, "stop")["stopRequested"] is True
        assert isolated.proc.wait(timeout=15) == 0, isolated.output()
        with socket.socket() as client:
            client.settimeout(2)
            with pytest.raises(ConnectionRefusedError):
                client.connect(("127.0.0.1", isolated.port))
