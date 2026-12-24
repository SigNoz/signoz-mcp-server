"""Trace fields against seeded traces — port of e2e_trace_fields_test.go.

Rows are complete span records with webUrl deep links, the shortcut filters
narrow on the canonical keys, group-bys work, and selectFields returns only the
named fields as flat keys.
All read-only against seeded traces (the Go test read staging's).
"""

import json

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
from fixtures.telemetry import seed_service_calls, seed_traces, wait_for

# SigNoz adds these to every explicit search_traces field list.
ALWAYS_SELECTED_SPAN_FIELDS = {"timestamp", "trace_id", "span_id"}


def test_trace_deep_links_shortcut_filters_and_group_by(mcp_client: MCPClient, test_id: str, telemetry: None) -> None:
    service = f"mcp-e2e-{test_id}"
    seed_traces(service, count=3)

    def search(extra: dict) -> list[dict]:
        result = mcp_client.call_tool(
            "signoz_search_traces",
            {"searchContext": f"traces from {service}", "service": service, "timeRange": "1h", "limit": "5", **extra},
        )
        if result.get("isError", False):
            return []
        return query_range_rows(first_text_block(result))

    # The seeding marks one of the three spans as an error and makes every span
    # 250ms long, so each shortcut filter below must narrow the rows, not just pass.
    def error_and_ok_rows() -> list[dict]:
        found = search({})
        return found if {r.get("has_error") for r in found} >= {True, False} else []

    rows = wait_for(error_and_ok_rows, f"seeded spans for {service} with has_error true and false visible")

    row = next((r for r in rows if r.get("trace_id")), None)
    assert row, f"search_traces returned rows but none carried canonical trace_id: {rows}"
    trace_id = row["trace_id"]
    assert "/trace/" in str(row.get("webUrl")), (
        f"search_traces row webUrl = {row.get('webUrl')!r}, want trace deep link"
    )

    for error in (False, True):
        filtered = assert_tool_ok(
            mcp_client.call_tool(
                "signoz_search_traces",
                {
                    "searchContext": f"traces with error={error} within duration bounds",
                    "service": service,
                    "timeRange": "1h",
                    "limit": "5",
                    "error": error,
                    "minDuration": "0",
                    "maxDuration": "86400000000000",
                },
            )
        )
        filtered_rows = query_range_rows(first_text_block(filtered))
        assert filtered_rows, f"error={error} within duration bounds returned no seeded spans"
        assert all(r.get("has_error") is error for r in filtered_rows), (
            f"error={error} returned rows with another has_error: {[r.get('has_error') for r in filtered_rows]}"
        )
    # The seeded spans are 250ms long. Each bound below is written in a form the
    # duration parameters document: a unit string, nanosecond digits, or a JSON number.
    for bounds, want_rows in (
        ({"maxDuration": "1000000"}, False),
        ({"maxDuration": "1ms"}, False),
        ({"maxDuration": 1000000}, False),
        ({"minDuration": "200ms", "maxDuration": "1s"}, True),
        ({"minDuration": "300ms"}, False),
    ):
        bounded = assert_tool_ok(
            mcp_client.call_tool(
                "signoz_search_traces",
                {"searchContext": f"traces within {bounds}", "service": service, "timeRange": "1h", **bounds},
            )
        )
        assert bool(query_range_rows(first_text_block(bounded))) is want_rows, (
            f"duration bounds {bounds} should {'match' if want_rows else 'exclude'} the 250ms seeded spans"
        )

    grouped = assert_tool_ok(
        mcp_client.call_tool(
            "signoz_aggregate_traces",
            {
                "searchContext": "trace count by service",
                "timeRange": "1h",
                "aggregations": "count()",
                "groupBy": "service.name",
                "limit": "5",
                "requestType": "scalar",
            },
        )
    )
    columns, row_count = aggregate_columns_and_row_count(first_text_block(grouped))
    assert row_count > 0, "aggregate_traces groupBy=service.name returned no aggregate rows despite recent trace rows"
    assert "service.name" in columns, f"aggregate_traces groupBy columns missing service.name; columns: {columns}"

    details = assert_tool_ok(
        mcp_client.call_tool("signoz_get_trace_details", {"searchContext": f"trace {trace_id}", "traceId": trace_id})
    )
    assert "/trace/" in first_block_json(details).get("webUrl", ""), "get_trace_details response missing trace webUrl"


