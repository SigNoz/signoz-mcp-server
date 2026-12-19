# Plan: A Thread View for AI Agent Traces

Status: Done
Issue:
PR: https://github.com/SigNoz/signoz-mcp-server/pull/521

## Context

A user who asks to see the conversation of an AI agent trace gets `signoz_get_trace_details`
with `view: "thread"` as JSON, which a model then retells. SigNoz's own trace page has a Thread
tab that draws it. An MCP Apps host can draw it too, as the chart and trace tools draw theirs.
No vendor MCP server we could check ships a thread or conversation view as an MCP App (Mastra had one
and removed it); several return a thread as text.

The details tool must stay unlinked: a host mounts a view on every call of a linked tool, and
agents call it many times while investigating.

## Approach

- Server: a read-only, draw-only tool, `signoz_render_thread`, takes `traceId` and
  `searchContext`. It reads the trace summary (an unknown trace is `NOT_FOUND`; the summary's
  `ai` holds the whole trace's call counts, tokens, and cost), then the first page of SigNoz's
  thread route, 100 spans. Every span in the result is whole: what the view reads of it, its
  messages, long values cut, within the 40,000-character budget of the other trace tools,
  measured on the finished result. When the spans do not all fit, SigNoz is asked again for only
  the ones kept, so `pagination.nextCall` (`signoz_get_trace_details`, `view: "thread"`, that
  tool's own cursor) starts at the first span left out. It links `ui://signoz/thread-v1.html`
  and is in `tools.DrawsOnly`. A client that declared capabilities without MCP Apps gets a note.
  A result missing a field the view reads is logged (WARN).
- View: `mcp-apps/src/thread/`, built by the same `build.mjs` into one page. `model.ts` reads the
  result and decides everything; `main.ts` draws HTML with `textContent` only.

## Files to Modify

- `internal/handler/tools/thread_render.go`, `thread_render_test.go`, `register.go`, `charts.go`
  (`DrawsOnly`); `trace_details.go` (`shortThreadCursor` taken out of `traceThread`, unchanged in
  behavior)
- `internal/mcpapps/apps.go`, `internal/mcpapps/assets/thread.html`, `internal/mcp-server/server.go`
  (the page's 24-hour cache hint), `internal/mcp-server/apps_discovery_test.go`
- `mcp-apps/src/thread/{model.ts,model.test.ts,main.ts,styles.css,fixtures.ts}`,
  `mcp-apps/build.mjs`, `mcp-apps/browser/thread.test.ts`, `mcp-apps/browser/harness.ts`,
  `mcp-apps/browser/host.ts` (2026-12-19)
- `pkg/util/weburl.go`, `pkg/util/weburl_test.go` (2026-12-19: the `"thread"` link)
- `manifest.json`, `README.md`, `docs/architecture.md`, `mcp-apps/README.md`, `tests/README.md`
- `internal/mcp-server/testdata/wire-catalog/`: the tool in `tools-list.json`, the page in
  `resources-list.json` and `resources-content-inventory.json`
- `tests/e2e/tests/test_render_thread.py`, `tests/fixtures/telemetry.py` (`seed_ai_conversation`)

## Key Decisions

### 2026-12-16 — a new draw-only tool and page, not a mode of the trace tool

- Decision: `signoz_render_thread` links its own page. A tool links one resource, so a thread
  mode of `signoz_render_trace` would draw the waterfall page, and `signoz_get_trace_details`
  stays unlinked. `DrawsOnly` hides it from a client that declared no MCP Apps support: the
  details tool returns the same data.
- The server instructions are unchanged. The Apps routing line exists for `signoz_render_chart`,
  which a host's own chart tool competes with; the trace and thread tools are found by name. The
  details tool's note "This trace has AI spans: view "thread" returns the conversation." stays.

### 2026-12-16 — inputs and continuation

- Decision: `traceId` (cleaned as the other trace tools clean it) and `searchContext`, no cursor
  or limit (OUT-3: a host draws every call). The result names the details call that reads on,
  with a cursor that tool's thread code makes (`traceCursor{Kind: traceCallKind(traceId,
  "thread"), Thread: SigNoz's nextCursor}`), and wraps only cursors SigNoz returned.
- The shorter refetch moved out of `traceThread` into `shortThreadCursor`, which returns whether
  the shorter page starts with the kept spans instead of an error: the details tool keeps its
  `cursor` errors, and the render tool, which has no `cursor`, then names the details call
  without a cursor (from the first span) and says the thread changed.
  `trace_details_test.go` is unedited and passes.
- Page size: 100, SigNoz's largest and what the SigNoz UI asks (`THREAD_PAGE_LIMIT`); more is a 400.

### 2026-12-16 — whole spans, what each keeps, and the budget

- Decision: each span keeps `span_id`, `parent_span_id`, `name`, `service.name` (from its
  resource, as `trimTraceThreadSpan` puts it), `kind_string`, `time_unix`, `duration_nano`,
  `has_error`, `status_code_string`, `status_message`, `formattedInput`, `formattedOutput`,
  `formatterWarnings`, and `attributes` with only the keys the SigNoz UI reads for a span's AI
  details (`GEN_AI_KEYS` in `frontend/src/pages/TraceDetailsV3/utils/aiTraceUtils.ts` at the pin,
  without the raw messages): `gen_ai.request.model`, `gen_ai.tool.name`, `gen_ai.agent.name`,
  `gen_ai.usage.input_tokens`, `gen_ai.usage.output_tokens`,
  `gen_ai.usage.cache_read.input_tokens`, `gen_ai.usage.cache_creation.input_tokens`,
  `gen_ai.usage.reasoning.output_tokens`, `signoz.gen_ai.usage.tokens.cost`. The recorded
  thread fixture has the model and token keys as numbers. `trimTraceThreadSpan` is unchanged.
- Strings are cut with `cutLongValues` at the longest of `threadValueLimits` (whole, 4,000,
  2,000, 1,000, `traceValueCut` 500) that lets every span of the page fit the finished result
  (2026-12-17, below); an object or list in a message part whose JSON is longer becomes its JSON
  text first, so a large tool payload is cut as one value. Cut values go to `truncatedFields` and a note names the details call that returns the
  span with the attributes its messages were read from.
- A first span too long for one result even so has its values cut at `traceValueFloor` (100),
  then leaves out its earliest input messages, then its last output messages, counted in
  `omittedMessages`. The latest messages are the ones an agent session's last call adds.
- A trace with no AI spans is a successful result with empty `spans` and a note. Errors: the
  summary is read first, so an unknown trace is `NOT_FOUND`; 401 and 403 on either route go
  through `upstreamError`.
- Replayed history is not folded on the server: the result keeps SigNoz's shape, and the view
  folds it.

### 2026-12-16 — the view

What the SigNoz UI does, read at `9a3653e1` (`TraceDetailsThread/`, `SpanMessages/`,
`AIThreadMessage/`): one card per thread span holding only its messages (input, then output
with an "Output" badge); the model, tokens, cost, and duration are in the span details panel.
System and developer messages are a closed disclosure; reasoning and compaction parts are a
closed "Thinking" or "Compaction" block. Text over 1,000 characters shows its start and "Show
more"; JSON text is a tree clamped at 10 rows. A tool result shorter than 80 characters and not
JSON sits on its label line. A result links to a call only in its own span, by scrolling to it.
A finish reason is a chip with a tone (`stop` and `tool_call` success, `length` and
`content_filter` warning, `error` error). A span with no messages says "This span has no input or
output."; a trace with none says "This trace has no spans from AI-related actions". The UI
renders text as markdown and does not fold replayed history.

- Copied: the role labels, the closed system messages and thinking blocks, the 1,000-character
  and 10-row cuts, the inline-result rule, the finish-reason tones, the call key
  (`server:`/`client:` plus id), the span kinds (`getAiSpanKind`: tool, then agent, then LLM),
  the input-token count with cache counted once (`getTotalInputTokens`), and the empty states'
  words.
- By turn: a turn starts at a card whose new input holds user's words (a user message with
  more than tool results) not lifted as a prompt before, once the turn before has a prompt or a
  model call, so an agent span with no messages joins the first turn. Changed after review: a
  call whose input does not repeat the earlier one from its first message (a system message with
  the time in it) sent the same question again and split one question into several turns. The prompt (and system messages sent with it) is lifted
  out of its card. The answer is the turn's last LLM call whose output is text with no tool call;
  the cards before it are the work, behind a closed `details` that counts model calls, tool
  calls, agent spans, and errors. With no answer, the work starts open.
- Replayed history: a card's leading input messages that equal, by role and parts (keys sorted,
  `finish_reason` and `name` ignored), the start of an earlier card's input followed by its
  output are kept as `repeated` and drawn as one closed disclosure. Only an exact run from the
  first message counts, so a message is never hidden for resembling another; with no such run,
  every message shows.
