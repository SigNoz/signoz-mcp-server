"""Compare the gateway boundary in both licensed and unlicensed test stacks."""

from fixtures.mcpclient import MCPClient, assert_tool_ok
from fixtures.signoz import SigNoz


def test_gateway_availability_is_not_an_empty_limit_list(mcp_client: MCPClient, signoz: SigNoz) -> None:
    key_id = "019947a7-f200-7000-8000-000000000001"
    upstream = signoz.api("GET", f"/api/v2/gateway/ingestion_keys/{key_id}/limits")
    result = mcp_client.call_tool(
        "signoz_list_ingestion_limits",
        {"keyId": key_id, "searchContext": "Check this key's limits"},
    )
    if upstream.status_code == 200:
        limits = upstream.json()["data"]
        assert assert_tool_ok(result)["structuredContent"]["limits"] == ([] if limits is None else limits)
        return
    check_gateway_error(upstream.status_code, result)


def test_ingestion_key_search_without_matches(mcp_client: MCPClient, signoz: SigNoz, test_id: str) -> None:
    name = f"absent-{test_id}"
    upstream = signoz.api(
        "GET", "/api/v2/gateway/ingestion_keys/search", params={"name": name, "page": 1, "per_page": 10}
    )
    result = mcp_client.call_tool(
        "signoz_list_ingestion_keys", {"searchText": name, "searchContext": "Check for an existing exporter key"}
    )
    if upstream.status_code != 200:
        check_gateway_error(upstream.status_code, result)
        return
    assert upstream.json()["data"]["_pagination"]["total"] == 0
    page = assert_tool_ok(result)["structuredContent"]
    assert page["keys"] == []
    assert page["pagination"]["total"] == 0
    assert page["pagination"]["hasMore"] is False


def check_gateway_error(status: int, result: dict) -> None:
    # The licensed test cast has no external gateway. Its upstream can fail
    # while decoding the default localhost response. Preserve that failure.
    expected = {451: "LICENSE_UNAVAILABLE", 501: "UNSUPPORTED", 404: "NOT_FOUND", 500: "UPSTREAM_ERROR"}
    assert status in expected
    assert result["isError"]
    assert result["structuredContent"]["code"] == expected[status]
    assert result["structuredContent"]["status"] == status
    if status in (451, 501):
        assert "ingestion gateway" in result["structuredContent"]["message"]
