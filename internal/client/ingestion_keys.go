package client

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/SigNoz/signoz-mcp-server/internal/apiclient"
	"github.com/SigNoz/signoz-mcp-server/internal/apiclient/apitypes"
)

type IngestionKeyInput = apitypes.GatewaytypesPostableIngestionKey
type CreatedIngestionKey = apitypes.GatewaytypesGettableCreatedIngestionKey

// Keep embedded limits out of key results. Limit tools report units and
// distinguish missing usage from zero.
type IngestionKey struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Value     string     `json:"value"`
	Tags      *[]string  `json:"tags,omitempty"`
	ExpiresAt string     `json:"expiresAt"`
	CreatedAt *time.Time `json:"createdAt,omitempty"`
	UpdatedAt *time.Time `json:"updatedAt,omitempty"`
}

func (s *SigNoz) ingestionKey(ctx context.Context, key apitypes.GatewaytypesIngestionKey, id string) (IngestionKey, error) {
	if key.Id == nil || !ValidManagementID(*key.Id) || (id != "" && *key.Id != id) ||
		key.Name == nil || *key.Name == "" || key.ExpiresAt == nil || key.Value == nil || strings.TrimSpace(*key.Value) == "" {
		s.logger.WarnContext(ctx, "Missing or mismatched ingestion key fields")
		return IngestionKey{}, errors.New("SigNoz returned an incomplete or mismatched ingestion key")
	}
	expiry := "never"
	if !key.ExpiresAt.IsZero() {
		expiry = key.ExpiresAt.UTC().Format(time.RFC3339Nano)
	}
	return IngestionKey{
		ID: *key.Id, Name: *key.Name, Value: *key.Value, Tags: key.Tags,
		ExpiresAt: expiry, CreatedAt: key.CreatedAt, UpdatedAt: key.UpdatedAt,
	}, nil
}

func (s *SigNoz) ListIngestionKeys(ctx context.Context, search string, page, limit int) ([]IngestionKey, int, error) {
	var data apitypes.GatewaytypesGettableIngestionKeys
	err := s.managementCall(ctx, func(ctx context.Context, api *apiclient.Client) (*http.Response, error) {
		if search != "" {
			ctx = context.WithValue(ctx, privateQueryKey{}, true)
			return api.SearchIngestionKeys(ctx, &apiclient.SearchIngestionKeysParams{Name: search, Page: &page, PerPage: &limit})
		}
		return api.GetIngestionKeys(ctx, &apiclient.GetIngestionKeysParams{Page: &page, PerPage: &limit})
	}, &data, false)
	if err != nil {
		return nil, 0, err
	}

	// An empty gateway inventory may omit keys or return null. A short
	// non-final page would silently skip credentials on the next call.
	var keys []apitypes.GatewaytypesIngestionKey
	if data.Keys != nil {
		keys = *data.Keys
	}
	p := data.UnderscorePagination
	offset := int64(page-1) * int64(limit)
	if p == nil || p.Total == nil || *p.Total < 0 || p.Page == nil || *p.Page != page ||
		p.PerPage == nil || *p.PerPage != limit ||
		int64(len(keys)) != min(int64(limit), max(0, int64(*p.Total)-offset)) {
		s.logger.WarnContext(ctx, "Invalid or incomplete ingestion key page from SigNoz")
		return nil, 0, errors.New("SigNoz returned an inconsistent ingestion key page. Restart the list from the first page")
	}
	records := make([]IngestionKey, 0, len(keys))
	for _, key := range keys {
		record, err := s.ingestionKey(ctx, key, "")
		if err != nil {
			return nil, 0, err
		}
		records = append(records, record)
	}
	return records, *p.Total, nil
}

func (s *SigNoz) GetIngestionKey(ctx context.Context, id string) (IngestionKey, error) {
	var key apitypes.GatewaytypesIngestionKey
	err := s.managementCall(ctx, func(ctx context.Context, api *apiclient.Client) (*http.Response, error) {
		return api.GetIngestionKey(ctx, id)
	}, &key, false)
	if err != nil {
		return IngestionKey{}, err
	}
	return s.ingestionKey(ctx, key, id)
}

func (s *SigNoz) CreateIngestionKey(ctx context.Context, input IngestionKeyInput) (CreatedIngestionKey, error) {
	var created CreatedIngestionKey
	err := s.managementCall(ctx, func(ctx context.Context, api *apiclient.Client) (*http.Response, error) {
		return api.CreateIngestionKey(ctx, input)
	}, &created, true)
	if err != nil {
		return CreatedIngestionKey{}, err
	}
	if !ValidManagementID(created.Id) {
		s.logger.WarnContext(ctx, "Missing ingestion key ID after creation")
		return CreatedIngestionKey{}, ErrWriteResponse
	}
	if strings.TrimSpace(created.Value) == "" {
		s.logger.WarnContext(ctx, "Missing ingestion key value after creation")
		return CreatedIngestionKey{Id: created.Id}, ErrWriteResponse
	}
	return created, nil
}
