"""Alert-rule contract against real SigNoz — the taught v2alpha1 authoring flow.

The MCP server forwards alert payloads verbatim; SigNoz is the only validator.
These tests pin the claims the tool descriptions and signoz://alert resources
publish against the pinned release: the explicit v2alpha1 payload the
instructions teach round-trips through create/get/update/delete, SigNoz rejects
direct routing to a channel that does not exist, and the history endpoint keeps
the items/total envelope the completeness note parses.
"""

import time
from contextlib import ExitStack
from copy import deepcopy

from fixtures.mcpclient import MCPClient, assert_tool_ok
from fixtures.results import first_block_json, first_text_block, note_blocks, result_code
from fixtures.telemetry import seed_metrics, wait_for

SERVER_POPULATED_FIELDS = ("id", "state", "createdAt", "updatedAt", "createdBy", "updatedBy", "webUrl")


def threshold_rule(name: str, *, alert_type: str = "METRIC_BASED_ALERT", channels: list | None = None) -> dict:
    """A minimal explicit v2alpha1 threshold rule, as the instructions teach it.

    Policy routing (usePolicy=true) keeps the rule channel-free; passing
    channels switches the tier to direct routing instead.
    """
    tier: dict = {"name": "warning", "op": "above", "matchType": "at_least_once", "target": 99}
    notification_settings: dict = {"usePolicy": True}
    if channels is not None:
        tier["channels"] = channels
        notification_settings = {"usePolicy": False}
    return {
        "alert": name,
        "alertType": alert_type,
        "ruleType": "threshold_rule",
        "schemaVersion": "v2alpha1",
        "labels": {"severity": "warning"},
        "condition": {
            "compositeQuery": {
                "queryType": "builder",
                "panelType": "graph",
                "queries": [
                    {
                        "type": "builder_query",
                        "spec": {
                            "name": "A",
                            "signal": "metrics",
                            "stepInterval": 60,
                            "aggregations": [
                                {"metricName": "system.cpu.time", "timeAggregation": "rate", "spaceAggregation": "sum"}
                            ],
                        },
                    }
                ],
            },
            "selectedQueryName": "A",
            "thresholds": {"kind": "basic", "spec": [tier]},
        },
        "evaluation": {"kind": "rolling", "spec": {"evalWindow": "5m", "frequency": "1m"}},
        "notificationSettings": notification_settings,
    }


def create_rule(client: MCPClient, rule: dict) -> str:
    result = client.call_tool("signoz_create_alert", {"searchContext": f"create alert {rule['alert']}", **rule})
    assert_tool_ok(result)
    payload = first_block_json(result)
    rule_id = (payload.get("data") or {}).get("id")
    assert isinstance(rule_id, str) and rule_id, f"create_alert returned no rule id: {payload}"
    return rule_id


def delete_rule(client: MCPClient, rule_id: str) -> None:
    assert_tool_ok(client.call_tool("signoz_delete_alert", {"searchContext": f"delete rule {rule_id}", "id": rule_id}))


def listed_rule_names(client: MCPClient) -> set:
    result = client.call_tool("signoz_list_alert_rules", {"searchContext": "list alert rules", "limit": "1000"})
    assert_tool_ok(result)
    payload = first_block_json(result)
    data = payload.get("data")
    assert isinstance(data, list), f"list_alert_rules envelope drifted: {payload}"
    return {r.get("alert") for r in data if isinstance(r, dict)}


def test_alert_crud_round_trip(mcp_client: MCPClient, test_id: str) -> None:
    """The explicit v2alpha1 payload the instructions teach survives create/get/update/delete."""
    name = f"mcp-e2e-{test_id}"
    rule_id = create_rule(mcp_client, threshold_rule(name))
    try:
        fetched = assert_tool_ok(
            mcp_client.call_tool("signoz_get_alert", {"searchContext": f"get rule {name}", "id": rule_id})
        )
        rule = first_block_json(fetched).get("data")
        assert isinstance(rule, dict), f"get_alert envelope drifted: {fetched}"
        assert rule.get("alert") == name
        assert rule.get("alertType") == "METRIC_BASED_ALERT"
        assert rule.get("schemaVersion") == "v2alpha1", f"schemaVersion did not round-trip: {rule.get('schemaVersion')}"
        by_alias = assert_tool_ok(
            mcp_client.call_tool("signoz_get_alert", {"searchContext": f"get rule {name} by alias", "ruleId": rule_id})
        )
        assert first_block_json(by_alias)["data"].get("alert") == name, "the legacy ruleId alias read another rule"

        # Alert updates replace the entire rule.
        updated = {k: v for k, v in rule.items() if k not in SERVER_POPULATED_FIELDS}
        updated["description"] = "updated by e2e"
        result = mcp_client.call_tool(
            "signoz_update_alert", {"searchContext": f"update rule {name}", "id": rule_id, **updated}
        )
        assert_tool_ok(result)

        invalid = deepcopy(updated)
        for queries in (None, []):
            invalid["condition"]["compositeQuery"]["queries"] = queries
            rejected = mcp_client.call_tool(
                "signoz_update_alert", {"searchContext": "replace the query list", "id": rule_id, **invalid}
            )
            assert rejected.get("isError"), "SigNoz saved an alert without a query"
            assert result_code(rejected) == "VALIDATION_FAILED", first_text_block(rejected)[:300]

        refetched = assert_tool_ok(
            mcp_client.call_tool("signoz_get_alert", {"searchContext": f"re-get rule {name}", "id": rule_id})
        )
        saved = first_block_json(refetched)["data"]
        assert saved.get("description") == "updated by e2e"
        assert saved["condition"]["compositeQuery"]["queries"] == updated["condition"]["compositeQuery"]["queries"]
    finally:
        delete_rule(mcp_client, rule_id)
    assert name not in listed_rule_names(mcp_client), f"deleted rule {name} still listed"


