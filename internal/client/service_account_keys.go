package client

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/SigNoz/signoz-mcp-server/internal/apiclient"
	"github.com/SigNoz/signoz-mcp-server/internal/apiclient/apitypes"
)

type ServiceAccount struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
}

type ServiceAccountKey struct {
	ID               string     `json:"id"`
	ServiceAccountID string     `json:"serviceAccountId"`
	Name             string     `json:"name"`
	ExpiresAt        string     `json:"expiresAt"`
	LastObservedAt   *time.Time `json:"lastObservedAt,omitempty"`
	CreatedAt        *time.Time `json:"createdAt,omitempty"`
	UpdatedAt        *time.Time `json:"updatedAt,omitempty"`
}

func (s *SigNoz) ListServiceAccounts(ctx context.Context, filter string, offset, limit int) ([]ServiceAccount, int, error) {
	if filter != "" {
		ctx = context.WithValue(ctx, privateQueryKey{}, true)
	}
	var data apitypes.ServiceaccounttypesListableServiceAccount
	err := s.managementCall(ctx, func(ctx context.Context, api *apiclient.Client) (*http.Response, error) {
		return api.ListServiceAccounts(ctx, &apiclient.ListServiceAccountsParams{Query: optString(filter), Limit: &limit, Offset: ptr(bunListOffset(offset))})
	}, &data, false)
	if err != nil {
		return nil, 0, err
	}
	accounts := make([]ServiceAccount, 0, len(data.ServiceAccounts))
	if data.ServiceAccounts == nil || data.Total < 0 {
		s.logger.WarnContext(ctx, "Invalid service account list from SigNoz")
		return nil, 0, errors.New("SigNoz returned an invalid service account page")
	}
	for _, account := range data.ServiceAccounts {
		if !ValidManagementID(account.Id) || account.Name == "" {
			s.logger.WarnContext(ctx, "Missing service account ID or name")
			return nil, 0, errors.New("SigNoz returned incomplete service account metadata")
		}
		accounts = append(accounts, ServiceAccount{ID: account.Id, Name: account.Name, Status: string(account.Status)})
	}
	return accounts, int(data.Total), nil
}

func (s *SigNoz) ListServiceAccountKeys(ctx context.Context, accountID string) ([]ServiceAccountKey, error) {
	var data []apitypes.ServiceaccounttypesGettableFactorAPIKey
	err := s.managementCall(ctx, func(ctx context.Context, api *apiclient.Client) (*http.Response, error) {
		return api.ListServiceAccountKeys(ctx, accountID)
	}, &data, false)
	if err != nil {
		return nil, err
	}
	keys := make([]ServiceAccountKey, 0, len(data))
	for _, key := range data {
		if !ValidManagementID(key.Id) || key.ServiceAccountId != accountID || key.Name == nil || key.ExpiresAt < 0 {
			s.logger.WarnContext(ctx, "Mismatched or incomplete service account key")
			return nil, errors.New("SigNoz returned incomplete service account key metadata")
		}
		record := ServiceAccountKey{ID: key.Id, ServiceAccountID: accountID, Name: *key.Name, ExpiresAt: "never", CreatedAt: key.CreatedAt, UpdatedAt: key.UpdatedAt}
		if key.ExpiresAt != 0 {
			record.ExpiresAt = time.Unix(int64(key.ExpiresAt), 0).UTC().Format(time.RFC3339)
		}
		if !key.LastObservedAt.IsZero() {
			record.LastObservedAt = &key.LastObservedAt
		}
		keys = append(keys, record)
	}
	return keys, nil
}

func (s *SigNoz) CreateServiceAccountKey(ctx context.Context, accountID, name string, expires int, sink KeyHandoff) (string, error) {
	delivery, err := s.prepareKeyDelivery(ctx, sink, "serviceAccount", accountID)
	if err != nil {
		return "", err
	}
	var created apitypes.ServiceaccounttypesGettableFactorAPIKeyWithKey
	err = s.managementCall(ctx, func(ctx context.Context, api *apiclient.Client) (*http.Response, error) {
		return api.CreateServiceAccountKey(ctx, accountID, apiclient.CreateServiceAccountKeyJSONRequestBody{Name: name, ExpiresAt: expires})
	}, &created, true)
	if err != nil {
		return "", err
	}
	delivery.ID, delivery.Value = created.Id, created.Key
	return s.deliverKey(ctx, sink, delivery)
}

func (s *SigNoz) UpdateServiceAccountKey(ctx context.Context, accountID, id, name string, expires int) error {
	return s.managementCall(ctx, func(ctx context.Context, api *apiclient.Client) (*http.Response, error) {
		return api.UpdateServiceAccountKey(ctx, accountID, id, apiclient.UpdateServiceAccountKeyJSONRequestBody{Name: name, ExpiresAt: expires})
	}, nil, true)
}

func (s *SigNoz) RevokeServiceAccountKey(ctx context.Context, accountID, id string) error {
	return s.managementCall(ctx, func(ctx context.Context, api *apiclient.Client) (*http.Response, error) {
		return api.RevokeServiceAccountKey(ctx, accountID, id)
	}, nil, true)
}
