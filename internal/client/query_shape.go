package client

import (
	"encoding/json"
	"time"

	"github.com/SigNoz/signoz-mcp-server/internal/apiclient/apitypes"
)

func queryShape(body []byte) (language, signal, bucket string) {
	var request struct {
		Start          *int64 `json:"start"`
		End            *int64 `json:"end"`
		CompositeQuery struct {
			Queries []struct {
				Type apitypes.Querybuildertypesv5QueryType `json:"type"`
				Spec struct {
					Signal apitypes.TelemetrytypesSignal `json:"signal"`
				} `json:"spec"`
			} `json:"queries"`
		} `json:"compositeQuery"`
	}
	if json.Unmarshal(body, &request) != nil {
		return "unknown", "unknown", "unknown"
	}
	for _, q := range request.CompositeQuery.Queries {
		kind, source := string(q.Type), "unknown"
		switch q.Type {
		case apitypes.Querybuildertypesv5QueryTypeBuilderFormula, apitypes.Querybuildertypesv5QueryTypeBuilderTraceOperator:
			// Classify by the inputs, even when their own results are hidden.
			continue
		case apitypes.Querybuildertypesv5QueryTypeBuilderQuery:
			if q.Spec.Signal != "" && q.Spec.Signal.Valid() {
				source = string(q.Spec.Signal)
			}
		case apitypes.Querybuildertypesv5QueryTypeBuilderAiQuery:
			source = "traces"
		case apitypes.Querybuildertypesv5QueryTypePromql:
			source = "metrics"
		case apitypes.Querybuildertypesv5QueryTypeClickhouseSql:
			// SQL can read multiple signals and has no signal discriminator.
		default:
			kind = "unknown"
		}
		language = mergeQueryLabel(language, kind)
		signal = mergeQueryLabel(signal, source)
	}
	if language == "" {
		language, signal = "unknown", "unknown"
	}
	return language, signal, queryRangeBucket(request.Start, request.End)
}

func mergeQueryLabel(current, next string) string {
	if current != "" && current != next {
		return "mixed"
	}
	return next
}

func queryRangeBucket(start, end *int64) string {
	if start == nil || end == nil || *start < 0 || *end < *start {
		return "unknown"
	}
	ms := *end - *start
	const hour = int64(time.Hour / time.Millisecond)
	switch {
	case ms < hour:
		return "lt_1h"
	case ms < 24*hour:
		return "1h_to_1d"
	case ms < 7*24*hour:
		return "1d_to_7d"
	case ms < 30*24*hour:
		return "7d_to_30d"
	default:
		return "gte_30d"
	}
}
