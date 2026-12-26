package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/SigNoz/signoz-mcp-server/internal/apiclient/apitypes"
	signozclient "github.com/SigNoz/signoz-mcp-server/internal/client"
	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"

	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
	"github.com/SigNoz/signoz-mcp-server/pkg/metricsrules"
	"github.com/SigNoz/signoz-mcp-server/pkg/querybuilder"
)

type metricMetadata struct {
	MetricType         string
	IsMonotonic        bool
	Temporality        string
	TemporalityMissing bool
	IsMonotonicMissing bool
}

const metricMetadataDriftMarker = "metric metadata partial-field drift"

func (h *Handler) handleQueryMetrics(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args, errResult := requireArgsMap(req.Params.Arguments)
	if errResult != nil {
		return errResult, nil
	}

	mqr, err := parseMetricsQueryArgs(args)
	if err != nil {
		return errorWithCode(CodeValidationFailed, err.Error()), nil
	}

	h.logger.DebugContext(ctx, "Tool called: signoz_query_metrics",
		slog.String("metricName", mqr.MetricName),
		slog.String("metricType", mqr.MetricType))

	startTime, endTime, err := resolveTimestamps(args, "1h")
	if err != nil {
		return errorWithCode(CodeValidationFailed, err.Error()), nil
	}

	client, err := h.GetClient(ctx)
	if err != nil {
		return clientError(err), nil
	}

	var decisions []string
	decisions = append(decisions, fmt.Sprintf("metricName: %s", mqr.MetricName))

	// Defaults and notes can use inferred temporality even when the query
	// leaves mqr.Temporality for SigNoz to resolve.
	isMonotonic := false
	temporality := mqr.Temporality
	if mqr.MetricType == "" {
		meta, fetchErr := h.fetchMetricMetadata(ctx, client, mqr.MetricName, mqr.Source)
		if fetchErr != nil {
			return upstreamError(fmt.Errorf(
				"could not auto-fetch metric metadata for %q: %w. "+
					"Provide metricType, temporality, and isMonotonic manually "+
					"(get them from signoz_list_metrics)",
				mqr.MetricName, fetchErr)), nil
		}
		if meta != nil {
			mqr.MetricType = meta.MetricType
			decisions = append(decisions, fmt.Sprintf("metricType: %s (auto-fetched)", mqr.MetricType))
			switch {
			case mqr.Temporality != "":
				decisions = append(decisions, fmt.Sprintf("temporality: %s (caller-provided)", mqr.Temporality))
			case meta.TemporalityMissing:
				mqr.Temporality = meta.Temporality
				decisions = append(decisions, fmt.Sprintf("temporality: unknown (not returned by metadata; assumed %q)", mqr.Temporality))
			default:
				mqr.Temporality = meta.Temporality
				decisions = append(decisions, fmt.Sprintf("temporality: %s (auto-fetched)", mqr.Temporality))
			}
			switch {
			case mqr.IsMonotonic != nil:
				isMonotonic = *mqr.IsMonotonic
				decisions = append(decisions, fmt.Sprintf("isMonotonic: %t (caller-provided)", isMonotonic))
			case meta.IsMonotonicMissing:
				isMonotonic = meta.IsMonotonic
				decisions = append(decisions, fmt.Sprintf("isMonotonic: unknown (not returned by metadata; assumed %t)", isMonotonic))
			default:
				isMonotonic = meta.IsMonotonic
				decisions = append(decisions, fmt.Sprintf("isMonotonic: %t (auto-fetched)", isMonotonic))
			}
			temporality = mqr.Temporality
		} else {
			return errorWithCode(CodeValidationFailed, metricNotFoundMessage(mqr.MetricName, "")), nil
		}
	} else {
		decisions = append(decisions, fmt.Sprintf("metricType: %s (caller-provided)", mqr.MetricType))
		filled, monotonic, fillErr := h.fillOmittedMetricMetadata(ctx, client, mqr.MetricName, mqr.MetricType, mqr.Source, &temporality, mqr.IsMonotonic)
		if fillErr != nil {
			return upstreamError(fillErr), nil
		}
		isMonotonic = monotonic
		decisions = append(decisions, filled...)
	}

	stepInterval := mqr.StepInterval
	callerProvidedStep := stepInterval > 0
	stepDecision := -1
	if callerProvidedStep {
		stepDecision = len(decisions)
		decisions = append(decisions, fmt.Sprintf("stepInterval: %ds (caller-provided)", stepInterval))
	} else if mqr.StepIntervalInvalid != "" {
		decisions = append(decisions, fmt.Sprintf(
			"stepInterval: ignored invalid value %q (must be a positive integer count of seconds, e.g. 60); using backend auto-select",
			mqr.StepIntervalInvalid))
	}

	resolved, err := metricsrules.ApplyDefaults(metricsrules.MetricQueryParams{
		MetricType:       mqr.MetricType,
		IsMonotonic:      isMonotonic,
		Temporality:      temporality,
		TimeAggregation:  mqr.TimeAggregation,
		SpaceAggregation: mqr.SpaceAggregation,
		ReduceTo:         mqr.ReduceTo,
	}, mqr.RequestType)
	if err != nil {
		return errorWithCode(CodeValidationFailed, formatValidationError(err)), nil
	}

	decisions = append(decisions, resolved.Decisions...)
	decisions = append(decisions, fmt.Sprintf("requestType: %s", mqr.RequestType))

	var querySpecs []querybuilder.MetricsQuery

	primaryGroupBy := buildGroupByFields(mqr.GroupBy)
	if len(mqr.GroupBy) > 0 {
		decisions = append(decisions, fmt.Sprintf("groupBy: %s", strings.Join(mqr.GroupBy, ", ")))
	}

	primary := querybuilder.MetricsQuery{
		Name: "A",
		Aggregation: querybuilder.MetricAggregation(
			mqr.MetricName, mqr.Temporality, resolved.TimeAggregation, resolved.SpaceAggregation, resolved.ReduceTo,
		),
		Filter:    mqr.Filter,
		GroupBy:   primaryGroupBy,
		Functions: mqr.Functions,
		// SigNoz accepts having on a formula but ignores it there.
		Having: mqr.Having,
	}
	// Limiting formula inputs can drop series before the formula runs.
	if mqr.Formula == "" {
		primary.Limit, primary.OrderKey, primary.OrderDir = mqr.Limit, mqr.OrderKey, mqr.OrderDir
	}
	querySpecs = append(querySpecs, primary)

	for _, fq := range mqr.FormulaQueries {
		subResolved, subErr := resolveFormulaSubQuery(ctx, h, client, &fq, mqr.RequestType, mqr.Source, &decisions)
		if subErr != nil {
			if res, ok := asUpstreamResult(subErr); ok {
				return res, nil
			}
			return errorWithCode(CodeValidationFailed, subErr.Error()), nil
		}

		subGroupBy := buildGroupByFields(fq.GroupBy)
		querySpecs = append(querySpecs, querybuilder.MetricsQuery{
			Name: fq.Name,
			Aggregation: querybuilder.MetricAggregation(
				fq.MetricName, fq.Temporality, subResolved.TimeAggregation, subResolved.SpaceAggregation, subResolved.ReduceTo,
			),
			Filter:  fq.Filter,
			GroupBy: subGroupBy,
		})
	}

	if mqr.Formula != "" {
		querySpecs = append(querySpecs, querybuilder.MetricsQuery{
			Name:       formulaName(querySpecs),
			IsFormula:  true,
			Expression: mqr.Formula,
			Legend:     "formula_result",
			Limit:      mqr.Limit,
			OrderKey:   mqr.OrderKey,
			OrderDir:   mqr.OrderDir,
		})
		decisions = append(decisions, fmt.Sprintf("formula: %s", mqr.Formula))
	}
	resultLimit, resultOrder := querybuilder.DefaultAggregateQueryLimit, "__result desc"
	if mqr.Limit > 0 {
		resultLimit = mqr.Limit
	}
	if mqr.OrderKey != "" {
		resultOrder = mqr.OrderKey + " " + mqr.OrderDir
	}
	if mqr.Formula != "" {
		decisions = append(decisions, "formula input bounds: none; every input series reaches the formula")
		decisions = append(decisions, fmt.Sprintf("formula result bounds: limit=%d groups, order=%s", resultLimit, resultOrder))
	} else {
		decisions = append(decisions, fmt.Sprintf("result bounds: limit=%d groups, order=%s", resultLimit, resultOrder))
	}
	if mqr.LimitClamped {
		decisions = append(decisions, fmt.Sprintf("limit clamped to %d groups to bound server memory", MaxRawResultLimit))
	}
	if mqr.Having != "" && mqr.Formula != "" {
		decisions = append(decisions, fmt.Sprintf("having (on query A, before the formula; SigNoz ignores a having on the formula result): %s", mqr.Having))
	} else if mqr.Having != "" {
		decisions = append(decisions, fmt.Sprintf("having: %s", mqr.Having))
	}
	if mqr.RequestType == "time_series" {
		decisions = append(decisions, "time-series selection: top groups are ranked across the entire time range; a short-lived spike can fall outside the selected groups")
	}

	queryJSON, err := querybuilder.MetricsJSON(startTime, endTime, stepInterval, querySpecs, mqr.RequestType, mqr.Source)
	if err != nil {
		return validationResult(fmt.Sprintf("Failed to build query payload: %s", err.Error())), nil
	}

	h.logger.DebugContext(ctx, "Executing metrics query", slog.String("payload", logpkg.TruncBody(queryJSON)))

	result, err := client.QueryBuilderV5(ctx, queryJSON)
	if err != nil {
		h.logQueryFailure(ctx, "Metrics query failed", err)
		return upstreamQueryError(err, "metrics"), nil
	}

	effectiveStep := responseStepIntervals(ctx, h.logger, "signoz_query_metrics", result)["A"]
	switch {
	case effectiveStep > 0 && !callerProvidedStep:
		decisions = append(decisions, fmt.Sprintf("stepInterval: %ds (backend-determined)", effectiveStep))
	case effectiveStep > 0 && effectiveStep != stepInterval:
		decisions[stepDecision] = fmt.Sprintf("stepInterval: %ds (SigNoz used this step; %ds was requested)", effectiveStep, stepInterval)
	}
	backendWarnings := extractBackendWarningMessages(result)
	warnBackendWarnings(ctx, h.logger, "signoz_query_metrics", backendWarnings)
	warnUnparsedWarningEnvelope(ctx, h.logger, "signoz_query_metrics", result, len(backendWarnings))

	// The Query Builder response shape varies, so keep it as raw JSON in
	// block zero and put the notes in separate text blocks.
	notes := []string{windowNote(startTime, endTime)}
	if mqr.Formula == "" {
		notes = append(notes, h.recordMeasurementNotes(ctx, "signoz_query_metrics", metricMeasurementNotes(metricMeasurement{
			MetricName:       mqr.MetricName,
			MetricType:       mqr.MetricType,
			IsMonotonic:      isMonotonic,
			Temporality:      temporality,
			TimeAggregation:  resolved.TimeAggregation,
			SpaceAggregation: resolved.SpaceAggregation,
			ReduceTo:         resolved.ReduceTo,
			Filter:           mqr.Filter,
			GroupBy:          mqr.GroupBy,
			RequestType:      mqr.RequestType,
			StepSeconds:      effectiveStep,
			CallerStep:       callerProvidedStep,
			HasFunctions:     len(mqr.Functions) > 0,
			HasHaving:        strings.TrimSpace(mqr.Having) != "",
			StartMs:          startTime,
			EndMs:            endTime,
		}))...)
	}
	notes = append(notes, buildMetricsDecisionsNote(decisions, resolved.Warnings))
	return resultWithNotes(result, notes...), nil
}

