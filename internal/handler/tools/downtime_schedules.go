package tools

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/SigNoz/signoz-mcp-server/internal/apiclient"
	"github.com/SigNoz/signoz-mcp-server/internal/apiclient/apitypes"
	"github.com/SigNoz/signoz-mcp-server/internal/client"
	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
	"github.com/SigNoz/signoz-mcp-server/pkg/paginate"
)

type downtimeSchedulesOutput struct {
	Data       []client.DowntimeSchedule `json:"data"`
	Pagination paginate.Metadata         `json:"pagination"`
}

func (h *Handler) RegisterDowntimeScheduleHandlers(s *mcp.Server) {
	search := mcp.WithString("searchContext", mcp.Description(searchContextParamDescription))
	id := mcp.WithString("id", mcp.Required(), mcp.Description("Downtime schedule UUID from signoz_list_downtime_schedules."))
	h.addTool(s, mcp.NewTool("signoz_list_downtime_schedules", "List planned downtime",
		mcp.WithOutputSchema[downtimeSchedulesOutput](),
		withReadOnlyToolAnnotations(), search,
		mcp.WithDescription("Find planned maintenance windows that can mute alert notifications. Returns IDs, rule selection, label scope, timing, recurrence, kind and status. Empty alertIds means all rules. An active window alone does not prove a notification was suppressed. Use signoz_list_alerts for current alert instances."),
		mcp.WithBoolean("active", boolOrStringType(), mcp.Description("True for windows active now, false for upcoming or expired windows. Omit for all statuses.")),
		mcp.WithBoolean("recurring", boolOrStringType(), mcp.Description("True for repeating windows, false for one-time windows. Omit for both.")),
		mcp.WithString("limit", intOrStringType(), mcp.Description("Schedules per page. Defaults to 50, capped at 1000.")),
		mcp.WithString("offset", intOrStringType(), mcp.Description("Start at 0. Pass pagination.nextOffset with the same filters while pagination.hasMore is true.")),
	), h.handleListDowntimeSchedules)
	h.addTool(s, mcp.NewTool("signoz_get_downtime_schedule", "Get a downtime schedule",
		mcp.WithOutputSchema[client.DowntimeSchedule](),
		withReadOnlyToolAnnotations(), search, id,
		mcp.WithDescription("Read one planned maintenance window by ID before editing it. Use signoz_list_downtime_schedules to find IDs. Empty alertIds covers every rule subject to scope. Use signoz_get_alert for an alert rule's definition."),
	), h.handleGetDowntimeSchedule)
	h.addTool(s, mcp.NewTool("signoz_create_downtime_schedule", "Schedule planned downtime",
		mcp.WithOutputSchema[client.DowntimeSchedule](),
		withDestructiveNonIdempotentToolAnnotations(), downtimeFields(false), search,
		mcp.WithDescription(`Mute alert notifications during a new maintenance window and read back the schedule. Rules keep evaluating. Confirm the time and affected rules first. Use signoz_list_alert_rules for IDs and signoz_list_downtime_schedules to check for overlaps. To extend a window use signoz_update_downtime_schedule. Example for all rules matching a label
{"name":"Checkout deploy","alertIds":[],"scope":"service.name == \"checkout\"","schedule":{"timezone":"UTC","startTime":"2030-01-07T02:00:00Z","endTime":"2030-01-07T03:00:00Z"}}`),
	), h.handleCreateDowntimeSchedule)
	h.addTool(s, mcp.NewTool("signoz_update_downtime_schedule", "Update a downtime schedule",
		mcp.WithOutputSchema[client.DowntimeSchedule](),
		withUpdateToolAnnotations(), downtimeFields(true), search, id,
		mcp.WithDescription(`Change an existing maintenance window and read it back. Start from signoz_get_downtime_schedule. Send the ID and changed fields. Omitted top-level fields stay unchanged. A supplied schedule replaces the entire time window. To extend a repeating window, keep its recurrence. To switch to one-time downtime, set recurrence to null and include endTime. Confirm any wider mute first. Use signoz_list_alert_rules for rule IDs. Example
{"id":"019947a7-f200-7000-8000-000000000001","name":"Checkout release"}`),
	), h.handleUpdateDowntimeSchedule)
	h.addTool(s, mcp.NewTool("signoz_delete_downtime_schedule", "Delete a downtime schedule",
		mcp.WithOutputSchema[deletionResult](),
		withDeleteToolAnnotations(), search, id,
		mcp.WithDescription(`Permanently delete one confirmed maintenance window from signoz_list_downtime_schedules and verify removal. Notifications may resume. If rules are attached, first use signoz_update_downtime_schedule with both alertIds: [] and scope: "false" in the same call. This stops the mute without extending it to all rules. Verify both fields before deleting. Leave the alert rules in place.`),
	), h.handleDeleteDowntimeSchedule)
}

