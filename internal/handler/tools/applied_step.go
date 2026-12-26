package tools

import (
	"context"
	"fmt"
	"log/slog"
)

// For logs and traces, SigNoz sets a minimum step of window / 1500 with a 5-second floor.
const (
	minLogTraceStepSeconds = 5
	logTraceMaxPoints      = 1500
)

func aggregateStepNote(ctx context.Context, logger *slog.Logger, tool string, reqData *AggregateRequest, payload []byte) string {
	if reqData.RequestType != "time_series" || reqData.StepInterval == nil {
		return ""
	}
	if logger == nil {
		logger = slog.Default()
	}
	requested := *reqData.StepInterval
	applied := responseStepIntervals(ctx, logger, tool, payload)["A"]
	switch {
	case applied == 0:
		// SigNoz normally reports a step for every query.
		logger.WarnContext(ctx, "qb response has no step interval for query A", slog.String("tool", tool))
		return ""
	case applied < requested:
		logger.WarnContext(ctx, "qb ran a query below the requested step",
			slog.String("tool", tool),
			slog.Int64("requestedSeconds", requested),
			slog.Int64("appliedSeconds", applied))
		return ""
	case applied == requested:
		return ""
	}
	note := fmt.Sprintf("note: SigNoz raised stepInterval from %d s to %d s, the minimum it allows for this window.", requested, applied)
	target := requested
	if requested < minLogTraceStepSeconds {
		note += fmt.Sprintf(" Buckets are never smaller than %d s.", minLogTraceStepSeconds)
		target = minLogTraceStepSeconds
	}
	if applied > target {
		// Round down so the suggested window still fits the bucket limit.
		hours := target * logTraceMaxPoints / 3600
		note += fmt.Sprintf(" For %d s buckets, query a window of %d hours or less.", target, hours)
	}
	return note
}
