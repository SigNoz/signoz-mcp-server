package client

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"

	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
)

// Key searches can contain a pasted credential. otelhttp records the full
// URL, and the HTTP client includes it in transport errors.
type privateQueryKey struct{}

func hasPrivateQuery(req *http.Request) bool {
	private, _ := req.Context().Value(privateQueryKey{}).(bool)
	return private
}

func diagnosticURL(req *http.Request) string {
	if hasPrivateQuery(req) {
		return req.URL.EscapedPath()
	}
	return req.URL.String()
}

// The generated client cannot tell which POSTs are reads or how expensive
// they are to repeat, so callers can override the method's retry policy.
type retryPolicy uint8

const (
	noRetries retryPolicy = iota
	standardRetries
	rangeQueryRetries
)

type retryPolicyKey struct{}

func withRetryPolicy(ctx context.Context, policy retryPolicy) context.Context {
	return context.WithValue(ctx, retryPolicyKey{}, policy)
}

func retryPolicyFor(req *http.Request) retryPolicy {
	if policy, ok := req.Context().Value(retryPolicyKey{}).(retryPolicy); ok {
		return policy
	}
	return defaultRetryPolicy(req.Method)
}

// A successful status can precede a truncated body. Preserve it so
// callers can distinguish an accepted write from an unknown outcome.
type responseBodyError struct {
	error
	status int
}

func (e *responseBodyError) Unwrap() error { return e.error }

// readResponse reuses data to avoid a second copy of up to maxResponseBytes.
type bufferedBody struct {
	*bytes.Reader
	data []byte
}

func newBufferedBody(data []byte) *bufferedBody {
	return &bufferedBody{Reader: bytes.NewReader(data), data: data}
}

func (*bufferedBody) Close() error { return nil }

// Hand-written and generated requests share this transport. Callers need
// the final response even on non-2xx statuses to shape their own errors.
type doer struct {
	s *SigNoz
}

func (d doer) Do(req *http.Request) (*http.Response, error) {
	s := d.s
	ctx := req.Context()
	reqURL := diagnosticURL(req)

	s.setRequestHeaders(ctx, req, true)

	maxAttempts := 1
	policy := retryPolicyFor(req)
	canResend := req.Body == nil || req.Body == http.NoBody || req.GetBody != nil
	if policy != noRetries && canResend {
		maxAttempts = maxRetries
	}

	var lastErr error
	errorEnvelopeDriftWarned := false
	wait := retryBaseWait
	call := observedTool(ctx)
	reason := "initial"

	for attempt := range maxAttempts {
		attemptReq := req
		if attempt > 0 {
			attemptReq = req.Clone(ctx)
			if req.GetBody != nil {
				body, err := req.GetBody()
				if err != nil {
					return nil, fmt.Errorf("failed to create request: %w", err)
				}
				attemptReq.Body = body
			}
		}

		if call != nil && ctx.Err() == nil {
			call.attempt(ctx, reason)
		}
		resp, err := s.httpClient.Do(attemptReq)
		if err != nil {
			if failure, ok := err.(*url.Error); ok && hasPrivateQuery(req) {
				err = &url.Error{Op: failure.Op, URL: reqURL, Err: failure.Err}
			}
			if ctx.Err() != nil {
				return nil, fmt.Errorf("request cancelled: %w", err)
			}
			lastErr = fmt.Errorf("failed to do request: %w", err)
			if attempt < maxAttempts-1 {
				reason = "transport"
				s.logger.DebugContext(ctx, "Request failed, will retry",
					slog.String("url", reqURL),
					slog.Int("attempt", attempt+1),
					logpkg.ErrAttr(err))
				if err := sleepCtx(ctx, wait); err != nil {
					return nil, fmt.Errorf("retry aborted: %w", lastErr)
				}
				wait *= retryMultiply
				continue
			}
			if maxAttempts > 1 {
				s.logger.WarnContext(ctx, "Request failed after retries exhausted",
					slog.String("url", reqURL),
					slog.Int("attempt", attempt+1),
					logpkg.ErrAttr(err))
			} else {
				s.logger.WarnContext(ctx, "Request failed and method is not replay-safe",
					slog.String("url", reqURL),
					slog.String("method", req.Method),
					logpkg.ErrAttr(err))
			}
			break
		}

		// The extra byte distinguishes an oversized response from an exact fit.
		respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
		_ = resp.Body.Close()

		// A broken error body must not turn a known auth rejection into a
		// transport error that discovery callers can treat as a fallback.
		if (readErr != nil || int64(len(respBody)) > maxResponseBytes) &&
			(resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden) {
			s.logger.WarnContext(ctx, "SigNoz auth error response body unreadable; preserving status", slog.Int("status", resp.StatusCode))
			resp.Body = http.NoBody
			resp.ContentLength = 0
			return resp, nil
		}
		if readErr != nil {
			return nil, &responseBodyError{fmt.Errorf("failed to read response body: %w", readErr), resp.StatusCode}
		}
		if int64(len(respBody)) > maxResponseBytes {
			err := fmt.Errorf("response body (status %d) exceeds maximum allowed size of %d bytes; if this was a data query, narrow it (reduce limit, time range, or cardinality)", resp.StatusCode, maxResponseBytes)
			return nil, &responseBodyError{err, resp.StatusCode}
		}
		resp.Body = newBufferedBody(respBody)
		resp.ContentLength = int64(len(respBody))

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return resp, nil
		}

		if !errorEnvelopeDriftWarned {
			parsedError := ParseUpstreamErrorBody(string(respBody))
			if parsedError.StatusError && (!parsedError.Recognized || len(parsedError.DriftFields) > 0) {
				attrs := []any{
					slog.Int("status", resp.StatusCode),
					slog.Int("attempt", attempt+1),
					slog.Int("response.body.size_bytes", len(respBody)),
					slog.Bool("recognized", parsedError.Recognized),
				}
				if len(parsedError.DriftFields) > 0 {
					attrs = append(attrs, slog.Any("fields", append([]string(nil), parsedError.DriftFields...)))
				}
				s.logger.WarnContext(ctx, errorEnvelopeWarning, attrs...)
				errorEnvelopeDriftWarned = true
			}
		}

		retryable := maxAttempts > 1 && policy.retryableStatus(resp.StatusCode)
		if retryable && attempt < maxAttempts-1 {
			reason = strconv.Itoa(resp.StatusCode)
			lastErr = newHTTPStatusError(resp.StatusCode, respBody)
			s.logger.DebugContext(ctx, "Retryable status, will retry",
				slog.String("url", reqURL),
				slog.Int("status", resp.StatusCode),
				slog.Int("attempt", attempt+1),
				slog.Int("response.body.size_bytes", len(respBody)))
			if err := sleepCtx(ctx, wait); err != nil {
				return nil, fmt.Errorf("retry aborted: %w", lastErr)
			}
			wait *= retryMultiply
			continue
		}

		attrs := []any{
			slog.String("url", reqURL),
			slog.Int("status", resp.StatusCode),
			slog.Int("attempt", attempt+1),
			slog.Int("response.body.size_bytes", len(respBody)),
			slog.Bool("retryable", retryable),
		}
		if retryable {
			attrs = append(attrs, slog.Bool("retries_exhausted", true))
		}
		s.logger.WarnContext(ctx, "SigNoz request returned unexpected status", attrs...)
		return resp, nil
	}

	return nil, lastErr
}

func sleepCtx(ctx context.Context, wait time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(wait):
		return nil
	}
}
