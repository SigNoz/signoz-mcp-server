"""Manage future maintenance windows without muting a live notification."""

from datetime import UTC, datetime, timedelta

from e2e.tests.test_alerts import create_rule, delete_rule, threshold_rule
from fixtures.mcpclient import MCPClient, assert_tool_ok
from fixtures.signoz import SigNoz


def test_downtime_schedule_lifecycle(mcp_client: MCPClient, signoz: SigNoz, test_id: str) -> None:
    def call(tool: str, **args: object) -> dict:
        return assert_tool_ok(mcp_client.call_tool(tool, {"searchContext": tool, **args}))["structuredContent"]

    def listed(**filters: object) -> list[dict]:
        return call("signoz_list_downtime_schedules", **filters)["data"]

    path = "/api/v1/downtime_schedules"
    name = f"mcp-e2e-downtime-{test_id}"
    start = datetime.now(UTC).replace(microsecond=0) + timedelta(days=7)
    window = {
        "timezone": "UTC",
        "startTime": start.strftime("%Y-%m-%dT%H:%M:%SZ"),
        "endTime": (start + timedelta(hours=1)).strftime("%Y-%m-%dT%H:%M:%SZ"),
    }
    rule_id = create_rule(mcp_client, threshold_rule(name))
    try:
        selection = {"alertIds": [rule_id], "scope": 'severity == "warning"', "description": "Release"}
        created = call("signoz_create_downtime_schedule", name=name, schedule=window, **selection)
        schedule_id = created["id"]
        assert created["status"] == "upcoming" and created["kind"] == "fixed"
        assert created in listed(active="false", recurring=False)
        assert created not in listed(active=True)

        weekly = {
            "timezone": "America/New_York",
            "startTime": window["startTime"],
            "recurrence": {"repeatType": "weekly", "repeatOn": ["monday", "friday"], "duration": "45m"},
        }
        end = start + timedelta(days=30)
        bounded = call(
            "signoz_update_downtime_schedule", id=schedule_id, schedule={**weekly, "endTime": end.isoformat()}
        )
        assert datetime.fromisoformat(bounded["schedule"]["endTime"]) == end
        saved = call("signoz_update_downtime_schedule", id=schedule_id, schedule={**weekly, "endTime": None})
        assert saved == call("signoz_get_downtime_schedule", id=schedule_id)
        assert saved["kind"] == "recurring" and saved in listed(recurring="true")
        assert all(row["id"] != schedule_id for row in listed(recurring=False))
        stored = signoz.api("GET", f"{path}/{schedule_id}").json()["data"]
        for key, value in selection.items():
            assert saved[key] == stored[key] == value
        assert stored["schedule"] == saved["schedule"]
        assert stored["schedule"]["timezone"] == weekly["timezone"]
        assert stored["schedule"]["recurrence"] == weekly["recurrence"]
        assert datetime.fromisoformat(stored["schedule"]["startTime"]) == start
        assert "endTime" not in stored["schedule"]

        rejected = mcp_client.call_tool("signoz_update_downtime_schedule", {"id": schedule_id, "scope": "severity =="})
        assert rejected["isError"] and rejected["structuredContent"]["code"] == "VALIDATION_FAILED"
        assert call("signoz_get_downtime_schedule", id=schedule_id)["scope"] == selection["scope"]

        fixed = call("signoz_update_downtime_schedule", id=schedule_id, schedule={**window, "recurrence": None})
        assert fixed["kind"] == "fixed" and fixed["schedule"] == window

        blocked = mcp_client.call_tool("signoz_delete_downtime_schedule", {"id": schedule_id})["structuredContent"]
        assert blocked["code"] == "CONFLICT" and 'scope: "false"' in blocked["message"]
        detached = call("signoz_update_downtime_schedule", id=schedule_id, alertIds=[], scope="false")
        assert detached["alertIds"] == [] and detached["scope"] == "false"
        assert call("signoz_delete_downtime_schedule", id=schedule_id) == {"id": schedule_id, "deleted": True}
        assert signoz.api("GET", f"{path}/{schedule_id}").status_code == 404
        assert all(row["id"] != schedule_id for row in listed())
    finally:
        try:
            for row in signoz.api("GET", path).json()["data"]:
                if row["name"] == name:
                    url = f"{path}/{row['id']}"
                    if row["alertIds"]:
                        body = {"name": name, "schedule": window, "alertIds": [], "scope": "false"}
                        signoz.api("PUT", url, json=body).raise_for_status()
                    signoz.api("DELETE", url).raise_for_status()
        finally:
            delete_rule(mcp_client, rule_id)
