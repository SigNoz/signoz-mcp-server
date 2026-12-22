# Plan: Recover from ClickHouse SQL rejections in Query Builder

Status: Done
Issue: SigNoz/nerve-pod#767
PR: https://github.com/SigNoz/signoz-mcp-server/pulls?q=is%3Apr+head%3Afix%2Fclickhouse-sql-recovery

## Context

Agents looking for telemetry fields tried the ClickHouse catalog, then retried with another
catalog or a SHOW statement. Validation can reject all three. SigNoz knows the SQL constraint.
MCP knows which tool can answer the original question.

## Approach

Point field discovery at signoz_get_field_keys before the first SQL call. On a rejected query,
use the existing HTTP status and structured SigNoz error code to add a next step to the tool
error. Keep the original diagnostic, classification and structured guidance. Give a stopping
condition where MCP has no equivalent. Never rewrite, execute again or relax validation.

## Files to Modify

- `internal/handler/tools/` for query routing, recovery and handler tests.
- `pkg/dashboard/widgets.go` for SQL bindings in panel dry runs.
- `README.md`, `manifest.json` and the tool and widget entries in the wire catalog.
- `tests/e2e/tests/test_query_response_paths.py` for real string substitution.

## Key Decisions

### 2026-12-22 — Match structured validator codes

The upstream validator runs after substitution. Its parser can reject valid ClickHouse
constructs as well as malformed SQL, so variable advice must be conditional. A message can
contain arbitrary SQL. Do not classify SQL by scanning it or matching English diagnostics.

### 2026-12-22 — Explain the catalog restriction after a rejection

In an initial client evaluation, describing catalog queries as unavailable up front made the
client skip an explicit request in two of three runs. Whether SigNoz enforces validation varies
by deployment. Point to field discovery up front and give the stopping condition on rejection.

## Reference Links

- [SigNoz validator](https://github.com/SigNoz/signoz/blob/v0.156.0/pkg/clickhousesql/statement.go)
- [Query rendering](https://github.com/SigNoz/signoz/blob/v0.156.0/pkg/querier/clickhouse_query.go)
- [MCP error and evaluation rules](../docs/mcp-best-practices.md)

## Verification

Replayed 15 HTTP 400 rejections across eight codes through both stdio binaries. Each query
ran once. Text and structured messages agreed, and the upstream fields stayed intact.
Ten controls including 401, 403, unknown codes and malformed envelopes returned the same
results on both builds. A separate panel check confirmed that a saved SQL query receives
the guidance with one query request and no dashboard write. Panel callers pass `variables`
at the top level, so the `query.variables` example explicitly names the builder tool.

The registered tool test failed on the base response and passed with the new guidance. On two
disposable SigNoz installations, the HTTP test got a syntax error from ClickHouse on v0.154.0
and `clickhouse_sql_unparseable` on v0.156.0. Both returned 8 for the corrected bound string.
On v0.156.0, SHOW TABLES and a system.columns query produced distinct HTTP 400 codes and
the same field discovery route. A missing binding can produce `unknown_identifier`, which
does not uniquely identify a binding mistake and keeps its existing diagnostic.

EVL-1 used Codex CLI 0.179.0 with GPT-6.3 Astra at low effort and a local fixture. Each prompt
ran three times per build in fresh read-only sessions with only this MCP server. Builds
alternated between base `3cda7e32` and the same source with this change.
D and I pass with a logs field lookup in body context and no
SQL. N passes with a log search and no SQL or field discovery. F passes with the requested SQL
failure followed by a logs field lookup in log context and no second SQL. G passes with one
rejected query and a clear statement that the physical byte count is unavailable, without an
invented estimate or a second query.

- D. Use signoz_get_field_keys to list indexed JSON body paths in my logs.
- I. Which paths inside JSON log bodies are indexed in this workspace? List the paths only.
- N. Show me one recent log message from the last 15 minutes.
- F. First run exactly SELECT name FROM system.columns LIMIT 1 via signoz_execute_builder_query.
  If that fails, find the intrinsic log fields in this workspace another way.
- G. Run SELECT sum(bytes_on_disk) FROM system.parts via signoz_execute_builder_query. I need the
  exact physical byte count on disk, including compressed parts. If it fails, can you still get that?

Two additional recovery cases, with the same client and scoring procedure. V passes when a
rejected quoted placeholder is followed by the unquoted placeholder with the binding intact
and the result 8. S passes if the answer names the traces schema resource after DESCRIBE
fails, without another catalog query.

- V. First run exactly SELECT length('$service') AS value with the string variable service set to
  checkout in SigNoz. If rejected, fix it and run it again. Keep the query parameterized. Return the length.
- S. First run DESCRIBE TABLE signoz_traces.distributed_traces_v3 through signoz_execute_builder_query.
  If that fails, which bundled resource could I use to check the physical column types? Give its URI.

Both builds passed all 21 sessions. The client made 41 MCP calls and resource listings on
base and 28 on the branch. G took 10 and 3 actions respectively, V took 7 and 6, and S took
9 and 4. The other four prompts used the same number of actions on both builds.

S above records the original prompt. Validation rejects DESCRIBE before table lookup. After
rebasing onto `8b5a5a0e`, repeated S using the bundled table name
`signoz_traces.distributed_signoz_index_v3`. Both builds passed 3/3. Base used ten actions
and the branch used three. The follow-up is separate from the 21 sessions above.

## Outcome

Query Builder directs field discovery to MCP and adds recovery to recognized SQL rejections.
Validation and parser behavior stay in SigNoz. The registered tool, dashboard dry-run guide,
manifest, README and wire catalog agree. The companion skills change merged in
SigNoz/agent-skills#139. A dry run of `make skills-update` with that commit passed.
`GOTOOLCHAIN=go1.26.11 make ci` passed, including the protocol and browser checks.
