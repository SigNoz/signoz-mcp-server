package dashboard

import (
	"bytes"
	"fmt"
	"slices"
	"sort"
	"strings"

	schemamigrator "github.com/SigNoz/signoz-otel-collector/cmd/signozschemamigrator/schema_migrator"
)

const SchemaReadingInstructions = `
## Provenance and compatibility

This reference is generated from the SigNoz OpenTelemetry Collector migrations
bundled with this MCP server. The migration ID below identifies this snapshot.
A self-hosted installation may have older or different tables and columns.
Trust the instance's errors. Check spelling and aliases first. If a column is
unavailable, use signoz_get_field_keys for logical fields and a dedicated
query tool when it can preserve the filters, time range and measurement.
If it cannot, report the missing field. Never drop a filter to make SQL run.

## Instructions for using this ClickHouse schema

1. Read every table, column, and data type exactly as written.
2. Never skip or simplify types. Use LowCardinality(...), Map(...), JSON(...),
   AggregateFunction(...), Array(...), Tuple(...), Nullable(...) exactly as shown.
3. Do not infer or assume types absent from this snapshot.
4. When writing queries:
   • use exact column names
   • use exact data types
   • verify the column exists in the table
5. Aliases may be used, but their type is identical to the base column.
6. Do not hallucinate additional fields or hidden schema.
`

var LogsSchema string
var MetricsSchema string
var TracesSchema string

func InitClickhouseSchema() {
	LogsSchema = SchemaReadingInstructions + GetClickHouseSchema("logs")
	MetricsSchema = SchemaReadingInstructions + GetClickHouseSchema("metrics")
	TracesSchema = SchemaReadingInstructions + GetClickHouseSchema("traces")
}

var essentialTables = map[string][]string{
	"signoz_logs": {
		"logs_v2",
		"distributed_logs_v2",
		"logs_v2_resource",
		"distributed_logs_v2_resource",
		"tag_attributes_v2",
		"distributed_tag_attributes_v2",
	},
	"signoz_metrics": {
		"samples_v4",
		"distributed_samples_v4",
		"time_series_v4",
		"distributed_time_series_v4",
		"time_series_v4_6hrs",
		"distributed_time_series_v4_6hrs",
		"time_series_v4_1day",
		"distributed_time_series_v4_1day",
		"time_series_v4_1week",
		"distributed_time_series_v4_1week",
		"exp_hist",
		"distributed_exp_hist",
	},
	"signoz_traces": {
		"signoz_index_v3",
		"distributed_signoz_index_v3",
		"signoz_spans",
		"distributed_signoz_spans",
		"traces_v3_resource",
		"distributed_traces_v3_resource",
		"tag_attributes_v2",
		"distributed_tag_attributes_v2",
		"dependency_graph_minutes_v2",
		"distributed_dependency_graph_minutes_v2",
		"trace_summary",
		"distributed_trace_summary",
		"signoz_error_index_v2",
		"distributed_signoz_error_index_v2",
		"top_level_operations",
		"distributed_top_level_operations",
		"span_attributes_keys",
		"distributed_span_attributes_keys",
	},
}

type TableSchema struct {
	Name    string
	Columns []schemamigrator.Column
	Indexes []schemamigrator.Index
	Engine  any
}

func GetClickHouseSchema(signal string) string {
	var buf bytes.Buffer

	switch signal {
	case "logs":
		buf.WriteString("\n=== LOGS SCHEMA ===\n")
		// Fresh installations use the collector's custom retention baseline for logs.
		exportSchema(&buf, "signoz_logs", schemamigrator.CustomRetentionLogsMigrations, schemamigrator.LogsMigrations)
	case "metrics":
		buf.WriteString("\n=== METRICS SCHEMA ===\n")
		exportSchema(&buf, "signoz_metrics", schemamigrator.SquashedMetricsMigrations, schemamigrator.MetricsMigrations)
	case "traces":
		buf.WriteString("\n=== TRACES SCHEMA ===\n")
		exportSchema(&buf, "signoz_traces", schemamigrator.SquashedTracesMigrations, schemamigrator.TracesMigrations)
	default:
		fmt.Fprintf(&buf, "Error: unknown signal type '%s'. Use 'logs', 'metrics', or 'traces'\n", signal)
	}

	return buf.String()
}

func exportSchema(buf *bytes.Buffer, database string, baseline, migrations []schemamigrator.SchemaMigrationRecord) {
	tables := make(map[string]*TableSchema)

	var latestID uint64
	for _, migration := range slices.Concat(baseline, migrations) {
		latestID = max(latestID, migration.MigrationID)
		for _, op := range migration.UpItems {
			applyOperation(tables, op)
		}
	}

	fmt.Fprintf(buf, "Highest bundled migration ID for %s: %d\n", database, latestID)
	filteredTables := filterEssentialTables(database, tables)

	outputSummary(buf, database, filteredTables)
}

