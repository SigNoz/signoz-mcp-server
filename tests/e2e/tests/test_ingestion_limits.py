"""The pinned self-hosted deployment lacks an active gateway license."""

from fixtures.mcpclient import MCPClient


def test_unlicensed_gateway_is_not_an_empty_limit_list(mcp_client: MCPClient) -> None:
    result = mcp_client.call_tool(
        "signoz_list_ingestion_limits",
        {"keyId": "019947a7-f200-7000-8000-000000000001", "searchContext": "Check this key's limits"},
    )
    assert result["isError"]
    assert result["structuredContent"]["code"] == "LICENSE_UNAVAILABLE"
    assert result["structuredContent"]["status"] == 451
    assert "ingestion gateway" in result["structuredContent"]["message"]
