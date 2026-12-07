"""The time-series result the chart view reads, against the pinned release.

signoz_render_chart returns the query tool's result unchanged, and the chart
view (mcp-apps/src/chart/model.ts) draws it. The view cannot report a broken
read: if SigNoz renames one of these fields, a chart comes up empty or
mislabeled with no error anywhere. This suite fails first.
"""

from fixtures.mcpclient import MCPClient, assert_tool_ok
from fixtures.results import first_block_json, result_code
from fixtures.telemetry import seed_traces, wait_for

AGGREGATIONS = ["count()", "p99(duration_nano)"]


def _render(mcp_client: MCPClient, services: list[str], **extra: object) -> dict:
    quoted = ", ".join(f"'{service}'" for service in services)
    return mcp_client.call_tool(
        "signoz_render_chart",
        {
            "searchContext": "chart requests and p99 latency by service",
            "queryTool": "signoz_aggregate_traces",
            "queryArguments": {
                "aggregations": AGGREGATIONS,
                "groupBy": "service.name",
                "filter": f"service.name IN ({quoted})",
                "timeRange": "15m",
                "stepInterval": 60,
                **extra,
            },
            "title": "Requests and p99 by service",
        },
    )


def test_chart_result_has_every_field_the_view_reads(mcp_client: MCPClient, test_id: str, telemetry: None) -> None:
    services = [f"mcp-e2e-{test_id}-chart-a", f"mcp-e2e-{test_id}-chart-b"]
    for service in services:
        seed_traces(service, count=3)

    def series_by_aggregation() -> dict[int, list[dict]] | None:
        result = _render(mcp_client, services)
        if result.get("isError", False):
            return None
        (query,) = first_block_json(result)["data"]["data"]["results"]
        found = {entry["index"]: entry.get("series") or [] for entry in query.get("aggregations") or []}
        complete = len(found) == len(AGGREGATIONS) and all(len(series) == len(services) for series in found.values())
        return found if complete else None

    wait_for(series_by_aggregation, "both seeded services charted for both aggregations")

    data = first_block_json(assert_tool_ok(_render(mcp_client, services)))["data"]
    # The view refuses anything but time_series, and reads the bucket width per query name.
    assert data["type"] == "time_series", f"data.type moved: {data.get('type')!r}"
    (query,) = data["data"]["results"]
    assert data["meta"]["stepIntervals"][query["queryName"]] == 60, f"data.meta.stepIntervals moved: {data['meta']}"

    # One aggregations[] entry per requested expression, indexed in request
    # order: the view names each panel by that index, because the result never
    # repeats the expression.
    aggregations = sorted(query["aggregations"], key=lambda entry: entry["index"])
    assert [entry["index"] for entry in aggregations] == [0, 1], f"aggregations[].index moved: {aggregations}"

    for entry in aggregations:
        labels = set()
        for series in entry["series"]:
            (label,) = series["labels"]
            assert label["key"]["name"] == "service.name", f"series[].labels[].key.name moved: {label}"
            labels.add(label["value"])
            for point in series["values"]:
                assert isinstance(point["timestamp"], int) and point["timestamp"] > 10**12, (
                    f"values[].timestamp is not Unix milliseconds: {point}"
                )
                assert point["timestamp"] % 60_000 == 0, f"values[].timestamp is not a bucket start: {point}"
                assert isinstance(point["value"], (int, float)), f"values[].value is not a number: {point}"
                assert point.get("partial", False) in (True, False), f"values[].partial is not a boolean: {point}"
        assert labels == set(services), f"series labels do not name the seeded services: {labels}"

    # Three spans of 250 ms each: a p99 in nanoseconds, which the view shows as a duration.
    latency = [point["value"] for series in aggregations[1]["series"] for point in series["values"]]
    assert all(200_000_000 <= value <= 300_000_000 for value in latency), (
        f"p99(duration_nano) is not nanoseconds: {latency}"
    )


def test_chart_of_nothing_is_a_result_with_no_aggregations(mcp_client: MCPClient, test_id: str) -> None:
    """The view shows "no data" for this shape instead of an empty plot."""
    result = assert_tool_ok(_render(mcp_client, [f"mcp-e2e-{test_id}-no-such-service"]))
    data = first_block_json(result)["data"]
    assert data["type"] == "time_series"
    (query,) = data["data"]["results"]
    assert not query.get("aggregations"), f"an empty time series now carries aggregations: {query}"


def test_chart_tool_rejects_a_scalar_request_before_signoz(mcp_client: MCPClient) -> None:
    result = _render(mcp_client, ["any"], requestType="scalar")
    assert result.get("isError", False), "a scalar request was charted"
    assert result_code(result) == "VALIDATION_FAILED"
