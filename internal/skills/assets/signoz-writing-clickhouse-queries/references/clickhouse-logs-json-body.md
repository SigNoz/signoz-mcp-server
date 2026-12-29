# JSON log body reference (`body_v2`)

Read this when `use_json_body` is `true` or unknown, or when the time range starts
before the workspace moved to JSON bodies. The table schema, resource filter, time
filters, and panel templates are in
[clickhouse-logs-reference.md](./clickhouse-logs-reference.md).

## Contents

- SQL probe: which column holds the text or a key
- Ranges that cross the move to JSON bodies
- Reading keys: access syntax, finding paths and types
- Filtering on a key: path index, mixed numeric types, absent keys, arrays
- Searching text
- Grouping by a key
- Porting a query from `body`
- Example: p95 of a numeric key
- Checklist

## SQL probe

Run this with `signoz_execute_builder_query` and `requestType: "scalar"`, as in
SKILL.md step 6. For an unknown mode, use the last 15 minutes. For a range that
crosses the move, use the panel's own range.

```sql
SELECT count() AS total_rows,
       countIf(body != '') AS legacy_body_rows,
       countIf(body_v2.message != '') AS json_message_rows
FROM signoz_logs.distributed_logs_v2
WHERE timestamp >= $start_timestamp_nano AND timestamp <= $end_timestamp_nano
  AND ts_bucket_start BETWEEN $start_timestamp - 1800 AND $end_timestamp
```

| Result | Meaning |
|---|---|
| `Code: 47`, unknown identifier `body_v2` | Legacy: use `body` for text and keys |
| `total_rows` is 0 | No logs in the window: widen it or ask the user |
| Only `legacy_body_rows` above 0 | The text is in `body`; JSON rows without a message are not counted |
| Both above 0 | Dual ingestion, or the range crosses the move |
| Only `json_message_rows` above 0 | JSON body: use `body_v2` |
| Rows exist, both counts 0 | Still unknown: select `toString(body_v2)` for a few rows to see which keys they have |

The probe locates message text only. After a probe that succeeded, if the query
filters or groups on a key inside the body, also find where that key is. Use the
panel's time range and add its resource filter:

```sql
SELECT countIf(JSONHas(body, 'level') AND NOT has(JSONAllPaths(body_v2), 'level')) AS legacy_only,
       countIf(NOT JSONHas(body, 'level') AND has(JSONAllPaths(body_v2), 'level')) AS json_only,
       countIf(JSONHas(body, 'level') AND has(JSONAllPaths(body_v2), 'level')) AS both_columns
FROM signoz_logs.distributed_logs_v2
WHERE timestamp >= $start_timestamp_nano AND timestamp <= $end_timestamp_nano
  AND ts_bucket_start BETWEEN $start_timestamp - 1800 AND $end_timestamp
```

For a nested key, write `JSONHas(body, 'user', 'name')` and
`has(JSONAllPaths(body_v2), 'user.name')`. Use `body_v2` alone when `legacy_only`
is 0, `body` alone when `json_only` is 0, and both columns when neither is 0.

## Ranges that cross the move to JSON bodies

Rows ingested before the move keep their text in `body`, and later rows have it in
`body_v2`, so the query must read both. Do not choose the column with `body = ''`:
dual ingestion fills both, and only `body_v2` has the keys of a nested `message`
object at its top level.

```sql
-- message text
AND (
    lower(body_v2.message) LIKE '%settlement-requested%'
    OR (
        body_v2.message = ''
        AND lower(body) LIKE '%settlement-requested%'
        AND lower(if(JSONType(body) = 'Object', JSONExtractString(body, 'message'), body))
            LIKE '%settlement-requested%'
    )
)

-- a key inside the body
AND (
    (JSONHas(body, 'level') AND JSONExtractString(body, 'level') = 'error')
    OR (NOT JSONHas(body, 'level') AND has(JSONAllPaths(body_v2), 'level')
        AND dynamicElement(body_v2.`level`, 'String') = 'error')
)
```

In the message filter, the `lower(body) LIKE` line only lets the skip index prune.
The `if(...)` line does the match, so other fields of a serialized body do not
match. Drop the `lower(body) LIKE` line when the search text has characters that
JSON may escape: quotes, backslashes, newlines, `<`, `>`, `&`, or non-ASCII text.
If old bodies keep the message under `msg` or `log`, extract that key too.

Do not filter on `if(body != '', body, toString(body_v2))`. It uses no skip index
and also matches key names and unrelated fields. Use it to display the body, or
for a search of the whole document that the user asked for.

## Reading keys

`message` is a typed `String` sub-column: cheap to read, never NULL, and `''` when
the row has no message. Plain-text logs arrive as `{"message": "<text>"}`, and
ingestion moves `msg` and `log` into `message`. Every other key is decoded per row,
so a filter on it costs more, and `toString(body_v2)` rebuilds the whole document.

