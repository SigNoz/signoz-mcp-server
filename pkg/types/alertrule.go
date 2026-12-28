package types

import (
	"github.com/SigNoz/signoz-mcp-server/internal/apiclient/apitypes"
)

type CreateAlertInput struct {
	apitypes.RuletypesPostableRule
	SearchContext string `json:"searchContext,omitempty"`
}

type UpdateAlertInput struct {
	// Keep id optional in discovery so legacy ruleId calls reach the handler.
	ID           string `json:"id,omitempty" jsonschema:"UUIDv7 of the alert rule to update (required). Obtain it from signoz_list_alert_rules or signoz_get_alert."`
	LegacyRuleID string `json:"ruleId,omitempty" jsonschema:"Deprecated alias for 'id'."`
	apitypes.RuletypesPostableRule
	SearchContext string `json:"searchContext,omitempty"`
}