def test_search_traces_complete_rows_and_select_fields(mcp_client: MCPClient, test_id: str, telemetry: None) -> None:
    """Rows default to complete span records; selectFields returns only the named fields as flat keys."""
    service = f"mcp-e2e-{test_id}"
    seed_traces(service, count=2)

    def search(extra: dict) -> list[dict]:
        result = mcp_client.call_tool(
            "signoz_search_traces",
            {"searchContext": f"traces from {service}", "service": service, "timeRange": "1h", "limit": "5", **extra},
        )
        if result.get("isError", False):
            return []
        return query_range_rows(first_text_block(result))

    rows = wait_for(lambda: search({}), f"seeded traces for {service} visible")
    for row in rows:
        assert row.get("attributes", {}).get("e2e.marker") == service, f"span attributes missing: {row}"
        assert row.get("resource", {}).get("service.name") == service, f"span resource missing: {row}"
        assert {"name", "duration_nano", "events", "links"} <= set(row), f"span fields missing: {sorted(row)}"
    page = assert_tool_ok(
        mcp_client.call_tool(
            "signoz_search_traces",
            {"searchContext": f"traces from {service}", "service": service, "timeRange": "1h", "limit": "5"},
        )
    )
    assert "hasMore" in note_blocks(page), f"expected a completeness note with hasMore: {note_blocks(page)!r}"

    # Each accepted form returns the seeded span attribute e2e.marker as its own
    # flat key, next to the named fields and the ones SigNoz always adds.
    for select_fields, named in (
        (["e2e.marker"], {"e2e.marker"}),
        (["attribute.e2e.marker", "service.name"], {"e2e.marker", "service.name"}),
        ("e2e.marker, name", {"e2e.marker", "name"}),
    ):
        rows = search({"selectFields": select_fields})
        assert rows, f"selectFields={select_fields!r} returned no rows"
        for row in rows:
            assert row.get("e2e.marker") == service, (
                f"selectFields={select_fields!r} row lacks flat e2e.marker={service!r}; row keys: {sorted(row)}"
            )
            assert set(row) - {"webUrl"} == ALWAYS_SELECTED_SPAN_FIELDS | named, (
                f"selectFields={select_fields!r} must return only the named fields: {sorted(row)}"
            )

    invalid = mcp_client.call_tool(
        "signoz_search_traces",
        {"searchContext": "bad selectFields", "service": service, "timeRange": "1h", "selectFields": [1, 2]},
    )
    assert invalid.get("isError", False), "non-string selectFields items must be rejected"
    assert "selectFields" in first_text_block(invalid), f"error must name selectFields: {first_text_block(invalid)!r}"

    # An unknown field is never silent: SigNoz either rejects the key or runs the
    # query and returns a key-not-found warning in the response's data.warning.
    unknown_key = f"mcp.e2e.absent.{test_id.replace('-', '_')}"
    unknown = mcp_client.call_tool(
        "signoz_search_traces",
        {"searchContext": "unknown field", "service": service, "timeRange": "1h", "selectFields": [unknown_key]},
    )
    assert unknown_key in text_blocks(unknown), (
        f"unknown selectFields key {unknown_key!r} was dropped silently: {text_blocks(unknown)[:600]}"
    )