func applyOperation(tables map[string]*TableSchema, op schemamigrator.Operation) {
	switch operation := op.(type) {
	case schemamigrator.CreateTableOperation:
		tables[operation.Table] = &TableSchema{
			Name:    operation.Table,
			Columns: slices.Clone(operation.Columns),
			Indexes: slices.Clone(operation.Indexes),
			Engine:  operation.Engine,
		}
	case schemamigrator.DropTableOperation:
		delete(tables, operation.Table)
	case schemamigrator.AlterTableAddColumn:
		if table := tables[operation.Table]; table != nil {
			pos := len(table.Columns)
			if operation.After != nil {
				if i := table.columnIndex(operation.After.Name); i >= 0 {
					pos = i + 1
				}
			}
			table.Columns = slices.Insert(table.Columns, pos, operation.Column)
		}
	case schemamigrator.AlterTableModifyColumn:
		if table := tables[operation.Table]; table != nil {
			if i := table.columnIndex(operation.Column.Name); i >= 0 {
				table.Columns[i] = operation.Column
			}
		}
	case schemamigrator.AlterTableDropColumn:
		if table := tables[operation.Table]; table != nil {
			table.Columns = slices.DeleteFunc(table.Columns, func(col schemamigrator.Column) bool {
				return col.Name == operation.Column.Name
			})
		}
	case schemamigrator.AlterTableAddIndex:
		if table := tables[operation.Table]; table != nil {
			table.Indexes = append(table.Indexes, operation.Index)
		}
	case schemamigrator.AlterTableDropIndex:
		if table := tables[operation.Table]; table != nil {
			table.Indexes = slices.DeleteFunc(table.Indexes, func(idx schemamigrator.Index) bool {
				return idx.Name == operation.Index.Name
			})
		}
	}
}

func (table *TableSchema) columnIndex(name string) int {
	return slices.IndexFunc(table.Columns, func(col schemamigrator.Column) bool { return col.Name == name })
}

func filterEssentialTables(database string, tables map[string]*TableSchema) map[string]*TableSchema {
	essential, exists := essentialTables[database]
	if !exists {
		return tables
	}

	filtered := make(map[string]*TableSchema)
	for _, tableName := range essential {
		if table, exists := tables[tableName]; exists {
			filtered[tableName] = table
		}
	}

	return filtered
}

func outputSummary(buf *bytes.Buffer, database string, tables map[string]*TableSchema) {
	fmt.Fprintf(buf, "\nDatabase: %s\n\n", database)
	fmt.Fprintf(buf, "Total Tables: %d\n\n", len(tables))

	tableNames := make([]string, 0, len(tables))
	for name := range tables {
		tableNames = append(tableNames, name)
	}
	sort.Strings(tableNames)

	var localTables, distributedTables []string
	for _, name := range tableNames {
		if strings.HasPrefix(name, "distributed_") {
			distributedTables = append(distributedTables, name)
		} else {
			localTables = append(localTables, name)
		}
	}

	if len(localTables) > 0 {
		buf.WriteString("Local Tables\n\n")
		for _, tableName := range localTables {
			outputTableDetails(buf, tables[tableName])
		}
	}

	if len(distributedTables) > 0 {
		buf.WriteString("Distributed Tables\n\n")
		for _, tableName := range distributedTables {
			outputTableDetails(buf, tables[tableName])
		}
	}
}

func outputTableDetails(buf *bytes.Buffer, table *TableSchema) {
	fmt.Fprintf(buf, "Table: %s\n\n", table.Name)

	fmt.Fprintf(buf, "- Engine: %s\n", getEngineType(table.Engine))
	fmt.Fprintf(buf, "- Total Columns: %d\n", len(table.Columns))
	fmt.Fprintf(buf, "- Total Indexes: %d\n\n", len(table.Indexes))

	if len(table.Columns) > 0 {
		buf.WriteString("Columns:\n")
		for _, col := range table.Columns {
			details := []string{}

			if col.Default != "" {
				details = append(details, fmt.Sprintf("Default: %s", col.Default))
			}
			if col.Alias != "" {
				details = append(details, fmt.Sprintf("Alias: %s", col.Alias))
			}
			if col.TTL != "" {
				details = append(details, fmt.Sprintf("TTL: %s", col.TTL))
			}
			if col.Materialized != "" {
				details = append(details, fmt.Sprintf("Materialized: %s", col.Materialized))
			}

			line := fmt.Sprintf("- %s: %s", col.Name, col.Type.String())
			if len(details) > 0 {
				line += fmt.Sprintf(" - %s", strings.Join(details, ", "))
			}
			buf.WriteString(line + "\n")
		}
		buf.WriteString("\n")
	}

	if len(table.Indexes) > 0 {
		buf.WriteString("Indexes:\n")
		for _, idx := range table.Indexes {
			fmt.Fprintf(buf, "- %s (%s) - Type: %s\n", idx.Name, idx.Expression, idx.Type)
		}
		buf.WriteString("\n")
	}

	buf.WriteString("---\n\n")
}

func getEngineType(engine any) string {
	switch engine.(type) {
	case schemamigrator.MergeTree:
		return "MergeTree"
	case schemamigrator.ReplacingMergeTree:
		return "ReplacingMergeTree"
	case schemamigrator.AggregatingMergeTree:
		return "AggregatingMergeTree"
	case schemamigrator.SummingMergeTree:
		return "SummingMergeTree"
	case schemamigrator.Distributed:
		return "Distributed"
	default:
		return "Unknown"
	}
}
