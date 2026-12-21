"""A saved panel run by signoz_query_dashboard_panel, against the pinned release.

The tool builds the query_range request the SigNoz UI sends for a panel and
leaves the dashboard's variables for SigNoz to substitute. SigNoz answers a
filter whose variable it was not given with no rows and no error, so a mistake
here reads as "no data". This suite seeds two services with different span
counts and checks that each way of resolving a variable returns the rows of the
right one.
"""

import copy

from fixtures.mcpclient import MCPClient, assert_tool_ok
from fixtures.results import first_block_json, first_text_block, note_blocks, result_code
from fixtures.telemetry import seed_ai_trace, seed_logs, seed_traces, wait_for

GROUP_BY_SERVICE = [{"name": "service.name", "fieldContext": "resource", "fieldDataType": "string", "signal": "traces"}]


def _query(name: str, expressions: list[str], filter_expression: str, grouped: bool, **extra: object) -> dict:
    spec = {
        "signal": "traces",
        "name": name,
        "aggregations": [{"expression": expression} for expression in expressions],
        "filter": {"expression": filter_expression},
        "disabled": False,
        **extra,
    }
    if grouped:
        spec["groupBy"] = GROUP_BY_SERVICE
    return spec


def _panel(title: str, kind: str, options: dict, request_type: str, plugin: dict) -> dict:
    return {
        "kind": "Panel",
        "spec": {
            "display": {"name": title},
            "links": [],
            "plugin": {"kind": kind, "spec": options},
            "queries": [{"kind": request_type, "spec": {"name": "A", "plugin": plugin}}],
        },
    }


# Not #4E74F8, which SigNoz writes for a top list that saves no bar color.
TOP_LIST_BAR_COLOR = "#9C27B0"

# The line options the chart view reads from a time series and an area chart panel.
TIME_SERIES_LINES = {
    "lineInterpolation": "step_after",
    "lineStyle": "dashed",
    "showPoints": True,
    "fillMode": "gradient",
    "spanGaps": {"fillOnlyBelow": True, "fillLessThan": "5m"},
}
AREA_LINES = {"lineInterpolation": "linear", "fillMode": "gradient", "fillOpacity": 0.25}


def _series_name(service: str) -> str:
    return f'{{service.name="{service}"}}'


def _saved(sent: dict, got: object) -> bool:
    """Whether every option sent comes back as sent; SigNoz may add its own defaults beside them."""
    if not isinstance(got, dict):
        return False
    return all(
        _saved(value, got.get(key)) if isinstance(value, dict) else got.get(key) == value for key, value in sent.items()
    )


def _builder(spec: dict) -> dict:
    return {"kind": "signoz/BuilderQuery", "spec": spec}


def _list_variable(name: str, plugin: dict, **extra: object) -> dict:
    return {"kind": "ListVariable", "spec": {"name": name, "display": {"name": name}, "plugin": plugin, **extra}}


def _list_query(signal: str, filter_expression: str, **extra: object) -> dict:
    return {"signal": signal, "name": "A", "filter": {"expression": filter_expression}, "disabled": False, **extra}


def _columns(signal: str, *names: tuple[str, str]) -> list[dict]:
    return [{"name": name, "fieldContext": context, "signal": signal} for name, context in names]