def test_shortcut_filters_narrow_an_or_filter(mcp_client: MCPClient, test_id: str, telemetry: None) -> None:
    """The service shortcut ANDs with the whole filter, so a top-level OR cannot escape it."""
    service = f"mcp-e2e-{test_id}"
    other = f"mcp-e2e-other-{test_id}"
    seed_traces(service, count=2)
    seed_traces(other, count=2)
    either = f"service.name = '{other}' OR service.name = '{service}'"

    def search(extra: dict) -> list[dict]:
        result = mcp_client.call_tool(
            "signoz_search_traces",
            {
                "searchContext": f"spans from {service} or {other}",
                "filter": either,
                "timeRange": "1h",
                "limit": "20",
                **extra,
            },
        )
        if result.get("isError", False):
            return []
        return query_range_rows(first_text_block(result))

    # Wait until both services are visible, so the narrowed search below can fail.
    def both_visible() -> list[dict]:
        rows = search({})
        return rows if {r.get("resource", {}).get("service.name") for r in rows} == {service, other} else []

    wait_for(both_visible, f"seeded spans for {service} and {other} visible")
    rows = search({"service": service})
    assert rows, f"the service shortcut with an OR filter returned no spans for {service}"
    services = {r.get("resource", {}).get("service.name") for r in rows}
    assert services == {service}, f"service shortcut did not narrow the OR filter; got services {services}"


def test_trace_details_finds_a_trace_by_id_alone(mcp_client: MCPClient, test_id: str, telemetry: None) -> None:
    """Pins the contract the get_trace_details description teaches: no time window, traceId alone returns the
    overview, a list span has only service.name unless selected, spanId returns the span whole, and an unknown
    trace is NOT_FOUND."""
    service = f"mcp-e2e-{test_id}"
    trace_id = seed_traces(service, child_kind="client")[0]

    def call(arguments: dict) -> dict:
        return mcp_client.call_tool(
            "signoz_get_trace_details", {"searchContext": f"trace {trace_id}", "traceId": trace_id, **arguments}
        )

    def overview() -> dict:
        result = call({})
        return {} if result.get("isError", False) else first_block_json(result)

    trace = wait_for(overview, f"trace {trace_id} found by ID")
    summary = trace["summary"]
    assert summary.get("totalSpansCount") == 2, f"the overview counts other spans: {summary}"
    assert summary.get("rootServiceName") == service, f"the overview names another root service: {summary}"

    listed = first_block_json(assert_tool_ok(call({"scope": "all"})))
    # The 100 ms client span counts toward service own time but not estimated local work.
    (service_stats,) = trace["services"]
    assert service_stats["serviceName"] == service
    assert service_stats["ownTimeNano"] == 250_000_000
    assert service_stats["ownTimeExcludingOutboundNano"] == 150_000_000
    assert [item["treeStats"]["ownTimeNano"] for item in listed["items"]] == [150_000_000, 100_000_000]
    spans = [item["span"] for item in listed["items"]]
    assert [s.get("trace_id") for s in spans] == [trace_id, trace_id], f"the span list returned other spans: {spans}"
    assert spans[0].get("resource", {}).get("service.name") == service, f"list span missing service.name: {spans[0]}"
    assert not spans[0].get("attributes"), f"an unselected list span carried attributes: {spans[0]}"
    assert listed["pagination"]["hasMore"] is False, listed["pagination"]

    misspelled = "e2e.markre"
    warned = first_block_json(assert_tool_ok(call({"scope": "all", "selectFields": [misspelled]})))
    assert any(isinstance(w, str) and misspelled in w and w in warned["notes"] for w in warned["warnings"]), warned

    children = first_block_json(assert_tool_ok(call({"spanId": spans[0]["span_id"], "scope": "children"})))
    found = first_block_json(assert_tool_ok(call({"filter": "search('e2e-operation-child')"})))
    for result in (children, found):
        assert [item["span"]["span_id"] for item in result["items"]] == [spans[1]["span_id"]], result
    missing = first_block_json(assert_tool_ok(call({"filter": "search('no-such-operation')"})))
    assert missing["items"] == [] and missing["total"] == 0, missing
    failures = first_block_json(assert_tool_ok(call({"view": "error_origins"})))
    assert failures["errorOrigins"]["items"][0]["span"]["span_id"] == spans[0]["span_id"], failures

    # Opened by spanId, the span is its complete record: the seeding sets
    # e2e.marker as a span attribute and service.name as a resource attribute.
    detail = first_block_json(assert_tool_ok(call({"spanId": spans[0]["span_id"], "includeOverview": True})))
    assert detail["traceOverview"]["summary"]["rootServiceName"] == service, detail
    span = detail["span"]
    assert span.get("attributes", {}).get("e2e.marker") == service, f"span attributes missing: {span}"
    assert span.get("resource", {}).get("service.name") == service, f"span resource missing: {span}"

    selected = first_block_json(assert_tool_ok(call({"spanId": span["span_id"], "selectFields": ["e2e.marker"]})))
    assert selected["span"]["attributes"] == {"e2e.marker": service}, selected

    unknown = mcp_client.call_tool(
        "signoz_get_trace_details", {"searchContext": "trace that never existed", "traceId": "0" * 32}
    )
    assert unknown.get("isError", False), f"an unknown trace ID returned a result: {first_text_block(unknown)[:400]}"
    assert result_code(unknown) == "NOT_FOUND"


