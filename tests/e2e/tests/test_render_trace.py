"""A trace drawn by signoz_render_trace, against the pinned release.

The tool reads the trace through SigNoz's waterfall endpoint, the one the SigNoz
trace page calls, and the trace view draws the tree from fields of that
response. A renamed field reaches the view as an empty one, which it cannot
report, so this suite checks each field the view reads on a seeded root span
and its child. A trace under SigNoz's span limit comes back whole; the window
of a larger trace is not seeded here.
"""

from fixtures.mcpclient import MCPClient, assert_tool_ok, text_blocks
from fixtures.results import first_block_json, first_text_block, query_range_rows, result_code
from fixtures.telemetry import seed_traces, wait_for


def _render(mcp_client: MCPClient, trace_id: str) -> dict:
    return mcp_client.call_tool(
        "signoz_render_trace", {"searchContext": f"show me trace {trace_id}", "traceId": trace_id}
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
        data = first_block_json(result)["data"]
        return result if data.get("totalSpansCount") == 2 else None

    result = wait_for(both_spans, f"trace {trace_id} with its root and child span")
    payload = first_block_json(result)
    data = payload["data"]

    # The waterfall endpoint answered: the release has it, so the tool did not fall back.
    assert "waterfall endpoint" not in text_blocks(result), (
        f"the tool fell back to the details query: {payload.get('notes')}"
    )
    assert data["hasMore"] is False, f"a two-span trace came back as a window: {data}"
    assert data["hasMissingSpans"] is False
    assert data["totalErrorSpansCount"] == 1

    # The tree in SigNoz's order: the root at level 0 with one span under it, then its child.
    root, child = data["spans"]
    assert (root["name"], child["name"]) == ("e2e-operation", "e2e-operation-child")
    assert (root["level"], child["level"]) == (0, 1)
    assert (root["has_children"], child["has_children"]) == (True, False)
    assert (root["sub_tree_node_count"], child["sub_tree_node_count"]) == (2, 1)
    assert root["parent_span_id"] == "", f"root span: {root}"
    assert child["parent_span_id"] == root["span_id"], f"child span: {child}"
    assert {root["trace_id"], child["trace_id"]} == {trace_id}

    # Starts in Unix milliseconds, durations in nanoseconds: the child runs 50 ms to 150 ms into the root.
    assert child["time_unix"] - root["time_unix"] == 50, (root, child)
    assert data["startTimestampMillis"] == root["time_unix"]
    assert data["endTimestampMillis"] - data["startTimestampMillis"] == 250, data
    assert (root["duration_nano"], child["duration_nano"]) == (250_000_000, 100_000_000)
    assert (root["kind_string"], child["kind_string"]) == ("Server", "Internal")
    # The seeding marks the root as an error and the child as OK.
    assert (root["has_error"], child["has_error"]) == (True, False)
    assert (root["status_code_string"], child["status_code_string"]) == ("Error", "Ok")
    assert isinstance(root["status_message"], str)
    assert root["resource"]["service.name"] == service
    assert root["attributes"]["e2e.marker"] == service
    assert isinstance(root["events"], list) and isinstance(root["references"], list), f"events and references: {root}"

    # The same spans as the details tool reads: the waterfall adds the tree, not other spans.
    direct = assert_tool_ok(
        mcp_client.call_tool("signoz_get_trace_details", {"searchContext": f"trace {trace_id}", "traceId": trace_id})
    )
    rows = query_range_rows(first_text_block(direct))
    assert {row["span_id"] for row in rows} == {root["span_id"], child["span_id"]}


def test_a_trace_id_signoz_does_not_know_is_not_found(mcp_client: MCPClient) -> None:
    result = _render(mcp_client, "0" * 32)

    assert result.get("isError", False), f"an unknown trace ID returned a trace: {text_blocks(result)[:400]}"
    assert result_code(result) == "NOT_FOUND", text_blocks(result)[:400]
    assert "trace not found" in text_blocks(result)
