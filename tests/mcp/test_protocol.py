"""Check the HTTP and JSON-RPC responses that client libraries normally hide."""

import json

import httpx
import pytest

from harness import PROTOCOL

UNSUPPORTED = "2000-01-01"
SESSIONLESS = "2026-07-28"
CLIENT_INFO = {"name": "conformance", "version": "1"}


@pytest.fixture
def client():
    headers = {"Accept": "application/json, text/event-stream"}
    with httpx.Client(headers=headers, timeout=5, trust_env=False) as http:
        yield http


def _request(client, url, request_id, method, params, expected_status=200):
    message = {"jsonrpc": "2.0", "id": request_id, "method": method, "params": params}
    response = client.post(url, json=message)
    assert response.status_code == expected_status, response.text
    assert response.headers["content-type"].split(";")[0] == "application/json"
    reply = response.json()
    assert reply["jsonrpc"] == "2.0"
    assert reply["id"] == request_id
    assert ("result" in reply) == (expected_status == 200), reply
    assert ("error" in reply) == (expected_status != 200), reply
    return reply


def _handshake(client, url, proposed):
    reply = _request(client, url, 0, "initialize", {
        "protocolVersion": proposed,
        "clientInfo": CLIENT_INFO,
        "capabilities": {},
    })
    result = reply["result"]
    assert result["serverInfo"]["name"] == "medusa"
    assert result["serverInfo"]["version"].strip()
    assert "tools" in result["capabilities"]
    client.headers["MCP-Protocol-Version"] = result["protocolVersion"]
    response = client.post(url, json={"jsonrpc": "2.0", "method": "notifications/initialized"})
    assert response.status_code == 202
    assert response.content == b""
    return result["protocolVersion"]


@pytest.mark.parametrize("proposed, expected", [
    (PROTOCOL, PROTOCOL),
    ("2025-03-26", "2025-03-26"),
    (UNSUPPORTED, PROTOCOL),
])
def test_version_negotiation(campaign, client, proposed, expected):
    assert _handshake(client, campaign.url, proposed) == expected


def test_handshake_and_tool_call(campaign, client):
    url = campaign.url
    _handshake(client, url, PROTOCOL)
    stream = client.get(url, headers={"Accept": "text/event-stream"})
    assert stream.status_code == 405
    assert stream.headers["allow"] == "POST"

    tools = _request(client, url, 1, "tools/list", {})["result"]["tools"]
    assert "status" in {tool["name"] for tool in tools}
    for tool in tools:
        assert tool["inputSchema"]["type"] == "object"
        assert tool["outputSchema"]["type"] == "object"

    params = {"name": "status", "arguments": {}}
    result = _request(client, url, 2, "tools/call", params)["result"]
    assert not result.get("isError"), result
    (item,) = result["content"]
    assert item["type"] == "text"
    assert json.loads(item["text"]) == result["structuredContent"]
    assert result["structuredContent"]["workers"] == 2


def test_unknown_method_after_handshake(campaign, client):
    # The Go SDK rejects an unknown 2025 method before dispatching JSON-RPC.
    _handshake(client, campaign.url, PROTOCOL)
    message = {"jsonrpc": "2.0", "id": 1, "method": "no/such/method"}
    response = client.post(campaign.url, json=message)
    assert response.status_code == 400
    assert response.headers["content-type"].startswith("text/plain")
    assert message["method"] in response.text and "unsupported" in response.text


def _sessionless(client, url, method, version=SESSIONLESS, expected_status=200):
    # From 2026-07-28, each request carries its own protocol and capabilities.
    client.headers["MCP-Protocol-Version"] = version
    client.headers["Mcp-Method"] = method
    params = {"_meta": {
        "io.modelcontextprotocol/protocolVersion": version,
        "io.modelcontextprotocol/clientInfo": CLIENT_INFO,
        "io.modelcontextprotocol/clientCapabilities": {},
    }}
    return _request(client, url, "check-" + method, method, params, expected_status)


def test_sessionless_unknown_method(campaign, client):
    discovery = _sessionless(client, campaign.url, "server/discover")["result"]
    assert {PROTOCOL, SESSIONLESS} <= set(discovery["supportedVersions"])
    error = _sessionless(client, campaign.url, "no/such/method", expected_status=404)["error"]
    assert error["code"] == -32601
    assert error["message"].strip()


def test_sessionless_unsupported_version(campaign, client):
    unknown = "2999-01-01"
    error = _sessionless(client, campaign.url, "tools/list", unknown, expected_status=400)["error"]
    assert error["code"] == -32022
    assert error["data"]["requested"] == unknown
    assert SESSIONLESS in error["data"]["supported"]


@pytest.mark.parametrize("header, value, expected", [
    ("MCP-Protocol-Version", UNSUPPORTED, 400),
    ("Content-Type", "text/plain", 415),
    ("Accept", "application/json", 400),
    ("Host", "example.org", 403),
    ("Origin", "https://example.org", 403),
])
def test_invalid_request_headers(campaign, client, header, value, expected):
    message = {"jsonrpc": "2.0", "id": 1, "method": "tools/list"}
    response = client.post(campaign.url, headers={header: value}, json=message)
    assert response.status_code == expected, response.text
