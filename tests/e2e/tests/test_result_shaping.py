"""Result shaping on the query tools against the pinned release.

Each check teaches a claim the tool descriptions make about fields SigNoz
accepts: several aggregations, a having clause, and functions on the aggregate
tools, limit/orderBy/having, typed formulaQueries, and functions on
query_metrics, and selectFields and orderBy on the raw searches.
"""

import time

from fixtures.mcpclient import MCPClient, assert_tool_ok, text_blocks
from fixtures.results import (
    aggregate_columns_and_row_count,
    first_block_json,
    first_text_block,
    note_blocks,
    query_range_rows,
    result_code,
    scalar_rows,
)
from fixtures.telemetry import seed_logs, seed_metrics, seed_traces, wait_for

# SigNoz adds these to every explicit search_logs field list.
ALWAYS_SELECTED_LOG_FIELDS = {"timestamp", "id"}


def _aggregate_logs(mcp_client: MCPClient, **arguments) -> dict:
    return mcp_client.call_tool(
        "signoz_aggregate_logs",
        {"searchContext": "result shaping on aggregate_logs", "timeRange": "1h", **arguments},
    )


def test_aggregate_logs_several_aggregations_and_having(mcp_client: MCPClient, test_id: str, telemetry: None) -> None:
    """Sort by the second result column, reject an ambiguous key, and filter the small group with having."""
    big, small = f"mcp-e2e-big-{test_id}", f"mcp-e2e-small-{test_id}"
    seed_logs(big, f"marker-{test_id}", count=3)
    seed_logs(small, f"marker-{test_id}", severity="ERROR", count=1)
    scope = f"service.name IN ('{big}', '{small}')"

    def both_visible() -> bool:
        result = _aggregate_logs(mcp_client, aggregations="count()", groupBy="service.name", filter=scope)
        if result.get("isError", False):
            return False
        _, rows = aggregate_columns_and_row_count(first_text_block(result))
        return rows == 2

    wait_for(both_visible, "both seeded services visible through aggregate_logs")

    # Sorting by the first aggregation (the default) would select the smaller service.
    grouped = {
        "aggregations": ["countIf(severity_text = 'ERROR')", "count()"],
        "groupBy": "service.name",
        "filter": scope,
    }
    ranked = _aggregate_logs(mcp_client, **grouped, orderBy="__result_1 desc", limit=1)
    assert [row["service.name"] for row in scalar_rows(assert_tool_ok(ranked))] == [big]
    ambiguous = _aggregate_logs(mcp_client, **grouped, orderBy="__result desc")
    assert ambiguous.get("isError", False), first_text_block(ambiguous)[:300]
    assert result_code(ambiguous) == "VALIDATION_FAILED"
    assert "__result_1" in first_text_block(ambiguous)

    result = assert_tool_ok(
        _aggregate_logs(
            mcp_client,
            aggregations=["count()", "count_distinct(severity_text)"],
            groupBy=["service.name"],
            filter=scope,
            having="count() > 1",
        )
    )
    columns, rows = aggregate_columns_and_row_count(first_text_block(result))
    assert "__result_0" in columns and "__result_1" in columns, f"both aggregations must be returned: {columns}"
    assert rows == 1, f"having must keep only the service with more than one log: {first_text_block(result)[:600]}"
    # An alias inside the expression is rejected, and this tool has no alias field, so its aggregations
    # description says to write none.
    aliased = _aggregate_logs(mcp_client, aggregations="count() as total", filter=scope)
    assert aliased.get("isError", False), first_text_block(aliased)[:300]
    assert "aliasing is not allowed in expression" in first_text_block(aliased)
    assert big in first_text_block(result) and small not in first_text_block(result)


