package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/SigNoz/signoz-mcp-server/internal/apiclient"
	"github.com/SigNoz/signoz-mcp-server/internal/apiclient/apitypes"
	"github.com/SigNoz/signoz-mcp-server/pkg/types"
)

type NotificationPolicy = apitypes.AlertmanagertypesGettableRoutePolicy

func (s *SigNoz) ListNotificationPolicies(ctx context.Context) ([]NotificationPolicy, error) {
	body, err := s.callAPI(ctx, DefaultQueryTimeout, func(ctx context.Context, api *apiclient.Client) (*http.Response, error) {
		return api.GetAllRoutePolicies(ctx)
	})
	if err != nil {
		return nil, err
	}
	var policies []NotificationPolicy
	data, err := successResponseData(body, "notification policies")
	if err == nil {
		err = json.Unmarshal(data, &policies)
	}
	if err == nil {
		for _, policy := range policies {
			if !isNotificationPolicy(policy) {
				err = errors.New("unexpected notification policy in SigNoz response")
				break
			}
		}
	}
	if err != nil {
		s.logger.WarnContext(ctx, "Invalid notification policy list from SigNoz")
		return nil, err
	}
	return policies, nil
}

func isNotificationPolicy(p NotificationPolicy) bool {
	return p.Kind != nil && *p.Kind == apitypes.AlertmanagertypesExpressionKindPolicy &&
		types.ValidateUUID(p.Id) == nil && p.Name != "" && p.Expression != "" && p.Channels != nil && len(*p.Channels) > 0
}
