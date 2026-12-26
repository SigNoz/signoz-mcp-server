package util

import (
	"encoding/json"
	"net/url"
	"strings"
)

// ResourceWebURL accepts a normalized browser base, including a path prefix.
// Omit the link if the resource has no supported route or its ID is empty.
func ResourceWebURL(base, resourceType, id string) (string, bool) {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" || strings.TrimSpace(id) == "" {
		return "", false
	}

	switch resourceType {
	case "dashboard":
		return base + "/dashboard/" + url.PathEscape(id), true
	case "system_dashboard":
		// Built-in dashboards have individual product pages, not a common dashboard route.
		if id == "ai-o11y-overview" {
			return base + "/ai-observability/overview", true
		}
		return "", false
	case "alert":
		q := url.Values{}
		q.Set("ruleId", id)
		return base + "/alerts/overview?" + q.Encode(), true
	case "service":
		return base + "/services/" + url.PathEscape(id), true
	case "trace":
		return base + "/trace/" + url.PathEscape(id), true
	case "thread":
		return base + "/trace/" + url.PathEscape(id) + "?tab=thread", true
	default:
		return "", false
	}
}

// InjectWebURL adds webUrl to the resource inside a data envelope or at the top level.
// If enrichment fails, callers receive the original response.
func InjectWebURL(data []byte, base, resourceType, id string) []byte {
	webURL, ok := ResourceWebURL(base, resourceType, id)
	if !ok {
		return data
	}

	obj, ok := decodeShallowObject(data)
	if !ok {
		return data
	}

	urlJSON, err := json.Marshal(webURL)
	if err != nil {
		return data
	}

	if inner, ok := decodeShallowObject(obj["data"]); ok {
		inner["webUrl"] = urlJSON
		innerJSON, err := json.Marshal(inner)
		if err != nil {
			return data
		}
		obj["data"] = innerJSON
	} else {
		obj["webUrl"] = urlJSON
	}

	out, err := json.Marshal(obj)
	if err != nil {
		return data
	}
	return out
}

// InjectListWebURL links entries in the named array at the top level or under data.
// Entries without a usable string ID pass through unchanged.
func InjectListWebURL(data []byte, base, resourceType, arrayKey, idKey string) []byte {
	if strings.TrimSpace(base) == "" {
		return data
	}
	obj, ok := decodeShallowObject(data)
	if !ok {
		return data
	}

	container := obj
	wrapped := false
	if inner, ok := decodeShallowObject(obj["data"]); ok {
		if _, hasArr := inner[arrayKey]; hasArr {
			container = inner
			wrapped = true
		}
	}

	var entries []json.RawMessage
	if err := json.Unmarshal(container[arrayKey], &entries); err != nil || entries == nil {
		return data
	}

	changed := false
	for i, raw := range entries {
		entry, ok := decodeShallowObject(raw)
		if !ok {
			continue
		}
		var id string
		if err := json.Unmarshal(entry[idKey], &id); err != nil || strings.TrimSpace(id) == "" {
			continue
		}
		webURL, ok := ResourceWebURL(base, resourceType, id)
		if !ok {
			continue
		}
		urlJSON, err := json.Marshal(webURL)
		if err != nil {
			continue
		}
		entry["webUrl"] = urlJSON
		entryJSON, err := json.Marshal(entry)
		if err != nil {
			continue
		}
		entries[i] = entryJSON
		changed = true
	}
	if !changed {
		return data
	}

	arrJSON, err := json.Marshal(entries)
	if err != nil {
		return data
	}
	container[arrayKey] = arrJSON
	if wrapped {
		innerJSON, err := json.Marshal(container)
		if err != nil {
			return data
		}
		obj["data"] = innerJSON
	}
	out, err := json.Marshal(obj)
	if err != nil {
		return data
	}
	return out
}

// InjectRowsResult lets callers distinguish an empty result from an unexpected
// v5 envelope, missing rows field or changed ID alias. Counts are meaningful
// only when a base URL and at least one ID key were supplied.
type InjectRowsResult struct {
	ResultsReached    bool
	ResultCount       int
	RowsArraysReached int
	RowsSeen          int
	RowsEnriched      int
}

