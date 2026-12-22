package tools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/SigNoz/signoz-mcp-server/internal/apiclient/apitypes"
	"github.com/SigNoz/signoz-mcp-server/internal/client"
	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
)

func downtimeInput(ctx context.Context, args map[string]any, update bool) (client.DowntimeInput, *mcp.CallToolResult) {
	var input client.DowntimeInput
	fields := make(map[string]any)
	for key, value := range args {
		switch key {
		case "searchContext":
			continue
		case "id", "kind", "status", "createdAt", "createdBy", "updatedAt", "updatedBy":
			if !update {
				return input, validationError(key, "remove this field to create a new window, or use signoz_update_downtime_schedule")
			}
			markArgumentsHandled(ctx, key)
		case "name", "description", "scope", "alertIds", "schedule":
			if value == nil {
				return input, validationError(key, "cannot be null. Supply a value or omit the field")
			}
			fields[key] = value
		default:
			return input, validationError(key, "use only name, description, scope, alertIds and schedule to define a window")
		}
	}
	if update && len(fields) == 0 {
		return input, validationError("id", "send a schedule UUID and at least one field to change, such as name or schedule")
	}
	if err := decodeNotificationArgs(fields, &input); err != nil {
		if _, ok := errors.AsType[*time.ParseError](err); ok || strings.Contains(err.Error(), "Time.UnmarshalJSON") {
			return input, validationError("schedule", "use RFC 3339 timestamps with offsets for startTime and endTime, such as 2030-01-07T02:00:00Z")
		}
		if mismatch, ok := errors.AsType[*json.UnmarshalTypeError](err); ok {
			switch mismatch.Field {
			case "alertIds":
				return input, validationError("alertIds", "provide an array of rule UUIDs from signoz_list_alert_rules")
			case "schedule", "schedule.recurrence":
				return input, validationError(mismatch.Field, "use a JSON object with the fields shown in the schedule example")
			case "schedule.recurrence.repeatOn":
				return input, validationError(mismatch.Field, "provide an array of lowercase weekdays such as [\"monday\"]")
			default:
				return input, validationErrorf(mismatch.Field, "provide a string instead of %s", mismatch.Value)
			}
		}
		return input, validationError("schedule", "use schedule.timezone, schedule.startTime and schedule.endTime. Only repeatType, repeatOn and duration belong inside schedule.recurrence")
	}
	if (!update || fields["name"] != nil) && strings.TrimSpace(input.Name) == "" {
		return input, validationError("name", "provide a maintenance window name")
	}
	if !update && input.AlertIds == nil {
		return input, validationError("alertIds", "provide rule UUIDs from signoz_list_alert_rules. Use [] only for all rules")
	}
	if input.AlertIds != nil {
		for _, id := range *input.AlertIds {
			if !client.ValidManagementID(id) {
				return input, validationError("alertIds", "use rule UUIDs from signoz_list_alert_rules")
			}
		}
	}
	if !update || fields["schedule"] != nil {
		return input, validateDowntimeWindow(input.Schedule)
	}
	return input, nil
}

// An unbounded fixed schedule mutes forever. A weekly schedule with no
// weekdays runs every day. Require the same choices as the downtime form.
func validateDowntimeWindow(schedule apitypes.AlertmanagertypesSchedule) *mcp.CallToolResult {
	if strings.TrimSpace(schedule.Timezone) == "" {
		return validationError("schedule.timezone", "provide an IANA timezone such as UTC or America/New_York")
	}
	if schedule.StartTime.IsZero() {
		return validationError("schedule.startTime", "provide an RFC 3339 timestamp such as 2030-01-07T02:00:00Z")
	}
	if schedule.EndTime != nil && !schedule.EndTime.After(schedule.StartTime) {
		return validationError("schedule.endTime", "use a timestamp later than startTime")
	}
	recurrence := schedule.Recurrence
	if recurrence == nil {
		if schedule.EndTime == nil {
			return validationError("schedule.endTime", "provide an end time for one-time downtime or set schedule.recurrence")
		}
		return nil
	}
	if !recurrence.RepeatType.Valid() {
		return validationError("schedule.recurrence.repeatType", "use daily, weekly or monthly")
	}
	if d, err := time.ParseDuration(recurrence.Duration); err != nil || d <= 0 {
		return validationError("schedule.recurrence.duration", "use a positive duration such as 30m or 2h")
	}
	if recurrence.RepeatType == apitypes.AlertmanagertypesRepeatTypeWeekly {
		if recurrence.RepeatOn == nil || len(*recurrence.RepeatOn) == 0 {
			return validationError("schedule.recurrence.repeatOn", "choose at least one weekday for weekly downtime")
		}
		for _, day := range *recurrence.RepeatOn {
			if !day.Valid() {
				return validationError("schedule.recurrence.repeatOn", "use lowercase weekday names such as monday")
			}
		}
	} else if recurrence.RepeatOn != nil && len(*recurrence.RepeatOn) > 0 {
		return validationError("schedule.recurrence.repeatOn", "use weekdays only for weekly downtime")
	}
	return nil
}