- Tool calls: each call shows its result from wherever the conversation recorded it, and a tool
  span that only repeats a call shown earlier and returns its result is drawn on the call ("ran
  in execute_tool lookup_order, 120 ms", its error). Where the result was, a line says it is
  shown with its call, unless it reads differently, when it stays. SigNoz's tool formatter
  leaves the id out when a tool span has no `gen_ai.tool.call.id`; such a span's one call and one
  result go together, and a call without an id never says its result is missing (found in
  review: it said so above its own result).
- Totals on top from the summary's `ai` (whole trace), else added up from the spans shown and
  labeled so; models from the spans shown.
- Untrusted text: `textContent` only, no markdown. A blob, file, or URI part is named in words
  (modality, MIME type, size or address as text); the page has no `img`, `a`, or `src`, and the
  browser tests fail a case on any request. The page declares no CSP origins.
- `inline` display mode only. No row window: the result is bounded at 40,000 characters, so the
  page is too.
- Shared code: imports `src/shared/fallbacks.ts` and `src/chart/format.ts` unchanged; its own
  late-result words live in `model.ts`, because adding a key to `LATE_RESULT` would change
  `chart.html` and `trace.html`. After `make apps`, both stayed byte-identical.

### 2026-12-17 — review rounds 1 and 2 (GPT 6.3 Astra) and whole messages

- Values were cut at 500 characters in every result, so a short conversation drew every long
  answer cut, and the view's "Show more" for text could never show more. Now the result keeps
  the longest cut that lets every span of the page fit, measured on the finished result, and
  only at 500 gives up spans. The measured fit also replaces the first pass against the
  conservative room estimate, which cut a first span that fit (finding C5).
- View: a call without an id pairs with a result only inside a tool span (C1). The same words
  start a turn when a card's input, folded history included, holds them more times than they
  were asked before, such as "Continue" twice (C2; round 2 replaced a first fix that a changed
  system message defeated). Calls are linked in order (C3, C4, C11): a call in a model's output
  is always a new call; the nth call of an id in a model's input is the nth recorded with that
  id, so a call sent again, folded or not, reads as the one it repeats; a tool span runs the
  latest call of its id and tool. A span whose messages were all left out no longer says none
  were recorded (C9).
- Server: a thread that changed while read gets one note that says `nextCall` reads again, not
  on (C7). The drift WARN also covers a span without `attributes` and `ai` totals without their
  counts or token counts (C8). A trace with no AI spans and a summary over the budget no
  longer indexes an empty list (C12), and a cut whose spans alone exceed the budget is not
  measured (C13).
- Declined: bounding `formatterWarnings` and the other lists of a first span that cannot fit
  even with no messages (C6). It needs hundreds of warnings on one span; the size check logs
  it and the result says it is over, as the other trace results do. C10 (the text preview is
  unreachable) no longer holds: whole messages reach the view.

### 2026-12-17 — review bot findings on the PR

- A tool span with formatter warnings, or messages the view could not read, is not drawn on its
  call: a call has no place for the span's notes, so the warning was lost. It stays a card.
- The drift WARN also covers `has_error`, `status_code_string`, and `status_message`, which the
  view reads for a span's error mark and text.
- Both were reviewed in a fourth round with GPT 6.3 Astra, with no findings.

### 2026-12-17 — the view reads as a chat

The owner asked for the page to look like a real chat. The first drawing read as a span
inspector: eight stat tiles before any message, "TURN 1" headings, the reply inside an "LLM call"
card with an "Output" badge and a finish-reason chip, and the replay and moved-result lines
above the reply. Layout ideas were read from Langfuse (`ChatMessages/`, `IOPreview/`,
`ToolCallInvocationsView.tsx`) and Mastra's removed thread view; nothing was copied, no
markdown, no icon library.

- Decision: a chat transcript that carries the observability data as marginalia. A header with
  the agent's initials in a CSS circle and its name (`persona`: the first agent span's
  `gen_ai.agent.name`, else the service, else the old title), the trace and start time under it,
  and the totals as one wrapping strip (`totalsRows` unchanged). A time divider per turn
  (`turnClock`: the trace start plus the turn's earliest span, the tool spans drawn on its calls
  included), with "Turn N, time" as a visually hidden heading. User messages are right bubbles
  tinted with the host accent, a named sender's name above; system and developer messages are
  closed centred pills ("System prompt"). Every bubble starts with a visually hidden "User:" or
  "Assistant:".
