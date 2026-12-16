"""A trace drawn by signoz_render_trace, against the pinned release.

The tool reads the trace detail routes signoz_get_trace_details reads: the
summary, the span list in tree order, and with spanId the span, its ancestors
and its descendants; for a trace too large for one result, also its highlights.
The trace view draws the tree and the highlights from fields of those
responses. A renamed field reaches the view as an empty one, which it cannot
report, so this suite checks each field the view reads on a seeded root span
and its child, and on the highlights of a trace whose only error is deep in it.
"""

from fixtures.mcpclient import MCPClient, assert_tool_ok, text_blocks
from fixtures.results import first_block_json, result_code
from fixtures.telemetry import seed_trace_with_deep_error, seed_traces, wait_for


def _render(mcp_client: MCPClient, trace_id: str, **extra: str) -> dict:
    return mcp_client.call_tool(
        "signoz_render_trace", {"searchContext": f"show me trace {trace_id}", "traceId": trace_id, **extra}
    )


def test_a_rendered_trace_carries_the_tree_and_span_fields_the_waterfall_reads(
    mcp_client: MCPClient, test_id: str, telemetry: None
) -> None:
    service = f"mcp-e2e-{test_id}-waterfall"
    (trace_id,) = seed_traces(service, count=1, with_child=True)

    def both_spans() -> dict | None:
        result = _render(mcp_client, trace_id)
        if result.get("isError", False):
            return None
        payload = first_block_json(result)
        return payload if payload["summary"].get("totalSpansCount") == 2 else None

    payload = wait_for(both_spans, f"trace {trace_id} with its root and child span")
    summary = payload["summary"]
    assert summary["hasMissingSpans"] is False
    assert summary["totalErrorSpansCount"] == 1
    assert payload["traceSpanCount"] == 2 and payload["pagination"]["hasMore"] is False, payload["pagination"]
    assert payload["traceId"] == trace_id, payload.get("traceId")
    assert "/trace/" in payload.get("webUrl", ""), payload.get("webUrl")
    assert "highlights" not in payload, "a trace drawn whole asked for highlights"

    # The tree in SigNoz's order: the root at level 0 with one span below it, then its child, each compact.
    root, child = (item["span"] for item in payload["items"])
    root_stats, child_stats = (item["treeStats"] for item in payload["items"])
    assert (root["name"], child["name"]) == ("e2e-operation", "e2e-operation-child")
    assert (root_stats["level"], child_stats["level"]) == (0, 1)
    assert (root_stats["subtreeSpanCount"], child_stats["subtreeSpanCount"]) == (1, 0)
    assert root["parent_span_id"] == "", f"root span: {root}"
    assert child["parent_span_id"] == root["span_id"], f"child span: {child}"
    assert "attributes" not in root and "events" not in root, f"a compact span: {root}"

    # Starts in Unix milliseconds, durations in nanoseconds: the child runs 50 ms to 150 ms into the root.
    assert child["time_unix"] - root["time_unix"] == 50, (root, child)
    assert summary["startTimestampMillis"] == root["time_unix"]
    assert summary["endTimestampMillis"] - summary["startTimestampMillis"] == 250, summary
    assert (root["duration_nano"], child["duration_nano"]) == (250_000_000, 100_000_000)
    assert (root["kind_string"], child["kind_string"]) == ("Server", "Internal")
    # The seeding marks the root as an error and the child as OK.
    assert (root["has_error"], child["has_error"]) == (True, False)
    assert (root["status_code_string"], child["status_code_string"]) == ("Error", "Ok")
    assert isinstance(root["status_message"], str)
    assert root["service.name"] == service, f"root span: {root}"

    # Centered on the child: its parent above it, and the child whole with its attributes and references.
    centered = first_block_json(assert_tool_ok(_render(mcp_client, trace_id, spanId=child["span_id"])))
    assert [item["span"]["span_id"] for item in centered["ancestors"]] == [root["span_id"]], centered["ancestors"]
    assert centered["ancestors"][0]["treeStats"]["level"] == 0
    assert centered["span"]["span_id"] == child["span_id"]
    assert centered["span"]["attributes"]["e2e.marker"] == service, centered["span"]
    assert isinstance(centered["span"]["events"], list)
    assert isinstance(centered["span"]["references"], list), centered["span"]
    assert centered["span"]["resource"]["service.name"] == service, centered["span"]
    assert centered["spanPagination"] == {"hasMore": False}, centered["spanPagination"]
    assert centered["ancestorCount"] == 1 and centered["ancestorPagination"]["hasMore"] is False, centered
    assert centered["items"] == [] and centered["descendantCount"] == 0, centered


