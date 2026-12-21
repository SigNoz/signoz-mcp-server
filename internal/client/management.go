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

var ErrWriteResponse = errors.New("SigNoz accepted the change but did not return the expected record")

// An error envelope from a key API can echo credentials. Preserve HTTP status
// for the common auth and recovery path without relaying its free-form fields.
func (s *SigNoz) managementCall(ctx context.Context, call apiCall, data any, write bool) error {
	if write {
		ctx = withReplaySafe(ctx, false)
	}
	body, err := s.callAPI(ctx, DefaultQueryTimeout, call)
	if err != nil {
		var status *HTTPStatusError
		if errors.As(err, &status) {
			return &HTTPStatusError{StatusCode: status.StatusCode}
		}
		return err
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
