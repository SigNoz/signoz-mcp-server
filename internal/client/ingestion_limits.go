package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/SigNoz/signoz-mcp-server/internal/apiclient"
	"github.com/SigNoz/signoz-mcp-server/internal/apiclient/apitypes"
)

type IngestionLimit = apitypes.GatewaytypesLimit
type CreateIngestionLimitInput = apitypes.GatewaytypesPostableIngestionKeyLimit
type UpdateIngestionLimitInput = apitypes.GatewaytypesUpdatableIngestionKeyLimit

func (s *SigNoz) ListIngestionLimits(ctx context.Context, keyID string) ([]IngestionLimit, error) {
	body, err := s.callAPI(ctx, DefaultQueryTimeout, func(ctx context.Context, api *apiclient.Client) (*http.Response, error) {
		return api.GetIngestionKeyLimits(ctx, keyID)
	})
	if err != nil {
		return nil, safeManagementError(err)
	}
	// GetIngestionKeyLimits requires data but permits null for an empty list.
	data, err := nullableSuccessResponseData(body, "ingestion limits")
	var limits []IngestionLimit
	if err != nil || json.Unmarshal(data, &limits) != nil {
		s.logger.WarnContext(ctx, "Unexpected SigNoz ingestion limits response")
		return nil, errors.New("SigNoz returned an unreadable management record")
	}
	if limits == nil {
		return []IngestionLimit{}, nil
	}
	for _, limit := range limits {
		if err := s.validateLimit(ctx, limit, "", keyID); err != nil {
			return nil, err
		}
	}
	return limits, nil
}

func (s *SigNoz) GetIngestionLimit(ctx context.Context, id string) (IngestionLimit, error) {
	var limit IngestionLimit
	err := s.managementCall(ctx, func(ctx context.Context, api *apiclient.Client) (*http.Response, error) {
		return api.GetIngestionLimit(ctx, id)
	}, &limit, false)
	if err != nil {
		return IngestionLimit{}, err
	}
	return limit, s.validateLimit(ctx, limit, id, "")
}

func (s *SigNoz) validateLimit(ctx context.Context, limit IngestionLimit, id, keyID string) error {
	if limit.Id == nil || !ValidManagementID(*limit.Id) || (id != "" && id != *limit.Id) ||
		limit.KeyId == nil || !ValidManagementID(*limit.KeyId) || (keyID != "" && keyID != *limit.KeyId) ||
		limit.Config == nil || limit.Signal == nil || *limit.Signal == "" {
		s.logger.WarnContext(ctx, "Missing or mismatched ingestion limit fields")
		return errors.New("SigNoz returned an incomplete or mismatched ingestion limit")
	}
	return nil
}

func (s *SigNoz) CreateIngestionLimit(ctx context.Context, input CreateIngestionLimitInput) (string, error) {
	var created apitypes.TypesIdentifiable
	err := s.managementCall(ctx, func(ctx context.Context, api *apiclient.Client) (*http.Response, error) {
		return api.CreateIngestionLimit(ctx, input)
	}, &created, true)
	if err != nil {
		return "", err
	}
	if !ValidManagementID(created.Id) {
		s.logger.WarnContext(ctx, "Missing ingestion limit ID after creation")
		return "", ErrWriteResponse
	}
	return created.Id, nil
}

func (s *SigNoz) UpdateIngestionLimit(ctx context.Context, id string, input UpdateIngestionLimitInput) error {
	return s.managementCall(ctx, func(ctx context.Context, api *apiclient.Client) (*http.Response, error) {
		return api.UpdateIngestionLimit(ctx, id, input)
	}, nil, true)
}

func (s *SigNoz) DeleteIngestionLimit(ctx context.Context, id string) error {
	return s.managementCall(ctx, func(ctx context.Context, api *apiclient.Client) (*http.Response, error) {
		return api.DeleteIngestionLimit(ctx, id)
	}, nil, true)
}