def test_a_trace_too_large_to_draw_whole_highlights_its_deep_error_and_where_time_went(
    mcp_client: MCPClient, test_id: str, telemetry: None
) -> None:
    service = f"mcp-e2e-{test_id}-highlights"
    trace_id, ids = seed_trace_with_deep_error(service)
    total = 146

    def every_span() -> dict | None:
        result = _render(mcp_client, trace_id)
        if result.get("isError", False):
            return None
        payload = first_block_json(result)
        return payload if payload["traceSpanCount"] == total else None

    payload = wait_for(every_span, f"trace {trace_id} with its {total} spans")
    drawn = [item["span"]["span_id"] for item in payload["items"]]
    assert 0 < len(drawn) < total and payload["pagination"]["hasMore"] is True, (len(drawn), payload["pagination"])
    assert ids["charge"] not in drawn, "the error span is among the spans drawn, so this trace tests nothing"
    highlights = payload["highlights"]
    assert set(highlights) == {"errorOrigins", "unmarkedFailures", "timeSpent"}, set(highlights)

    # The one error origin: the deep error span, with the compact fields the view draws.
    origins = highlights["errorOrigins"]
    assert origins["total"] == 1 and len(origins["items"]) == 1, origins
    charge, charge_stats = origins["items"][0]["span"], origins["items"][0]["treeStats"]
    assert charge["span_id"] == ids["charge"] and charge["parent_span_id"] == ids["authorize"], charge
    assert (charge["name"], charge["service.name"], charge["has_error"]) == ("charge card", service, True), charge
    assert charge["duration_nano"] == 400_000_000 and isinstance(charge["time_unix"], int), charge
    assert charge["time_unix"] - payload["summary"]["startTimestampMillis"] == 400, charge
    assert charge_stats["level"] == 5 and "attributes" not in charge, (charge_stats, charge)

    # Where time went: sibling groups by summed own time, each shown by its longest span.
    spent = highlights["timeSpent"]
    assert spent["total"] == 7, spent["total"]
    assert [item["span"]["span_id"] for item in spent["items"]] == [ids["charge"], ids["select"], ids["authorize"]], (
        spent
    )
    alone, group = spent["items"][0]["treeStats"], spent["items"][1]["treeStats"]
    assert "sameNameSiblings" not in alone and alone["ownTimeNano"] == 400_000_000, alone
    assert group["sameNameSiblings"]["spanCount"] == 140, group
    assert group["sameNameSiblings"]["ownTimeNano"] == 281_000_000, group

    # No span here reports a failure without the error flag; the list is there with its total.
    assert isinstance(highlights["unmarkedFailures"]["items"], list), highlights["unmarkedFailures"]
    assert isinstance(highlights["unmarkedFailures"]["total"], int), highlights["unmarkedFailures"]
    notes = payload["notes"]
    assert any(note.startswith("highlights holds where to look in the whole trace") for note in notes), notes


def test_unknown_trace_and_span_ids_are_rejected(mcp_client: MCPClient, test_id: str, telemetry: None) -> None:
    unknown = _render(mcp_client, "0" * 32)
    assert unknown.get("isError", False), f"an unknown trace ID returned a trace: {text_blocks(unknown)[:400]}"
    assert result_code(unknown) == "NOT_FOUND", text_blocks(unknown)[:400]

    (trace_id,) = seed_traces(f"mcp-e2e-{test_id}-span", count=1)
    wait_for(lambda: not _render(mcp_client, trace_id).get("isError", False), f"trace {trace_id} found by ID")
    missing = _render(mcp_client, trace_id, spanId="0" * 16)
    assert missing.get("isError", False), (
        f"a span the trace does not have returned a trace: {text_blocks(missing)[:400]}"
    )
    assert result_code(missing) == "VALIDATION_FAILED", text_blocks(missing)[:400]
    assert '"spanId"' in text_blocks(missing)