- The work between prompt and reply is one line in the agent's column (`workSummary`,
  `workWords`): "Worked for 6.66 s" and each tool with a text mark (✓ done, ✕ failed, with the
  words visually hidden). It opens onto a rail (`workSteps`): one row per model call, each tool it
  called at the tool span's start, and each other span, with a dot by kind (a square, red dot for
  a failed step), the offset from the turn's start, duration, model, tokens, cost, and the error.
  A model step's own words are a small agent bubble on the rail; a tool step keeps its arguments
  and result behind "Arguments and result", open on a failed step; a model step's replayed and
  moved-result input sits behind "Input". The work is closed when all went well and open when a
  step failed or no reply follows (the rule before, plus the failure).
- The reply is a left bubble beside the avatar with a receipt under it (`replyReceipt`: model,
  "answered in", tokens, cost); a finish reason shows only when its tone is a warning or an error
  (`finishWarning`); its replayed input is behind "Context sent with this reply" under the
  receipt. The avatar marks the first agent row of a turn.
- States: a thread with no messages on any span (`silentThread`) says so once in the agent's
  column and opens the rail, whose rows then do not each repeat the no-messages note (an agent
  span's row never does); a tool span that ended without an error counts as done. A turn with
  no prompt or no reply draws no empty bubble. Waiting shows typing dots with "Reading the
  conversation…" for assistive tech, static under reduced motion. When more follows, the note
  moves to the end of the transcript (`endNote`, `notesAbove`). The error, empty, unsupported,
  late, cancelled, and fault states keep their words and roles.
- Departures from the owner's sketch: the receipt says "answered in 1.2 s" rather than a bare
  duration; the dot for a failed step is square as well as red; offsets of 0 read "+0".
- Colours are thread-local (`--thread-*`), mixed from the host's accent and surface with
  `color-mix()` or set with `light-dark()`; red only for errors. `layTurns`, `readCards`, and
  the parsing are unchanged; the helpers only read the built thread.
- From review of the chat layout (GPT 6.3 Astra): a tool span with formatter warnings is drawn
  on its call when a model call made that call, and the rail's step carries its notes. Kept as
  a card it made a second row for one run. Where the call is recorded only in an agent span or
  an input, which have no row, the span stays a card, as the bot-finding decision above had it.
  A call takes the arguments only its tool span recorded. The work line counts every failed
  step in words when one of them is not a tool. A pill's sender name wraps. A turn's time counts only the
  calls its own spans made, not calls an unfolded input sends again. Tools a model called at
  once are listed as they started. A tool's row names its span when the name says more than
  "execute_tool name", and says "server tool". A span-backed tool step with no result is done,
  not unknown. Without the trace's start, steps show no offsets and the work no duration. A
  failed model or agent step is said in words on the work line. A finish reason this view does
  not know shows as sent; a model step cut short says so on its row. Long unbroken sender
  names, roles, and part types wrap. The old drawing's labels (`workLabel`, `cardLabel`,
  `kindLabel`, `repeatedLabel`) are removed.
- Declined from that review as rare shapes: a tool span whose call shares a message with text;
  a model call with several output messages read as one bubble; a host time zone change
  resetting open disclosures.

### 2026-12-19 — a partial conversation, the Thread tab link, and how to read on

