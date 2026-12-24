package client

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/SigNoz/signoz-mcp-server/internal/apiclient"
)

// ErrNonJSONResponse means SigNoz answered a 2xx with a web page instead of an
// API payload. Self-hosted SigNoz serves its web app for API routes it doesn't
// have, and an auth proxy in front of SigNoz serves its login page.
var ErrNonJSONResponse = errors.New("SigNoz returned HTML instead of JSON. This SigNoz version may lack the requested API endpoint. " +
	"Check the SigNoz API URL and whether a proxy returned a login page. " +
	"If the endpoint is missing, upgrade SigNoz or use an older compatible version of signoz-mcp-server")

// jsonContentType is the request content type for every raw-passthrough body.
const jsonContentType = "application/json"

// apiCall is one request through the generated client.
type apiCall func(ctx context.Context, api *apiclient.Client) (*http.Response, error)

// apiServer is the base URL in the trailing-slash form the generated request
// constructors resolve operation paths against.
func (s *SigNoz) apiServer() string {
	return strings.TrimRight(s.baseURL, "/") + "/"
}

// callAPI runs a generated-client call with the tenant context, timeout, and
// shared transport, and returns the raw body. It rejects a 2xx web page. Mark
// read-only POSTs with withReplaySafe so the transport retries them, and
// mutations on replay-safe methods with withReplaySafe(ctx, false) so it doesn't.
func (s *SigNoz) callAPI(ctx context.Context, timeout time.Duration, call apiCall) (json.RawMessage, error) {
	ctx = s.ensureTenantContext(ctx)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	api := &apiclient.Client{
		Server: s.apiServer(),
		Client: doer{s: s},
	}
	resp, err := call(ctx, api)
	if err != nil {
		return nil, err
	}
	body, err := readResponse(resp)
	if err != nil {
		return nil, err
	}
	if err := s.rejectHTML(ctx, resp, body); err != nil {
		return nil, err
	}
	return body, nil
}

func (s *SigNoz) rejectHTML(ctx context.Context, resp *http.Response, body []byte) error {
	contentType := resp.Header.Get(ContentType)
	if !strings.Contains(strings.ToLower(contentType), "html") && !isHTMLBody(body) {
		return nil
	}
	s.logger.WarnContext(ctx, "SigNoz returned a web page instead of JSON",
		slog.String("url", diagnosticURL(resp.Request)),
		slog.Int("status", resp.StatusCode),
		slog.String("content_type", contentType),
		slog.Int("response.body.size_bytes", len(body)))
	return ErrNonJSONResponse
}

// withRawQuery appends query parameters the pinned spec does not document for
// an operation, so a call can keep using the generated path and method.
func withRawQuery(rawQuery string) apiclient.RequestEditorFn {
	return func(_ context.Context, req *http.Request) error {
		if rawQuery != "" {
			req.URL.RawQuery = rawQuery
		}
		return nil
	}
}

// The generated parameter structs take pointers so an omitted parameter is
// left off the query string, which keeps SigNoz's own defaults in charge.

func ptr[T any](v T) *T { return &v }

func optString(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

func optInt(v int) *int {
	if v <= 0 {
		return nil
	}
	return &v
}

// bunListOffset bounds the offset sent to a SigNoz list stored with Bun, which
// narrows offsets to int32: a larger one wraps and returns an earlier page
// instead of none. Every offset past MaxInt32 is past the end of such a list.
func bunListOffset(offset int) int {
	return min(offset, math.MaxInt32)
}

func optEnum[T ~string](v string) *T {
	if v == "" {
		return nil
	}
	return ptr(T(v))
}