def test_create_alert_unknown_channel_rejected(mcp_client: MCPClient, test_id: str) -> None:
    """SigNoz rejects direct routing to a channel that does not exist, as the descriptions teach."""
    name = f"mcp-e2e-{test_id}-ghost-channel"
    result = mcp_client.call_tool(
        "signoz_create_alert",
        {
            "searchContext": "create an alert routed to a channel that does not exist",
            **threshold_rule(name, channels=["mcp-e2e-no-such-channel"]),
        },
    )
    if not result.get("isError", False):
        leaked = (first_block_json(result).get("data") or {}).get("id")
        if isinstance(leaked, str) and leaked:
            delete_rule(mcp_client, leaked)
        raise AssertionError(f"SigNoz accepted an unknown channel: {first_text_block(result)[:300]}")
    body = first_text_block(result)
    assert body.startswith("SigNoz API error:"), f"channel rejection lost the uniform prefix: {body!r}"
    assert "mcp-e2e-no-such-channel" in body, f"rejection does not name the unknown channel: {body!r}"
    assert name not in listed_rule_names(mcp_client), "rejected rule was persisted anyway"

    # Go durations for evaluation windows have no day unit.
    day_window = threshold_rule(f"{name}-day-window")
    day_window["evaluation"] = {"kind": "rolling", "spec": {"evalWindow": "1d", "frequency": "1m"}}
    rejected = mcp_client.call_tool(
        "signoz_create_alert", {"searchContext": "create an alert over one day", **day_window}
    )
    if not rejected.get("isError", False):
        leaked = (first_block_json(rejected).get("data") or {}).get("id")
        if isinstance(leaked, str) and leaked:
            delete_rule(mcp_client, leaked)
        raise AssertionError(f"SigNoz accepted a 1d window: {first_text_block(rejected)[:300]}")
    assert 'unknown unit "d"' in first_text_block(rejected), first_text_block(rejected)[:300]


def test_alert_history_envelope(mcp_client: MCPClient, test_id: str) -> None:
    """History keeps the data.items/total envelope the completeness note parses (empty timeline is fine).

    SigNoz validates order itself, so both taught values are sent.
    """
    name = f"mcp-e2e-{test_id}-history"
    rule_id = create_rule(mcp_client, threshold_rule(name))
    try:
        for order in ("asc", "desc"):
            result = mcp_client.call_tool(
                "signoz_get_alert_history", {"searchContext": f"history for {name}", "id": rule_id, "order": order}
            )
            assert_tool_ok(result)
            data = first_block_json(result).get("data")
            assert isinstance(data, dict), f"alert history envelope drifted: {data}"
            assert "items" in data, f"history items field missing: {data}"
            assert isinstance(data["items"], list | None.__class__), f"history items shape drifted: {data}"
            assert isinstance(data.get("total"), int), f"history total shape drifted: {data}"
            assert "hasMore" in note_blocks(result), (
                f"expected a completeness note with hasMore: {note_blocks(result)!r}"
            )
    finally:
        delete_rule(mcp_client, rule_id)


def test_list_alert_rules_filters_in_signoz(mcp_client: MCPClient, test_id: str) -> None:
    """filter, states, sort, and order reach the rules list endpoint and narrow the page there."""
    prefix = f"mcp-e2e-{test_id}"
    latency = threshold_rule(f"{prefix} High Response Time")
    latency["labels"] = {"severity": "critical", "cluster": f"{prefix}-a"}
    disk = threshold_rule(f"{prefix} Disk Usage")
    disk["labels"] = {"severity": "warning", "cluster": f"{prefix}-b"}
    disk["disabled"] = True
    rule_ids: list[str] = []
    try:
        rule_ids.append(create_rule(mcp_client, latency))
        rule_ids.append(create_rule(mcp_client, disk))

        def listed(**args: object) -> list[str]:
            result = assert_tool_ok(
                mcp_client.call_tool("signoz_list_alert_rules", {"searchContext": "find alert rules", **args})
            )
            return [rule["alert"] for rule in first_block_json(result)["data"]]

        ours = f"name CONTAINS '{prefix}'"
        assert listed(filter=f"name CONTAINS '{prefix} High'") == [latency["alert"]]
        assert listed(filter=f"cluster = '{prefix}-b'") == [disk["alert"]]
        assert listed(filter=f"{ours} AND severity IN ('critical', 'error')") == [latency["alert"]]
        assert listed(filter=ours, states=["disabled"]) == [disk["alert"]]
        assert listed(filter=ours, sort="name", order="asc") == [disk["alert"], latency["alert"]]
        assert listed(filter=ours, sort="name", order="desc") == [latency["alert"], disk["alert"]]
    finally:
        failures = []
        for rule_id in rule_ids:
            try:
                delete_rule(mcp_client, rule_id)
            except AssertionError as exc:
                failures.append(f"{rule_id}: {exc}")
        assert not failures, f"rules left behind: {failures}"