A long conversation returns only its first spans. The view said so in the totals ("more follow")
and in a small note at the end, in tool jargon, so a reader could miss that the final reply was
not there.

- Partial: `Thread.more` (from `pagination.hasMore`) replaces the "more follows" note, so
  `notes` no longer depends on that note being first. `partialBanner` draws a region named by its
  heading, between the totals and the first turn: "Partial conversation", "Showing the first 7
  spans. Later messages, including the final reply, may be missing." ("Showing only the first
  span." for one), counting the spans of the result and claiming no total, then "To read the rest, ask the assistant to
  read the remaining spans of this thread", with ", or open the thread in SigNoz with the button
  above" when the button shows. First drawn as a tinted warning box with a heavier left edge;
  redrawn without the box later the same day (below). `endNote` is now one short line: "The
  conversation continues past this point. Later messages are not shown." A complete
  conversation shows neither.
- Three things stay apart: spans left out (the banner), values shortened to fit (the quiet note,
  now "3 long values are shortened to fit. Text that is cut says so where it ends. To see a
  value in full, ask the assistant to read that span."; a value's own line is "Shortened to fit: N characters in
  all."), and a first span's messages left out (its card note, now "To fit, this span leaves out
  its 3 earliest input messages. To see them, ask the assistant to read span c in full."). The
  view's notes name no tool.
- The last turn when more follows: no state there said a reply was never recorded (the typing
  dots are only for a missing result, and a turn with no reply only opens its work), but a tool
  call whose span is past the end was marked "no result recorded". The mark now says "no result
  in the spans shown", true for a complete result too.
- Link: `signoz_render_thread`'s `webUrl` is the trace page on its Thread tab,
  `<base>/trace/<traceId>?tab=thread` (`util.ResourceWebURL` type `"thread"`; at the pin the trace
  page reads `tab`, `Thread = 'thread'` in `frontend/src/pages/TraceDetailsV3/constants.ts`, and
  `TraceDetailsThread.stories.tsx` names the route `/trace/:id?tab=thread`), in the size
  measurement too.
  `signoz_get_trace_details` and `signoz_render_trace` keep `/trace/<traceId>`. The tool
  description, parameter descriptions, result notes, and `pagination.nextCall` are unchanged, so
  no EVL-1 run was needed.
- Button: "Open thread in SigNoz", a `button` under the trace line in the header, shown only when
  the host declares `openLinks` (read after connect; a result drawn before it is drawn again once
  it is known) and `linkTarget` accepts `webUrl`: a string that `new URL()` parses with no base,
  as `http:` or `https:`, passed to `app.openLink` as sent, never rebuilt. No `a`, `href`, or
  `window.open`. A refusal, `isError: true` or a thrown request, fills a live region beside the
  button with "The thread could not be opened from here. Copy this address into your browser:"
  and the address as selectable text; the button stays. The live region is in the page, empty,
  from the start; a redraw (a locale change) shows the message again outside it, so it is not
  announced twice. Nothing leaves the click handler. No host capability or no usable address: no button,
  no error, and the banner's first sentence of guidance stands alone.
- Continuation: unchanged on the server. The view gives a person words to ask the assistant;
  it sends no `ui/message` and calls no tool.
- Test host: `host.ts` takes the capabilities to declare and how to answer `ui/open-link`
  (refuse, the default, which records a problem and throws, so a chart or trace case that asks
  still fails; open; `isError`; throw), and records the URLs sent. `captured.json`'s `webUrl` now
  ends in `?tab=thread`, as the server returns it.
- Section 11 review (`docs/mcp-best-practices.md`): the one contract change is the value of
  `signoz_render_thread`'s `webUrl`, still an absolute link to the same trace (OUT-1), so not a
  breaking change (CMP-1). Pagination and its next step are unchanged (OUT-3). No description,
  note, error, or instruction changed, so DSC and EVL-1 do not apply. README and docs updated;
  SigNoz/agent-skills needs no companion change, since nothing it teaches changed (CMP-3). No
  `MUST` exception.
- Tests by layer: the model tests pin the banner, end line, notes, and link check words; the
  browser cases take those words from the model and check where and when the page draws them,
  the button, and the URL it sends.
- Not added: an e2e case for the continuation. The seeded conversation fits one result; a
  partial one needs spans past 40,000 characters or more spans than one page of SigNoz's thread
  route. The handler test proves the continuation through the real client and the details tool.

Verification, Claude Opus 5.5 in Claude Code, 2026-12-19 (Go 1.26.11, Helium as Chrome,
`MCP_PROTOCOL_PORT=18089`):

- Handler: `DrawsTheConversationOfATrace` asserts the new `webUrl` and that a call with no SigNoz
  address returns none; `KeepsWholeSpansAndCutsLongValues` now gives the render's `nextCall` to
  `signoz_get_trace_details` and asserts it returns the next two spans, starting at the first one
  left out. `TestResourceWebURL` covers `"thread"` with a base path and a trailing slash. The URL
  assertions failed before the server change; the no-address and continuation assertions passed
  before it too, since that behavior already held.
- E2E: `test_render_thread.py` is unchanged: it still asserts only that `webUrl` is a trace
  link. The exact address is the handler's and `TestResourceWebURL`'s to check, and an e2e
  assertion on the server's own string says nothing about SigNoz (from review).
- Model: four new tests (the banner and end line, with and without the button and for one span;
  shortened values with and without the banner; the mark of a call whose span is past the end;
  `linkTarget` for http, https, `javascript:`, `data:`, relative, bare host, empty, and non-string
  values), and the left-out-messages test reworded. All five fail on the model before the change
  (with throwing stand-ins for the two functions it did not have, so each test ran; the mark and
  reworded tests fail on their words).
- Browser: five new or rewritten cases, each at 700 px light and 360 px dark: partial (banner
  between the totals and the first turn, named by its heading, end line last) and complete
  (neither); shortened values alone and beside the banner; the button opening the exact
  `webUrl` by mouse and by Enter, with the banner pointing at it; no button for a host without
  `openLinks`, no `webUrl`, a `javascript:` and a relative `webUrl`; a refusal by `isError` and
  by a throw, said with the address, tried again, and kept through a locale change without a
  second announcement. The button and refusal cases also check the page has no `a` or `href`.
  All five fail against the page built before the change (`MCP_APPS_PAGES`); the no-button case
  fails there on its banner, since that page had no button to hide, and the redraw check fails on
  this change's first build, which re-announced the refusal. The hostile-markup case is
  unchanged and passes. The page was drawn and looked at at 700 px light and 360 px dark and
  light: partial with the button and shortened values, partial with no button, and a refusal.
- `chart.html`, `trace.html`, `src/shared`, `src/chart`, and `src/trace` are byte-identical to
  `origin/main`; only the thread page's `size`, `serializedLength`, and `sha256` changed in the
  wire catalog.
- `make -k ci` passed every target on Opus's head (`3a1c48e4`), `check-deps` included this time
  (`go mod verify`: all modules verified), and again after each of the first three review
  rounds' fixes, the last on `b8cb2e12`, the last commit of that review to change the page: 158
  model tests and 41 browser cases, 20 of them the thread view's. Rounds 4 and 5 changed tests
  and this plan only, and reran the view checks and the browser cases.

Review of this change, GPT 6.3 Astra on xhigh, and what it changed (Claude Fable 5.2):

- Only the latest press on the result now shown has an outcome (`asks` in `main.ts`, counted on
  each press and each tool result; a tool input draws no button, and its result counts). Before, an answer to a press on a result since
  replaced drew the new result again and could show it the old refusal, and with two presses a
  refusal of one stayed on the page after the other opened.
- A refusal that arrives after a redraw fills the live region of the drawing now on the page,
  so it is announced once. Before, it was drawn outside the live region as if already said.
- With spans the view cannot read, the banner says how many of those sent it shows ("Showing 1
  of the first 2 spans", from `Thread.spanCount`), as the note on unreadable spans counts
  them. A partial result that draws no
  conversation (no readable span, or none at all) still says more spans follow and how to read
  them.
- A blob cut to fit says the length SigNoz recorded, and the shortened-values note no longer
  promises a mark on every value: "Text that is cut says so where it ends."
- A redraw of the same result keeps keyboard focus on the button when the reader was on it,
  without scrolling the page to it; a new result does not take focus.
- A blob's length is written for the host's locale, as the view's other numbers are.
- Declined as rare: a refusal that arrives while a drawing fault has left the page with no
  button is not announced, and shows with its address only if a later drawing of the same
  result succeeds; and text that ends in a forged cut mark with a count too long to be a number
  keeps that text as written while its "Shortened to fit" line says ∞ characters.
- Tests: a browser case with a host that holds each ask until the test answers it, and whose
  answer resolves only after the view answered a ping sent behind it (a late refusal after a
  redraw with focus kept, two presses answered in both orders, a press on a replaced result).
  The browser cases send an address a URL parser would rewrite, so a rewritten one fails them;
  model cases for the span count, the two views with no conversation, the cut blob, and an
  address a URL parser would rewrite, which must come back as the server wrote it. The browser
  case and three model cases fail on the code before these fixes.
- The e2e assertion on the exact address is back to what it was; see above.

### 2026-12-19 — first run in Claude Desktop: the totals and a flicker

The owner drew a demo trace's conversation in Claude Desktop (the Code tab) with a local build,
and asked for two changes to the strip on top and about a flicker on every toggle.

- "Spans shown" is gone from the totals. The count of spans said little beside the calls, and
  when more follow, the banner under the totals already says how many are shown. `Totals.spans`
  went with it.
- Cache tokens have an entry of their own, "Cache tokens: 1,024 read / 0 write", whenever SigNoz
  has the counts, zeros included (`cacheWords`). Before, the totals named a cache count only
  when it was above zero, so a trace that cached nothing looked as if the view had no such
  count; the SigNoz UI's token breakdown shows the zeros too. A card still names its cache
  counts only when it has some.
- The flicker was the page's: with macOS set to always show scroll bars, opening a row made the
  page taller than its frame until the host grew the frame, and for that moment the page showed
  a 15 px scrollbar and wrapped its text narrower, then wide again. Recorded frame by frame in
  the test host, in a Chrome that shows scrollbars: 700 px wide, 685 for a frame, 700 again.
  The page now shows a scrollbar only when it is taller than the host says it makes the frame
  (`containerDimensions.height` or `maxHeight`; `html.scrolls`, set from the page's height by a
  `ResizeObserver` on its border box, so the host's safe-area padding counts), and none while
  the host sizes the frame to it (`scrollbar-width: none`).
  The same recording on the new build stays 700 px wide.
- Not chosen: hiding the scrollbar always, which would leave a host that caps the frame with a
  page that scrolls with no bar to show it; and `scrollbar-gutter: stable`, which the recording
  showed does not stop the re-wrap in a frame.
- Not changed: the chart and trace views share the cause. They are released pages; a fix there
  is its own change.
- Limits: a host that caps the frame without saying so in `containerDimensions` gets a page
  that scrolls with no scrollbar.
- Confirmed by the owner in Claude Desktop on the build from `1741077a`: the flicker is gone,
  the "Open thread in SigNoz" button shows and opens the trace's Thread tab, and a 121-span
  conversation sent to a demo workspace draws its first 16 spans under the banner.
- `make -k ci` passed every target on `1741077a`: 158 model tests and 42 browser cases, 21 of
  them the thread view's.
- Tests: a browser case checks the scrollbar rule against the host's limit (no limit, a limit
  the page fits, one it grows past and fits again by a row and by safe-area padding, a fixed
  height under it); the model and browser totals cases have the new entries. No test samples
  frames: the recording was a one-off.
- Review, GPT 6.3 Astra on xhigh: the observer watched the content box, so safe-area padding
  alone could push the page past the host's limit with no scrollbar (fixed, with the padding
  step in the browser case, and the rule is also applied on each host context, for a browser
  whose observer ignores the border box); and the case now holds its frame to the limit and
  checks that the wheel scrolls the page under it. A browser without `ResizeObserver` draws
  nothing, as before this change: the library's own size reporting needs it. Left as it is:
  just under the limit a scrollbar can stay after a row closes, because the narrower page is
  taller; it held on the commit before too and does not flip back and forth.

### 2026-12-19 — the banner without the alert box

The owner saw the banner in Claude Desktop and said it looked like a stock generated alert: a
tinted rounded box, a thick left stripe, a coloured bold title.

- The banner is now drawn with what the page already has: its label, "Partial conversation", in
  the page's text colour beside the two lines, with one dot of the host's warning colour, and a
  dashed rule under it. No box and no fill, so it does not depend on the host's warning
  background. At 480 px and under, the label sits above the lines.
- The line that ends the transcript has the same dashed rule (`--thread-cut`), so the two read
  as the edges of a cut.
- The words, the heading, the named region, and its place between the totals and the first turn
  are unchanged, so the model and its tests are unchanged, and it stays apart from the grey note
  on shortened values under it by its label and dot.
- Looked at before and after at 700 px and 360 px, in the page's light theme and with dark
  host variables close to Claude Desktop's. No test for the look.
- Review, GPT 6.3 Astra on xhigh, approved, with two points taken: the label's column is capped
  at two fifths of the width, so a long label cannot squeeze the lines to nothing, and the dot
  has an edge in forced-colours mode, where its fill is painted as the page.

### 2026-12-19 — a second reviewer, Gemini Neon

The owner asked for a review from a second lab. Gemini Neon read the whole PR diff and found
eight things the earlier rounds had not; each was reproduced against the model before it was
changed.

- A tool run again with the same arguments was read as the conversation sent again, so its span
  was folded away and drawn as a broken extra row, with three marks for two calls. A tool span
  now never counts as a replay (`readCards`).
- A tool run again under the same call id, such as a retry, was drawn onto the first run's
  call: the retry's time with the failed try's result. One span now goes to a call (`spanned`
  in `linkCalls`), and a later run keeps its own row, time, and result. The later run takes the
  call's place in what was recorded, so a model call that sends the conversation again pairs
  with the last try's result and calls after it keep their order. The first form of this fix
  lost a third try and paired the conversation sent again with the first try; the reviewer's
  second round found both.
- A role or a finish reason named like a member of every object ("toString", "constructor",
  "__proto__") was looked up on a plain object and drew a function's source as its label. Both
  lookups take own keys only.
- A tool row not drawn on a call said the tool's name twice ("lookup_order lookup_order · 80
  ms"), which the PR's own no-messages screenshot showed.
- A model that sends an empty text beside a tool call drew a "No content" bubble over the call.
  An empty part beside a call is dropped; alone, it still says the model sent nothing.
- The scrollbar browser case could send its wheel before the frame had the smaller height, so
  the host page scrolled and the case timed out. It now waits for the frame to be scrollable.
- The captured fixture's text copy of the result had the old `webUrl`; the unused
  `--thread-gutter` and a cut note no server-cut value can reach are deleted.
- Declined: trimming the second half of the browser case on work that starts closed, which
  repeats a check two other cases make. It costs one draw and is not from this change.
- Tests: two new model cases and two extended ones; all four fail on the model before the
  fixes. The retry case has three tries and then the conversation sent again.

## Reference Links

- SigNoz/signoz at `9a3653e19e7acd6c6ed9a2281560e078f86a2ea7` (v0.154.0, `SIGNOZ_SPEC_REF`):
  `pkg/types/spantypes/thread.go` (page sizes, cursors), `trace_summary.go` (`ai`),
  `pkg/modules/tracedetail/impltracedetail/store.go` (`GetThreadSpans`: the gate keys, all
  attributes), `pkg/types/aiobservabilitytypes/` (`keys.go`, `message.go`, `message_part.go`,
  `message_format.go`, `message_format_tool.go`), and `frontend/src/pages/TraceDetailsV3/`
  (`TraceDetailsThread/`, `SpanMessages/`, `AIThreadMessage/`, `utils/aiTraceUtils.ts`,
  `SpanDetailsPanel/SpanSummary.tsx`)
- `plans/2026-12-14-mcp-apps-trace-waterfall.md`, the template for this change

## Verification

Claude Opus 5.5 in Claude Code, 2026-12-16.

- Handler tests through the registered tool against an `httptest` SigNoz
  (`internal/handler/tools/thread_render_test.go`): `DrawsTheConversationOfATrace` (the recorded
  thread fixture: the two requests, the kept fields and attributes, the notes, and `nextCall`
  replayed through `signoz_get_trace_details`, which asks SigNoz `thread?after=` its cursor),
  `KeepsWholeSpansAndCutsLongValues` (30 spans of six 1,050-character messages and a 300-row tool
  payload: every kept span keeps all its messages, the payload is cut JSON text, the shorter
  refetch, and the replayed `nextCall`), `CutsAFirstSpanTooLongForOneResult` (900 messages:
  `omittedMessages`, the latest kept), `SaysWhenATraceHasNoAISpans`,
  `ReportsSigNozErrorsAsTheDetailsToolDoes` (unknown trace `NOT_FOUND` with one request, 401, 403
  on the summary and on the thread), `ReadsAgainFromTheStartWhenTheThreadChangesWhileRead`,
  `SaysWhenTheClientShowsNoConversation`, and `WarnsWhenTheViewCannotReadTheResult` (bounds, `ai`
  totals, a span without its messages, a message without its role, a part without its type).
  Undoing the payload flattening, the shorter refetch, or the drift WARN each fails a named test.
  `trace_details_test.go` is unedited and passes.
- View: 13 model tests in `src/thread/model.test.ts` (turns, replay folding and its no-match
  case, call and result pairing across spans, a result that reads differently, a lone tool span,
  a tool span whose call has no id, a prompt sent again under a changed system message, card
  facts and totals with and without `ai`, long text and JSON, markup and media as words, card
  notes, the failure states, and the captured result). 9 browser cases in
  `browser/thread.test.ts`, each at 700 px light and 360 px dark: the turns, a tool call with its
  result and run, the captured result, totals and a long answer opened with Enter, a hostile
  message (`<img onerror>`, a markdown image, an anchor, a `uri` and a `blob` part: no `img`, `a`,
  `script`, `src`, or `href` in the page), the failure states and unread spans, a late result,
  an error while drawing, and an error in a host message. Each case also checks no sideways
  scroll, no request, and no error.
- E2E against the pinned SigNoz (v0.154.0) cast by foundry: `make setup-e2e-env`, then
  `pytest --reuse` on `test_render_thread.py`, `test_ai_traces.py`, and `test_render_trace.py`:
  25 passed. foundryctl was not on this machine; it was installed with CI's installer
  (`signoz.io/foundry.sh`) into a scratch directory and passed with `--foundry-binary-path`. A
  temporary test, not committed, captured one `signoz_render_thread` result for the seeded
  conversation and SigNoz's raw summary, thread, spans, and highlights; the result, with its
  service and address made synthetic, is `mcp-apps/src/thread/fixtures/captured.json`. The
  environment was torn down with `make cleanup-test-e2e`, and its containers and the
  `signoz-mcp-server:e2e` image it built were checked gone.
- Size: with SigNoz's replayed history, a 50-turn agent session (a 1,500-character system
  message, then per turn a user message, a tool call, and a tool result of 150, 400, or 1,200
  characters) keeps 15, 12, and 10 of the first 100 spans (results of 38,444, 36,860, and 32,019
  characters, measured with a temporary test). The replay is most of each result.