def test_is_root_selects_root_spans(mcp_client: MCPClient, test_id: str, telemetry: None) -> None:
    """Pins the isRoot span-scope filter the traces guide teaches: child spans are excluded."""
    service = f"mcp-e2e-{test_id}"
    seed_traces(service, count=2, child_kind="internal")

    def search(extra: dict) -> list[dict]:
        result = mcp_client.call_tool(
            "signoz_search_traces",
            {"searchContext": f"spans of {service}", "service": service, "timeRange": "1h", "limit": "20", **extra},
        )
        if result.get("isError", False):
            return []
        return query_range_rows(first_text_block(result))

    # Wait until the child spans are visible, so the isRoot search below can fail.
    wait_for(lambda: len(search({})) == 4, f"root and child spans for {service} visible")
    children = search({"filter": "search('e2e-operation-child')"})
    assert [r.get("name") for r in children] == ["e2e-operation-child"] * 2, children
    rows = search({"filter": "isRoot = true"})
    assert sorted(r.get("name") for r in rows) == ["e2e-operation", "e2e-operation"], (
        f"isRoot = true must return only the two roots: {rows}"
    )


ENTRY_SPANS = "isEntryPoint = true OR isRoot = true"
SERVER_ENTRIES = f"({ENTRY_SPANS}) AND kind_string = 'Server'"


