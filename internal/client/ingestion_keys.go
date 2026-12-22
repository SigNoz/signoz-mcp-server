package client

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/SigNoz/signoz-mcp-server/internal/apiclient"
	"github.com/SigNoz/signoz-mcp-server/internal/apiclient/apitypes"
)

type IngestionKeyInput = apitypes.GatewaytypesPostableIngestionKey

// The gateway sends the credential even on reads. Only these fields may
// leave the client, including when a future gateway adds more fields.
type IngestionKey struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Tags      *[]string  `json:"tags,omitempty"`
	ExpiresAt string     `json:"expiresAt"`
	CreatedAt *time.Time `json:"createdAt,omitempty"`
	UpdatedAt *time.Time `json:"updatedAt,omitempty"`
}

func (s *SigNoz) ingestionKeyMetadata(ctx context.Context, key apitypes.GatewaytypesIngestionKey, id string) (IngestionKey, error) {
	if key.Id == nil || !ValidManagementID(*key.Id) || (id != "" && *key.Id != id) || key.Name == nil || *key.Name == "" || key.ExpiresAt == nil {
		s.logger.WarnContext(ctx, "Missing or mismatched ingestion key fields")
		return IngestionKey{}, errors.New("SigNoz returned incomplete ingestion key metadata")
	}
	expiry := "never"
	if !key.ExpiresAt.IsZero() {
		expiry = key.ExpiresAt.UTC().Format(time.RFC3339Nano)
	}
	return IngestionKey{ID: *key.Id, Name: *key.Name, Tags: key.Tags, ExpiresAt: expiry, CreatedAt: key.CreatedAt, UpdatedAt: key.UpdatedAt}, nil
}

func (s *SigNoz) ListIngestionKeys(ctx context.Context, search string, page, limit int) ([]IngestionKey, int, error) {
	if search != "" {
		ctx = context.WithValue(ctx, privateQueryKey{}, true)
	}
	var data apitypes.GatewaytypesGettableIngestionKeys
	err := s.managementCall(ctx, func(ctx context.Context, api *apiclient.Client) (*http.Response, error) {
		if search != "" {
			return api.SearchIngestionKeys(ctx, &apiclient.SearchIngestionKeysParams{Name: search, Page: &page, PerPage: &limit})
		}
		return api.GetIngestionKeys(ctx, &apiclient.GetIngestionKeysParams{Page: &page, PerPage: &limit})
	}, &data, false)
	if err != nil {
		return nil, 0, err
	}
	p := data.UnderscorePagination
	if p == nil || p.Total == nil || *p.Total < 0 || p.Page == nil || *p.Page != page || p.PerPage == nil || *p.PerPage != limit {
		s.logger.WarnContext(ctx, "Invalid ingestion key pagination from SigNoz")
		return nil, 0, errors.New("SigNoz returned an invalid ingestion key page")
	}
	// The gateway allows null keys. Keep the total so the caller can reject
	// an empty page when more results should be available.
	if data.Keys == nil {
		return []IngestionKey{}, *p.Total, nil
	}
	keys := make([]IngestionKey, 0, len(*data.Keys))
	for _, key := range *data.Keys {
		record, err := s.ingestionKeyMetadata(ctx, key, "")
		if err != nil {
			return nil, 0, err
		}
		keys = append(keys, record)
	}
	return keys, *p.Total, nil
}

func (s *SigNoz) GetIngestionKey(ctx context.Context, id string) (IngestionKey, error) {
	var key apitypes.GatewaytypesIngestionKey
	err := s.managementCall(ctx, func(ctx context.Context, api *apiclient.Client) (*http.Response, error) {
		return api.GetIngestionKey(ctx, id)
	}, &key, false)
	if err != nil {
		return IngestionKey{}, err
	}
	return s.ingestionKeyMetadata(ctx, key, id)
}

func (s *SigNoz) CreateIngestionKey(ctx context.Context, input IngestionKeyInput, sink KeyHandoff) (string, error) {
	delivery, err := s.prepareKeyDelivery(ctx, sink, "ingestion", "")
	if err != nil {
		return "", err
	}
	var created apitypes.GatewaytypesGettableCreatedIngestionKey
	err = s.managementCall(ctx, func(ctx context.Context, api *apiclient.Client) (*http.Response, error) {
		return api.CreateIngestionKey(ctx, input)
	}, &created, true)
	if err != nil {
		return "", err
	}
	delivery.ID, delivery.Value = created.Id, created.Value
	return s.deliverKey(ctx, sink, delivery)
}

func (s *SigNoz) UpdateIngestionKey(ctx context.Context, id string, input IngestionKeyInput) error {
	return s.managementCall(ctx, func(ctx context.Context, api *apiclient.Client) (*http.Response, error) {
		return api.UpdateIngestionKey(ctx, id, input)
	}, nil, true)
}

func (s *SigNoz) DeleteIngestionKey(ctx context.Context, id string) error {
	return s.managementCall(ctx, func(ctx context.Context, api *apiclient.Client) (*http.Response, error) {
		return api.DeleteIngestionKey(ctx, id)
	}, nil, true)
}