def _dashboard(title: str, small: str, large: str) -> dict:
    both = f"service.name IN ('{small}', '{large}')"
    panels = {
        # Every value of a dynamic variable: SigNoz drops the condition, and the literal one keeps the two services.
        "by-service": _panel(
            "Spans by service",
            "signoz/TimeSeriesPanel",
            {
                "visualization": {"timePreference": "global_time", "fillSpans": False},
                "formatting": {"unit": "none"},
                # SigNoz names a grouped series {key="value"}, and saves its color under that name.
                "legend": {"position": "bottom", "customColors": {_series_name(small): "#eccd03"}},
                # A unit SigNoz would not write by itself, so a server that reset it would fail this test.
                "thresholds": [{"value": 4, "color": "#F1575F", "label": "Busy", "unit": "ms"}],
                # Every option differs from the default, so a server that dropped one would fail this test.
                "chartAppearance": TIME_SERIES_LINES,
            },
            "time_series",
            _builder(_query("A", ["count()"], f"service.name IN $service AND {both}", grouped=True)),
        ),
        # A saved default.
        "pinned-count": _panel(
            "Spans of the pinned service",
            "signoz/NumberPanel",
            {
                "visualization": {"timePreference": "global_time"},
                "formatting": {"unit": "none", "decimalPrecision": "0"},
                "thresholds": [{"value": 4, "color": "#F1575F", "operator": "above_or_equal", "format": "background"}],
            },
            "scalar",
            _builder(_query("A", ["count()"], "service.name = $pinned", grouped=False)),
        ),
        # No saved default and no "all": the UI would pick a first value.
        "needs-host": _panel(
            "Spans of one host",
            "signoz/NumberPanel",
            {"visualization": {"timePreference": "global_time"}},
            "scalar",
            _builder(_query("A", ["count()"], f"host.name = $host AND {both}", grouped=False)),
        ),
        "summary": _panel(
            "Service summary",
            "signoz/TablePanel",
            {
                "visualization": {"timePreference": "global_time"},
                "formatting": {"columnUnits": {"B": "ns"}},
                "thresholds": [
                    {
                        "columnName": "B",
                        "value": 1,
                        "unit": "s",
                        "color": "#F1575F",
                        "operator": "above",
                        "format": "text",
                    }
                ],
            },
            "scalar",
            {
                "kind": "signoz/CompositeQuery",
                "spec": {
                    "queries": [
                        {"type": "builder_query", "spec": _query("A", ["count()"], both, grouped=True, legend="Spans")},
                        {
                            "type": "builder_query",
                            "spec": _query("B", ["p99(duration_nano)"], both, grouped=True, legend="p99"),
                        },
                    ]
                },
            },
        ),
        "bars": _panel(
            "Spans per minute",
            "signoz/BarChartPanel",
            {"visualization": {"timePreference": "global_time", "fillSpans": True, "stackedBarChart": True}},
            "time_series",
            _builder(_query("A", ["count()"], both, grouped=True)),
        ),
        "share": _panel(
            "Span share",
            "signoz/AreaChartPanel",
            {
                "visualization": {"timePreference": "global_time", "fillSpans": False, "stack": "normal"},
                "chartAppearance": AREA_LINES,
            },
            "time_series",
            _builder(_query("A", ["count()"], both, grouped=True)),
        ),
        "top": _panel(
            "Busiest services",
            "signoz/TopListPanel",
            {"visualization": {"timePreference": "global_time"}, "appearance": {"barColor": TOP_LIST_BAR_COLOR}},
            "scalar",
            _builder(
                _query("A", ["count()"], both, grouped=True, order=[{"key": {"name": "count()"}, "direction": "desc"}])
            ),
        ),
        # A logs list with no saved limit: the UI's first page, ordered to the log's id.
        "recent-logs": _panel(
            "Recent logs",
            "signoz/ListPanel",
            {
                "selectFields": _columns(
                    "logs",
                    ("timestamp", "log"),
                    ("service.name", "resource"),
                    ("severity_text", "log"),
                    ("body", "log"),
                )
            },
            "raw",
            _builder(_list_query("logs", f"service.name = '{small}'")),
        ),
        # A traces list with a saved limit.
        "slow-spans": _panel(
            "Slow spans",
            "signoz/ListPanel",
            {
                "selectFields": _columns(
                    "traces", ("service.name", "resource"), ("name", "span"), ("duration_nano", "span")
                )
            },
            "raw",
            _builder(_list_query("traces", both, limit=3)),
        ),
    }
    variables = [
        _list_variable(
            "service",
            {"kind": "signoz/DynamicVariable", "spec": {"name": "service.name", "signal": "traces"}},
            allowMultiple=True,
            allowAllValue=True,
        ),
        _list_variable(
            "pinned",
            {"kind": "signoz/CustomVariable", "spec": {"customValue": f"{small},{large}"}},
            allowMultiple=False,
            allowAllValue=False,
            defaultValue=small,
        ),
        _list_variable(
            "host",
            {"kind": "signoz/DynamicVariable", "spec": {"name": "host.name", "signal": "traces"}},
            allowMultiple=False,
            allowAllValue=False,
        ),
    ]
    return {
        "searchContext": f"create a dashboard named {title} with variables and one panel of each drawn kind",
        "schemaVersion": "v6",
        "tags": [],
        "spec": {
            "display": {"name": title},
            "variables": variables,
            "panels": panels,
            "layouts": [
                {
                    "kind": "Grid",
                    "spec": {
                        "items": [
                            {"x": 0, "y": 6 * i, "width": 12, "height": 6, "content": {"$ref": f"#/spec/panels/{key}"}}
                            for i, key in enumerate(panels)
                        ]
                    },
                }
            ],
        },
    }