def test_entry_spans_count_each_request_once(mcp_client: MCPClient, test_id: str, telemetry: None) -> None:
    """Pins the request-rate, Server-scope, and filter-only scope-selector rules the trace tools teach.

    Each request reaches the caller as a root server span with a second server span
    inside it, and reaches the callee as one server span under a remote parent. One
    extra Internal root span on the caller pins why incoming server counts add
    kind_string = 'Server' to the entry-span filter.
    """
    caller, callee = f"mcp-e2e-{test_id}-web", f"mcp-e2e-{test_id}-api"
    calls = 3
    seed_service_calls(
        caller,
        callee,
        count=calls,
        callee_duration_ns=50_000_000,
        environment=f"mcp-e2e-{test_id}",
        inner_server_span=True,
    )
    seed_traces(caller, span_name="e2e-internal-job", count=1, root_kind="internal")

    def count(service: str, filter_expr: str | None = None) -> int | None:
        args = {"searchContext": f"request count of {service}", "service": service, "aggregations": "count()"}
        if filter_expr:
            args["filter"] = filter_expr
        result = mcp_client.call_tool("signoz_aggregate_traces", {**args, "timeRange": "1h"})
        if result.get("isError", False):
            return None
        payload = json.loads(first_text_block(result))
        rows = [row for r in payload["data"]["data"]["results"] for row in r.get("data") or []]
        return int(rows[0][-1]) if rows else 0

    # Wait for every span, then for the entry-point index, so every count below can fail.
    wait_for(lambda: count(caller) == 3 * calls + 1, f"root, inner server, client, and internal spans for {caller}")
    wait_for(lambda: count(callee, ENTRY_SPANS) == calls, f"entry spans for {callee}")

    assert count(caller, ENTRY_SPANS) == calls + 1, "entry spans include the Internal root as well as server roots"
    assert count(caller, SERVER_ENTRIES) == calls, (
        "adding kind_string = 'Server' keeps only incoming server requests, excluding nested server and Internal roots"
    )
    assert count(caller, "kind_string = 'Server'") == 2 * calls, "server spans alone count each request twice"
    assert count(caller, "isRoot = true") == calls + 1, "isRoot = true matches roots of any span kind"
    assert count(caller, "isEntryPoint = true") == 0, "the caller's root and nested work must stay out of this count"
    assert count(callee, "isRoot = true") == 0, "a span under a remote parent is an entry point, not a root"
    assert count(callee, "isEntryPoint = true") == calls, "each call enters the callee under a remote parent"

    # The all-span count's note names the filter whose count above is the request count.
    args = {"searchContext": "request count", "service": caller, "aggregations": "count()", "timeRange": "1h"}
    all_spans_notes = note_blocks(assert_tool_ok(mcp_client.call_tool("signoz_aggregate_traces", args)))
    assert ENTRY_SPANS in all_spans_notes, all_spans_notes

    # SigNoz rejects filter-only span scope selectors in groupBy and selectFields,
    # and MCP adds recovery guidance pointing callers to separate filtered queries.
    for tool_name, tool_args, want_upstream in (
        (
            "signoz_aggregate_traces",
            {
                "searchContext": "group by isRoot",
                "service": caller,
                "aggregations": "count()",
                "groupBy": "isRoot",
                "timeRange": "1h",
            },
            "can be filtered but not selected or grouped",
        ),
        (
            "signoz_search_traces",
            {
                "searchContext": "select isEntryPoint",
                "service": caller,
                "selectFields": ["isEntryPoint"],
                "timeRange": "1h",
            },
            "isRoot and isEntryPoint fields are not supported in selectFields",
        ),
    ):
        rejected = mcp_client.call_tool(tool_name, tool_args)
        assert rejected.get("isError", False), f"{tool_name} should reject filter-only scope selector: {rejected}"
        assert result_code(rejected) == "VALIDATION_FAILED", rejected
        text = first_text_block(rejected)
        assert want_upstream in text, text
        assert '"isRoot = true"' in text and '"isEntryPoint = true"' in text, text


def test_http_requests_exclude_grpc_server_entries(mcp_client: MCPClient, test_id: str, telemetry: None) -> None:
    """SigNoz derives http_method from both generations of HTTP instrumentation."""
    service = f"mcp-e2e-{test_id}"
    seed_traces(service, span_name="GET /cart", root_attributes={"http.request.method": "GET"})
    seed_traces(service, span_name="POST /cart", root_attributes={"http.method": "POST"})
    seed_traces(service, span_name="cart.Cart/Get", root_attributes={"rpc.system.name": "grpc"})

    def aggregate(expression: str) -> dict:
        return mcp_client.call_tool(
            "signoz_aggregate_traces",
            {
                "searchContext": "request count by operation",
                "service": service,
                "aggregations": "count()",
                "groupBy": ["name", "http_method"],
                "filter": expression,
                "timeRange": "1h",
            },
        )

    def all_visible() -> bool:
        result = aggregate(SERVER_ENTRIES)
        return not result.get("isError") and len(scalar_rows(result)) == 3

    wait_for(all_visible, f"HTTP and gRPC operations for {service} visible")
    rows = scalar_rows(assert_tool_ok(aggregate(f"{SERVER_ENTRIES} AND http_method != ''")))
    assert {(row["name"], row["http_method"]) for row in rows} == {("GET /cart", "GET"), ("POST /cart", "POST")}


