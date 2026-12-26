package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
)

// Malformed QB warnings must never block a successful query response.
func extractBackendWarningMessages(response json.RawMessage) []string {
	var resp struct {
		Data struct {
			Warning struct {
				Warnings []struct {
					Message string `json:"message"`
				} `json:"warnings"`
			} `json:"warning"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response, &resp); err != nil {
		return nil
	}
	var messages []string
	for _, warning := range resp.Data.Warning.Warnings {
		if strings.TrimSpace(warning.Message) != "" {
			messages = append(messages, warning.Message)
		}
	}
	return messages
}

func warnBackendWarnings(ctx context.Context, logger *slog.Logger, toolName string, messages []string) {
	if len(messages) == 0 {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if logger == nil {
		logger = slog.Default()
	}
	logger.WarnContext(ctx,
		"SigNoz query builder returned non-fatal warnings",
		slog.String("tool", toolName),
		slog.Int("warningCount", len(messages)),
	)
}

// Nonempty warnings without readable messages can signal a renamed QB field.
func warnUnparsedWarningEnvelope(ctx context.Context, logger *slog.Logger, toolName string, payload []byte, extractedCount int) {
	if extractedCount > 0 {
		return
	}
	var probe struct {
		Data struct {
			Warning struct {
				Warnings []json.RawMessage `json:"warnings"`
			} `json:"warning"`
		} `json:"data"`
	}
	if err := json.Unmarshal(payload, &probe); err != nil {
		return
	}
	entries := 0
	for _, raw := range probe.Data.Warning.Warnings {
		switch string(bytes.TrimSpace(raw)) {
		case "", "null", "{}":
			continue
		}
		entries++
	}
	if entries == 0 {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if logger == nil {
		logger = slog.Default()
	}
	logger.WarnContext(ctx,
		"qb warning envelope unparsed",
		slog.String("tool", toolName),
	)
}