| Need | Expression | Type |
|---|---|---|
| Message text | `body_v2.message` | `String` |
| Key | ``dynamicElement(body_v2.`level`, 'String')`` | `Nullable(String)` |
| Nested key | ``dynamicElement(body_v2.`user.name`, 'String')`` | `Nullable(String)` |
| Number or boolean | ``dynamicElement(body_v2.`user.id`, 'Int64')``, or `'Float64'`, `'Bool'` | `Nullable(...)` |
| Array of strings | ``dynamicElement(body_v2.`tags`, 'Array(Nullable(String))')`` | `Array(Nullable(String))` |
| Array of objects | ``dynamicElement(body_v2.`items`, 'Array(JSON(max_dynamic_types=16, max_dynamic_paths=0))')`` | `Array(JSON(...))` |
| Whole document | `toString(body_v2)` | `String` |
| Keys in the row | `JSONAllPaths(body_v2)` | `Array(String)` |

- Put the path in backticks, with dots for nesting. This also works for keys with
  hyphens.
- Always wrap a key in `dynamicElement`. A bare `` body_v2.`level` `` is `Dynamic`:
  it fails in `GROUP BY` (`Code: 44`), and a numeric comparison fails
  (`Code: 386`) as soon as one row holds a string, so a working panel can break
  later.
- The type must match the stored type exactly. On a mismatch, `dynamicElement`
  returns NULL or an empty array, with no error. Find the types with
  ``SELECT dynamicType(body_v2.`key`) AS t, count() ... GROUP BY t`` over a short
  window, on rows that have the path.
- To find paths, call `signoz_get_field_keys` with `signal: "logs"` and
  `fieldContext: "body"`. `signoz_metadata.distributed_field_keys` holds them with
  a `last_seen` column (`signal = 'logs' AND field_context = 'body'`). Their data
  types are SigNoz labels such as `string` or `[]string`. `dynamicElement` rejects
  those (`Code: 36`), so take the type from `dynamicType`.
- For a path inside an array of objects, such as `items[].sku`, look for `items` in
  `JSONAllPaths` and read `sku` in each element. Copy the array type from
  `dynamicType`: one level deeper it is
  `Array(JSON(max_dynamic_types=8, max_dynamic_paths=0))`, and a wrong parameter
  matches nothing.
- Query `body_v2`, not `body_promoted`. The latter holds only promoted paths and
  can lack rows from before a path was promoted.

## Filtering on a key

### Path index

A comparison on `dynamicElement` uses no skip index. When the filter needs the key
to exist, add `has(JSONAllPaths(body_v2), '<key>')`, which skips the granules where
no row has it:

```sql
WHERE has(JSONAllPaths(body_v2), 'level')
  AND dynamicElement(body_v2.`level`, 'String') = 'error'
```

Write the path as `JSONAllPaths` reports it: nested keys with dots, and an array of
objects by its own key only. The condition removes every row without the key, so
leave it out when those rows must stay.

### Mixed numeric types

JSON stores `20` as `Int64` and `20.5` as `Float64`, so one key often holds both,
and reading one type skips the other rows. Read both:

```sql
coalesce(
    dynamicElement(body_v2.`latency`, 'Float64'),
    toFloat64(dynamicElement(body_v2.`latency`, 'Int64'))
) AS latency
```

For a key that arrives as `200` and as `"200"`, coalesce the `String` element with
`toString(dynamicElement(..., 'Int64'))`.

### Absent keys

- Exists, for a key that holds a value or an array:
  `has(JSONAllPaths(body_v2), '<key>')`. An `IS NOT NULL` test on
  `dynamicElement(..., 'String')` misses values of other types.
- Does not exist, for the same kind of key: `` body_v2.`key` IS NULL ``.
- A key that can hold an object needs another test, because `JSONAllPaths` lists
  `user.name` and leaves out `user`:
  `arrayExists(p -> p = 'user' OR startsWith(p, 'user.'), JSONAllPaths(body_v2))`.
  Negate the whole expression for "does not exist".
- `message` exists when `body_v2.message != ''`.
- `!=`, `NOT LIKE`, `NOT IN`, and `NOT BETWEEN` drop rows without the key, because
  the comparison is NULL. To keep those rows, and rows where the key has another
  type, write ``ifNull(dynamicElement(body_v2.`key`, 'String') != 'x', true)``. Do
  not use `assumeNotNull`: it turns a missing key into `''` or `0`, which a filter
  such as `!= ''` still drops.

### Arrays

For an array of strings, use
``has(dynamicElement(body_v2.`tags`, 'Array(Nullable(String))'), 'prod')``, or
`arrayExists(x -> x LIKE 'prod%', ...)` for a pattern. For an array of objects,
read the key in each element:

