"""Search for an unused ingestion key name and exercise a separate service account key."""

from datetime import UTC, datetime, timedelta

from fixtures.mcpclient import MCPClient, assert_tool_ok
from fixtures.signoz import SERVICE_ACCOUNT_NAME, SigNoz, mint_key_for_service_account


def test_ingestion_key_search_without_matches(mcp_client: MCPClient, signoz: SigNoz, test_id: str) -> None:
    name = f"absent-{test_id}"
    upstream = signoz.api(
        "GET", "/api/v2/gateway/ingestion_keys/search", params={"name": name, "page": 1, "per_page": 10}
    )
    result = mcp_client.call_tool(
        "signoz_list_ingestion_keys", {"searchText": name, "searchContext": "Check for a duplicate key"}
    )
    if upstream.status_code != 200:
        # A missing license or gateway must not look like permission to issue a new key.
        expected = {451: "LICENSE_UNAVAILABLE", 501: "UNSUPPORTED", 404: "NOT_FOUND", 500: "UPSTREAM_ERROR"}
        assert upstream.status_code in expected
        assert result["isError"]
        assert result["structuredContent"]["code"] == expected[upstream.status_code]
        assert result["structuredContent"]["status"] == upstream.status_code
        return
    assert upstream.json()["data"]["_pagination"]["total"] == 0
    page = assert_tool_ok(result)["structuredContent"]
    assert page["keys"] == []
    assert page["pagination"]["total"] == 0
    assert page["pagination"]["hasMore"] is False


def test_service_account_key_metadata_and_revocation(mcp_client: MCPClient, signoz: SigNoz, test_id: str) -> None:
    __tracebackhide__ = True
    account = signoz.service_account_id
    page = assert_tool_ok(
        mcp_client.call_tool(
            "signoz_list_service_accounts",
            {"filter": f"name = '{SERVICE_ACCOUNT_NAME}'", "searchContext": "Find the test service account"},
        )
    )["structuredContent"]
    assert any(row["id"] == account for row in page["serviceAccounts"])

    def call(tool: str, **args: object) -> dict:
        result = mcp_client.call_tool(tool, {"serviceAccountId": account, "searchContext": tool, **args})
        if secret in str(result):
            raise AssertionError("an API key reached an MCP result")
        return assert_tool_ok(result)["structuredContent"]

    name = f"e2e-key-{test_id}".lower().replace("_", "-")
    secret, key_id = mint_key_for_service_account(signoz.endpoint, signoz.bearer_token, account, name=name)
    try:
        listed = call("signoz_list_service_account_keys")
        assert any(key["id"] == key_id and key["name"] == name for key in listed["keys"])
        fetched = call("signoz_get_service_account_key", id=key_id)
        assert fetched["expiresAt"] == "never"
        expiry = (datetime.now(UTC) + timedelta(days=1)).replace(microsecond=0)
        updated = call("signoz_update_service_account_key", id=key_id, name=f"{name}-new", expiresAt=expiry.isoformat())
        assert updated["name"] == f"{name}-new"
        assert datetime.fromisoformat(updated["expiresAt"]) == expiry
        assert call("signoz_revoke_service_account_key", id=key_id)["revoked"]
        assert all(key["id"] != key_id for key in call("signoz_list_service_account_keys")["keys"])
    finally:
        path = f"/api/v1/service_accounts/{account}/keys"
        response = signoz.api("GET", path)
        assert response.status_code == 200
        if any(key["id"] == key_id for key in response.json()["data"]):
            assert signoz.api("DELETE", f"{path}/{key_id}").status_code == 204
            assert all(key["id"] != key_id for key in signoz.api("GET", path).json()["data"])