def test_span_metrics_count_every_span_and_say_so(mcp_client: MCPClient, test_id: str, telemetry: None) -> None:
    """signoz_calls_total counts one call per span; signoz_list_services counts requests."""
    caller, callee = f"mcp-e2e-{test_id}-web", f"mcp-e2e-{test_id}-api"
    calls = 4
    seed_service_calls(
        caller,
        callee,
        count=calls,
        callee_duration_ns=50_000_000,
        environment=f"mcp-e2e-{test_id}",
        inner_server_span=True,
    )

    def span_metric_count(key: str = "service.name") -> dict | None:
        result = mcp_client.call_tool(
            "signoz_query_metrics",
            {
                "searchContext": f"request count of {caller}",
                "metricName": "signoz_calls_total",
                "filter": f"{key} = '{caller}'",
                "timeAggregation": "increase",
                "reduceTo": "sum",
                "requestType": "scalar",
                "timeRange": "1h",
            },
        )
        if result.get("isError", False):
            return None
        payload = json.loads(first_text_block(result))
        rows = [row for r in payload["data"]["data"]["results"] for row in r.get("data") or []]
        return result if rows and rows[0][-1] == 3 * calls else None

    # The collector flushes span metrics on an interval, so wait for all three spans per request.
    result = wait_for(span_metric_count, f"signoz_calls_total for {caller} counting every span", timeout=300)
    # The note names signoz_list_services, whose count below is the request count, and the entry-span
    # filter test_entry_spans_count_each_request_once proves.
    notes = note_blocks(result)
    assert "signoz_list_services" in notes and ENTRY_SPANS in notes, notes
    # Metric filters read every field context from one label set, which the note's service match relies on.
    for key in ("attribute.service.name", "resource.service.name"):
        assert span_metric_count(key), f"filter {key} = '{caller}' did not select the same {3 * calls} span calls"

    def listed_calls() -> list:
        services = json.loads(
            first_text_block(
                assert_tool_ok(
                    mcp_client.call_tool(
                        "signoz_list_services", {"searchContext": "services", "timeRange": "1h", "limit": "1000"}
                    )
                )
            )
        )
        entries = services if isinstance(services, list) else services.get("data") or []
        return [entry.get("numCalls") for entry in entries if entry.get("serviceName") == caller]

    # Span metrics can flush before the spans are queryable, so wait for the service to be listed.
    numbers = wait_for(listed_calls, f"{caller} in signoz_list_services")
    assert numbers == [calls], f"signoz_list_services numCalls for {caller}: {numbers}"


def test_group_by_resolves_custom_and_intrinsic_trace_fields(
    mcp_client: MCPClient, test_id: str, telemetry: None
) -> None:
    """SigNoz resolves bare groupBy names; no MCP field list names e2e.marker."""
    service = f"mcp-e2e-{test_id}"
    seed_traces(service, count=3)

    def grouped() -> list:
        result = mcp_client.call_tool(
            "signoz_aggregate_traces",
            {
                "searchContext": f"span count by marker and error for {service}",
                "service": service,
                "aggregations": "count()",
                "groupBy": ["e2e.marker", "has_error"],
                "timeRange": "1h",
                "requestType": "scalar",
            },
        )
        if result.get("isError", False):
            return []
        payload = json.loads(first_text_block(result))
        rows = [row for r in payload["data"]["data"]["results"] for row in r.get("data") or []]
        return rows if sum(row[-1] for row in rows) == 3 else []

    rows = wait_for(grouped, f"grouped spans for {service}")
    # The seeding sets e2e.marker to the service name and marks one span as an error.
    assert {(row[0], str(row[1]).lower()) for row in rows} == {(service, "true"), (service, "false")}, rows