def _render(mcp_client: MCPClient, dashboard_id: str, panel: str, **extra: object) -> dict:
    return mcp_client.call_tool(
        "signoz_query_dashboard_panel",
        {
            "searchContext": f"show the {panel} panel",
            "dashboardId": dashboard_id,
            "panel": panel,
            "timeRange": "15m",
            **extra,
        },
    )


def _scalar_rows(result: dict) -> list[list]:
    (query,) = first_block_json(result)["result"]["data"]["data"]["results"]
    return query.get("data") or []


def _series_services(result: dict) -> set[str]:
    services = set()
    for query in first_block_json(result)["result"]["data"]["data"]["results"]:
        for aggregation in query.get("aggregations") or []:
            for series in aggregation.get("series") or []:
                services.update(label["value"] for label in series.get("labels") or [])
    return services


def test_system_dashboard_panel_counts_only_the_selected_service(
    mcp_client: MCPClient, test_id: str, telemetry: None
) -> None:
    service = f"mcp-e2e-{test_id}-ai-panel"
    seed_ai_trace(service, llm_calls=2, tool_calls=0)
    seed_ai_trace(f"{service}-other", llm_calls=1, tool_calls=0)

    def selected_calls() -> bool:
        result = mcp_client.call_tool(
            "signoz_query_dashboard_panel",
            {
                "searchContext": "How many LLM calls does this service show on the AI Observability overview?",
                "systemName": "ai-o11y-overview",
                "panel": "LLM calls",
                "variables": {"service_name": service},
                "timeRange": "15m",
            },
        )
        return _scalar_rows(assert_tool_ok(result)) == [[2]]

    wait_for(selected_calls, "the AI overview's LLM calls panel to count only the selected service")


