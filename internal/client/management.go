package client

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/SigNoz/signoz-mcp-server/pkg/types"
)

// A gateway ID travels in a URL path, including IDs returned by a create.
func ValidManagementID(id string) bool {
	return len(id) == 36 && types.ValidateUUID(id) == nil
}

// An error envelope from a key API can echo credentials. Preserve HTTP status
// for the common auth and recovery path without relaying its free-form fields.
func safeManagementError(err error) error {
	var status *HTTPStatusError
	if errors.As(err, &status) {
		return &HTTPStatusError{StatusCode: status.StatusCode, authCode: status.AssistantAuthCode()}
	}
	return err
}

func (s *SigNoz) managementCall(ctx context.Context, call apiCall, data any, write bool) error {
	var body json.RawMessage
	var err error
	if write {
		body, err = s.callManagementWrite(ctx, data != nil, call)
	} else {
		body, err = s.callAPI(ctx, DefaultQueryTimeout, call)
	}
	if err != nil {
		return safeManagementError(err)
	}
	if data == nil {
		return nil
	}
	raw, err := successResponseData(body, "management")
	if err != nil || json.Unmarshal(raw, data) != nil {
		s.logger.WarnContext(ctx, "Unexpected SigNoz management response")
		if write {
			return ErrWriteResponse
		}
		return errors.New("SigNoz returned an unreadable management record")
	}
	return nil
}
