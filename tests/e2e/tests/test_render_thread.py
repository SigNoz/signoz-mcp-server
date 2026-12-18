"""The conversation of an AI agent trace drawn by signoz_render_thread, against the pinned release.

The tool reads the trace's summary and its thread, the routes signoz_get_trace_details
reads for view "thread". The thread view draws totals from the summary's ai counts,
cards from each thread span's fields and gen_ai attributes, and messages from the
formatted input and output SigNoz builds from the span's message attributes. A renamed
field reaches the view as an empty one, which it cannot report, so this suite checks
each field the view reads on a seeded agent conversation. It also checks the property
the view folds replayed history on: a model call's input repeats the earlier call's
input and output with the same role and parts.
"""

from fixtures.mcpclient import MCPClient, assert_tool_ok, text_blocks
from fixtures.results import first_block_json, result_code
from fixtures.telemetry import seed_ai_conversation, seed_traces, wait_for


def _render(mcp_client: MCPClient, trace_id: str) -> dict:
    return mcp_client.call_tool(
        "signoz_render_thread", {"searchContext": f"show me the conversation of trace {trace_id}", "traceId": trace_id}
    )


def _without_finish(messages: list[dict]) -> list[dict]:
    return [{"role": message["role"], "parts": message["parts"]} for message in messages]


def test_a_rendered_thread_carries_the_fields_the_conversation_view_reads(
    mcp_client: MCPClient, test_id: str, telemetry: None
) -> None:
    service = f"mcp-e2e-{test_id}-thread"
    trace_id, ids = seed_ai_conversation(service)

    def every_span() -> dict | None:
        result = _render(mcp_client, trace_id)
        if result.get("isError", False):
            return None
        payload = first_block_json(result)
        return payload if len(payload["spans"]) == 4 else None

    payload = wait_for(every_span, f"trace {trace_id} with its four AI spans")
    assert payload["traceId"] == trace_id, payload.get("traceId")
    # The link opens the trace page on its Thread tab; the view hands it to the host unchanged.
    assert payload.get("webUrl", "").endswith(f"/trace/{trace_id}?tab=thread"), payload.get("webUrl")
    assert payload["pagination"] == {"hasMore": False}, payload["pagination"]
    assert "omittedMessages" not in payload and "truncatedFieldCount" not in payload, sorted(payload)

    # Totals over the whole trace: the summary's bounds and its ai counts.
    summary = payload["summary"]
    assert summary["endTimestampMillis"] - summary["startTimestampMillis"] == 900, summary
    assert summary["totalErrorSpansCount"] == 0, summary
    ai = summary["ai"]
    assert (ai["llmCallCount"], ai["toolCallCount"]) == (2, 1), ai
    assert (ai["tokens"]["input"], ai["tokens"]["output"]) == (700, 50), ai["tokens"]
    assert {"cacheRead", "cacheWrite", "reasoning"} <= set(ai["tokens"]), ai["tokens"]

    # The spans in time order, each with the fields a card shows.
    agent, ask, tool, answer = payload["spans"]
    assert [span["span_id"] for span in payload["spans"]] == [ids["agent"], ids["ask"], ids["tool"], ids["answer"]]
    for span in payload["spans"]:
        assert span["service.name"] == service, span
        assert isinstance(span["time_unix"], int) and isinstance(span["duration_nano"], int), span
        assert (span["has_error"], span["status_code_string"]) == (False, "Ok"), span
        assert isinstance(span["status_message"], str) and isinstance(span["formatterWarnings"], list), span
        assert not {"resource", "events", "references", "trace_id"} & set(span), sorted(span)
    assert ask["time_unix"] - agent["time_unix"] == 100 and ask["duration_nano"] == 200_000_000, ask
    # Only the attributes the view reads are kept. SigNoz may also stamp a cost when a pricing rule matches.
    kept = {
        "gen_ai.request.model",
        "gen_ai.tool.name",
        "gen_ai.agent.name",
        "gen_ai.usage.input_tokens",
        "gen_ai.usage.output_tokens",
        "gen_ai.usage.cache_read.input_tokens",
        "gen_ai.usage.cache_creation.input_tokens",
        "gen_ai.usage.reasoning.output_tokens",
        "signoz.gen_ai.usage.tokens.cost",
    }
    for span in payload["spans"]:
        assert set(span["attributes"]) <= kept, sorted(span["attributes"])
    assert agent["attributes"]["gen_ai.agent.name"] == "e2e-agent", agent["attributes"]
    assert (agent["formattedInput"], agent["formattedOutput"]) == ([], []), agent
    assert ask["attributes"]["gen_ai.request.model"] == "gpt-4o-mini", ask["attributes"]
    assert (ask["attributes"]["gen_ai.usage.input_tokens"], ask["attributes"]["gen_ai.usage.output_tokens"]) == (
        300,
        20,
    )
    assert tool["attributes"]["gen_ai.tool.name"] == "lookup_order", tool["attributes"]

    # The messages, as SigNoz formats them: roles, parts by type, and the finish reason it maps.
    lookup = {"type": "tool_call", "id": "call_e2e_1", "name": "lookup_order", "arguments": {"order_id": "ord_7719"}}
    assert [message["role"] for message in ask["formattedInput"]] == ["system", "user"], ask["formattedInput"]
    assert ask["formattedInput"][1]["parts"] == [{"type": "text", "content": "Where is order ord_7719?"}]
    assert ask["formattedOutput"] == [{"role": "assistant", "parts": [lookup], "finish_reason": "tool_call"}], ask
    # A tool span's call and result carry the call's id, which links them to the model's call.
    assert tool["formattedInput"] == [{"role": "assistant", "parts": [lookup]}], tool["formattedInput"]
    response = {
        "type": "tool_call_response",
        "id": "call_e2e_1",
        "response": {"order_id": "ord_7719", "status": "shipped"},
    }
    assert tool["formattedOutput"] == [{"role": "tool", "parts": [response]}], tool["formattedOutput"]
    # The answer sends the first call's input and output again, with the same role and parts.
    replay = _without_finish(answer["formattedInput"])
    assert replay[:3] == _without_finish(ask["formattedInput"] + ask["formattedOutput"]), replay
    assert replay[3] == {"role": "tool", "parts": [response]}, replay
    assert answer["formattedOutput"][0]["finish_reason"] == "stop", answer["formattedOutput"]
    assert answer["formattedOutput"][0]["parts"] == [{"type": "text", "content": "Order ord_7719 has shipped."}]


def test_a_trace_without_ai_spans_has_an_empty_conversation_and_an_unknown_trace_is_not_found(
    mcp_client: MCPClient, test_id: str, telemetry: None
) -> None:
    (trace_id,) = seed_traces(f"mcp-e2e-{test_id}-no-thread", count=1)
    wait_for(lambda: not _render(mcp_client, trace_id).get("isError", False), f"trace {trace_id} found by ID")
    plain = first_block_json(assert_tool_ok(_render(mcp_client, trace_id)))
    assert plain["spans"] == [] and plain["pagination"] == {"hasMore": False}, plain
    assert "ai" not in plain["summary"], plain["summary"]
    assert any("has no AI spans" in note for note in plain["notes"]), plain["notes"]

    unknown = _render(mcp_client, "0" * 32)
    assert unknown.get("isError", False), f"an unknown trace ID returned a conversation: {text_blocks(unknown)[:400]}"
    assert result_code(unknown) == "NOT_FOUND", text_blocks(unknown)[:400]
