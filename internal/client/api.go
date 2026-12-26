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

// Unsupported routes and login proxies can serve HTML with a 2xx status.
var ErrNonJSONResponse = errors.New("SigNoz returned HTML instead of JSON. This SigNoz version may lack the requested API endpoint. " +
	"Check the SigNoz API URL and whether a proxy returned a login page. " +
	"If the endpoint is missing, upgrade SigNoz or use an older compatible version of signoz-mcp-server")

const jsonContentType = "application/json"

type apiCall func(ctx context.Context, api *apiclient.Client) (*http.Response, error)

// The trailing slash keeps generated paths relative to the configured prefix.
func (s *SigNoz) apiServer() string {
	return strings.TrimRight(s.baseURL, "/") + "/"
}

// Use withReplaySafe(ctx, true) for read-only POSTs and withReplaySafe(ctx, false)
// for mutations on methods the transport normally retries.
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

// Some endpoints accept query parameters missing from the pinned spec.
func withRawQuery(rawQuery string) apiclient.RequestEditorFn {
	return func(_ context.Context, req *http.Request) error {
		if rawQuery != "" {
			req.URL.RawQuery = rawQuery
		}
		return nil
	}
}

func ptr[T any](v T) *T { return &v }

// Nil leaves the parameter out of the query, preserving SigNoz's default.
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

// Bun narrows offsets to int32, so larger values would wrap to an earlier page.
func bunListOffset(offset int) int {
	return min(offset, math.MaxInt32)
}

func optEnum[T ~string](v string) *T {
	if v == "" {
		return nil
	}
	return ptr(T(v))
}
