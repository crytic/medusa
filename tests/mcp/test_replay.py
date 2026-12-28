"""Check live sequence isolation and disk imports against a local deployment."""

import json

import pytest

from harness import STEERING, call, launch, poll, tool_error


@pytest.fixture
def setter_campaign():
    # A single straight-line method reaches full worker coverage on the first
    # call, so we can compare coverage and disk contents while fuzzing continues.
    config = {
        "workers": 1,
        "testing": {"targetFunctionSignatures": ["Steering.set(uint256)"]},
        "blockNumberDelayMax": 4,
        "blockTimestampDelayMax": 16,
    }
    with launch(steering=True, fuzzing=config) as c:
        poll(lambda: call(c, "status")["sequences"] >= 8)
        yield c


def test_replay_order_logs_trace_and_isolation(setter_campaign):
    c = setter_campaign
    call(c, "sample", {"function": "get"})
    before = call(c, "status")
    assert before["samples"][0]["calls"] == 0
    coverage = call(c, "show_coverage")
    lines = [line.strip() for line in STEERING.read_text().splitlines()]
    assert lines.index("return value;") + 1 in coverage["files"][0]["uncoveredLines"]

    value = 9007199254740993
    word = f"0x{value:064x}"
    transactions = [
        {"contract": "Steering", "function": "set", "args": [value]},
        {"function": "check()"},
        {"function": "nested"},
    ]
    reply = call(c, "execute_sequence", {"transactions": transactions, "trace": True})
    assert "failedIndex" not in reply
    rows = reply["results"]
    assert [row["function"] for row in rows] == ["set(uint256)", "check()", "nested()"]
    for row in rows:
        assert row["contract"] == "Steering"
        assert row["success"] is True and row["gasUsed"] > 0
    setter, check, nested = rows
    assert setter["returnData"] == "0x"
    target = setter["trace"][0]["to"]
    assert setter["logs"] == [{
        "address": target,
        "event": "Set",
        "topics": ["0xdf7a95aebff315db1b7716215d602ab537373cdb769232aae6055c06e798425b"],
        "data": word,
    }]
    for row in (check, nested):
        assert row["returnData"] == word
        assert row["returnValues"] == [str(value)]
        assert row["logs"] == []
    outer, inner = nested["trace"]
    assert outer == {
        "depth": 0, "from": setter["trace"][0]["from"], "to": target, "selector": "0x4ce2d543",
    }
    assert inner == {"depth": 1, "from": target, "to": target, "selector": "0x6d4ce63c"}

    # A second replay starts from zero and stops before the trailing setter.
    fresh = [{"function": "get"}, {"function": "check"}, transactions[0]]
    reply = call(c, "execute_sequence", {"transactions": fresh})
    assert reply["failedIndex"] == 1
    getter, failure = reply["results"]
    assert getter["returnValues"] == ["0"]
    assert failure["success"] is False and failure["revertReason"] == "wrong order"
    assert "trace" not in getter and "trace" not in failure
    after = call(c, "status")
    assert after["samples"] == before["samples"]
    assert after["branchesHit"] == before["branchesHit"]
    assert call(c, "show_coverage") == coverage
    assert call(c, "reload_corpus")["total"] == 1


def test_replay_invalid_arguments_and_first_revert():
    with launch(steering=True) as c:
        for txs, message in [
            ([], "1 to 32"),
            ([{"function": "get"}] * 33, "1 to 32"),
            ([{"function": "set", "args": [None]}], "null"),
            ([{"function": "overloaded", "args": [True]}], "ambiguous"),
            ([{"function": "get", "from": "0x1"}], "from"),
        ]:
            assert message in tool_error(c, "execute_sequence", {"transactions": txs})
        txs = [{"function": "fail"}, {"function": "get"}]
        reply = call(c, "execute_sequence", {"transactions": txs})
        assert reply["failedIndex"] == 0
        (failure,) = reply["results"]
        assert failure["success"] is False and failure["revertReason"] == "steering failure"


def test_replay_controls_disabled_with_ffi():
    with launch(steering=True, fuzzing={"chainConfig": {"cheatCodes": {"enableFFI": True}}}) as c:
        plan = {"transactions": [{"function": "set", "args": ["1"]}]}
        for tool in ("execute_sequence", "inject_fuzz_transactions"):
            assert "FFI" in tool_error(c, tool, plan)
        assert "FFI" in tool_error(c, "reload_corpus")
        assert call(c, "status")["priorityActive"] is False


def test_reload_native_files_without_replay_or_writes(setter_campaign):
    c = setter_campaign
    directory = c.directory / "corpus" / "call_sequences"
    (source,) = directory.glob("*.json")
    (element,) = json.loads(source.read_bytes())
    assert "path" in tool_error(c, "reload_corpus", {"path": "other"})
    assert call(c, "reload_corpus") == {"added": 0, "total": 1, "skipped": 1, "invalid": 0}

    # Vary only a native delay, always within the campaign limits.
    delays = [n for n in range(4, 17) if n != element["blockTimestampDelay"]]
    for i in range(4):
        seed = [dict(element, blockTimestampDelay=delays[i])]
        (directory / f"new-{i}.json").write_text(json.dumps(seed))
    (directory / "copy.json").write_bytes(source.read_bytes())
    (directory / "duplicate.json").write_bytes((directory / "new-0.json").read_bytes())
    (directory / "broken.json").write_text("[")
    invalid = dict(element, call=dict(element["call"], data="0x"))
    (directory / "incompatible.json").write_text(json.dumps([invalid]))

    def snapshot():
        return {p.name: (p.read_bytes(), p.stat().st_mtime_ns) for p in directory.glob("*.json")}

    files = snapshot()
    assert call(c, "reload_corpus") == {"added": 4, "total": 5, "skipped": 3, "invalid": 2}
    assert call(c, "reload_corpus") == {"added": 0, "total": 5, "skipped": 7, "invalid": 2}
    assert snapshot() == files
    # A repaired file is eligible again. Previously imported names stay known.
    for index, name in enumerate(("broken.json", "new-1.json"), start=4):
        seed = [dict(element, blockTimestampDelay=delays[index])]
        (directory / name).write_text(json.dumps(seed))
    files = snapshot()
    assert call(c, "reload_corpus") == {"added": 1, "total": 6, "skipped": 7, "invalid": 1}

    # Normal mutations fill all four slots. Replaying four one-call seeds as
    # startup sequences would leave a deficit even with one sequence in flight.
    start = call(c, "status")["sequences"]
    poll(lambda: call(c, "status")["sequences"] >= start + 16)
    status = call(c, "status")
    assert status["calls"] >= 4 * status["sequences"]
    assert call(c, "stop")["stopRequested"] is True
    assert c.proc.wait(timeout=15) == 0, c.output()
    assert snapshot() == files


@pytest.mark.parametrize("config", [{"coverage": False}, {"fuzzing": {"corpusDirectory": ""}}])
def test_reload_requires_persistent_coverage(config):
    with launch(steering=True, **config) as c:
        assert "coverage and a configured corpus directory" in tool_error(c, "reload_corpus")