func downtimeFields(update bool) mcp.ToolOption {
	return func(t *mcp.Tool) {
		mcp.WithString("name", mcp.Description("Name of the maintenance window."))(t)
		mcp.WithString("description", mcp.Description("Reason for the downtime. Send an empty string to clear it."))(t)
		mcp.WithArray("alertIds", mcp.WithStringItems(), mcp.Description("Rule UUIDs from signoz_list_alert_rules. Send [] only to include every rule, subject to scope."))(t)
		mcp.WithString("scope", mcp.Description(`Further restrict the selected rules with a boolean alert-label expression such as service.name == "checkout" && severity == "critical". An empty string clears this restriction.`))(t)
		mcp.WithObject("schedule", mcp.FromSchema(mcp.SchemaFor[apitypes.AlertmanagertypesSchedule](describeDowntimeWindow)),
			mcp.Description(`Complete maintenance window. One-time downtime requires endTime. A repeating window without an end date repeats indefinitely. Example
{"timezone":"America/New_York","startTime":"2030-01-07T02:00:00-05:00","recurrence":{"repeatType":"weekly","repeatOn":["monday"],"duration":"1h"}}`))(t)
		if !update {
			t.InputSchema.(map[string]any)["required"] = []string{"name", "alertIds", "schedule"}
		}
	}
}

func describeDowntimeWindow(s *jsonschema.Schema) {
	s.Properties["timezone"].Description = "IANA time zone for the schedule, for example America/New_York or UTC."
	s.Properties["startTime"].Description = "Start of the first window in RFC 3339 with an offset, for example 2030-01-07T02:00:00-05:00."
	s.Properties["endTime"].Description = "End of one-time downtime or cutoff for repeats, in RFC 3339 with an offset. When editing a repeating schedule with a cutoff, include it or send null to remove it."
	recurrence := s.Properties["recurrence"]
	recurrence.Description = "How often downtime repeats. Set to null and include endTime to switch to one-time downtime."
	recurrence.Properties["duration"].Description = "Positive length of each window, for example 30m or 2h."
	recurrence.Properties["repeatType"].Description = "How often to start a window. Use daily, weekly or monthly."
	recurrence.Properties["repeatOn"].Description = "Required for weekly schedules. Use lowercase weekday names, for example [\"monday\", \"friday\"]."
}

func (h *Handler) handleListDowntimeSchedules(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args, failure := requireArgsMap(req.Params.Arguments)
	if failure != nil {
		return failure, nil
	}
	if failure := managementFields(args, "active", "recurring", "limit", "offset"); failure != nil {
		return failure, nil
	}
	limit, offset, clamped, failure := pageArgs(args)
	if failure != nil {
		return failure, nil
	}
	active, err := parseTriStateBool(args, "active")
	if err != nil {
		return validationError("active", "use true or false, or omit this filter"), nil
	}
	recurring, err := parseTriStateBool(args, "recurring")
	if err != nil {
		return validationError("recurring", "use true or false, or omit this filter"), nil
	}
	upstream, err := h.GetClient(ctx)
	if err != nil {
		return clientError(err), nil
	}
	schedules, err := upstream.ListDowntimeSchedules(ctx, &apiclient.ListDowntimeSchedulesParams{Active: active, Recurring: recurring})
	if err != nil {
		return upstreamError(err), nil
	}
	// SigNoz returns the whole collection without a guaranteed order. An
	// offset into the next response could otherwise repeat or skip a window.
	slices.SortFunc(schedules, func(a, b client.DowntimeSchedule) int {
		return strings.Compare(a.Id, b.Id)
	})
	total := len(schedules)
	start := min(offset, total)
	return listResult(ctx, h.logger, encodeJSON(downtimeSchedulesOutput{
		Data:       schedules[start:min(start+limit, total)],
		Pagination: paginate.NewMetadata(total, offset, limit),
	}), clamped), nil
}

func (h *Handler) currentDowntime(ctx context.Context, args map[string]any) (client.Client, client.DowntimeSchedule, *mcp.CallToolResult) {
	id, _ := args["id"].(string)
	if !client.ValidManagementID(id) {
		return nil, client.DowntimeSchedule{}, validationError("id", "use a schedule UUID from signoz_list_downtime_schedules")
	}
	upstream, err := h.GetClient(ctx)
	if err != nil {
		return nil, client.DowntimeSchedule{}, clientError(err)
	}
	schedule, err := upstream.GetDowntimeSchedule(ctx, strings.ToLower(id))
	if err != nil {
		return nil, client.DowntimeSchedule{}, upstreamError(err)
	}
	return upstream, schedule, nil
}

