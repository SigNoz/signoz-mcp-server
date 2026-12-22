"""Exercise policy routing without sending a notification."""

from fixtures.mcpclient import MCPClient, assert_tool_ok
from fixtures.results import first_block_json
from fixtures.seeded import channel_gone, create_channel, delete_channel


def test_notification_policy_lifecycle(mcp_client: MCPClient, test_id: str) -> None:
    def call(tool: str, **args: object) -> dict:
        return first_block_json(assert_tool_ok(mcp_client.call_tool(tool, {"searchContext": tool, **args})))

    def listed() -> list[dict]:
        return call("signoz_list_notification_policies")["policies"]

    name = f"mcp-policy-{test_id}".lower().replace("_", "-")
    channels = [f"{name}-z", f"{name}-a"]
    ids = []
    policy_id = ""
    try:
        for channel in channels:
            ids.append(
                create_channel(mcp_client, channel, {"kind": "webhook", "spec": {"url": "http://example.invalid"}})
            )
        routing = {"name": name, "expression": f'group == "{name}"', "channels": channels}
        created = call("signoz_create_notification_policy", **routing, description="keep", tags=["z", "a"])
        policy_id = created["id"]
        assert created["channels"] == channels
        assert any(p["id"] == policy_id and p["expression"] == routing["expression"] for p in listed())
        routing["expression"] += ' && tier == "api"'
        routing["channels"] = channels[::-1]
        saved = call("signoz_update_notification_policy", id=policy_id, **routing)
        fetched = call("signoz_get_notification_policy", id=policy_id)
        for key, value in {**routing, "description": "keep", "tags": ["z", "a"]}.items():
            assert saved[key] == fetched[key] == value
        removed = call("signoz_delete_notification_policy", id=policy_id)
        assert removed["deleted"] and all(p["id"] != policy_id for p in listed())
        policy_id = ""
    finally:
        for policy in listed():
            if policy["id"] == policy_id or policy["name"] == name:
                call("signoz_delete_notification_policy", id=policy["id"])
        for channel_id in ids:
            delete_channel(mcp_client, channel_id)
            assert channel_gone(mcp_client, channel_id)