```sql
arrayExists(
    item -> dynamicElement(item.`sku`, 'String') = 'ABC-1',
    dynamicElement(body_v2.`items`, 'Array(JSON(max_dynamic_types=16, max_dynamic_paths=0))')
)
```

This matches only arrays whose elements are all objects. Check the stored types
with `dynamicType`, and join the forms you find with `OR`:

- `Array(Nullable(JSON(...)))`, objects and nulls: the same query with the exact
  type string that `dynamicType` returns.
- `Array(Dynamic)`, objects and other values: keep the JSON elements first.

```sql
arrayExists(
    item -> dynamicElement(item.`sku`, 'String') = 'ABC-1',
    arrayMap(x -> assumeNotNull(dynamicElement(x, 'JSON')),
        arrayFilter(x -> dynamicType(x) = 'JSON',
            dynamicElement(body_v2.`items`, 'Array(Dynamic)')))
)
```

SigNoz matches any element. It does not support an index lookup such as
`items[0]`.

## Searching text

`lower(body_v2.message)` and `lower(toString(body_v2))` each have a token index and
an ngram index. The predicate table for `lower(body)` in the logs reference applies
to both, and without `lower` neither uses an index.

1. When the text is in the message, filter on `lower(body_v2.message) LIKE`. Add
   `hasToken(lower(body_v2.message), '<rare token>')` only when that token must be
   a whole word: `settlement` does not match `presettlement-requested`.
2. Use `lower(toString(body_v2)) LIKE` only when the text can be under any key, and
   keep the window short. SigNoz sets no row budget on SQL queries.

The message indexes come from a later migration. A workspace without them returns
the same rows and scans more.

## Grouping by a key

Group on the typed element. The `IS NOT NULL` condition drops rows where the key
has another type, which otherwise form a NULL group:

```sql
SELECT dynamicElement(body_v2.`level`, 'String') AS level, toFloat64(count()) AS value
FROM signoz_logs.distributed_logs_v2
WHERE ... AND has(JSONAllPaths(body_v2), 'level')
  AND dynamicElement(body_v2.`level`, 'String') IS NOT NULL
GROUP BY level
ORDER BY value DESC
```

For a key with mixed types, group on the `coalesce` expression.

## Porting a query from `body`

| `body` (String) | `body_v2` (JSON) |
|---|---|
| `JSONExtractString(body, 'level')` | ``dynamicElement(body_v2.`level`, 'String')`` |
| `JSONExtractInt(body, 'status')` | ``dynamicElement(body_v2.`status`, 'Int64')`` |
| `JSONExtractFloat(body, 'latency')` | the `coalesce` expression for mixed types |
| `JSON_EXISTS(body, '$.user.id')` | `has(JSONAllPaths(body_v2), 'user.id')` |
| `lower(body) LIKE`, `hasToken(lower(body), ...)` | the same on `lower(body_v2.message)` or `lower(toString(body_v2))` |
| `body` in `SELECT` | `toString(body_v2) AS body` |
| `OCTET_LENGTH(body)` | `OCTET_LENGTH(toString(body_v2))` |

`JSONExtractString(toString(body_v2), 'level')` also works, but it rebuilds every
document and uses no index. Keep it for a one-off check.

## Example: p95 of a numeric key

```sql
SELECT
    toStartOfInterval(fromUnixTimestamp64Nano(timestamp), INTERVAL 1 MINUTE) AS ts,
    quantile(0.95)(coalesce(
        dynamicElement(body_v2.`latency`, 'Float64'),
        toFloat64(dynamicElement(body_v2.`latency`, 'Int64'))
    )) AS value
FROM signoz_logs.distributed_logs_v2
WHERE timestamp >= $start_timestamp_nano AND timestamp <= $end_timestamp_nano
  AND ts_bucket_start BETWEEN $start_timestamp - 1800 AND $end_timestamp
  AND has(JSONAllPaths(body_v2), 'latency')
GROUP BY ts
ORDER BY ts ASC
SETTINGS log_comment = 'signoz-writing-clickhouse-queries skill | YYYY-MM-DD'
```

## Checklist

Check these together with the checklist in the logs reference.

- [ ] Keys are read with ``dynamicElement(body_v2.`key`, '<type>')`` and the message
      with `body_v2.message`. No bare `` body_v2.`key` `` is compared or grouped.
- [ ] A filter that needs the key has `has(JSONAllPaths(body_v2), '<key>')`. A filter
      that must keep rows without the key does not.
- [ ] Numeric keys read both `Float64` and `Int64`.
- [ ] A negative filter that must keep rows without the key uses
      `ifNull(<comparison>, true)`.
- [ ] `GROUP BY` on a key has the `IS NOT NULL` condition on the typed element.
- [ ] Text searches use `lower(body_v2.message)` or `lower(toString(body_v2))`.
- [ ] A range that crosses the move reads both `body` and `body_v2`.
