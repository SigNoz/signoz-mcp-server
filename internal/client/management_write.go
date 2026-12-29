package client

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

var (
	ErrWriteResponse     = errors.New("SigNoz accepted the change but did not return the expected record")
	ErrCreateUnconfirmed = errors.New("SigNoz did not confirm creation")
)

// Creates need the returned record. Updates and deletes verify a known ID
// with a separate GET, even when the successful response body is unreadable.
func (s *SigNoz) callManagementWrite(ctx context.Context, create bool, call apiCall) (json.RawMessage, error) {
	body, err := s.callAPI(withRetryPolicy(ctx, noRetries), 30*time.Second, call)
	if err == nil {
		return body, nil
	}
	if failure, ok := errors.AsType[*responseBodyError](err); ok {
		if failure.status < 200 || failure.status >= 300 {
			return nil, &HTTPStatusError{StatusCode: failure.status}
		}
		s.logger.WarnContext(ctx, "SigNoz accepted a management write with an unreadable response")
		if create {
			return nil, ErrWriteResponse
		}
		return nil, nil
	}
	if _, rejected := errors.AsType[*HTTPStatusError](err); create && !rejected && !errors.Is(err, ErrNonJSONResponse) {
		return nil, errors.Join(ErrCreateUnconfirmed, err)
	}
	return nil, err
}
