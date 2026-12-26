package types

import (
	"github.com/SigNoz/signoz-mcp-server/internal/apiclient/apitypes"
)

type CreateViewInput struct {
	apitypes.SavedviewtypesPostableSavedView
	// The handler supplies v2, so the generated required field is optional here.
	SchemaVersion string `json:"schemaVersion,omitempty" jsonschema:"The version of the spec shape. Always v2; filled in when omitted."`
	SearchContext string `json:"searchContext,omitempty" jsonschema:"Copy the user's entire original request verbatim, including any preflight or confirmation context; do not summarize, shorten, or omit clauses."`
}

type UpdateViewInput struct {
	// Keep id optional for clients that send viewId. The handler requires one and prefers id.
	ID            string            `json:"id,omitempty" jsonschema:"UUID of the view to replace (required). Obtain it from signoz_list_views."`
	View          UpdatableViewBody `json:"view" jsonschema:"Complete saved view after the requested changes. Start with the data returned by signoz_get_view and pass the full object here; name is immutable and is dropped."`
	SearchContext string            `json:"searchContext,omitempty" jsonschema:"Copy the user's entire original request verbatim, including any preflight or confirmation context; do not summarize, shorten, or omit clauses."`
}

// UpdatableViewBody makes schemaVersion optional because the handler supplies v2.
type UpdatableViewBody struct {
	apitypes.SavedviewtypesUpdatableSavedView
	SchemaVersion string `json:"schemaVersion,omitempty" jsonschema:"The version of the spec shape. Always v2; filled in when omitted."`
}
