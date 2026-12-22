package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/SigNoz/signoz-mcp-server/internal/apiclient"
	"github.com/SigNoz/signoz-mcp-server/internal/apiclient/apitypes"
)

type DowntimeSchedule = apitypes.AlertmanagertypesPlannedMaintenance
type DowntimeInput = apitypes.AlertmanagertypesPostablePlannedMaintenance

func (s *SigNoz) ListDowntimeSchedules(ctx context.Context, params *apiclient.ListDowntimeSchedulesParams) ([]DowntimeSchedule, error) {
	body, err := s.callAPI(ctx, DefaultQueryTimeout, func(ctx context.Context, api *apiclient.Client) (*http.Response, error) {
		return api.ListDowntimeSchedules(ctx, params)
	})
	if err != nil {
		return nil, err
	}
	var schedules []DowntimeSchedule
	data, err := successResponseData(body, "downtime schedules")
	if err != nil || json.Unmarshal(data, &schedules) != nil {
		s.logger.WarnContext(ctx, "Unreadable downtime schedule list from SigNoz")
		return nil, errors.New("SigNoz returned an unreadable downtime schedule list")
	}
	for _, schedule := range schedules {
		if !validDowntime(schedule) {
			s.logger.WarnContext(ctx, "Incomplete downtime schedule in SigNoz list")
			return nil, errors.New("SigNoz returned an incomplete downtime schedule")
		}
	}
	return schedules, nil
}

// Never turn missing rules or recurrence into a broader mute on a later PUT.
func validDowntime(d DowntimeSchedule) bool {
	return ValidManagementID(d.Id) && d.Name != "" && d.AlertIds != nil && d.Status != "" && d.Kind != "" &&
		(d.Kind != apitypes.AlertmanagertypesMaintenanceKindRecurring || d.Schedule.Recurrence != nil) &&
		d.Schedule.Timezone != "" && !d.Schedule.StartTime.IsZero()
}

func (s *SigNoz) GetDowntimeSchedule(ctx context.Context, id string) (DowntimeSchedule, error) {
	body, err := s.callAPI(ctx, DefaultQueryTimeout, func(ctx context.Context, api *apiclient.Client) (*http.Response, error) {
		return api.GetDowntimeScheduleByID(ctx, id)
	})
	if err != nil {
		return DowntimeSchedule{}, err
	}
	var schedule DowntimeSchedule
	data, err := successResponseData(body, "downtime schedule")
	if err != nil || json.Unmarshal(data, &schedule) != nil || schedule.Id != id || !validDowntime(schedule) {
		s.logger.WarnContext(ctx, "Unreadable or mismatched downtime schedule from SigNoz")
		return DowntimeSchedule{}, errors.New("SigNoz returned an unreadable or mismatched downtime schedule")
	}
	return schedule, nil
}

func (s *SigNoz) CreateDowntimeSchedule(ctx context.Context, input DowntimeInput) (string, error) {
	body, err := s.callManagementWrite(ctx, true, func(ctx context.Context, api *apiclient.Client) (*http.Response, error) {
		return api.CreateDowntimeSchedule(ctx, input)
	})
	if err != nil {
		return "", err
	}
	var created apitypes.TypesIdentifiable
	data, err := successResponseData(body, "created downtime schedule")
	if err != nil || json.Unmarshal(data, &created) != nil || !ValidManagementID(created.Id) {
		s.logger.WarnContext(ctx, "Missing downtime schedule ID after creation")
		return "", ErrWriteResponse
	}
	return created.Id, nil
}

func (s *SigNoz) UpdateDowntimeSchedule(ctx context.Context, id string, input DowntimeInput) error {
	_, err := s.callManagementWrite(ctx, false, func(ctx context.Context, api *apiclient.Client) (*http.Response, error) {
		return api.UpdateDowntimeScheduleByID(ctx, id, input)
	})
	return err
}

func (s *SigNoz) DeleteDowntimeSchedule(ctx context.Context, id string) error {
	_, err := s.callManagementWrite(ctx, false, func(ctx context.Context, api *apiclient.Client) (*http.Response, error) {
		return api.DeleteDowntimeScheduleByID(ctx, id)
	})
	return err
}