def test_saved_panels_run_with_the_dashboards_variables(mcp_client: MCPClient, test_id: str, telemetry: None) -> None:
    small, large = f"mcp-e2e-{test_id}-panel-small", f"mcp-e2e-{test_id}-panel-large"
    seed_traces(small, count=3)
    seed_traces(large, count=5)
    seed_logs(small, f"mcp-e2e-{test_id}-list-log", count=30)
    title = f"mcp-e2e-panel-{test_id}"

    created = assert_tool_ok(mcp_client.call_tool("signoz_create_dashboard", _dashboard(title, small, large)))
    payload = first_block_json(created)
    dashboard_id = payload.get("data", payload)["id"]
    try:
        # A saved default reaches SigNoz and selects the pinned service's spans.
        def pinned_rows() -> list[list] | None:
            result = _render(mcp_client, dashboard_id, "pinned-count")
            if result.get("isError", False):
                return None
            rows = _scalar_rows(result)
            return rows if rows and rows[0][0] == 3 else None

        wait_for(pinned_rows, "the pinned service's three spans in the number panel")

        # The caller's value replaces the saved default.
        overridden = assert_tool_ok(_render(mcp_client, dashboard_id, "pinned-count", variables={"pinned": large}))
        assert _scalar_rows(overridden) == [[5]], (
            f"the caller's variable did not select the large service: {overridden}"
        )

        # Equality would silently select just the first service. The same pair works with IN below.
        multiple = _render(mcp_client, dashboard_id, "pinned-count", variables={"pinned": [small, large]})
        assert multiple.get("isError", False), "the equality filter silently discarded a service"
        assert result_code(multiple) == "VALIDATION_FAILED"
        assert "variables.pinned" in first_text_block(multiple)

        # The panel can be named by its title, and the result says which panel that was.
        by_title = first_block_json(assert_tool_ok(_render(mcp_client, dashboard_id, "spans of the pinned service")))
        assert by_title["panel"]["id"] == "pinned-count"
        assert by_title["panel"]["kind"] == "signoz/NumberPanel"
        assert by_title["panel"]["options"]["formatting"] == {"unit": "none", "decimalPrecision": "0"}, (
            f"the panel's saved display options moved: {by_title['panel']}"
        )
        # The chart view colors a number by the thresholds its panel saves.
        number_rules = [
            (t["value"], t["color"], t["operator"], t["format"]) for t in by_title["panel"]["options"]["thresholds"]
        ]
        assert number_rules == [(4, "#F1575F", "above_or_equal", "background")], (
            f"the number panel's thresholds: {by_title}"
        )
        assert by_title["dashboard"]["title"] == title
        assert by_title["query"]["requestType"] == "scalar"
        assert by_title["query"]["variables"]["pinned"] == {"type": "custom", "value": small}
        assert "window queried: " in note_blocks(_render(mcp_client, dashboard_id, "pinned-count"))

        # Every value of a dynamic variable: SigNoz drops that condition and keeps the rest of the filter.
        everything = assert_tool_ok(_render(mcp_client, dashboard_id, "by-service"))
        assert first_block_json(everything)["query"]["variables"]["service"] == {"type": "dynamic", "value": "__all__"}
        assert _series_services(everything) == {small, large}, f"every value did not return both services: {everything}"
        # The chart view draws the colors and the threshold lines a panel saves, from these fields.
        drawn = first_block_json(everything)["panel"]["options"]
        assert drawn["legend"]["customColors"] == {_series_name(small): "#eccd03"}, f"the saved series colors: {drawn}"
        lines = [(t["value"], t["color"], t["label"], t["unit"]) for t in drawn["thresholds"]]
        assert lines == [(4, "#F1575F", "Busy", "ms")], f"the saved threshold lines: {drawn}"
        assert _saved(TIME_SERIES_LINES, drawn.get("chartAppearance")), f"the saved line options: {drawn}"
        one = assert_tool_ok(_render(mcp_client, dashboard_id, "by-service", variables={"service": large}))
        assert _series_services(one) == {large}
        several = assert_tool_ok(_render(mcp_client, dashboard_id, "by-service", variables={"service": [small, large]}))
        assert _series_services(several) == {small, large}

        # A variable the panel needs and the dashboard saves no value for is asked for, not guessed.
        missing = _render(mcp_client, dashboard_id, "needs-host")
        assert missing.get("isError", False), "a panel with an unresolved variable was run"
        assert result_code(missing) == "VALIDATION_FAILED"
        assert "variables.host" in first_text_block(missing)

        # A table: SigNoz merges both queries into one set of rows, with a column per query.
        table = first_block_json(assert_tool_ok(_render(mcp_client, dashboard_id, "summary")))
        assert table["query"]["formatOptions"] == {"formatTableResultForUI": True, "fillGaps": False}
        assert table["panel"]["options"]["formatting"]["columnUnits"] == {"B": "ns"}
        column_rules = [
            (t["columnName"], t["value"], t["unit"], t["color"], t["operator"], t["format"])
            for t in table["panel"]["options"]["thresholds"]
        ]
        assert column_rules == [("B", 1, "s", "#F1575F", "above", "text")], f"the table's thresholds: {table['panel']}"
        assert table["result"]["data"]["type"] == "scalar"
        (merged,) = table["result"]["data"]["data"]["results"]
        kinds = [column["columnType"] for column in merged["columns"]]
        assert kinds == ["group", "aggregation", "aggregation"], (
            f"the merged table's columns moved: {merged['columns']}"
        )
        values = [column["queryName"] for column in merged["columns"] if column["columnType"] == "aggregation"]
        assert values == ["A", "B"], f"a merged value column no longer names its query: {merged['columns']}"
        assert {row[0]: row[1] for row in merged["data"]} == {small: 3, large: 5}, f"merged rows: {merged['data']}"
        assert all(200_000_000 <= row[2] <= 300_000_000 for row in merged["data"]), f"p99 is not nanoseconds: {merged}"

        # A bar chart: a time series with gaps filled and the step the UI gives a one-hour window.
        bars = first_block_json(assert_tool_ok(_render(mcp_client, dashboard_id, "bars")))
        assert bars["query"]["requestType"] == "time_series"
        assert bars["query"]["formatOptions"] == {"formatTableResultForUI": False, "fillGaps": True}
        assert bars["query"]["compositeQuery"]["queries"][0]["spec"]["stepInterval"] == 60
        assert bars["result"]["data"]["type"] == "time_series"
        assert bars["panel"]["options"]["visualization"]["stackedBarChart"] is True
        (bar_query,) = bars["result"]["data"]["data"]["results"]
        totals = {
            series["labels"][0]["value"]: sum(point["value"] for point in series["values"])
            for series in bar_query["aggregations"][0]["series"]
        }
        assert totals == {small: 3, large: 5}, f"the bars do not add up to the seeded spans: {totals}"

        # An area chart: its line options, with the fill opacity only an area chart saves.
        share = first_block_json(assert_tool_ok(_render(mcp_client, dashboard_id, "share")))
        assert share["query"]["requestType"] == "time_series"
        assert _saved(AREA_LINES, share["panel"]["options"].get("chartAppearance")), (
            f"the area chart's line options: {share['panel']}"
        )
        assert share["panel"]["options"]["visualization"]["stack"] == "normal"

        # A top list: ranked rows, ten at most when the panel saves no limit.
        top = first_block_json(assert_tool_ok(_render(mcp_client, dashboard_id, "top")))
        assert top["query"]["compositeQuery"]["queries"][0]["spec"]["limit"] == 10
        (top_query,) = top["result"]["data"]["data"]["results"]
        assert [row[0] for row in top_query["data"]] == [large, small], f"the top list is not ranked: {top_query}"
        assert top["panel"]["options"]["appearance"]["barColor"] == TOP_LIST_BAR_COLOR, (
            f"the saved bar color: {top['panel']}"
        )

        # A logs list: raw rows in the shape the view reads, at the UI's first page of 25.
        def log_rows() -> dict | None:
            result = _render(mcp_client, dashboard_id, "recent-logs")
            if result.get("isError", False):
                return None
            payload = first_block_json(result)
            return payload if payload.get("pagination", {}).get("rowsReturned") == 25 else None

        logs = wait_for(log_rows, "a page of 25 seeded log rows in the list panel")
        spec = logs["query"]["compositeQuery"]["queries"][0]["spec"]
        assert logs["query"]["requestType"] == "raw"
        assert (spec["limit"], spec["offset"]) == (25, 0), spec
        assert [entry["key"]["name"] for entry in spec["order"]] == ["timestamp", "id"], spec["order"]
        assert logs["result"]["data"]["type"] == "raw"
        page = logs["pagination"]
        assert (page["hasMore"], page["rowsReturned"], page["limit"]) == (True, 25, 25), page
        assert 1 <= page["rowsShown"] <= 25 and page["nextOffset"] == page["rowsShown"], page
        row = logs["result"]["data"]["data"]["results"][0]["rows"][0]
        # A row holds the panel's columns, its maps lifted one level as the UI lifts them, and the record's id.
        assert row["data"]["body"] == f"mcp-e2e-{test_id}-list-log", row
        assert row["data"]["severity_text"] == "INFO", row
        assert row["data"]["service.name"] == small, row
        assert set(row["data"]) <= {"service.name", "severity_text", "body", "id", "timestamp"}, row
        assert isinstance(row["data"]["id"], str) and row["data"]["id"], row
        assert isinstance(row["timestamp"], str) and row["timestamp"], row
        assert "nextCursor" not in logs["result"]["data"]["data"]["results"][0], "a raw cursor would skip rows"
        spec_sent = logs["query"]["compositeQuery"]["queries"][0]["spec"]
        assert "selectFields" not in spec_sent, spec_sent
        # The UI's default logs columns start with timestamp, which SigNoz selects for every raw log anyway.
        assert [field["name"] for field in logs["panel"]["options"]["selectFields"]] == [
            "timestamp",
            "service.name",
            "severity_text",
            "body",
        ]
        more_rows = note_blocks(_render(mcp_client, dashboard_id, "recent-logs"))
        assert "More rows may exist" in more_rows
        assert "spec.selectFields to panel.options.selectFields" in more_rows, more_rows

        # The continuation the note names, with the panel's columns as its selectFields: the next rows,
        # holding those columns and the record's id and timestamp, not whole records.
        follow = copy.deepcopy(logs["query"])
        follow_spec = follow["compositeQuery"]["queries"][0]["spec"]
        follow_spec["offset"] = page["nextOffset"]
        follow_spec["selectFields"] = logs["panel"]["options"]["selectFields"]
        next_rows = first_block_json(
            assert_tool_ok(
                mcp_client.call_tool(
                    "signoz_execute_builder_query",
                    {"searchContext": "read the next rows of the recent logs panel", "query": follow},
                )
            )
        )["data"]["data"]["results"][0]["rows"]
        assert next_rows, "the continuation returned no rows"
        for next_row in next_rows:
            assert set(next_row["data"]) <= {"service.name", "severity_text", "body", "id", "timestamp"}, next_row
            assert next_row["data"]["body"] == f"mcp-e2e-{test_id}-list-log", next_row
            assert next_row["data"]["service.name"] == small, next_row
            assert next_row["data"]["severity_text"] == "INFO", next_row
        assert row["data"]["id"] not in {next_row["data"]["id"] for next_row in next_rows}, (
            "the continuation repeated row 1"
        )

        # A traces list keeps its saved limit; its spans carry their duration in nanoseconds.
        spans = first_block_json(assert_tool_ok(_render(mcp_client, dashboard_id, "slow-spans")))
        assert spans["query"]["compositeQuery"]["queries"][0]["spec"]["limit"] == 3
        span_rows = spans["result"]["data"]["data"]["results"][0]["rows"]
        assert len(span_rows) == 3, span_rows
        span = span_rows[0]["data"]
        assert span["duration_nano"] == 250_000_000, span
        assert span["name"] == "e2e-operation", span
        assert span["service.name"] in {small, large}, span
        assert isinstance(span["trace_id"], str) and isinstance(span["span_id"], str), span

        # A panel the dashboard does not have is rejected with the ones it does.
        unknown = _render(mcp_client, dashboard_id, "no such panel")
        assert unknown.get("isError", False)
        assert result_code(unknown) == "VALIDATION_FAILED"
        assert '"pinned-count" "Spans of the pinned service" (NumberPanel)' in first_text_block(unknown)
    finally:
        assert_tool_ok(
            mcp_client.call_tool(
                "signoz_delete_dashboard",
                {"searchContext": f"cleanup dashboard {dashboard_id}", "id": dashboard_id},
            )
        )
        gone = mcp_client.call_tool(
            "signoz_get_dashboard",
            {"searchContext": f"confirm dashboard {dashboard_id} is gone after cleanup", "id": dashboard_id},
        )
        assert gone.get("isError", False), f"dashboard {dashboard_id} remained after cleanup"


def test_a_panel_of_a_dashboard_that_does_not_exist_is_not_found(mcp_client: MCPClient) -> None:
    result = _render(mcp_client, "019b1e3a-0000-7000-8000-000000000000", "anything")
    assert result.get("isError", False)
    assert result_code(result) == "NOT_FOUND"
