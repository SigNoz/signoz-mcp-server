"""Read back direct and policy routing without contacting the provider."""

from contextlib import ExitStack

from e2e.tests.test_alerts import create_rule, delete_rule, threshold_rule
from fixtures.mcpclient import MCPClient, assert_tool_ok
from fixtures.results import first_block_json
from fixtures.seeded import channel_gone, create_channel, delete_channel
from fixtures.signoz import SigNoz
from fixtures.webhooksink import WebhookSink


def test_alert_routes_are_read_only(
    mcp_client: MCPClient, signoz: SigNoz, test_id: str, local_webhook_sink: WebhookSink
) -> None:
    name = f"mcp-route-{test_id}".lower().replace("_", "-")

    def route(rule_id: str) -> dict:
        args = {"id": rule_id, "labels": {"service.name": name}, "searchContext": "where would this group page?"}
        return first_block_json(assert_tool_ok(mcp_client.call_tool("signoz_get_alert_route", args)))

    def remove_policy(policy_id: str) -> None:
        signoz.api("DELETE", f"/api/v1/route_policies/{policy_id}").raise_for_status()

    with ExitStack() as cleanup:
        channel = create_channel(mcp_client, name, {"kind": "webhook", "spec": {"url": local_webhook_sink.url}})
        cleanup.callback(delete_channel, mcp_client, channel)
        direct = threshold_rule(f"{name}-direct", channels=[name])
        direct["disabled"] = True
        direct["condition"].update({"alertOnAbsent": True, "absentFor": 5})
        direct_id = create_rule(mcp_client, direct)
        cleanup.callback(delete_rule, mcp_client, direct_id)
        routed = route(direct_id)
        assert routed["disabled"] and routed["mode"] == "direct"
        assert routed["thresholds"][0]["channels"] == routed["noData"]["channels"] == [name]
        assert routed["delivery"]["status"] == "unknown"

        policy = {"name": name, "expression": f'service.name == "{name}" && severity == "warning"', "channels": [name]}
        created = signoz.api("POST", "/api/v1/route_policies", json=policy)
        created.raise_for_status()
        policy_id = created.json()["data"]["id"]
        cleanup.callback(remove_policy, policy_id)
        rule = threshold_rule(f"{name}-policy")
        rule["disabled"] = True
        rule["condition"].update({"alertOnAbsent": True, "absentFor": 5})
        policy_rule_id = create_rule(mcp_client, rule)
        cleanup.callback(delete_rule, mcp_client, policy_rule_id)
        routed = route(policy_rule_id)
        assert routed["mode"] == "policy"
        assert name in routed["thresholds"][0]["channels"]
        assert policy_id in {item["id"] for item in routed["thresholds"][0]["matchedPolicies"]}
        assert name not in routed["noData"]["channels"]
        assert local_webhook_sink.captured_requests() == []
    assert channel_gone(mcp_client, channel)
