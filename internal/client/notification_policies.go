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

type NotificationPolicyInput = apitypes.AlertmanagertypesPostableRoutePolicy

func (s *SigNoz) GetNotificationPolicy(ctx context.Context, id string) (NotificationPolicy, error) {
	body, err := s.callAPI(ctx, DefaultQueryTimeout, func(ctx context.Context, api *apiclient.Client) (*http.Response, error) {
		return api.GetRoutePolicyByID(ctx, id)
	})
	if err != nil {
		return NotificationPolicy{}, err
	}
	var policy NotificationPolicy
	data, err := successResponseData(body, "notification policy")
	if err == nil {
		err = json.Unmarshal(data, &policy)
	}
	// The single-record endpoint can return routes owned by alert rules.
	if err == nil && policy.Id == id && policy.Kind != nil && *policy.Kind == apitypes.AlertmanagertypesExpressionKindRule {
		return NotificationPolicy{}, errors.New("expected a notification policy from signoz_list_notification_policies. Manage direct routes with signoz_update_alert")
	}
	if err != nil || policy.Id != id || !isNotificationPolicy(policy) {
		s.logger.WarnContext(ctx, "Invalid notification policy record from SigNoz")
		return NotificationPolicy{}, errors.New("SigNoz returned an unreadable or mismatched notification policy")
	}
	return policy, nil
}

func (s *SigNoz) CreateNotificationPolicy(ctx context.Context, input NotificationPolicyInput) (string, error) {
	body, err := s.callAPI(withReplaySafe(ctx, false), ChannelWriteTimeout, func(ctx context.Context, api *apiclient.Client) (*http.Response, error) {
		return api.CreateRoutePolicy(ctx, input)
	})
	if err != nil {
		return "", err
	}
	var created struct {
		ID string `json:"id"`
	}
	data, err := successResponseData(body, "created notification policy")
	if err != nil || json.Unmarshal(data, &created) != nil || types.ValidateUUID(created.ID) != nil {
		s.logger.WarnContext(ctx, "SigNoz accepted a notification policy without returning a usable ID")
		// A successful POST with an unreadable ID must never invite another POST.
		return "", nil
	}
	return created.ID, nil
}

func (s *SigNoz) UpdateNotificationPolicy(ctx context.Context, id string, input NotificationPolicyInput) error {
	_, err := s.callAPI(withReplaySafe(ctx, false), ChannelWriteTimeout, func(ctx context.Context, api *apiclient.Client) (*http.Response, error) {
		return api.UpdateRoutePolicy(ctx, id, input)
	})
	return err
}

func (s *SigNoz) DeleteNotificationPolicy(ctx context.Context, id string) error {
	_, err := s.callAPI(withReplaySafe(ctx, false), ChannelWriteTimeout, func(ctx context.Context, api *apiclient.Client) (*http.Response, error) {
		return api.DeleteRoutePolicyByID(ctx, id)
	})
	return err
}