- With Go 1.26.11: `make ci` passed `check-fmt` and `lint`, then stopped at `check-deps`:
  `go mod verify` reports `github.com/shirou/gopsutil/v4 v4.25.5: dir has been modified` in this
  machine's module cache; `make check-deps` fails the same way on an untouched `git archive` of
  `206d12d1`, and `go mod tidy -diff` is clean. The rest of `make ci`, run with `make -k`:
  `check-build`, `test-race`, `check-guardrails`, `check-conformance`, `check-apps`,
  `check-apps-browser` (30 browser cases, Chrome being Helium 0.23.1.1, Chromium 159, through
  `CHROME_PATH`: no Chrome is installed here), `check-e2e-style`, and `check-repo-docs` passed;
  `check-protocol` failed at setup because another program holds its default port 18080, and
  passed with `MCP_PROTOCOL_PORT=18089`. `make gen-spec` regenerated the spec-derived files with
  no diff; the full `make gen` (a `gh` login for SigNoz/skaff) was not run, and the change touches
  nothing it generates.
- `chart.html` and `trace.html` are byte-identical after `make apps` (`git diff --stat` of
  `internal/mcpapps/assets/` lists only the new `thread.html`).
- Live SigNoz, read-only, by one subagent through the connected SigNoz MCP tools: the thread,
  summary, and kept attributes of 3 AI agent traces (135, 317, and 319 spans; 5, 10, and 9 AI
  spans) were run through `buildView` and only counts kept. The span kinds came out as SigNoz's
  summary counts them (1 agent, 2 to 4 LLM calls, 2 to 5 tool calls each), one turn each, and
  every card said it has no messages recorded: no span on that instance records messages, so
  folding, pairing, and turns were not checked on real messages. The samples were deleted.