func (h *Handler) handleGetDowntimeSchedule(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	_, schedule, failure := h.currentDowntime(ctx, req.GetArguments())
	if failure != nil {
		return failure, nil
	}
	return managementResult(schedule), nil
}

const downtimeRecovery = "Check signoz_list_downtime_schedules before another change."

func (h *Handler) handleCreateDowntimeSchedule(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	input, failure := downtimeInput(ctx, req.GetArguments(), false)
	if failure != nil {
		return failure, nil
	}
	upstream, err := h.GetClient(ctx)
	if err != nil {
		return clientError(err), nil
	}
	id, err := upstream.CreateDowntimeSchedule(ctx, input)
	if errors.Is(err, client.ErrCreateUnconfirmed) {
		return errorWithCause(err, CodeUpstreamError, "Downtime creation could not be confirmed. Do not repeat the write. "+downtimeRecovery), nil
	}
	if errors.Is(err, client.ErrWriteResponse) {
		return managementReadbackError(upstreamResponseError("The new downtime schedule ID is unavailable."), "", downtimeRecovery), nil
	}
	if err != nil {
		return upstreamError(err), nil
	}
	return readBackDowntime(ctx, upstream, id), nil
}

func (h *Handler) handleUpdateDowntimeSchedule(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := req.GetArguments()
	input, failure := downtimeInput(ctx, args, true)
	if failure != nil {
		return failure, nil
	}
	upstream, current, failure := h.currentDowntime(ctx, args)
	if failure != nil {
		return failure, nil
	}
	if input.Name == "" {
		input.Name = current.Name
	}
	if input.Schedule.StartTime.IsZero() {
		input.Schedule = current.Schedule
	} else if current.Schedule.Recurrence != nil {
		window, _ := args["schedule"].(map[string]any)
		if _, explicit := window["recurrence"]; !explicit {
			return validationError("schedule.recurrence", "keep the recurrence from signoz_get_downtime_schedule, or set it to null to mute continuously from startTime to endTime"), nil
		}
		if _, explicit := window["endTime"]; current.Schedule.EndTime != nil && !explicit {
			return validationError("schedule.endTime", "keep the endTime from signoz_get_downtime_schedule, or set it to null to repeat indefinitely"), nil
		}
	}
	if input.AlertIds == nil {
		input.AlertIds = current.AlertIds
	}
	if input.Description == nil {
		input.Description = current.Description
	}
	if input.Scope == nil {
		input.Scope = current.Scope
	}
	if err := upstream.UpdateDowntimeSchedule(ctx, current.Id, input); err != nil {
		return upstreamError(err), nil
	}
	return readBackDowntime(ctx, upstream, current.Id), nil
}

func readBackDowntime(ctx context.Context, upstream client.Client, id string) *mcp.CallToolResult {
	saved, err := upstream.GetDowntimeSchedule(ctx, id)
	if err != nil {
		return downtimeReadbackError(id, err)
	}
	return managementResult(saved)
}

func downtimeReadbackError(id string, err error) *mcp.CallToolResult {
	return managementReadbackError(upstreamError(err), id, "Check schedule "+id+" with signoz_get_downtime_schedule before another change.")
}

func (h *Handler) handleDeleteDowntimeSchedule(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := req.GetArguments()
	if failure := managementFields(args, "id"); failure != nil {
		return failure, nil
	}
	// SigNoz can return 204 even if the ID was absent before DELETE.
	upstream, current, failure := h.currentDowntime(ctx, args)
	if failure != nil {
		return failure, nil
	}
	if err := upstream.DeleteDowntimeSchedule(ctx, current.Id); err != nil {
		result := upstreamError(err)
		if status, ok := errors.AsType[*client.HTTPStatusError](err); ok && status.StatusCode == http.StatusConflict &&
			client.ParseUpstreamErrorBody(status.Body).Code == "already_exists" && len(*current.AlertIds) > 0 {
			appendNotes(ctx, h.logger, result, `For a confirmed deletion, call signoz_update_downtime_schedule with the same id, alertIds: [] and scope: "false" together. This stops the mute. Clearing alertIds alone can mute every rule. Verify both saved fields before calling signoz_delete_downtime_schedule again.`)
		}
		return result, nil
	}
	_, err := upstream.GetDowntimeSchedule(ctx, current.Id)
	if status, ok := errors.AsType[*client.HTTPStatusError](err); ok && status.StatusCode == http.StatusNotFound {
		return managementResult(deletionResult{ID: current.Id, Deleted: true}), nil
	}
	if err == nil {
		err = errors.New("the downtime schedule still exists")
	}
	return downtimeReadbackError(current.Id, err), nil
}
