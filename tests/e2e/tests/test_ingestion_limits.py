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
    # The licensed test cast has no external gateway. Its upstream can fail
    # while decoding the default localhost response. Preserve that failure.
    expected = {451: "LICENSE_UNAVAILABLE", 501: "UNSUPPORTED", 404: "NOT_FOUND", 500: "UPSTREAM_ERROR"}
    assert upstream.status_code in expected
    assert result["isError"]
    assert result["structuredContent"]["code"] == expected[upstream.status_code]
    assert result["structuredContent"]["status"] == upstream.status_code
    if upstream.status_code in (451, 501):
        assert "ingestion gateway" in result["structuredContent"]["message"]