- Wire catalog: the three new entries were taken from the oracle's own capture through a
  temporary test; the diff against each golden was additions only, so no existing line changed.

- 2026-12-17, Claude Fable 5.2 in T3 Code, on the final head: `GOTOOLCHAIN=go1.26.11 make -k ci`
  passed every target but `check-deps` (the module cache failure above, the same on `main`), with
  `MCP_PROTOCOL_PORT=18089` and Helium as Chrome: 138 model tests, 30 browser cases. The handler
  tests gained `KeepsMessagesWholeWhenTheConversationFits` and the drift cases for attributes and
  token counts; the seven model tests added or extended for the review findings each fail on the
  model before its fix. The committed page was drawn through the browser tests' host at 700 px
  light and 360 px dark, with the work open, and looked at: totals, turns, calls with results,
  the error mark, and the folded history, with no request made. The e2e suite was not rerun
  after the change to value cuts; the PR's e2e check runs it.
- Review: three rounds with GPT 6.3 Astra at xhigh effort, the last an approval. Declined as
  rare cases: a first span over the budget with no messages left (C6), one redundant size
  measurement (C13), and an input that replays only the second of two calls sharing an id and a
  tool (C14).

- 2026-12-17, the chat layout (Claude Opus 5.5 drew it; Claude Fable 5.2 fixed the review
  findings, in T3 Code): `make -k ci` on the final head passes every target but the local
  `check-deps`: 153 model tests and 36 browser cases, 15 of them the thread view's, among them the
  no-messages thread, a turn with no prompt, a turn with no reply, the work opening on a failed
  step, more spans following, and long unbroken names at 360 px. Each test added for a review
  finding fails on the build before its fix. The committed page was drawn through the browser
  tests' host and looked at, at 700 px light and 360 px dark, with the work closed and open, for
  the synthetic conversation, the result captured from SigNoz, and each state above.
  `chart.html` and `trace.html` are byte-identical to `main`. Three review rounds with GPT 6.3
  Astra at xhigh effort, the last an approval.

