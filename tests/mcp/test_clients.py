"""Replay Echidna's observed Codex handshake and exercise the official Python SDK."""

import asyncio
import json
from itertools import count

import httpx
from mcp import ClientSession
from mcp.client.streamable_http import streamable_http_client

from harness import PROTOCOL, poll


def _calls(status, text):
    assert json.loads(text) == status
    assert status["workers"] == 2
    assert status["registeredTests"] == 3
    assert status["coverageEnabled"] is True
    assert status["calls"] >= status["sequences"] >= 0
    return status["calls"]


def test_codex_rmcp_handshake_replay(campaign):
    headers = {"Accept": "application/json, text/event-stream"}
    with httpx.Client(headers=headers, timeout=5, trust_env=False) as client:
        ids = count()

        def request(method, params=None):
            body = {"jsonrpc": "2.0", "id": next(ids), "method": method}
            if params is not None:
                body["params"] = params
            response = client.post(campaign.url, json=body)
            assert response.status_code == 200, response.text
            reply = response.json()
            assert reply["id"] == body["id"] and "error" not in reply, reply
            return reply["result"]

        # Match the Codex client observed in Echidna's test_mcp_codex.py.
        init = request("initialize", {
            "protocolVersion": "2025-06-18",
            "capabilities": {"roots": {"listChanged": True}},
            "clientInfo": {"name": "codex", "version": "0"},
        })
        assert init["protocolVersion"] == "2025-06-18"
        assert init["serverInfo"]["name"] == "medusa"
        client.headers["MCP-Protocol-Version"] = init["protocolVersion"]
        note = client.post(campaign.url, json={"jsonrpc": "2.0", "method": "notifications/initialized"})
        assert note.status_code == 202 and note.content == b""
        stream = client.get(campaign.url, headers={"Accept": "text/event-stream"})
        assert stream.status_code == 405
        assert "status" in {tool["name"] for tool in request("tools/list")["tools"]}

        def calls():
            result = request("tools/call", {"name": "status", "arguments": {}})
            assert not result.get("isError"), result
            return _calls(result["structuredContent"], result["content"][0]["text"])

        before = calls()
        poll(lambda: calls() > before)


def test_python_mcp_sdk_session(campaign):
    async def exercise():
        async with streamable_http_client(campaign.url) as (read, write, _):
            async with ClientSession(read, write) as session:
                init = await session.initialize()
                assert init.protocolVersion == PROTOCOL
                assert init.serverInfo.name == "medusa"
                tools = await session.list_tools()
                assert "status" in {tool.name for tool in tools.tools}

                async def calls():
                    result = await session.call_tool("status", {})
                    assert not result.isError, result
                    return _calls(result.structuredContent, result.content[0].text)

                before = await calls()
                while await calls() <= before:
                    await asyncio.sleep(0.05)

    asyncio.run(asyncio.wait_for(exercise(), timeout=15))
