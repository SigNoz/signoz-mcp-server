package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
)

const resultNotesKey = "notes"

const resultNotesDescription = "Advisory notes about this result, such as a clamped limit or an argument the tool ignored. Omitted when there are none."

// Keep the first block parseable as JSON for clients that read only the payload.
func resultWithNotes(payload []byte, notes ...string) *mcp.CallToolResult {
	res := mcp.NewToolResultText(string(payload))
	appendNotes(context.Background(), nil, res, notes...)
	return res
}

func structuredResultWithNotes(ctx context.Context, logger *slog.Logger, payload []byte, notes ...string) *mcp.CallToolResult {
	res := structuredResult(payload)
	appendNotes(ctx, logger, res, notes...)
	return res
}

// Some clients, including Claude Code, show the model only StructuredContent.
// Mirror notes there and keep the first text block in sync.
func appendNotes(ctx context.Context, logger *slog.Logger, res *mcp.CallToolResult, notes ...string) {
	kept := make([]string, 0, len(notes))
	for _, note := range notes {
		if strings.TrimSpace(note) == "" {
			continue
		}
		kept = append(kept, note)
		res.Content = append(res.Content, mcp.NewTextContent(note))
	}
	if len(kept) == 0 || res.IsError || res.StructuredContent == nil {
		return
	}
	if err := addStructuredNotes(res, kept); err != nil {
		if logger == nil {
			logger = slog.Default()
		}
		logger.WarnContext(ctx, "Structured result keeps its notes only as text blocks", logpkg.ErrAttr(err))
	}
}

// Use json.Number to preserve large integers in both representations.
func addStructuredNotes(res *mcp.CallToolResult, notes []string) error {
	block0, ok := mcp.AsTextContent(res.Content[0])
	if !ok {
		return errors.New("block 0 of a structured result is not text")
	}
	// Only a []string notes value was added here; a payload's own "notes" field
	// decodes as []any or another type and is never overwritten.
	prior, _ := res.StructuredContent.(map[string]any)
	priorNotes, ours := prior[resultNotesKey].([]string)

	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		return fmt.Errorf("encode structured content: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var object map[string]any
	if err := dec.Decode(&object); err != nil || object == nil {
		return errors.New("structured content is not a JSON object")
	}
	if _, taken := object[resultNotesKey]; taken && !ours {
		return fmt.Errorf("structured content already has its own %q field", resultNotesKey)
	}
	object[resultNotesKey] = append(append([]string(nil), priorNotes...), notes...)

	var text bytes.Buffer
	enc := json.NewEncoder(&text)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(object); err != nil {
		return fmt.Errorf("encode structured content with notes: %w", err)
	}
	replaced := *block0
	replaced.Text = strings.TrimSuffix(text.String(), "\n")
	res.Content[0] = &replaced
	res.StructuredContent = object
	return nil
}

func rawSearchResult(ctx context.Context, logger *slog.Logger, toolName string, payload []byte, limit, offset int, limitClamped bool, emptyNote string, extraNotes ...string) *mcp.CallToolResult {
	notes := append([]string(nil), extraNotes...)
	if limitClamped {
		notes = append(notes, fmt.Sprintf(
			"note: result limited to %d rows to bound server memory; paginate with \"offset\" (or narrow the time range/filters) for more.",
			MaxRawResultLimit))
	}
	returnedRows, rowsKnown := countQueryRangeRows(payload)
	warnRowCountUnknown(ctx, logger, toolName, payload, rowsKnown)
	notes = append(notes, completenessNote(returnedRows, limit, offset, rowsKnown))
	if rowsKnown && returnedRows == 0 && offset == 0 {
		notes = append(notes, emptyNote)
	}
	warnings := extractBackendWarningMessages(payload)
	warnBackendWarnings(ctx, logger, toolName, warnings)
	warnUnparsedWarningEnvelope(ctx, logger, toolName, payload, len(warnings))
	return resultWithNotes(payload, notes...)
}