func buildMetricsDecisionsNote(decisions, defaultWarnings []string) string {
	var b strings.Builder
	b.WriteString("[Decisions applied]\n")
	for _, d := range decisions {
		fmt.Fprintf(&b, "  %s\n", d)
	}
	for _, w := range defaultWarnings {
		fmt.Fprintf(&b, "  WARNING: %s\n", w)
	}
	return strings.TrimRight(b.String(), "\n")
}

type metricMetadataClient interface {
	ListMetrics(ctx context.Context, start, end int64, limit int, searchText, source string) (json.RawMessage, error)
	GetMetricMetadata(ctx context.Context, metricName string) (json.RawMessage, error)
}

// Cost Meter searches by substring, so check for an exact match locally.
func (h *Handler) fetchMetricMetadata(ctx context.Context, client metricMetadataClient, metricName, source string) (*metricMetadata, error) {
	var meta *metricMetadata
	if source == "" {
		result, err := client.GetMetricMetadata(ctx, metricName)
		var statusErr *signozclient.HTTPStatusError
		if errors.As(err, &statusErr) && statusErr.StatusCode == http.StatusNotFound {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		meta = parseExactMetricMetadata(result)
		if meta == nil {
			// A 200 without a metric type indicates upstream drift.
			h.logger.WarnContext(ctx, metricMetadataDriftMarker,
				slog.String("metricName", metricName),
				slog.String("missingField", "type"))
			return nil, nil
		}
	} else {
		result, err := client.ListMetrics(ctx, 0, 0, 10, metricName, source)
		if err != nil {
			return nil, err
		}
		if meta, err = parseMetricMetadataFromResponse(result, metricName); err != nil {
			return nil, err
		}
	}
	if meta != nil {
		if meta.TemporalityMissing {
			h.logger.WarnContext(ctx, metricMetadataDriftMarker,
				slog.String("metricName", metricName),
				slog.String("missingField", "temporality"),
				slog.String("metricType", meta.MetricType))
		}
		if meta.IsMonotonicMissing {
			h.logger.WarnContext(ctx, metricMetadataDriftMarker,
				slog.String("metricName", metricName),
				slog.String("missingField", "isMonotonic"),
				slog.String("metricType", meta.MetricType))
		}
	}
	return meta, nil
}

// When the caller supplies a type, missing metadata need not block the query.
// Still propagate auth failures so clients can re-authenticate.
func (h *Handler) fillOmittedMetricMetadata(ctx context.Context, client metricMetadataClient, metricName, metricType, source string, temporality *string, sent *bool) (decisions []string, isMonotonic bool, err error) {
	if *temporality != "" {
		decisions = append(decisions, fmt.Sprintf("temporality: %s (caller-provided)", *temporality))
	}
	if sent != nil {
		isMonotonic = *sent
		decisions = append(decisions, fmt.Sprintf("isMonotonic: %t (caller-provided)", isMonotonic))
	}
	// A gauge has neither value, and only a sum has a monotonicity.
	needTemporality := *temporality == "" && !strings.EqualFold(metricType, "gauge")
	needMonotonic := sent == nil && strings.EqualFold(metricType, "sum")
	if !needTemporality && !needMonotonic {
		return decisions, isMonotonic, nil
	}

	meta, err := h.fetchMetricMetadata(ctx, client, metricName, source)
	unknown := ""
	switch {
	case err != nil && isGlobalUpstreamFailure(ctx, err):
		return nil, false, err
	case err != nil:
		unknown = "metadata lookup failed"
		h.logger.WarnContext(ctx, "Metric metadata lookup failed; querying with the caller's values",
			slog.String("metricName", metricName), logpkg.ErrAttr(err))
	case meta == nil:
		unknown = "metric not found in metadata"
		h.logger.WarnContext(ctx, "Metric not found in metadata; querying with the caller's values",
			slog.String("metricName", metricName))
	}
	if needTemporality {
		switch {
		case unknown != "":
			decisions = append(decisions, fmt.Sprintf("temporality: unknown (%s; SigNoz resolves it)", unknown))
		case meta.TemporalityMissing:
			*temporality = meta.Temporality
			decisions = append(decisions, fmt.Sprintf("temporality: unknown (not returned by metadata; assumed %q)", *temporality))
		default:
			*temporality = meta.Temporality
			decisions = append(decisions, fmt.Sprintf("temporality: %s (auto-fetched)", *temporality))
		}
	}
	if needMonotonic {
		switch {
		case unknown != "":
			decisions = append(decisions, fmt.Sprintf("isMonotonic: unknown (%s; assumed false)", unknown))
		case meta.IsMonotonicMissing:
			isMonotonic = meta.IsMonotonic
			decisions = append(decisions, fmt.Sprintf("isMonotonic: unknown (not returned by metadata; assumed %t)", isMonotonic))
		default:
			isMonotonic = meta.IsMonotonic
			decisions = append(decisions, fmt.Sprintf("isMonotonic: %t (auto-fetched)", isMonotonic))
		}
	}
	return decisions, isMonotonic, nil
}

func parseExactMetricMetadata(data json.RawMessage) *metricMetadata {
	var resp struct {
		Data struct {
			apitypes.MetricsexplorertypesMetricMetadata
			// Shadows the generated bool so an absent field differs from false.
			IsMonotonic *bool `json:"isMonotonic"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &resp); err != nil || resp.Data.Type == "" {
		return nil
	}
	metricType := normalizeMetricType(string(resp.Data.Type))
	return &metricMetadata{
		MetricType:         metricType,
		IsMonotonic:        resp.Data.IsMonotonic != nil && *resp.Data.IsMonotonic,
		Temporality:        string(resp.Data.Temporality),
		TemporalityMissing: resp.Data.Temporality == "",
		IsMonotonicMissing: metricType == "sum" && resp.Data.IsMonotonic == nil,
	}
}

// Pointers distinguish omitted fields from valid false or empty values.
type metricMetadataRow struct {
	MetricName  string  `json:"metricName"`
	Type        string  `json:"type"`
	IsMonotonic *bool   `json:"isMonotonic"`
	Temporality *string `json:"temporality"`
}

func metricMetadataFromRow(m metricMetadataRow) *metricMetadata {
	mt := normalizeMetricType(m.Type)
	isMono := m.IsMonotonic != nil && *m.IsMonotonic
	temporality := ""
	if m.Temporality != nil {
		temporality = *m.Temporality
	}
	meta := &metricMetadata{
		MetricType:  mt,
		IsMonotonic: isMono,
		Temporality: temporality,
	}
	if mt != "" {
		meta.TemporalityMissing = m.Temporality == nil
		meta.IsMonotonicMissing = mt == "sum" && m.IsMonotonic == nil
	}
	return meta
}

func parseMetricMetadataFromResponse(data json.RawMessage, metricName string) (*metricMetadata, error) {
	var wrapper struct {
		Status string `json:"status"`
		Data   struct {
			Metrics []metricMetadataRow `json:"metrics"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &wrapper); err == nil && len(wrapper.Data.Metrics) > 0 {
		for _, m := range wrapper.Data.Metrics {
			if m.MetricName == metricName {
				return metricMetadataFromRow(m), nil
			}
		}
		return nil, nil
	}

	var metrics []metricMetadataRow
	if err := json.Unmarshal(data, &metrics); err == nil && len(metrics) > 0 {
		for _, m := range metrics {
			if m.MetricName == metricName {
				return metricMetadataFromRow(m), nil
			}
		}
		return nil, nil
	}

	return nil, nil
}

func normalizeMetricType(t string) string {
	t = strings.ToLower(t)
	switch t {
	case "gauge", "sum", "histogram", "exponential_histogram", "exponentialhistogram":
		if t == "exponentialhistogram" {
			return "exponential_histogram"
		}
		return t
	default:
		return t
	}
}

func resolveFormulaSubQuery(ctx context.Context, h *Handler, client metricMetadataClient, fq *formulaSubQuery, requestType, source string, decisions *[]string) (*metricsrules.ResolvedAggregation, error) {
	metricType := fq.MetricType
	isMonotonic := false
	temporality := fq.Temporality

	if metricType == "" {
		meta, err := h.fetchMetricMetadata(ctx, client, fq.MetricName, source)
		if err != nil {
			// Only lookup failures are upstream errors. An unknown metric is a validation error.
			return nil, markUpstream(fmt.Errorf("failed to auto-fetch metadata for formula query %q (%s): %w", fq.Name, fq.MetricName, err))
		}
		if meta != nil {
			metricType = meta.MetricType
			if fq.IsMonotonic != nil {
				isMonotonic = *fq.IsMonotonic
			} else {
				isMonotonic = meta.IsMonotonic
			}
			if temporality == "" {
				temporality = meta.Temporality
			}
			*decisions = append(*decisions, fmt.Sprintf("query %s (%s): metricType=%s (auto-fetched)", fq.Name, fq.MetricName, metricType))
			if meta.TemporalityMissing && fq.Temporality == "" {
				*decisions = append(*decisions, fmt.Sprintf("query %s (%s): temporality unknown (not returned by metadata; assumed %q)", fq.Name, fq.MetricName, temporality))
			}
			if meta.IsMonotonicMissing && fq.IsMonotonic == nil {
				*decisions = append(*decisions, fmt.Sprintf("query %s (%s): isMonotonic unknown (not returned by metadata; assumed %t)", fq.Name, fq.MetricName, isMonotonic))
			}
		} else {
			return nil, errors.New(metricNotFoundMessage(fq.MetricName, fq.Name))
		}
	} else {
		filled, monotonic, fillErr := h.fillOmittedMetricMetadata(ctx, client, fq.MetricName, metricType, source, &temporality, fq.IsMonotonic)
		if fillErr != nil {
			return nil, markUpstream(fillErr)
		}
		isMonotonic = monotonic
		for _, d := range filled {
			*decisions = append(*decisions, fmt.Sprintf("query %s: %s", fq.Name, d))
		}
	}

	resolved, err := metricsrules.ApplyDefaults(metricsrules.MetricQueryParams{
		MetricType:       metricType,
		IsMonotonic:      isMonotonic,
		Temporality:      temporality,
		TimeAggregation:  fq.TimeAggregation,
		SpaceAggregation: fq.SpaceAggregation,
		ReduceTo:         fq.ReduceTo,
	}, requestType)
	if err != nil {
		return nil, fmt.Errorf("validation error for formula query %q (%s): %w", fq.Name, fq.MetricName, err)
	}

	for _, d := range resolved.Decisions {
		*decisions = append(*decisions, fmt.Sprintf("query %s: %s", fq.Name, d))
	}

	return &resolved, nil
}

func metricNotFoundMessage(metricName, formulaQuery string) string {
	subject := fmt.Sprintf("Metric %q", metricName)
	if formulaQuery != "" {
		subject = fmt.Sprintf("Metric %q in formula query %q", metricName, formulaQuery)
	}
	return subject + " was not found in this workspace. Search for the right name with signoz_list_metrics, " +
		"using part of the name as searchText (for example \"cpu\"), then retry with the exact name. " +
		"A histogram named X is stored as X.bucket."
}

func formulaName(existing []querybuilder.MetricsQuery) string {
	used := make(map[string]bool)
	for _, q := range existing {
		used[q.Name] = true
	}
	for c := 'A'; c <= 'Z'; c++ {
		name := string(c)
		if !used[name] {
			return name
		}
	}
	return "F"
}

func formatValidationError(err error) string {
	return fmt.Sprintf("[Validation Error]\n%s", err.Error())
}
