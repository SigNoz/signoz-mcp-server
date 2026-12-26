// Package mcpapps links tools to sandboxed HTML views via _meta.ui.resourceUri.
// The host sends arguments and results over postMessage. Views need no network access.
package mcpapps

import (
	"context"
	_ "embed"
	"slices"
)

const (
	// Clients advertise MCP Apps support under capabilities.extensions.
	ExtensionID = "io.modelcontextprotocol/ui"

	// Hosts reject ui:// resources served with any other MIME type.
	ResourceMIMEType = "text/html;profile=mcp-app"

	// Hosts may cache views by URI. Bump the version on the first change to
	// a released view to avoid pairing new results with cached HTML.
	ChartResourceURI  = "ui://signoz/chart-v1.html"
	TraceResourceURI  = "ui://signoz/trace-v1.html"
	ThreadResourceURI = "ui://signoz/thread-v1.html"

	// The reference SDK's registerAppTool publishes both the flat and nested URI keys.
	legacyResourceURIKey = "ui/resourceUri"
)

// `make apps` inlines scripts and styles so the views need no external origins.
//
//go:embed assets/chart.html
var ChartHTML string

//go:embed assets/trace.html
var TraceHTML string

//go:embed assets/thread.html
var ThreadHTML string

// Hosts mount the view on every call. Keep this metadata off ordinary query tools.
func ToolMeta(resourceURI string) map[string]any {
	return map[string]any{
		"ui":                 map[string]any{"resourceUri": resourceURI},
		legacyResourceURIKey: resourceURI,
	}
}

// Empty origin lists request the host's most restrictive content security policy.
func ResourceMeta() map[string]any {
	return map[string]any{
		// Claude requires a connector-specific hash in ui.domain and rejects it on stdio.
		// The ChatGPT alias leaves each other host in control of its sandbox.
		"openai/widgetDomain": "https://signoz.io",
		"ui": map[string]any{
			"csp": map[string]any{
				"connectDomains":  []string{},
				"resourceDomains": []string{},
			},
			"prefersBorder": true,
		},
	}
}

type Support int

const (
	// Stateless HTTP requests cannot reuse capabilities sent only during initialization.
	SupportUnknown Support = iota
	SupportAbsent
	SupportPresent
)

// SupportFrom treats a declared extension as supported unless its MIME list
// excludes the view. A false negative tells users a visible chart is missing.
func SupportFrom(extensions map[string]any, known bool) Support {
	if !known {
		return SupportUnknown
	}
	settings, declared := extensions[ExtensionID]
	if !declared {
		return SupportAbsent
	}
	object, _ := settings.(map[string]any)
	switch mimeTypes := object["mimeTypes"].(type) {
	case []any:
		if !slices.Contains(mimeTypes, any(ResourceMIMEType)) {
			return SupportAbsent
		}
	case []string:
		if !slices.Contains(mimeTypes, ResourceMIMEType) {
			return SupportAbsent
		}
	}
	return SupportPresent
}

// Discovery keeps tools when capabilities are unavailable or a declared extension
// lacks a valid mimeTypes list. Only an explicit MIME match confirms support.
type Discovery int

const (
	DiscoveryUnknown Discovery = iota
	DiscoveryConfirmed
	DiscoveryUnsupported
)

// Keep these labels stable for telemetry.
func (d Discovery) String() string {
	switch d {
	case DiscoveryConfirmed:
		return "confirmed"
	case DiscoveryUnsupported:
		return "unsupported"
	default:
		return "unknown"
	}
}

func DiscoveryFrom(extensions map[string]any, known bool) Discovery {
	if !known {
		return DiscoveryUnknown
	}
	settings, declared := extensions[ExtensionID]
	if !declared {
		return DiscoveryUnsupported
	}
	object, _ := settings.(map[string]any)
	listed, isList := object["mimeTypes"].([]any)
	if !isList {
		return DiscoveryUnknown
	}
	confirmed := false
	for _, entry := range listed {
		mimeType, isString := entry.(string)
		if !isString {
			return DiscoveryUnknown
		}
		confirmed = confirmed || mimeType == ResourceMIMEType
	}
	if confirmed {
		return DiscoveryConfirmed
	}
	return DiscoveryUnsupported
}

type supportKey struct{}

func WithSupport(ctx context.Context, support Support) context.Context {
	return context.WithValue(ctx, supportKey{}, support)
}

func SupportOf(ctx context.Context) Support {
	support, _ := ctx.Value(supportKey{}).(Support)
	return support
}