def test_threshold_unit_converts_only_with_a_query_unit(mcp_client: MCPClient, test_id: str, telemetry: None) -> None:
    """Pins the alert-unit rule: a targetUnit converts only to a set compositeQuery.unit.

    The series holds 2 (nanoseconds) and both rules set target 1 with targetUnit s. With query
    unit ns the target becomes 1e9, so "below" fires only if SigNoz converted it; with no query
    unit the target stays 1, so "above" fires only if SigNoz did not convert it.
    """
    metric = f"mcp_e2e_alert_unit_{test_id.replace('-', '_')}"
    seed_metrics(f"mcp-e2e-{test_id}", metric, value=2.0, count=24)

    def rule(name: str, unit: str, op: str) -> dict:
        body = threshold_rule(name)
        query = body["condition"]["compositeQuery"]
        query["queries"][0]["spec"]["aggregations"] = [
            {"metricName": metric, "timeAggregation": "max", "spaceAggregation": "max"}
        ]
        query["unit"] = unit
        body["condition"]["thresholds"]["spec"][0].update({"target": 1, "targetUnit": "s", "op": op})
        return body

    def state(rule_id: str) -> str:
        result = mcp_client.call_tool("signoz_get_alert", {"searchContext": "alert state", "id": rule_id})
        return (first_block_json(result).get("data") or {}).get("state") or ""

    with ExitStack() as cleanup:
        converted = create_rule(mcp_client, rule(f"mcp-e2e-{test_id}-ns", "ns", "below"))
        cleanup.callback(delete_rule, mcp_client, converted)
        unconverted = create_rule(mcp_client, rule(f"mcp-e2e-{test_id}-none", "", "above"))
        cleanup.callback(delete_rule, mcp_client, unconverted)
        # The ruler evaluates every minute.
        wait_for(lambda: state(converted) == "firing", "2 ns below a target converted to 1e9 ns", timeout=300)
        wait_for(lambda: state(unconverted) == "firing", "2 ns above an unconverted target of 1", timeout=300)


def test_rule_on_a_missing_metric_saves(mcp_client: MCPClient, test_id: str, telemetry: None) -> None:
    """Pins why the alert tools say to dry-run the query: SigNoz saves a rule whose query has no data."""
    rule = threshold_rule(f"mcp-e2e-{test_id}-missing")
    aggregation = rule["condition"]["compositeQuery"]["queries"][0]["spec"]["aggregations"][0]
    aggregation["metricName"] = f"mcp_e2e_missing_{test_id.replace('-', '_')}"
    rule_id = create_rule(mcp_client, rule)
    delete_rule(mcp_client, rule_id)

    # SigNoz saves the rule without defaulting timeAggregation, then rejects the query at runtime.
    gauge = f"mcp_e2e_no_time_aggregation_{test_id.replace('-', '_')}"
    seed_metrics(f"mcp-e2e-{test_id}", gauge, value=1.0, count=2, age_seconds=120)
    rule = threshold_rule(f"mcp-e2e-{test_id}-no-time-aggregation")
    spec = rule["condition"]["compositeQuery"]["queries"][0]["spec"]
    spec["aggregations"] = [{"metricName": gauge, "spaceAggregation": "sum"}]
    rule_id = create_rule(mcp_client, rule)
    try:
        fetched = assert_tool_ok(
            mcp_client.call_tool("signoz_get_alert", {"searchContext": "read the saved rule", "id": rule_id})
        )
    finally:
        delete_rule(mcp_client, rule_id)
    spec = first_block_json(fetched)["data"]["condition"]["compositeQuery"]["queries"][0]["spec"]
    assert not spec["aggregations"][0].get("timeAggregation"), f"SigNoz saved a timeAggregation: {spec['aggregations']}"

    def dry_run() -> str | None:
        now = int(time.time() * 1000)
        query = {"schemaVersion": "v1", "start": now - 3_600_000, "end": now, "requestType": "time_series"}
        query["compositeQuery"] = {"queries": [{"type": "builder_query", "spec": spec}]}
        result = mcp_client.call_tool("signoz_execute_builder_query", {"searchContext": "dry-run it", "query": query})
        text = first_text_block(result)
        return text if result.get("isError", False) and "invalid time aggregation" in text else None

    wait_for(dry_run, f"a dry-run of {gauge} without timeAggregation to fail")