def test_aggregate_traces_functions_change_time_series_and_not_scalars(
    mcp_client: MCPClient, test_id: str, telemetry: None
) -> None:
    """clampMax caps every time_series value; on a scalar request the tool says SigNoz skipped it."""
    service = f"mcp-e2e-{test_id}"
    seed_traces(service, count=3)

    def aggregate(**arguments) -> dict:
        return mcp_client.call_tool(
            "signoz_aggregate_traces",
            {
                "searchContext": "span count over time",
                "service": service,
                "aggregations": "count()",
                "timeRange": "1h",
                **arguments,
            },
        )

    def series_values(result: dict) -> list[float]:
        values = []
        for query_result in first_block_json(result)["data"]["data"]["results"]:
            for bucket in query_result.get("aggregations") or []:
                for series in bucket.get("series") or []:
                    values.extend(point["value"] for point in series.get("values") or [])
        return values

    def all_seeded() -> bool:
        result = aggregate(requestType="time_series")
        return not result.get("isError", False) and sum(series_values(result)) == 3

    wait_for(all_seeded, f"all three seeded spans for {service} counted through aggregate_traces")

    raw_values = series_values(assert_tool_ok(aggregate(requestType="time_series")))
    clamped = assert_tool_ok(
        aggregate(requestType="time_series", functions=[{"name": "clampMax", "args": [{"value": 1}]}])
    )
    clamped_values = series_values(clamped)
    assert clamped_values and max(clamped_values) == 1 and max(raw_values) > 1, (
        f"clampMax 1 must cap every value: raw {raw_values}, clamped {clamped_values}"
    )

    scalar = assert_tool_ok(aggregate(functions=[{"name": "clampMax", "args": [{"value": 1}]}]))
    scalar_rows = [row for r in first_block_json(scalar)["data"]["data"]["results"] for row in r.get("data") or []]
    assert [row[-1] for row in scalar_rows] == [3], f"the scalar count must come back unchanged: {scalar_rows}"
    assert "functions other than timeshift were not applied" in note_blocks(scalar), (
        f"scalar results must say clampMax did nothing: {note_blocks(scalar)!r}"
    )


def test_aggregate_logs_time_shift_reads_an_earlier_window(
    mcp_client: MCPClient, test_id: str, telemetry: None
) -> None:
    """timeShift reads the window its argument in seconds earlier, on scalar and time_series requests alike."""
    service = f"mcp-e2e-{test_id}"
    # Three logs 90 minutes ago and one now: the last hour holds one, the hour before it three.
    seed_logs(service, f"marker-{test_id}", count=3, age_seconds=5400)
    seed_logs(service, f"marker-{test_id}", count=1)
    shift = [{"name": "timeShift", "args": [{"value": 3600}]}]

    def aggregate(**arguments) -> dict:
        return mcp_client.call_tool(
            "signoz_aggregate_logs",
            {
                "searchContext": "log count in the last hour and the hour before",
                "service": service,
                "aggregations": "count()",
                "timeRange": "1h",
                **arguments,
            },
        )

    def scalar_count(result: dict) -> float:
        if result.get("isError", False):
            return -1
        rows = [row for r in first_block_json(result)["data"]["data"]["results"] for row in r.get("data") or []]
        return rows[0][-1] if rows else 0

    wait_for(lambda: scalar_count(aggregate(timeRange="3h")) == 4, f"all four seeded logs for {service} counted")
    assert scalar_count(assert_tool_ok(aggregate())) == 1, "the last hour must hold only the recent log"

    shifted = assert_tool_ok(aggregate(functions=shift))
    assert scalar_count(shifted) == 3, (
        f"timeShift 3600 must count the hour before the window: {first_text_block(shifted)[:600]}"
    )
    assert "were not applied" not in note_blocks(shifted), f"timeShift applies to scalars: {note_blocks(shifted)!r}"

    window_start_ms = time.time() * 1000 - 3600_000
    series = assert_tool_ok(aggregate(requestType="time_series", functions=shift))
    points = [
        point
        for query_result in first_block_json(series)["data"]["data"]["results"]
        for bucket in query_result.get("aggregations") or []
        for one in bucket.get("series") or []
        for point in one.get("values") or []
    ]
    assert sum(point["value"] for point in points) == 3, f"the shifted series must hold the earlier logs: {points}"
    # The points come back on the current window's timestamps, so they overlay an unshifted query.
    assert all(point["timestamp"] >= window_start_ms - 60_000 for point in points), (
        f"shifted points must land inside the requested window: {points}"
    )


def test_query_metrics_applies_functions_before_reduce_to(mcp_client: MCPClient, test_id: str, telemetry: None) -> None:
    """On a scalar request, functions run on the series before reduceTo turns it into one value."""
    metric = f"mcp_e2e_{test_id.replace('-', '_')}_gauge"
    service = f"mcp-e2e-{test_id}"
    # Behind the current minute, whose bucket SigNoz leaves out until the minute ends.
    seed_metrics(service, metric, value=40.0, count=2, age_seconds=120)
    notes: list[str] = []

    def value(**arguments) -> float:
        result = mcp_client.call_tool(
            "signoz_query_metrics",
            {
                "searchContext": "seeded gauge",
                "metricName": metric,
                "requestType": "scalar",
                "reduceTo": "max",
                "timeRange": "1h",
                **arguments,
            },
        )
        if result.get("isError", False):
            return -1
        notes.append(note_blocks(result))
        rows = [row for r in first_block_json(result)["data"]["data"]["results"] for row in r.get("data") or []]
        return rows[0][-1] if rows else 0

    wait_for(lambda: value() > 1, f"seeded gauge {metric} visible through query_metrics")
    assert value(functions=[{"name": "clampMax", "args": [{"value": 1}]}]) == 1, (
        "clampMax must cap the series before reduceTo"
    )
    assert "not applied" not in notes[-1], f"the decisions note must not say functions were skipped: {notes[-1]!r}"


