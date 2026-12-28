"""Exercise live priority changes and observations across worker resets."""

from concurrent.futures import ThreadPoolExecutor
from threading import Barrier

import pytest

from harness import call, launch, poll, tool_error


@pytest.fixture
def steering():
    # Avoid replaying previous selections through the coverage corpus.
    with launch(steering=True, coverage=False, worker_reset_limit=2) as c:
        try:
            yield c
        finally:
            if c.proc.poll() is None:
                call(c, "clear_fuzz_priorities")
                call(c, "sample", {"function": "off"})


def wait_for(c, counter, minimum):
    def progress():
        status = call(c, "status")
        if status[counter] >= minimum:
            return status

    return poll(progress)


def test_ordered_priorities_across_resets_and_clear(steering):
    c = steering
    call(c, "sample", {"function": "check"})
    precise = 9007199254740993
    plan = [
        {"contract": "Steering", "function": "set(uint256)", "args": [precise]},
        {"function": "check"},
        {"function": "set", "args": [str(precise)]},
        {"function": "check()"},
    ]
    assert call(c, "inject_fuzz_transactions", {"transactions": plan}) == {
        "workers": 2, "priorityActive": True, "prioritySelections": 0,
    }
    status = wait_for(c, "prioritySelections", 32)
    assert status["priorityActive"] is True
    # Each selected sequence must make both checks succeed. At most one
    # selection per worker can still be executing when status is read.
    completed = status["prioritySelections"] - status["workers"]
    (check,) = status["samples"]
    assert check["returns"] >= 2 * completed
    assert check["returnRange"] == {"min": str(precise), "max": str(precise)}
    assert status["sequences"] >= 2 * completed  # Ordinary turns between selections.

    cleared = call(c, "clear_fuzz_priorities")
    assert cleared["workers"] == 2
    assert cleared["priorityActive"] is False
    assert cleared["prioritySelections"] >= status["prioritySelections"]
    assert call(c, "clear_fuzz_priorities") == cleared
    before = call(c, "status")
    after = wait_for(c, "sequences", before["sequences"] + 32)
    assert after["priorityActive"] is False
    assert after["prioritySelections"] == cleared["prioritySelections"]


def test_wildcards_and_concurrent_samples(steering):
    c = steering
    enabled = call(c, "sample", {"function": "choose", "contract": "Steering"})
    assert enabled == {
        "enabled": True, "workers": 2, "contract": "Steering", "function": "choose(bool)",
    }
    call(c, "sample", {"function": "fail()"})
    # Include both endpoints so the expected range never depends on a lucky draw.
    plan = [{"function": "choose", "args": [value]} for value in (None, False, True)]
    plan.append({"function": "fail"})
    call(c, "inject_fuzz_transactions", {"transactions": plan})
    first = wait_for(c, "prioritySelections", 32)
    assert call(c, "sample", {"function": "choose(bool)"}) == enabled
    start = Barrier(3, timeout=5)

    def read(_):
        start.wait()
        return call(c, "status")

    with ThreadPoolExecutor(max_workers=3) as pool:
        for status in pool.map(read, range(3)):
            choice, failure = status["samples"]
            completed = status["prioritySelections"] - status["workers"]
            assert choice["function"] == "choose(bool)"
            assert choice["calls"] >= first["samples"][0]["calls"]
            assert choice["returns"] == choice["calls"] >= 3 * completed
            assert choice["reverts"] == 0
            assert choice["returnRange"] == {"min": "3", "max": "11"}
            assert choice["recentReverts"] == []
            assert failure["function"] == "fail()"
            assert failure["reverts"] == failure["calls"] >= completed
            assert failure["returns"] == 0
            assert failure["recentReverts"] == ["steering failure"] * 5
            assert "returnRange" not in failure
            assert choice["calls"] + failure["calls"] <= status["calls"]

    for _ in range(2):
        assert call(c, "sample", {"function": "off"}) == {"enabled": False, "workers": 2}
    stopped = call(c, "status")
    assert stopped["samples"] == []
    later = wait_for(c, "sequences", stopped["sequences"] + 32)
    assert later["samples"] == []
    assert call(c, "sample", {"function": "choose"}) == enabled
    plan = [{"function": "choose", "args": [None]}] * 4
    replaced = call(c, "inject_fuzz_transactions", {"transactions": plan})
    assert replaced["prioritySelections"] >= later["prioritySelections"]
    fresh = wait_for(c, "prioritySelections", replaced["prioritySelections"] + 32)
    (choice,) = fresh["samples"]
    selected = fresh["prioritySelections"] - replaced["prioritySelections"]
    assert choice["returns"] >= 4 * (selected - fresh["workers"])
    # A worker may have incremented the campaign total just before observing.
    assert choice["calls"] <= fresh["calls"] - later["calls"] + fresh["workers"]


def test_rejected_controls_preserve_active_plan_and_samples(steering):
    c = steering
    call(c, "sample", {"function": "fail"})
    fail = {"function": "fail"}
    call(c, "inject_fuzz_transactions", {"transactions": [fail] * 4})
    for plan, message in [
        ([], "1 to 4"),
        ([fail] * 5, "1 to 4"),
        ([fail, {"function": "missing"}], "unknown function"),
        ([{"function": "get"}], "excluded"),
        ([{"function": "set"}], "expected 1"),
        ([{"function": "set", "args": [str(2**256)]}], "out of range"),
        ([{"function": "choose", "args": [1]}], "boolean"),
    ]:
        assert message in tool_error(c, "inject_fuzz_transactions", {"transactions": plan})
    assert "transactions" in tool_error(c, "inject_fuzz_transactions", {"transactions": "bad"})
    assert "extra" in tool_error(c, "clear_fuzz_priorities", {"extra": True})
    assert "ambiguous" in tool_error(c, "sample", {"function": "overloaded"})
    assert "unknown" in tool_error(c, "sample", {"function": "missing"})
    assert "omit contract" in tool_error(c, "sample", {"contract": "Steering", "function": "off"})

    before = call(c, "status")
    after = wait_for(c, "prioritySelections", before["prioritySelections"] + 32)
    assert after["priorityActive"] is True
    (failure,) = after["samples"]
    assert failure["function"] == "fail()"
    assert failure["reverts"] >= 4 * (after["prioritySelections"] - after["workers"])
