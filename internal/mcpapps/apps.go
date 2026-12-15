// Package mcpapps holds the views this server ships for MCP Apps hosts and the
// protocol values that link a tool to one.
//
// MCP Apps (extension io.modelcontextprotocol/ui) lets a host render an HTML
// resource in a sandboxed iframe next to a tool call. The server's part is
// small: a ui:// resource holding the page, and _meta.ui.resourceUri on the
// tool whose result the page draws. The page gets the tool's arguments and
// result from the host over postMessage; it never talks to this server or to
// SigNoz itself.
package mcpapps

import (
	"context"
	_ "embed"
	"slices"
)

const (
	// ExtensionID is the key a client uses in capabilities.extensions to say
	// that it renders MCP Apps views.
	ExtensionID = "io.modelcontextprotocol/ui"

	// ResourceMIMEType is the one MIME type the MCP Apps specification defines
	// for a view. Hosts refuse to render a ui:// resource served as anything else.
	ResourceMIMEType = "text/html;profile=mcp-app"

	// ChartResourceURI names the chart view. A host may cache a view by its
	// URI, so every change to the page ships under the next version: a host
	// then never draws a new result shape with an older copy of the page, or
	// keeps a copy with a fixed bug.
	ChartResourceURI = "ui://signoz/chart-v5.html"

	// TraceResourceURI names the trace waterfall view. It is versioned the
	// same way as the chart view.
	TraceResourceURI = "ui://signoz/trace-v1.html"

	// legacyResourceURIKey is the flat tool _meta key from before the stable
	// specification. The reference SDK's registerAppTool still writes both keys
	// and tells hosts to read both, so ToolMeta does the same.
	legacyResourceURIKey = "ui/resourceUri"
)

// ChartHTML is the chart view: one self-contained HTML document with its script
// and styles inlined, built from mcp-apps/ by `make apps`. It loads nothing
// from the network, which is why ResourceMeta declares no origins.
//
//go:embed assets/chart.html
var ChartHTML string

// TraceHTML is the trace waterfall view, built the same way as ChartHTML.
//
//go:embed assets/trace.html
var TraceHTML string

// ToolMeta is the _meta of a tool whose result the view at resourceURI draws.
func ToolMeta(resourceURI string) map[string]any {
	return map[string]any{
		"ui":                 map[string]any{"resourceUri": resourceURI},
		legacyResourceURIKey: resourceURI,
	}
}

// ResourceMeta is the _meta of a view's resources/read contents. The empty
// origin lists state that the page fetches and loads nothing external, so a
// host applies its most restrictive content security policy.
func ResourceMeta() map[string]any {
	return map[string]any{
		"ui": map[string]any{
			"csp": map[string]any{
				"connectDomains":  []string{},
				"resourceDomains": []string{},
			},
			"prefersBorder": true,
		},
	}
}

// Support says whether the client that sent a request renders MCP Apps views.
type Support int

const (
	// SupportUnknown means the request carried no client capabilities. That is
	// every stateless HTTP request on a protocol version that sends them only
	// in initialize, so it is the common case, not an error.
	SupportUnknown Support = iota
	// SupportAbsent means the client sent capabilities without this extension.
	SupportAbsent
	// SupportPresent means the client declared the extension and did not rule out the view MIME type.
	SupportPresent
)

// SupportFrom reads a client's capabilities.extensions map. known is false
// when the request carried no capabilities at all.
//
// Absent is the claim that leads to a "no chart is shown" note, and a wrong
// note on a host that does draw the chart is worse than a missing one. So a
// client that names the extension counts as support unless it lists MIME
// types and the view's is not among them.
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

// Discovery is what a client declared about MCP Apps, as discovery reads it.
// It decides whether the tools that link a view are listed and whether the
// server instructions route to them. Support stays separate: it decides a
// tool result's note, where a wrong "no chart is shown" is the worse mistake.
type Discovery int

const (
	// DiscoveryUnknown: no capabilities reached the request, or the extension
	// is declared with mimeTypes missing or malformed. The client may draw
	// views, so it keeps the tools.
	DiscoveryUnknown Discovery = iota
	// DiscoveryConfirmed: the extension's mimeTypes list holds the view type.
	DiscoveryConfirmed
	// DiscoveryUnsupported: capabilities arrived without the extension, or
	// with a list of MIME types that leaves the view type out.
	DiscoveryUnsupported
)

// String names the state for telemetry. The three values are fixed.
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

// DiscoveryFrom reads a client's capabilities.extensions map. known is false
// when the request carried no capabilities at all.
//
//	extension not declared                          -> unsupported
//	settings not an object, or no mimeTypes key     -> unknown
//	mimeTypes null, a string, a number, an object   -> unknown
//	mimeTypes an array with any non-string entry    -> unknown, even beside the view type
//	mimeTypes strings holding the view type exactly -> confirmed
//	mimeTypes strings without it, or empty          -> unsupported
func DiscoveryFrom(extensions map[string]any, known bool) Discovery {
	if !known {
		return DiscoveryUnknown
	}
	settings, declared := extensions[ExtensionID]
	if !declared {
		return DiscoveryUnsupported
	}
	object, _ := settings.(map[string]any)
	var mimeTypes []string
	switch listed := object["mimeTypes"].(type) {
	case []string:
		mimeTypes = listed
	case []any:
		mimeTypes = make([]string, 0, len(listed))
		for _, entry := range listed {
			mimeType, isString := entry.(string)
			if !isString {
				return DiscoveryUnknown
			}
			mimeTypes = append(mimeTypes, mimeType)
		}
	default:
		return DiscoveryUnknown
	}
	if slices.Contains(mimeTypes, ResourceMIMEType) {
		return DiscoveryConfirmed
	}
	return DiscoveryUnsupported
}

// LinksView reports whether a tool's _meta links a view, as ToolMeta writes it.
func LinksView(meta map[string]any) bool {
	ui, _ := meta["ui"].(map[string]any)
	uri, _ := ui["resourceUri"].(string)
	return uri != ""
}

type supportKey struct{}

// WithSupport records what the calling client declared, for the handler of a
// tool that owns a view.
func WithSupport(ctx context.Context, support Support) context.Context {
	return context.WithValue(ctx, supportKey{}, support)
}

// SupportOf returns what WithSupport recorded, or SupportUnknown.
func SupportOf(ctx context.Context) Support {
	support, _ := ctx.Value(supportKey{}).(Support)
	return support
}