def test_search_logs_select_fields_and_order(mcp_client: MCPClient, test_id: str, telemetry: None) -> None:
    """Rows default to complete records, selectFields returns only the named fields, and orderBy flips the order."""
    service = f"mcp-e2e-{test_id}"
    marker = f"marker-{test_id}"
    seed_logs(service, marker, count=3)

    def search(**arguments) -> dict:
        return mcp_client.call_tool(
            "signoz_search_logs",
            {"searchContext": "seeded logs", "service": service, "timeRange": "1h", **arguments},
        )

    def all_visible() -> bool:
        result = search(limit="10")
        return not result.get("isError", False) and len(query_range_rows(first_text_block(result))) == 3

    wait_for(all_visible, f"all three seeded logs for {service} visible")

    complete_rows = query_range_rows(first_text_block(assert_tool_ok(search(limit="10"))))
    for row in complete_rows:
        assert row.get("attributes_string", {}).get("e2e.marker") == marker, f"attribute map missing: {row}"
        assert row.get("resources_string", {}).get("service.name") == service, f"resource map missing: {row}"
        assert "body" in row and "severity_text" in row, f"log columns missing: {sorted(row)}"

    selected = query_range_rows(
        first_text_block(assert_tool_ok(search(limit="10", selectFields=["service.name", "e2e.marker"])))
    )
    for row in selected:
        assert set(row) == ALWAYS_SELECTED_LOG_FIELDS | {"service.name", "e2e.marker"}, (
            f"selectFields must return only the named fields: {sorted(row)}"
        )
        assert row["service.name"] == service

    newest_first = [row["timestamp"] for row in complete_rows]
    oldest_first = [
        row["timestamp"]
        for row in query_range_rows(first_text_block(assert_tool_ok(search(limit="10", orderBy="timestamp asc"))))
    ]
    assert oldest_first == sorted(newest_first), f"orderBy timestamp asc must return oldest first: {oldest_first}"


def test_search_traces_order_by_duration(mcp_client: MCPClient, test_id: str, telemetry: None) -> None:
    """orderBy on search_traces reaches SigNoz: duration_nano desc returns the slowest span first."""
    service = f"mcp-e2e-{test_id}"
    seed_traces(service, count=3)

    def search(**arguments) -> list[dict]:
        result = mcp_client.call_tool(
            "signoz_search_traces",
            {"searchContext": "seeded spans", "service": service, "timeRange": "1h", "limit": "10", **arguments},
        )
        if result.get("isError", False):
            return []
        return query_range_rows(first_text_block(result))

    wait_for(lambda: len(search()) == 3, f"all three seeded spans for {service} visible")
    durations = [int(row["duration_nano"]) for row in search(orderBy="duration_nano desc")]
    assert durations == sorted(durations, reverse=True), f"spans must come back slowest first: {durations}"


def test_query_metrics_limit_order_having_and_typed_formula_queries(
    mcp_client: MCPClient, test_id: str, telemetry: None
) -> None:
    """limit and orderBy bound the series, having filters them, and typed formulaQueries run."""
    metric = f"mcp_e2e_{test_id.replace('-', '_')}_gauge"
    low, high = f"mcp-e2e-low-{test_id}", f"mcp-e2e-high-{test_id}"
    seed_metrics(low, metric, value=10.0, count=2, age_seconds=120)
    seed_metrics(high, metric, value=1000.0, count=2, age_seconds=120)

    def query(**arguments) -> dict:
        return mcp_client.call_tool(
            "signoz_query_metrics",
            {
                "searchContext": "seeded gauge per service",
                "metricName": metric,
                "groupBy": "service.name",
                "requestType": "scalar",
                "reduceTo": "avg",
                "timeRange": "1h",
                **arguments,
            },
        )

    def both_visible() -> bool:
        result = query()
        if result.get("isError", False):
            return False
        _, rows = aggregate_columns_and_row_count(first_text_block(result))
        return rows == 2

    wait_for(both_visible, "both seeded services visible through query_metrics")

    smallest = assert_tool_ok(query(limit="1", orderBy="__result asc"))
    _, rows = aggregate_columns_and_row_count(first_text_block(smallest))
    assert rows == 1, "limit=1 must return one series"
    assert low in first_text_block(smallest) and high not in first_text_block(smallest), (
        "orderBy __result asc must keep the smallest series"
    )
    assert "limit=1 groups, order=__result asc" in note_blocks(smallest), note_blocks(smallest)

    filtered = assert_tool_ok(query(having="__result > 500"))
    _, rows = aggregate_columns_and_row_count(first_text_block(filtered))
    assert rows == 1 and high in first_text_block(filtered), "having must keep only the large series"

    def formula_rows(result: dict) -> list:
        results = first_block_json(result)["data"]["data"]["results"]
        formula_result = [r for r in results if r.get("queryName") == "C"]
        assert formula_result, (
            f"the formula result C must be returned next to its inputs: {[r.get('queryName') for r in results]}"
        )
        return formula_result[0].get("data") or []

    formula_queries = [{"name": "B", "metricName": metric, "groupBy": "service.name", "reduceTo": "avg"}]
    ratio = assert_tool_ok(query(formula="A / B", formulaQueries=formula_queries))
    assert len(formula_rows(ratio)) == 2, (
        f"the typed formulaQueries item must run and the formula must return both groups: {formula_rows(ratio)}"
    )
    assert "Input validation notice" not in "".join(text_blocks(ratio)), text_blocks(ratio)

    # having filters query A before the formula; SigNoz ignores a having on the formula itself.
    filtered_ratio = assert_tool_ok(query(formula="A / B", formulaQueries=formula_queries, having="__result > 500"))
    assert len(formula_rows(filtered_ratio)) == 1, (
        f"having on query A must leave one formula group: {formula_rows(filtered_ratio)}"
    )
    assert "having (on query A" in note_blocks(filtered_ratio), note_blocks(filtered_ratio)


