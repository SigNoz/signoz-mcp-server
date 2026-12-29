package client

import (
	"context"
	"sync"

	otelpkg "github.com/SigNoz/signoz-mcp-server/pkg/otel"
	"github.com/SigNoz/signoz-mcp-server/pkg/util"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

type toolObservationKey struct{}

// Parallel upstream requests share one tool outcome. A cached client can
// serve many concurrent tools, so this state belongs to the call context.
type toolObservation struct {
	request                  context.Context
	meters                   *otelpkg.Meters
	mu                       sync.Mutex
	language, signal, bucket string
	retries, afterDisconnect int
}

func ObserveTool(ctx, request context.Context, meters *otelpkg.Meters) context.Context {
	metricsEnabled := meters != nil && (meters.QueryCalls.Enabled(ctx) || meters.UpstreamAttempts.Enabled(ctx))
	if !metricsEnabled && !trace.SpanFromContext(ctx).IsRecording() {
		return ctx
	}
	return context.WithValue(ctx, toolObservationKey{}, &toolObservation{request: request, meters: meters})
}

func observedTool(ctx context.Context) *toolObservation {
	o, _ := ctx.Value(toolObservationKey{}).(*toolObservation)
	return o
}

func (o *toolObservation) query(body []byte) {
	language, signal, bucket := queryShape(body)
	o.mu.Lock()
	defer o.mu.Unlock()
	o.language = mergeQueryLabel(o.language, language)
	o.signal = mergeQueryLabel(o.signal, signal)
	o.bucket = mergeQueryLabel(o.bucket, bucket)
}

func (o *toolObservation) attempt(ctx context.Context, reason string) {
	disconnected := o.request != nil && o.request.Err() != nil
	attrs := []attribute.KeyValue{attribute.String("mcp.retry.reason", reason)}
	if o.request != nil {
		attrs = append(attrs, attribute.Bool("mcp.http.disconnected", disconnected))
	}
	if reason != "initial" || disconnected {
		o.mu.Lock()
		if reason != "initial" {
			o.retries++
		}
		if disconnected {
			o.afterDisconnect++
		}
		o.mu.Unlock()
		trace.SpanFromContext(ctx).AddEvent("mcp.upstream.attempt", trace.WithAttributes(attrs...))
	}
	if o.meters != nil {
		tool, _ := util.GetToolName(ctx)
		attrs = append(attrs, otelpkg.GenAIToolNameKey.String(tool))
		o.meters.UpstreamAttempts.Add(ctx, 1, metric.WithAttributes(otelpkg.AppendClientSource(ctx, attrs)...))
	}
}

func RecordToolOutcome(ctx context.Context, outcome string) {
	o := observedTool(ctx)
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	span := trace.SpanFromContext(ctx)
	attrs := []attribute.KeyValue{attribute.String("mcp.tool.outcome", outcome)}
	if o.request != nil {
		attrs = append(attrs, attribute.Bool("mcp.http.disconnected", o.request.Err() != nil))
		span.SetAttributes(attribute.Int("mcp.upstream.attempts_after_disconnect", o.afterDisconnect))
	}
	span.SetAttributes(attribute.Int("mcp.upstream.retry_count", o.retries))
	if o.language != "" {
		attrs = append(attrs,
			attribute.String("mcp.query.language", o.language),
			attribute.String("mcp.query.signal", o.signal),
			attribute.String("mcp.query.range", o.bucket))
		if o.meters != nil {
			o.meters.QueryCalls.Add(ctx, 1, metric.WithAttributes(otelpkg.AppendClientSource(ctx, attrs)...))
		}
	}
	span.SetAttributes(attrs...)
}
