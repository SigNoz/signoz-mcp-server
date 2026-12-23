# Changelog

All notable changes to the SigNoz MCP Server will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).































## [1.3.0] - 2026-12-23

### Added
- manage planned downtime for alert notifications ([#545](https://github.com/SigNoz/signoz-mcp-server/pull/545))
- find and create ingestion keys and manage their limits ([#540](https://github.com/SigNoz/signoz-mcp-server/pull/540))
- show where to send OTLP data for this workspace ([#538](https://github.com/SigNoz/signoz-mcp-server/pull/538))
- manage notification policies and verify routing changes ([#539](https://github.com/SigNoz/signoz-mcp-server/pull/539))
- read built-in dashboards and query their panels ([#536](https://github.com/SigNoz/signoz-mcp-server/pull/536))
- track AI observability queries across MCP tools ([#535](https://github.com/SigNoz/signoz-mcp-server/pull/535))
- give MCP clients SigNoz workflows without a plugin ([#532](https://github.com/SigNoz/signoz-mcp-server/pull/532))
- let clients discover the regional MCP endpoint before sign-in ([#525](https://github.com/SigNoz/signoz-mcp-server/pull/525))
- show an AI agent trace's conversation as a thread view ([#521](https://github.com/SigNoz/signoz-mcp-server/pull/521))
- show SigNoz Cloud setup when opening /mcp in a browser ([#526](https://github.com/SigNoz/signoz-mcp-server/pull/526))
- show the SigNoz server identity during discovery ([#524](https://github.com/SigNoz/signoz-mcp-server/pull/524))

### Fixed
- test each MCP release against the latest stable SigNoz ([#547](https://github.com/SigNoz/signoz-mcp-server/pull/547))
- patch Go HTTP and cross-spawn vulnerabilities ([#544](https://github.com/SigNoz/signoz-mcp-server/pull/544))
- guide clients after ClickHouse SQL rejections ([#543](https://github.com/SigNoz/signoz-mcp-server/pull/543))
- correct MCP examples and report silent step increases ([#530](https://github.com/SigNoz/signoz-mcp-server/pull/530))
- keep the tenant URL on HTTP client spans ([#529](https://github.com/SigNoz/signoz-mcp-server/pull/529))
- run required checks for the merge queue ([#534](https://github.com/SigNoz/signoz-mcp-server/pull/534))
- give every tool a display title and declare the ChatGPT app domain ([#523](https://github.com/SigNoz/signoz-mcp-server/pull/523))
- clarify service own time in trace details ([#513](https://github.com/SigNoz/signoz-mcp-server/pull/513))
- say the attributes and resource maps cannot be selected whole ([#527](https://github.com/SigNoz/signoz-mcp-server/pull/527))
- explain that isRoot and isEntryPoint accept only true ([#522](https://github.com/SigNoz/signoz-mcp-server/pull/522))
- guide agents to filter by isRoot and isEntryPoint ([#520](https://github.com/SigNoz/signoz-mcp-server/pull/520))

### Documentation
- rename Cursor to Grok Build, link the benchmark, and fix setup steps ([#519](https://github.com/SigNoz/signoz-mcp-server/pull/519))

### Other
- perf(ci): speed up PR checks and run them all in the merge queue ([#549](https://github.com/SigNoz/signoz-mcp-server/pull/549))
- pre-release v1.13.0 ([#546](https://github.com/SigNoz/signoz-mcp-server/pull/546))

## [1.13.0] - 2026-12-22

### Added
- manage planned downtime for alert notifications ([#545](https://github.com/SigNoz/signoz-mcp-server/pull/545))
- find and create ingestion keys and manage their limits ([#540](https://github.com/SigNoz/signoz-mcp-server/pull/540))
- show where to send OTLP data for this workspace ([#538](https://github.com/SigNoz/signoz-mcp-server/pull/538))
- manage notification policies and verify routing changes ([#539](https://github.com/SigNoz/signoz-mcp-server/pull/539))
- read built-in dashboards and query their panels ([#536](https://github.com/SigNoz/signoz-mcp-server/pull/536))
- track AI observability queries across MCP tools ([#535](https://github.com/SigNoz/signoz-mcp-server/pull/535))
- give MCP clients SigNoz workflows without a plugin ([#532](https://github.com/SigNoz/signoz-mcp-server/pull/532))
- let clients discover the regional MCP endpoint before sign-in ([#525](https://github.com/SigNoz/signoz-mcp-server/pull/525))
- show an AI agent trace's conversation as a thread view ([#521](https://github.com/SigNoz/signoz-mcp-server/pull/521))
- show SigNoz Cloud setup when opening /mcp in a browser ([#526](https://github.com/SigNoz/signoz-mcp-server/pull/526))
- show the SigNoz server identity during discovery ([#524](https://github.com/SigNoz/signoz-mcp-server/pull/524))

### Fixed
- patch Go HTTP and cross-spawn vulnerabilities ([#544](https://github.com/SigNoz/signoz-mcp-server/pull/544))
- guide clients after ClickHouse SQL rejections ([#543](https://github.com/SigNoz/signoz-mcp-server/pull/543))
- correct MCP examples and report silent step increases ([#530](https://github.com/SigNoz/signoz-mcp-server/pull/530))
- keep the tenant URL on HTTP client spans ([#529](https://github.com/SigNoz/signoz-mcp-server/pull/529))
- run required checks for the merge queue ([#534](https://github.com/SigNoz/signoz-mcp-server/pull/534))
- give every tool a display title and declare the ChatGPT app domain ([#523](https://github.com/SigNoz/signoz-mcp-server/pull/523))
- clarify service own time in trace details ([#513](https://github.com/SigNoz/signoz-mcp-server/pull/513))
- say the attributes and resource maps cannot be selected whole ([#527](https://github.com/SigNoz/signoz-mcp-server/pull/527))
- explain that isRoot and isEntryPoint accept only true ([#522](https://github.com/SigNoz/signoz-mcp-server/pull/522))
- guide agents to filter by isRoot and isEntryPoint ([#520](https://github.com/SigNoz/signoz-mcp-server/pull/520))

### Documentation
- rename Cursor to Grok Build, link the benchmark, and fix setup steps ([#519](https://github.com/SigNoz/signoz-mcp-server/pull/519))

## [1.2.0] - 2026-12-16

### Breaking changes
- return a trace in bounded pieces from the trace detail routes ([#487](https://github.com/SigNoz/signoz-mcp-server/pull/487))

### Added
- list and route the view tools by what the client declared ([#514](https://github.com/SigNoz/signoz-mcp-server/pull/514))
- say what a view could not draw, and draw the embedded views in CI ([#515](https://github.com/SigNoz/signoz-mcp-server/pull/515))
- draw a trace, donuts and list panels, and zoom charts ([#512](https://github.com/SigNoz/signoz-mcp-server/pull/512))
- draw SigNoz charts and saved dashboard panels with MCP Apps ([#510](https://github.com/SigNoz/signoz-mcp-server/pull/510))

### Fixed
- explain how to read same-name fields and whole-trace duration ([#516](https://github.com/SigNoz/signoz-mcp-server/pull/516))
- describe the logs query guide as the server does ([#517](https://github.com/SigNoz/signoz-mcp-server/pull/517))
- order AI trace rows by last activity when asked for timestamp ([#491](https://github.com/SigNoz/signoz-mcp-server/pull/491))
- say when the instance URL is the MCP server's own address ([#507](https://github.com/SigNoz/signoz-mcp-server/pull/507))

### Other
- add checks for agent guidance rules ([#508](https://github.com/SigNoz/signoz-mcp-server/pull/508))
- keep read-only tool parameter names in one vocabulary ([#511](https://github.com/SigNoz/signoz-mcp-server/pull/511))

## [1.1.1] - 2026-12-09

### Documentation
- fix the binary install steps and say how to upgrade safely ([#505](https://github.com/SigNoz/signoz-mcp-server/pull/505))

### Other
- post-release v1.1.0 ([#504](https://github.com/SigNoz/signoz-mcp-server/pull/504))

## [1.1.0] - 2026-12-09

### Added
- accept feedback messages of up to 8000 characters ([#502](https://github.com/SigNoz/signoz-mcp-server/pull/502))
- list the hosted regional endpoints and icons in server.json ([#495](https://github.com/SigNoz/signoz-mcp-server/pull/495))
- identify the MCP client on every request span ([#493](https://github.com/SigNoz/signoz-mcp-server/pull/493))
- support OpenAI Apps domain verification ([#490](https://github.com/SigNoz/signoz-mcp-server/pull/490))

### Fixed
- show error text to clients that read only structuredContent ([#492](https://github.com/SigNoz/signoz-mcp-server/pull/492))
- stop list tools returning a page the caller did not ask for ([#494](https://github.com/SigNoz/signoz-mcp-server/pull/494))

## [1.0.1] - 2026-11-27

### Added
- adding support for audit logs ([#464](https://github.com/SigNoz/signoz-mcp-server/pull/464))
- let the agent name the app that hosts it ([#484](https://github.com/SigNoz/signoz-mcp-server/pull/484))
- tell agents to send feedback in the server instructions ([#482](https://github.com/SigNoz/signoz-mcp-server/pull/482))

### Fixed
- reject SigNoz URL hosts that contain a percent sign ([#486](https://github.com/SigNoz/signoz-mcp-server/pull/486))
- keep searchContext from blocking calls ([#483](https://github.com/SigNoz/signoz-mcp-server/pull/483))

### Documentation
- say how to run an EVL-1 prompt evaluation ([#485](https://github.com/SigNoz/signoz-mcp-server/pull/485))

### Other
- query SigNoz audit events seeded on collector v0.144.16 ([#470](https://github.com/SigNoz/signoz-mcp-server/pull/470))

## [1.0.0] - 2026-11-23

### Added
- route questions in the instructions and say what a query measured ([#475](https://github.com/SigNoz/signoz-mcp-server/pull/475))
- accept RFC 3339 and relative start and end on time-windowed tools ([#467](https://github.com/SigNoz/signoz-mcp-server/pull/467))
- cap top operations with a limit and state units on service tools ([#465](https://github.com/SigNoz/signoz-mcp-server/pull/465))
- move to SigNoz v0.151.0, teach its new panels and heatmaps, and fix scoped-role service filters ([#466](https://github.com/SigNoz/signoz-mcp-server/pull/466))
- add signoz_get_service_map for service dependencies ([#460](https://github.com/SigNoz/signoz-mcp-server/pull/460))
- refresh the docs index from the website manifest ([#458](https://github.com/SigNoz/signoz-mcp-server/pull/458))

### Fixed
- say when SigNoz raised the requested step ([#477](https://github.com/SigNoz/signoz-mcp-server/pull/477))
- say when a text search only looked in the log body ([#473](https://github.com/SigNoz/signoz-mcp-server/pull/473))
- say which spans count as a service's requests ([#474](https://github.com/SigNoz/signoz-mcp-server/pull/474))
- show notes to clients that read only structured content ([#472](https://github.com/SigNoz/signoz-mcp-server/pull/472))
- teach a smaller step to find when a change happened ([#468](https://github.com/SigNoz/signoz-mcp-server/pull/468))
- skip fallback page fetches when sitemap is unchanged ([#462](https://github.com/SigNoz/signoz-mcp-server/pull/462))

### Documentation
- ask for new tools to use routes in the SigNoz spec ([#461](https://github.com/SigNoz/signoz-mcp-server/pull/461))

### Other
- Revert "feat(oauth): sign in with your SigNoz account" ([#469](https://github.com/SigNoz/signoz-mcp-server/pull/469))

## [0.20.0] - 2026-11-18

### Added
- sign in with your SigNoz account ([#456](https://github.com/SigNoz/signoz-mcp-server/pull/456))
- let agents report problems with the MCP server ([#442](https://github.com/SigNoz/signoz-mcp-server/pull/442))
- tell agents which arguments a tool ignored ([#450](https://github.com/SigNoz/signoz-mcp-server/pull/450))
- add --version with a cobra root command ([#451](https://github.com/SigNoz/signoz-mcp-server/pull/451))

### Fixed
- cast SigNoz v0.150.0, the release the pinned spec matches ([#448](https://github.com/SigNoz/signoz-mcp-server/pull/448))

### CI
- bump the signoz-mcp-server chart in SigNoz/charts on release tags ([#444](https://github.com/SigNoz/signoz-mcp-server/pull/444))

### Other
- resolve dependency vulnerabilities ([#453](https://github.com/SigNoz/signoz-mcp-server/pull/453))
- move the SigNoz spec pin to the v0.150.0 release ([#449](https://github.com/SigNoz/signoz-mcp-server/pull/449))

## [0.19.0] - 2026-11-12

### Breaking changes
- return complete records from get_trace_details and the search tools ([#403](https://github.com/SigNoz/signoz-mcp-server/pull/403))

### Added
- pass limit to SigNoz and say what to do when a list is cut ([#431](https://github.com/SigNoz/signoz-mcp-server/pull/431))

### Fixed
- teach timeShift window comparisons and what functions do on scalar requests ([#438](https://github.com/SigNoz/signoz-mcp-server/pull/438))

### Other
- move the SigNoz spec pin to main and drop the retired alert fields ([#440](https://github.com/SigNoz/signoz-mcp-server/pull/440))

## [0.18.0] - 2026-11-05

### Added
- log the requested name of an unknown tool ([#430](https://github.com/SigNoz/signoz-mcp-server/pull/430))

### Fixed
- log expected patch failures below ERROR ([#436](https://github.com/SigNoz/signoz-mcp-server/pull/436))
- accept a caller-chosen SigNoz URL only through the allowlist ([#434](https://github.com/SigNoz/signoz-mcp-server/pull/434))
- do not follow redirects from the SigNoz API ([#435](https://github.com/SigNoz/signoz-mcp-server/pull/435))
- send the server-held API key only to SIGNOZ_URL ([#433](https://github.com/SigNoz/signoz-mcp-server/pull/433))
- send each backend warning once ([#429](https://github.com/SigNoz/signoz-mcp-server/pull/429))
- read top operations from the v2 endpoint so tag filters match ([#428](https://github.com/SigNoz/signoz-mcp-server/pull/428))

### Changed
- split aggregate_helper.go by owner ([#424](https://github.com/SigNoz/signoz-mcp-server/pull/424))

### Documentation
- add SECURITY.md with private vulnerability reporting ([#432](https://github.com/SigNoz/signoz-mcp-server/pull/432))

### Other
- bump @hono/node-server from 1.19.17 to 2.1.5 in /tools/mcp-ci ([#426](https://github.com/SigNoz/signoz-mcp-server/pull/426))
- bump qs from 6.15.3 to 6.17.1 in /tools/mcp-ci ([#427](https://github.com/SigNoz/signoz-mcp-server/pull/427))
- bump mcp from 2.1.1 to 2.2.0 in /tests ([#366](https://github.com/SigNoz/signoz-mcp-server/pull/366))
- bump github.com/klauspost/compress from 1.18.0 to 1.18.7 ([#367](https://github.com/SigNoz/signoz-mcp-server/pull/367))
- bump hono from 4.13.7 to 4.13.16 in /tools/mcp-ci ([#368](https://github.com/SigNoz/signoz-mcp-server/pull/368))
- bump certifi from 2026.7.22 to 2026.10.18 in /tests ([#369](https://github.com/SigNoz/signoz-mcp-server/pull/369))
- bump fast-uri from 3.1.7 to 3.1.9 in /tools/mcp-ci ([#374](https://github.com/SigNoz/signoz-mcp-server/pull/374))
- bump opentelemetry-api from 1.44.0 to 1.45.1 in /tests ([#375](https://github.com/SigNoz/signoz-mcp-server/pull/375))
- bump undici from 7.30.0 to 7.30.1 in /tools/mcp-ci ([#376](https://github.com/SigNoz/signoz-mcp-server/pull/376))

## [0.17.0] - 2026-10-30

### Breaking changes
- build anomaly rules as v2alpha1 and target SigNoz v0.148.1 ([#420](https://github.com/SigNoz/signoz-mcp-server/pull/420))
- make reduceTo an explicit choice for scalar queries ([#396](https://github.com/SigNoz/signoz-mcp-server/pull/396))
- reject the legacy query alias like the log and trace tools ([#395](https://github.com/SigNoz/signoz-mcp-server/pull/395))
- find a trace by ID alone in get_trace_details ([#388](https://github.com/SigNoz/signoz-mcp-server/pull/388))
- reject the legacy query alias like the log tools ([#385](https://github.com/SigNoz/signoz-mcp-server/pull/385))
- aggregations expressions, having, functions, order, and selectFields on the query tools ([#380](https://github.com/SigNoz/signoz-mcp-server/pull/380))

### Added
- report the org's feature flags ([#419](https://github.com/SigNoz/signoz-mcp-server/pull/419))
- log and count tool arguments the input schema does not declare ([#415](https://github.com/SigNoz/signoz-mcp-server/pull/415))
- filter, state, and sort alert rules in SigNoz before paging ([#418](https://github.com/SigNoz/signoz-mcp-server/pull/418))
- signoz_test_ai_attribute_mapping runs sample spans through the mappings ([#411](https://github.com/SigNoz/signoz-mcp-server/pull/411))
- route LLM and agent questions to builder_ai_query and explain AI results ([#410](https://github.com/SigNoz/signoz-mcp-server/pull/410))
- add pricing and mapping tools ([#407](https://github.com/SigNoz/signoz-mcp-server/pull/407))
- AI aggregates and the AI query guide ([#404](https://github.com/SigNoz/signoz-mcp-server/pull/404))
- AI search and trace rows on signoz_search_traces ([#390](https://github.com/SigNoz/signoz-mcp-server/pull/390))
- add queryType to select AI fields on signoz_get_field_keys ([#381](https://github.com/SigNoz/signoz-mcp-server/pull/381))
- derive the signoz_execute_builder_query input schema from the SigNoz spec ([#378](https://github.com/SigNoz/signoz-mcp-server/pull/378))
- drive tool schemas, descriptions, and examples from the SigNoz spec ([#377](https://github.com/SigNoz/signoz-mcp-server/pull/377))
- search the template catalog with searchText ([#371](https://github.com/SigNoz/signoz-mcp-server/pull/371))

### Fixed
- name REGEXP when SigNoz rejects a PromQL =~ matcher ([#421](https://github.com/SigNoz/signoz-mcp-server/pull/421))
- list services from the v2 endpoint, sorted by name ([#417](https://github.com/SigNoz/signoz-mcp-server/pull/417))
- reject a filter sent as the {"expression": ...} wire object ([#414](https://github.com/SigNoz/signoz-mcp-server/pull/414))
- read a JSON-encoded array string for groupBy and selectFields ([#413](https://github.com/SigNoz/signoz-mcp-server/pull/413))
- match the severity shortcut as a case-insensitive prefix ([#398](https://github.com/SigNoz/signoz-mcp-server/pull/398))
- parse query_metrics groupBy like the other query tools ([#394](https://github.com/SigNoz/signoz-mcp-server/pull/394))
- look up query_metrics metadata by exact name ([#393](https://github.com/SigNoz/signoz-mcp-server/pull/393))
- let SigNoz validate aggregation combinations ([#392](https://github.com/SigNoz/signoz-mcp-server/pull/392))
- let SigNoz parse minDuration and maxDuration units ([#387](https://github.com/SigNoz/signoz-mcp-server/pull/387))
- parenthesize the filter and quote shortcut values ([#386](https://github.com/SigNoz/signoz-mcp-server/pull/386))
- ignore searchScope without searchText instead of failing ([#384](https://github.com/SigNoz/signoz-mcp-server/pull/384))
- teach the unknown-key fallback instead of a hard error ([#383](https://github.com/SigNoz/signoz-mcp-server/pull/383))
- stop limiting formula input queries ([#405](https://github.com/SigNoz/signoz-mcp-server/pull/405))
- log rejected SigNoz requests at WARN, not ERROR ([#397](https://github.com/SigNoz/signoz-mcp-server/pull/397))

### Changed
- let SigNoz resolve trace field names ([#400](https://github.com/SigNoz/signoz-mcp-server/pull/400))
- keep the query tools' parameter descriptions in one file ([#382](https://github.com/SigNoz/signoz-mcp-server/pull/382))
- send every documented SigNoz call through the generated client ([#379](https://github.com/SigNoz/signoz-mcp-server/pull/379))

### Documentation
- teach that orderBy names the query's own aggregation ([#422](https://github.com/SigNoz/signoz-mcp-server/pull/422))
- teach searching list_metrics by one word, not a separator guess ([#416](https://github.com/SigNoz/signoz-mcp-server/pull/416))
- group and select a body field only when field keys list it ([#412](https://github.com/SigNoz/signoz-mcp-server/pull/412))
- teach the filter operators agents reach for that do not exist ([#399](https://github.com/SigNoz/signoz-mcp-server/pull/399))
- teach explicit full-text predicates in the query-builder example ([#409](https://github.com/SigNoz/signoz-mcp-server/pull/409))
- teach the filter grammar agents trip on ([#389](https://github.com/SigNoz/signoz-mcp-server/pull/389))

## [0.16.0] - 2026-10-23

### Breaking changes
- replace the hand-copied QB v5 mirror with the generated types ([#358](https://github.com/SigNoz/signoz-mcp-server/pull/358))
- delete client-side validation and the hand-copied rule types, SigNoz is the only validator ([#354](https://github.com/SigNoz/signoz-mcp-server/pull/354))
- delete the hand-copied provider specs and validation, SigNoz is the only validator ([#355](https://github.com/SigNoz/signoz-mcp-server/pull/355))
- delete client-side validation, SigNoz is the only validator ([#349](https://github.com/SigNoz/signoz-mcp-server/pull/349))
- delete MockClient and everything that relied on it ([#352](https://github.com/SigNoz/signoz-mcp-server/pull/352))
- delete client-side validation and teach the truncation signal ([#351](https://github.com/SigNoz/signoz-mcp-server/pull/351))
- stop injecting limit/order into alert evaluation queries ([#345](https://github.com/SigNoz/signoz-mcp-server/pull/345))
- return a core field set from search and add optional `selectFields` ([#325](https://github.com/SigNoz/signoz-mcp-server/pull/325))

### Added
- generate the SigNoz API client with skaff ([#341](https://github.com/SigNoz/signoz-mcp-server/pull/341))

### Fixed
- stop pinning temporality in dashboard and metrics examples ([#370](https://github.com/SigNoz/signoz-mcp-server/pull/370))
- discover browser links from SigNoz global config ([#339](https://github.com/SigNoz/signoz-mcp-server/pull/339))
- stop logging the value of a custom header that collides with the auth header ([#359](https://github.com/SigNoz/signoz-mcp-server/pull/359))
- stop teaching the legacy 'tag' fieldContext alias ([#350](https://github.com/SigNoz/signoz-mcp-server/pull/350))
- use public SigNoz URL for resource links ([#332](https://github.com/SigNoz/signoz-mcp-server/pull/332))

### Other
- keep only the checks that need SigNoz ([#365](https://github.com/SigNoz/signoz-mcp-server/pull/365))
- keep each rule pinned once, at the lowest layer that runs it ([#364](https://github.com/SigNoz/signoz-mcp-server/pull/364))
- drop tests that assert the wrong thing or only test library behavior ([#363](https://github.com/SigNoz/signoz-mcp-server/pull/363))
- drop re-pins of the wire catalog, wording pins, and count pins ([#362](https://github.com/SigNoz/signoz-mcp-server/pull/362))
- drop logger and telemetry plumbing tests ([#361](https://github.com/SigNoz/signoz-mcp-server/pull/361))
- record what the server sends instead of rewriting it into mcp-go shapes ([#360](https://github.com/SigNoz/signoz-mcp-server/pull/360))
- delete dead code left behind by the validation-deletion wave ([#356](https://github.com/SigNoz/signoz-mcp-server/pull/356))
- bump @modelcontextprotocol/sdk from 1.29.0 to 1.32.1 in /tools/mcp-ci ([#342](https://github.com/SigNoz/signoz-mcp-server/pull/342))
- bump proxy-addr from 2.0.7 to 2.0.8 in /tools/mcp-ci ([#343](https://github.com/SigNoz/signoz-mcp-server/pull/343))
- apply the testing standard to the existing suite ([#348](https://github.com/SigNoz/signoz-mcp-server/pull/348))
- add testing doc ([#340](https://github.com/SigNoz/signoz-mcp-server/pull/340))
- bump urllib3 from 2.7.0 to 2.8.0 in /tests ([#337](https://github.com/SigNoz/signoz-mcp-server/pull/337))
- bump ip-address from 10.5.0 to 10.7.3 in /tools/mcp-ci ([#330](https://github.com/SigNoz/signoz-mcp-server/pull/330))
- bump undici from 7.29.0 to 7.30.0 in /tools/mcp-ci ([#336](https://github.com/SigNoz/signoz-mcp-server/pull/336))
- bump pyjwt from 2.13.0 to 2.15.0 in /tests ([#338](https://github.com/SigNoz/signoz-mcp-server/pull/338))
- upgrade MCP Go SDK to v1.8.0 ([#326](https://github.com/SigNoz/signoz-mcp-server/pull/326))

## [0.15.0] - 2026-09-25

### Breaking changes
- align MCP with released SigNoz feature contracts ([#313](https://github.com/SigNoz/signoz-mcp-server/pull/313))

### Added
- teach panel query dry-runs in the widget guide ([#323](https://github.com/SigNoz/signoz-mcp-server/pull/323))
- support SigNoz area chart panels ([#320](https://github.com/SigNoz/signoz-mcp-server/pull/320))
- rank by all-term and most-term matches, stem titles, and guide client queries ([#309](https://github.com/SigNoz/signoz-mcp-server/pull/309))

### Fixed
- accept SigNoz Slack message settings ([#319](https://github.com/SigNoz/signoz-mcp-server/pull/319))
- name the real PromQL and ClickHouse envelope types ([#318](https://github.com/SigNoz/signoz-mcp-server/pull/318))

### Documentation
- correct percentile guards and anomaly guidance ([#314](https://github.com/SigNoz/signoz-mcp-server/pull/314))
- align planning convention with AI Assistant ([#307](https://github.com/SigNoz/signoz-mcp-server/pull/307))

### CI
- list breaking changes in the generated changelog ([#316](https://github.com/SigNoz/signoz-mcp-server/pull/316))

### Other
- remove unused ListMetricKeys ([#322](https://github.com/SigNoz/signoz-mcp-server/pull/322))
- bump go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc from 1.42.0 to 1.45.0 ([#310](https://github.com/SigNoz/signoz-mcp-server/pull/310))
- bump go.opentelemetry.io/otel/exporters/otlp/otlptrace from 1.42.0 to 1.45.0 ([#311](https://github.com/SigNoz/signoz-mcp-server/pull/311))
- bump go.opentelemetry.io/otel/sdk from 1.44.0 to 1.45.0 ([#312](https://github.com/SigNoz/signoz-mcp-server/pull/312))
- add make ci target and share CI checks with make ([#315](https://github.com/SigNoz/signoz-mcp-server/pull/315))
- perf(docs): bound docs refresh memory with conditional fetches, content gating, chunked builds, and live-index deltas ([#308](https://github.com/SigNoz/signoz-mcp-server/pull/308))
- bump google.golang.org/grpc from 1.83.1 to 1.83.2 ([#306](https://github.com/SigNoz/signoz-mcp-server/pull/306))
- bump google.golang.org/grpc from 1.82.1 to 1.83.1 ([#300](https://github.com/SigNoz/signoz-mcp-server/pull/300))
- bump hono from 4.13.2 to 4.13.7 in /tools/mcp-ci ([#304](https://github.com/SigNoz/signoz-mcp-server/pull/304))
- bump fast-uri from 3.1.5 to 3.1.7 in /tools/mcp-ci ([#302](https://github.com/SigNoz/signoz-mcp-server/pull/302))
- post-release v0.14.0 ([#301](https://github.com/SigNoz/signoz-mcp-server/pull/301))

## [0.14.0] - 2026-09-02

### Added
- migrate saved view tools to v2 saved_views API (nerve-pod#100) ([#296](https://github.com/SigNoz/signoz-mcp-server/pull/296))

### Changed
- retire live resource templates ([#295](https://github.com/SigNoz/signoz-mcp-server/pull/295))

### Documentation
- remove AI-slop patterns and fix misreadings in client-visible copy ([#294](https://github.com/SigNoz/signoz-mcp-server/pull/294))

### Other
- port the Go e2e families to the Python harness ([#298](https://github.com/SigNoz/signoz-mcp-server/pull/298))
- foundry-provisioned e2e harness and CI workflow ([#297](https://github.com/SigNoz/signoz-mcp-server/pull/297))

## [0.13.0] - 2026-08-19

### Added
- migrate to the official Go SDK ([#286](https://github.com/SigNoz/signoz-mcp-server/pull/286))

### Fixed
- preserve recognized backend error guidance ([#289](https://github.com/SigNoz/signoz-mcp-server/pull/289))

### Documentation
- add Grok Build MCP configuration ([#292](https://github.com/SigNoz/signoz-mcp-server/pull/292))

### Other
- upgrade to go 1.26 ([#290](https://github.com/SigNoz/signoz-mcp-server/pull/290))
- add selected official conformance ([#287](https://github.com/SigNoz/signoz-mcp-server/pull/287))

## [0.12.0] - 2026-08-12

### Changed
- validate credentials via service_accounts/me only ([#280](https://github.com/SigNoz/signoz-mcp-server/pull/280))

## [0.11.0] - 2026-08-05

### Added
- capture failed MCP requests ([#276](https://github.com/SigNoz/signoz-mcp-server/pull/276))
- add organization overview and auth recovery ([#267](https://github.com/SigNoz/signoz-mcp-server/pull/267))

### Fixed
- support policy routing and preflight reuse ([#264](https://github.com/SigNoz/signoz-mcp-server/pull/264))

## [0.10.0] - 2026-07-27

### Changed
- **Breaking change:** dashboard tools now use the v2 Perses APIs and require SigNoz v0.135.0 or later ([#260](https://github.com/SigNoz/signoz-mcp-server/pull/260))

### Documentation
- streamline CLAUDE.md and extract plan templates ([#258](https://github.com/SigNoz/signoz-mcp-server/pull/258))

### Other
- bump google.golang.org/grpc from 1.79.3 to 1.82.1 ([#259](https://github.com/SigNoz/signoz-mcp-server/pull/259))

## [0.9.0] - 2026-07-22

### Added
- add tier 1 MCP contract guardrails ([#249](https://github.com/SigNoz/signoz-mcp-server/pull/249))
- accurate MCP tool annotations — explicit readOnly/destructive/idempotent triples with pinned inventory test ([#245](https://github.com/SigNoz/signoz-mcp-server/pull/245))
- add key-not-found recovery guidance and missingKeys error field ([#244](https://github.com/SigNoz/signoz-mcp-server/pull/244))
- add explicit limits and ordering ([#241](https://github.com/SigNoz/signoz-mcp-server/pull/241))

### Fixed
- code tool error results ([#256](https://github.com/SigNoz/signoz-mcp-server/pull/256))
- enforce wire-contract budgets ([#247](https://github.com/SigNoz/signoz-mcp-server/pull/247))
- classify expired-workspace 404s as permanent instance-not-found errors ([#243](https://github.com/SigNoz/signoz-mcp-server/pull/243))
- stop logging expected subscribe rejections and client cancellations at ERROR ([#242](https://github.com/SigNoz/signoz-mcp-server/pull/242))
- align service version across signals ([#240](https://github.com/SigNoz/signoz-mcp-server/pull/240))

### Changed
- clarify full catalog metadata ([#248](https://github.com/SigNoz/signoz-mcp-server/pull/248))

### Documentation
- add best-practices guide ([#255](https://github.com/SigNoz/signoz-mcp-server/pull/255))

### Other
- add Inspector protocol CI ([#254](https://github.com/SigNoz/signoz-mcp-server/pull/254))
- pre-release v0.8.0 ([#239](https://github.com/SigNoz/signoz-mcp-server/pull/239))

## [0.8.0] - 2026-07-15

### Added
- migrate get_alert_history to v2 rule-history API ([#235](https://github.com/SigNoz/signoz-mcp-server/pull/235))
- upgrade mcp-go to v0.56.0 with shadow-mode schema validation ([#231](https://github.com/SigNoz/signoz-mcp-server/pull/231))

### Fixed
- align MCP telemetry and OAuth guidance ([#237](https://github.com/SigNoz/signoz-mcp-server/pull/237))
- deduplicate docs corpus and improve ranking ([#233](https://github.com/SigNoz/signoz-mcp-server/pull/233))

## [0.7.0] - 2026-07-07

### Added
- add signoz_check_metric_cardinality tool ([#208](https://github.com/SigNoz/signoz-mcp-server/pull/208))
- add signoz_check_metric_usage tool ([#205](https://github.com/SigNoz/signoz-mcp-server/pull/205))

### Fixed
- classify upstream authz errors ([#227](https://github.com/SigNoz/signoz-mcp-server/pull/227))
- migrate trace fields to snake_case ([#225](https://github.com/SigNoz/signoz-mcp-server/pull/225))

### Other
- bump golang.org/x/net from 0.51.0 to 0.55.0 ([#228](https://github.com/SigNoz/signoz-mcp-server/pull/228))

## [0.6.0] - 2026-06-25

### Added
- resolve K1-K5 — units, window, limit, requestType, id naming (Family E, #366) ([#221](https://github.com/SigNoz/signoz-mcp-server/pull/221))
- harmonize param schema, types & descriptions (Family D, #367) ([#220](https://github.com/SigNoz/signoz-mcp-server/pull/220))
- JSON-first output + structuredContent + error codes (Family C, #365) ([#219](https://github.com/SigNoz/signoz-mcp-server/pull/219))
- fix silent-failures across read/write tools (Family A, #363) ([#217](https://github.com/SigNoz/signoz-mcp-server/pull/217))
- add signoz_get_top_metrics tool for ingestion cost analysis ([#196](https://github.com/SigNoz/signoz-mcp-server/pull/196))
- add per-row webUrl deep links to signoz_search_traces ([#206](https://github.com/SigNoz/signoz-mcp-server/pull/206))

### Fixed
- emit VALIDATION_FAILED on remaining read-tool validation paths ([#222](https://github.com/SigNoz/signoz-mcp-server/pull/222))
- honor ingress header for user/session tokens ([#223](https://github.com/SigNoz/signoz-mcp-server/pull/223))
- author typed-struct field descriptions in the native jsonschema tag ([#214](https://github.com/SigNoz/signoz-mcp-server/pull/214))
- standardize filter-expression param on `filter` (accept legacy `query` alias) ([#213](https://github.com/SigNoz/signoz-mcp-server/pull/213))
- prevent nil-Arguments panic in MCP tool handlers ([#207](https://github.com/SigNoz/signoz-mcp-server/pull/207))

### Changed
- converge error/validation strings onto shared helpers (Family B, #364) ([#218](https://github.com/SigNoz/signoz-mcp-server/pull/218))

### Documentation
- add agent-skills sync check and Git/PR conventions to CLAUDE.md ([#215](https://github.com/SigNoz/signoz-mcp-server/pull/215))

### CI
- auto-publish server.json to the MCP Registry on release ([#209](https://github.com/SigNoz/signoz-mcp-server/pull/209))

## [0.5.1] - 2026-06-17

### Other
- [codex] Align docs tool registration parity ([#203](https://github.com/SigNoz/signoz-mcp-server/pull/203))
- post-release v0.5.0 ([#202](https://github.com/SigNoz/signoz-mcp-server/pull/202))

## [0.5.0] - 2026-06-16

### Added
- add webUrl resource deep links to tool outputs ([#197](https://github.com/SigNoz/signoz-mcp-server/pull/197))

### Fixed
- file Cost Meter saved views under sourcePage "meter" ([#200](https://github.com/SigNoz/signoz-mcp-server/pull/200))

### Other
- [codex] Add instant API key help tooltip ([#198](https://github.com/SigNoz/signoz-mcp-server/pull/198))

## [0.4.1] - 2026-05-20

### Fixed
- preserve PromQL & ClickHouse SQL queries through typed round-trip ([#180](https://github.com/SigNoz/signoz-mcp-server/pull/180))

## [0.4.0] - 2026-05-13

### Added
- tag MCP traffic with assistant correlation headers ([#167](https://github.com/SigNoz/signoz-mcp-server/pull/167))
- add signoz_create_dashboard_from_template MCP tool ([#157](https://github.com/SigNoz/signoz-mcp-server/pull/157))
- add signoz_search_docs and signoz_fetch_doc MCP tools ([#143](https://github.com/SigNoz/signoz-mcp-server/pull/143))

### Fixed
- omit null tags and drop unused category filter ([#166](https://github.com/SigNoz/signoz-mcp-server/pull/166))
- parse having expression strings into clause arrays ([#160](https://github.com/SigNoz/signoz-mcp-server/pull/160))

### Documentation
- track plan files for assistant-correlation-headers + correct CLAUDE.md ([#168](https://github.com/SigNoz/signoz-mcp-server/pull/168))
- clarify threshold format and operator constraints ([#164](https://github.com/SigNoz/signoz-mcp-server/pull/164))
- document alert rule version floor ([#156](https://github.com/SigNoz/signoz-mcp-server/pull/156))

### CI
- add workflow to refresh bundled dashboard template catalog ([#161](https://github.com/SigNoz/signoz-mcp-server/pull/161))

### Other
- improve MCP auth failure telemetry ([#170](https://github.com/SigNoz/signoz-mcp-server/pull/170))
- [codex] Fix OAuth auth form URL normalization ([#165](https://github.com/SigNoz/signoz-mcp-server/pull/165))
- Accept notification channel UUIDs in MCP tools ([#163](https://github.com/SigNoz/signoz-mcp-server/pull/163))
- refresh bundled dashboard template catalog ([#162](https://github.com/SigNoz/signoz-mcp-server/pull/162))

## [0.3.0] - 2026-04-28

### Added
- normalize GET/write shape quirks and reject filter i… ([#144](https://github.com/SigNoz/signoz-mcp-server/pull/144))
- add OTel dotted-name guidance and generalize the resour… ([#142](https://github.com/SigNoz/signoz-mcp-server/pull/142))
- migrate to v2 rules API and refresh schema per SigNoz P… ([#140](https://github.com/SigNoz/signoz-mcp-server/pull/140))
- add CRUD MCP tools for saved explorer views ([#138](https://github.com/SigNoz/signoz-mcp-server/pull/138))

### Changed
- Self-hosted SigNoz users must run SigNoz v0.120.0 or newer for alert rule tools that use the `/api/v2/rules` APIs.

### Fixed
- accept typed-slice filter items in normalizers and co… ([#148](https://github.com/SigNoz/signoz-mcp-server/pull/148))

### Other
- [codex] Expose searchContext in MCP schemas ([#150](https://github.com/SigNoz/signoz-mcp-server/pull/150))
- [codex] add alert rules listing tool ([#147](https://github.com/SigNoz/signoz-mcp-server/pull/147))
- [codex] fix internal otel exporter defaults ([#149](https://github.com/SigNoz/signoz-mcp-server/pull/149))
- [codex] Fix timestamp precedence over timeRange ([#146](https://github.com/SigNoz/signoz-mcp-server/pull/146))
- [codex] Normalize advertised MCP tool schemas ([#145](https://github.com/SigNoz/signoz-mcp-server/pull/145))
- enrich tool-call observability with protocol version, error type, and result size ([#141](https://github.com/SigNoz/signoz-mcp-server/pull/141))

## [0.2.1] - 2026-04-21

### Added
- move to slog + pkg/otel + custom meters ([#137](https://github.com/SigNoz/signoz-mcp-server/pull/137))
- attach name on analytics identity events ([#134](https://github.com/SigNoz/signoz-mcp-server/pull/134))

### CI
- bump version pre-release instead of after publish ([#132](https://github.com/SigNoz/signoz-mcp-server/pull/132))

### Other
- bump google.golang.org/grpc from 1.79.2 to 1.79.3 ([#71](https://github.com/SigNoz/signoz-mcp-server/pull/71))
- bump github.com/buger/jsonparser from 1.1.1 to 1.1.2 ([#76](https://github.com/SigNoz/signoz-mcp-server/pull/76))
- bump go.opentelemetry.io/otel/sdk from 1.42.0 to 1.43.0 ([#111](https://github.com/SigNoz/signoz-mcp-server/pull/111))
- Add CONTRIBUTING/CLAUDE docs, update README and manifest for new MCP tools ([#135](https://github.com/SigNoz/signoz-mcp-server/pull/135))
- Align analytics identity tracking ([#131](https://github.com/SigNoz/signoz-mcp-server/pull/131))
- post-release v0.2.0 ([#130](https://github.com/SigNoz/signoz-mcp-server/pull/130))

## [0.2.0] - 2026-04-18

### Added
- support custom HTTP headers via SIGNOZ_CUSTOM_HEADERS env var ([#129](https://github.com/SigNoz/signoz-mcp-server/pull/129))
- validate notification channels before creating alerts ([#128](https://github.com/SigNoz/signoz-mcp-server/pull/128))
- add signoz_create_alert MCP tool with v2 schema validation ([#123](https://github.com/SigNoz/signoz-mcp-server/pull/123))
- add signoz_list_notification_channels MCP tool ([#126](https://github.com/SigNoz/signoz-mcp-server/pull/126))
- add signoz_update_notification_channel MCP tool ([#125](https://github.com/SigNoz/signoz-mcp-server/pull/125))
- add signoz_create_notification_channel MCP tool ([#124](https://github.com/SigNoz/signoz-mcp-server/pull/124))
- add signoz_delete_dashboard MCP tool ([#122](https://github.com/SigNoz/signoz-mcp-server/pull/122))
- add dashboard validation pipeline with builder and panel validator ([#121](https://github.com/SigNoz/signoz-mcp-server/pull/121))
- add Segment analytics for session and tool call tracking ([#120](https://github.com/SigNoz/signoz-mcp-server/pull/120))
- add OTel GenAI semantic instrumentation and standardize log att… ([#116](https://github.com/SigNoz/signoz-mcp-server/pull/116))

### Other
- post-release v0.1.2 ([#114](https://github.com/SigNoz/signoz-mcp-server/pull/114))
- improve logs ([#115](https://github.com/SigNoz/signoz-mcp-server/pull/115))

## [0.1.2] - 2026-04-09

### Fixed
- use service account endpoint for API key validation ([#112](https://github.com/SigNoz/signoz-mcp-server/pull/112))

### Other
- simplify MCP link guidance and goimports setup ([#109](https://github.com/SigNoz/signoz-mcp-server/pull/109))
- add signoz cloud setup to readme ([#107](https://github.com/SigNoz/signoz-mcp-server/pull/107))
- bump version to v0.1.0 and update manifest ([#106](https://github.com/SigNoz/signoz-mcp-server/pull/106))

## [0.1.0] - 2026-03-25

### Deprecated
- **`Authorization: Bearer <key>` header for API key authentication.** Use the `SIGNOZ-API-KEY` header instead. The `Authorization` header will stop working in the next release. ([#86](https://github.com/SigNoz/signoz-mcp-server/pull/86))

### Added
- JWT token support and `SIGNOZ-API-KEY` header for authentication ([#86](https://github.com/SigNoz/signoz-mcp-server/pull/86))
- Stateless OAuth 2.1 authentication for MCP clients ([#84](https://github.com/SigNoz/signoz-mcp-server/pull/84))
- `searchContext` param and session ID enrichment for logs ([#103](https://github.com/SigNoz/signoz-mcp-server/pull/103))
- State filter param for `signoz_get_alert_history` tool ([#100](https://github.com/SigNoz/signoz-mcp-server/pull/100))
- Server-side filtering params for `signoz_list_alerts` tool ([#99](https://github.com/SigNoz/signoz-mcp-server/pull/99))
- `signoz_query_metrics` tool with smart aggregation defaults ([#88](https://github.com/SigNoz/signoz-mcp-server/pull/88))
- Consolidated metrics tools and generic field discovery tools ([#85](https://github.com/SigNoz/signoz-mcp-server/pull/85))
- Filter support for `signoz_get_trace_error_analysis` ([#80](https://github.com/SigNoz/signoz-mcp-server/pull/80))
- `signoz_execute_builder_query` docs as MCP resource ([#79](https://github.com/SigNoz/signoz-mcp-server/pull/79))
- Prompts, resource templates, hooks, and retry with backoff ([#95](https://github.com/SigNoz/signoz-mcp-server/pull/95))
- `selectFields` for spans ([#74](https://github.com/SigNoz/signoz-mcp-server/pull/74))
- Handler unit tests, mock client, and integration tests ([#96](https://github.com/SigNoz/signoz-mcp-server/pull/96))

### Fixed
- Set `destructiveHint=false` on all read-only tools ([#102](https://github.com/SigNoz/signoz-mcp-server/pull/102))
- Remove `selectFields` params in logs ([#72](https://github.com/SigNoz/signoz-mcp-server/pull/72))
- Remove hardcoded `scalar` resultType from trace and logs aggregate tools ([#82](https://github.com/SigNoz/signoz-mcp-server/pull/82))

### Changed
- Remove `signoz_get_logs_for_alert` tool ([#104](https://github.com/SigNoz/signoz-mcp-server/pull/104))
- Merge redundant tools (26 → 22) ([#92](https://github.com/SigNoz/signoz-mcp-server/pull/92))
- Split `handler.go`, add Client interface and middleware ([#94](https://github.com/SigNoz/signoz-mcp-server/pull/94))
- Add tool annotations, extract `doRequest` helper, name constants ([#93](https://github.com/SigNoz/signoz-mcp-server/pull/93))
- Delegate step interval to backend and enhance server instructions ([#97](https://github.com/SigNoz/signoz-mcp-server/pull/97))
- Clarify signal before querying if not clear ([#91](https://github.com/SigNoz/signoz-mcp-server/pull/91))
- Enhance context handling for API key and SigNoz URL in middleware ([#63](https://github.com/SigNoz/signoz-mcp-server/pull/63))
- Feature brainstorming and CLAUDE.md ([#87](https://github.com/SigNoz/signoz-mcp-server/pull/87))

### Documentation
- Add jsonschema description for legend field ([#83](https://github.com/SigNoz/signoz-mcp-server/pull/83))
- Update `SIGNOZ_URL` example in README for clarity ([#57](https://github.com/SigNoz/signoz-mcp-server/pull/57))

### CI
- Split builds of binary and docker ([#78](https://github.com/SigNoz/signoz-mcp-server/pull/78))
- Add main branch to build workflow triggers ([#77](https://github.com/SigNoz/signoz-mcp-server/pull/77))
- Push images to GCP repository ([#75](https://github.com/SigNoz/signoz-mcp-server/pull/75))

## [0.0.5] - 2026-02-20

### Added
- Aggregate logs and generic log search tools ([#54](https://github.com/SigNoz/signoz-mcp-server/pull/54))
- Support for getting real metrics/logs/trace fields and options
- Create and update dashboard tools ([#43](https://github.com/SigNoz/signoz-mcp-server/pull/43))
- SigNoz MCP Server as Claude Desktop extension ([#33](https://github.com/SigNoz/signoz-mcp-server/pull/33))
- `server.json` for MCP registry ([#47](https://github.com/SigNoz/signoz-mcp-server/pull/47))

### Fixed
- Allow `time_series` aggregations for logs ([#55](https://github.com/SigNoz/signoz-mcp-server/pull/55))
- Trim trailing slashes from `SIGNOZ_URL` to prevent double-slash issues ([#50](https://github.com/SigNoz/signoz-mcp-server/pull/50))

### Changed
- Prefix all tool names with `signoz_` ([#48](https://github.com/SigNoz/signoz-mcp-server/pull/48))

## [0.0.4] - 2025-11-10

### Added
- Pagination support for client ([#44](https://github.com/SigNoz/signoz-mcp-server/pull/44))

### Fixed
- Query builder for metrics ([#45](https://github.com/SigNoz/signoz-mcp-server/pull/45))
- Golang CI lint issues ([#46](https://github.com/SigNoz/signoz-mcp-server/pull/46))

## [0.0.3] - 2025-10-31

### Fixed
- Metric search by text ([#42](https://github.com/SigNoz/signoz-mcp-server/pull/42))

### Changed
- Address community feedback ([#41](https://github.com/SigNoz/signoz-mcp-server/pull/41))

## [0.0.2] - 2025-10-24

### Changed
- Add MCP registry label ([#39](https://github.com/SigNoz/signoz-mcp-server/pull/39))

### CI
- Add Docker build workflow ([#38](https://github.com/SigNoz/signoz-mcp-server/pull/38))
- Add additional CI workflows ([#37](https://github.com/SigNoz/signoz-mcp-server/pull/37))
- Fix id-token permission ([#40](https://github.com/SigNoz/signoz-mcp-server/pull/40))

## [0.0.1] - 2025-10-23

### Added
- Initial release of SigNoz MCP Server
- Query builder tool for metrics, logs, and traces
- Alert listing and alert history tools
- Log search and error log tools
- Trace search, detail, error analysis, and span hierarchy tools
- Service listing and top operations tools
- Dashboard listing and retrieval tools
- Saved log views listing and retrieval
- HTTP transport support for remote MCP server
- API key authentication via Authorization header
- Enhanced time input handling for LLM-to-API calls
- LLM-friendly error messages and logging

### CI
- Primus workflow for publishing artifacts

[0.1.0]: https://github.com/SigNoz/signoz-mcp-server/compare/v0.0.5...v0.1.0
[0.0.5]: https://github.com/SigNoz/signoz-mcp-server/compare/v0.0.4...v0.0.5
[0.0.4]: https://github.com/SigNoz/signoz-mcp-server/compare/v0.0.3...v0.0.4
[0.0.3]: https://github.com/SigNoz/signoz-mcp-server/compare/v0.0.2...v0.0.3
[0.0.2]: https://github.com/SigNoz/signoz-mcp-server/compare/v0.0.1...v0.0.2
[0.0.1]: https://github.com/SigNoz/signoz-mcp-server/releases/tag/v0.0.1
[0.1.2]: https://github.com/SigNoz/signoz-mcp-server/compare/v0.1.0...v0.1.2
[0.2.0]: https://github.com/SigNoz/signoz-mcp-server/compare/v0.1.2...v0.2.0
[0.2.1]: https://github.com/SigNoz/signoz-mcp-server/compare/v0.2.0...v0.2.1
[0.3.0]: https://github.com/SigNoz/signoz-mcp-server/compare/v0.2.1...v0.3.0
[0.4.0]: https://github.com/SigNoz/signoz-mcp-server/compare/v0.3.0...v0.4.0
[0.4.1]: https://github.com/SigNoz/signoz-mcp-server/compare/v0.4.0...v0.4.1
[0.5.0]: https://github.com/SigNoz/signoz-mcp-server/compare/v0.4.2...v0.5.0
[0.5.1]: https://github.com/SigNoz/signoz-mcp-server/compare/v0.5.0...v0.5.1
[0.6.0]: https://github.com/SigNoz/signoz-mcp-server/compare/v0.5.1...v0.6.0
[0.7.0]: https://github.com/SigNoz/signoz-mcp-server/compare/v0.6.0...v0.7.0
[0.8.0]: https://github.com/SigNoz/signoz-mcp-server/compare/v0.7.0...v0.8.0
[0.9.0]: https://github.com/SigNoz/signoz-mcp-server/compare/v0.8.0...v0.9.0
[0.10.0]: https://github.com/SigNoz/signoz-mcp-server/compare/v0.9.0...v0.10.0
[0.11.0]: https://github.com/SigNoz/signoz-mcp-server/compare/v0.10.0...v0.11.0
[0.12.0]: https://github.com/SigNoz/signoz-mcp-server/compare/v0.11.0...v0.12.0
[0.13.0]: https://github.com/SigNoz/signoz-mcp-server/compare/v0.12.0...v0.13.0
[0.14.0]: https://github.com/SigNoz/signoz-mcp-server/compare/v0.13.0...v0.14.0
[0.15.0]: https://github.com/SigNoz/signoz-mcp-server/compare/v0.14.0...v0.15.0
[0.16.0]: https://github.com/SigNoz/signoz-mcp-server/compare/v0.15.0...v0.16.0
[0.17.0]: https://github.com/SigNoz/signoz-mcp-server/compare/v0.16.0...v0.17.0
[0.18.0]: https://github.com/SigNoz/signoz-mcp-server/compare/v0.17.0...v0.18.0
[0.19.0]: https://github.com/SigNoz/signoz-mcp-server/compare/v0.18.0...v0.19.0
[0.20.0]: https://github.com/SigNoz/signoz-mcp-server/compare/v0.19.0...v0.20.0
[1.0.0]: https://github.com/SigNoz/signoz-mcp-server/compare/v0.20.0...v1.0.0
[1.0.1]: https://github.com/SigNoz/signoz-mcp-server/compare/v1.0.0...v1.0.1
[1.1.0]: https://github.com/SigNoz/signoz-mcp-server/compare/v1.0.1...v1.1.0
[1.1.1]: https://github.com/SigNoz/signoz-mcp-server/compare/v1.1.0...v1.1.1
[1.2.0]: https://github.com/SigNoz/signoz-mcp-server/compare/v1.1.1...v1.2.0
[1.13.0]: https://github.com/SigNoz/signoz-mcp-server/compare/v1.2.0...v1.13.0
[1.3.0]: https://github.com/SigNoz/signoz-mcp-server/compare/v1.2.0...v1.3.0