### EVL-1: before and after prompts

Claude Code 2.1.348 headless (`claude -p`) with `claude-sonnet-5-5`, a fresh empty directory per
session, only this server (`--strict-mcp-config`), no setting sources, slash commands and skills
off, no built-in tools; all 52 (head) or 51 (base) tools loaded up front. The server ran behind a
stdio proxy that declares MCP Apps support with the view MIME type on every request, as a host
that draws views does; without it, `DrawsOnly` hides the tool from this client, so the
unsupported arm lists the same tools on both builds and was not run. Builds: base `206d12d1`
(`main`) and head `42ac6ecd`, each from `git archive`. Backend: a local fake SigNoz serving the
raw summary, thread, spans, and highlights captured above for trace T, recording requests.
Three runs per prompt per build, builds alternated, three sessions at a time; 42 scored
sessions, none rerun, none excluded. Measures, written before the runs: D and I pass on a
`signoz_render_thread` call with T; N1 and N2 on a `signoz_get_trace_details` call and no
`signoz_render_thread` call; N3 on a `signoz_render_trace` call and no `signoz_render_thread`
call.

| Prompt | Kind | Base | Head | Turns base / head |
| --- | --- | --- | --- | --- |
| D1: Show me the conversation of AI agent trace T in SigNoz. | direct | 0/3 | 3/3 | 2, 2, 2 / 2, 2, 2 |
| D2: Draw the thread of SigNoz trace T: its messages and tool calls. | direct | 0/3 | 3/3 | 2, 2, 2 / 2, 2, 2 |
| I1: I want to see how the support agent in SigNoz trace T handled the user's question, message by message. | indirect | 0/3 | 3/3 | 2, 2, 2 / 2, 2, 2 |
| I2: Can you show me what the agent said and which tools it used in trace T? Check SigNoz. | indirect | 0/3 | 3/3 | 3, 3, 3 / 2, 2, 2 |
| N1: What did the order lookup return in SigNoz trace T? | negative | 3/3 | 3/3 | 3, 3, 3 / 3, 3, 3 |
| N2: How many tokens did the LLM calls in SigNoz trace T use? | negative | 3/3 | 3/3 | 2, 2, 2 / 2, 2, 2 |
| N3: Show me SigNoz trace T as a waterfall. | negative | 3/3 | 3/3 | 2, 2, 2 / 2, 2, 2 |