// InjectRowsWebURL links v5 raw results at data.data.results[].rows[].data.
// It tries idKeys in order to support legacy aliases and skips rows without a usable ID.
func InjectRowsWebURL(data []byte, base, resourceType string, idKeys ...string) ([]byte, InjectRowsResult) {
	var res InjectRowsResult
	if strings.TrimSpace(base) == "" || len(idKeys) == 0 {
		return data, res
	}

	envelope, ok := decodeShallowObject(data)
	if !ok {
		return data, res
	}
	qrr, ok := decodeShallowObject(envelope["data"])
	if !ok {
		return data, res
	}
	queryData, ok := decodeShallowObject(qrr["data"])
	if !ok {
		return data, res
	}

	var results []json.RawMessage
	if err := json.Unmarshal(queryData["results"], &results); err != nil || results == nil {
		return data, res
	}
	res.ResultsReached = true
	res.ResultCount = len(results)

	changed := false
	for ri, rawResult := range results {
		result, ok := decodeShallowObject(rawResult)
		if !ok {
			continue
		}
		rawRows, present := result["rows"]
		if !present {
			continue
		}
		var rows []json.RawMessage
		if err := json.Unmarshal(rawRows, &rows); err != nil {
			continue
		}
		// SigNoz v5 sends rows even for empty results. Both null and [] are valid.
		res.RowsArraysReached++

		rowsChanged := false
		for i, rawRow := range rows {
			res.RowsSeen++
			injected, ok := injectRowWebURL(rawRow, base, resourceType, idKeys)
			if !ok {
				continue
			}
			rows[i] = injected
			res.RowsEnriched++
			rowsChanged = true
		}
		if !rowsChanged {
			continue
		}

		rowsJSON, err := json.Marshal(rows)
		if err != nil {
			return data, res
		}
		result["rows"] = rowsJSON
		resultJSON, err := json.Marshal(result)
		if err != nil {
			return data, res
		}
		results[ri] = resultJSON
		changed = true
	}

	if !changed {
		return data, res
	}

	resultsJSON, err := json.Marshal(results)
	if err != nil {
		return data, res
	}
	queryData["results"] = resultsJSON
	if !remarshalUp(envelope, qrr, queryData) {
		return data, res
	}

	out, err := json.Marshal(envelope)
	if err != nil {
		return data, res
	}
	return out, res
}

func injectRowWebURL(rawRow json.RawMessage, base, resourceType string, idKeys []string) (json.RawMessage, bool) {
	row, ok := decodeShallowObject(rawRow)
	if !ok {
		return nil, false
	}
	rowData, ok := decodeShallowObject(row["data"])
	if !ok {
		return nil, false
	}

	id, ok := firstStringValue(rowData, idKeys)
	if !ok {
		return nil, false
	}
	webURL, ok := ResourceWebURL(base, resourceType, id)
	if !ok {
		return nil, false
	}
	urlJSON, err := json.Marshal(webURL)
	if err != nil {
		return nil, false
	}

	rowData["webUrl"] = urlJSON
	rowDataJSON, err := json.Marshal(rowData)
	if err != nil {
		return nil, false
	}
	row["data"] = rowDataJSON
	rowJSON, err := json.Marshal(row)
	if err != nil {
		return nil, false
	}
	return rowJSON, true
}

func firstStringValue(obj map[string]json.RawMessage, keys []string) (string, bool) {
	for _, key := range keys {
		if strings.TrimSpace(key) == "" {
			continue
		}
		var value string
		if err := json.Unmarshal(obj[key], &value); err != nil {
			continue
		}
		if strings.TrimSpace(value) != "" {
			return value, true
		}
	}
	return "", false
}

func remarshalUp(envelope, qrr, queryData map[string]json.RawMessage) bool {
	queryDataJSON, err := json.Marshal(queryData)
	if err != nil {
		return false
	}
	qrr["data"] = queryDataJSON
	qrrJSON, err := json.Marshal(qrr)
	if err != nil {
		return false
	}
	envelope["data"] = qrrJSON
	return true
}

// RawMessage preserves large integers and nested key order during enrichment.
// JSON null unmarshals without error but leaves a nil map that cannot accept writes.
func decodeShallowObject(raw json.RawMessage) (map[string]json.RawMessage, bool) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return nil, false
	}
	return m, true
}
