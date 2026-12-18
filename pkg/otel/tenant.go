package otel

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

const SigNozTenantNameKey = attribute.Key("signoz.tenant.name")

type tenantNameKey struct{}

// WithTenantName tags the span already open at authentication and keeps the
// name local to this process. Baggage would send it to other services.
func WithTenantName(ctx context.Context, name string) context.Context {
	if name == "" {
		return ctx
	}
	trace.SpanFromContext(ctx).SetAttributes(SigNozTenantNameKey.String(name))
	return context.WithValue(ctx, tenantNameKey{}, name)
}

func TenantName(ctx context.Context) string {
	name, _ := ctx.Value(tenantNameKey{}).(string)
	return name
}

// tenantSpanProcessor includes spans started by libraries such as otelhttp,
// which do not inherit attributes from the parent span.
type tenantSpanProcessor struct{}

func (tenantSpanProcessor) OnStart(ctx context.Context, span sdktrace.ReadWriteSpan) {
	if name := TenantName(ctx); name != "" {
		span.SetAttributes(SigNozTenantNameKey.String(name))
	}
}

func (tenantSpanProcessor) OnEnd(sdktrace.ReadOnlySpan)      {}
func (tenantSpanProcessor) Shutdown(context.Context) error   { return nil }
func (tenantSpanProcessor) ForceFlush(context.Context) error { return nil }