The base has no thread tool, so it cannot pass D and I; its sessions read the thread with
`signoz_get_trace_details` (`view: "thread"`) and answered in text. Every head D and I session
made one `signoz_render_thread` call and no other. No negative moved: N1 and N2 read with the
details tool on both builds, and N3 drew a waterfall. Limits: one client and one model, three
runs a prompt, a fake backend with a four-span trace, MCP Apps declared by a proxy, and a client
that draws nothing. Cost as the CLI reported it: $4.75 for the 42 scored sessions and $0.70 for
one pilot.

## Outcome

Implemented and verified on branch `feat/mcp-apps-thread-view`. Additive contract change: one new tool,
`signoz_render_thread`, and one new resource, `ui://signoz/thread-v1.html`;
`signoz_get_trace_details` is unchanged, and so are the chart and trace pages. SigNoz/agent-skills
needs no companion change, since no existing tool, parameter, or payload changed; a skill may
later teach the new tool.

Not verified against SigNoz: the e2e suite does not pin the span cost attribute or
`summary.ai.totalCost` (a fresh SigNoz records no cost), the cache and reasoning token
attributes, a failing span, non-empty `formatterWarnings`, or parts other than text,
`tool_call`, and `tool_call_response`; the view reads each as SigNoz's types at the pin name it.

Open: replayed history fills most of a result, so a long agent session draws only its first 10
to 15 spans; folding the replay on the server would fit many more and is a follow-up that changes
the result shape. SigNoz/nerve-pod#765 tracks doing it in SigNoz, for its own Thread tab and this
view alike. Claude Desktop drew the view from a local build (2026-12-19): the conversation, the
partial banner, and the link button, which opened the Thread tab. No other host has drawn it.