def test_formula_input_limit_drops_series_and_says_so(mcp_client: MCPClient, test_id: str, telemetry: None) -> None:
    """Pins the formula-input note: a limit on an input applies before the formula and drops its other series.

    A ranks the services 1, 2, 3 and B ranks them the other way, 30, 20, 10.
    seed_metrics writes each gauge as value and value + 1, so the averages are
    0.5 higher and A + B is 32, 23, 14. A limit of 1 on A keeps A's top service,
    whose sum is the smallest; a limit applied to the formula would keep the largest.
    The samples are aged into completed minutes, so the query never reads one
    sample of a pair without the other.
    """
    prefix = f"mcp_e2e_{test_id.replace('-', '_')}_formula"
    metric_a, metric_b = f"{prefix}_a", f"{prefix}_b"
    services = [f"mcp-e2e-{test_id}-{i}" for i in range(3)]
    for i, service in enumerate(services):
        seed_metrics(service, metric_a, value=float(i + 1), count=2, age_seconds=120)
        seed_metrics(service, metric_b, value=float(10 * (3 - i)), count=2, age_seconds=120)

    def request(limit_on_input: bool) -> dict:
        now = int(time.time() * 1000)

        def spec(name: str, metric: str) -> dict:
            return {
                "name": name,
                "signal": "metrics",
                "aggregations": [
                    {"metricName": metric, "timeAggregation": "avg", "spaceAggregation": "sum", "reduceTo": "avg"}
                ],
                "groupBy": [{"name": "service.name"}],
                "filter": {"expression": f"service.name LIKE 'mcp-e2e-{test_id}-%'"},
            }

        first = spec("A", metric_a)
        if limit_on_input:
            first.update({"limit": 1, "order": [{"key": {"name": "__result"}, "direction": "desc"}]})
        return {
            "schemaVersion": "v1",
            "start": now - 3_600_000,
            "end": now,
            "requestType": "scalar",
            "compositeQuery": {
                "queries": [
                    {"type": "builder_query", "spec": first},
                    {"type": "builder_query", "spec": spec("B", metric_b)},
                    {"type": "builder_formula", "spec": {"name": "F", "expression": "A + B"}},
                ]
            },
        }

    def formula_rows(limit_on_input: bool) -> tuple[list[list], str]:
        result = mcp_client.call_tool(
            "signoz_execute_builder_query",
            {"searchContext": "sum two queries per service", "query": request(limit_on_input)},
        )
        assert not result.get("isError", False), first_text_block(result)[:400]
        results = first_block_json(result)["data"]["data"]["results"]
        rows = [row for r in results if r.get("queryName") == "F" for row in r.get("data") or []]
        return rows, note_blocks(result)

    unlimited = {services[0]: 32, services[1]: 23, services[2]: 14}
    wait_for(
        lambda: {row[0]: row[-1] for row in formula_rows(False)[0]} == unlimited,
        f"A + B for all {len(services)} services through the formula",
    )
    rows, notes = formula_rows(True)
    assert [(row[0], row[-1]) for row in rows] == [(services[2], 14)], (
        f"a limit of 1 on input A keeps A's top service: {rows}"
    )
    assert 'query "A" is a formula input with limit 1' in notes, notes
    assert "is a formula input" not in formula_rows(False)[1]
