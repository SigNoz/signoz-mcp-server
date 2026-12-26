package mcp_server

import (
	"context"
	"encoding/json"
	"net/http"
	"sync/atomic"

	"github.com/SigNoz/signoz-mcp-server/pkg/toolerrors"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type sessionOutcomeKey struct{}

// sessionOutcome records whether SigNoz rejected the user session on the tool
// calls of one POST. A legacy batch can hold several.
type sessionOutcome struct {
	rejected atomic.Bool
	kept     atomic.Bool
}

// needsChallenge is false when any call has a result to keep: the client
// repeats the whole POST after a 401.
func (o *sessionOutcome) needsChallenge() bool { return o.rejected.Load() && !o.kept.Load() }

func recordSessionOutcome(ctx context.Context, result mcp.Result, err error) {
	outcome, ok := ctx.Value(sessionOutcomeKey{}).(*sessionOutcome)
	if !ok {
		return
	}
	if err == nil && isSessionRejection(result) {
		outcome.rejected.Store(true)
	} else {
		outcome.kept.Store(true)
	}
}

// isSessionRejection reports whether SigNoz answered 401 and nothing was
// written, so the call is safe to repeat.
func isSessionRejection(result mcp.Result) bool {
	toolResult, ok := result.(*mcp.CallToolResult)
	if !ok || toolResult == nil || !toolResult.IsError {
		return false
	}
	fields, code := toolerrors.NormalizeStructuredContent(toolResult.StructuredContent)
	if code != toolerrors.CodeUnauthorized {
		return false
	}
	if committed, _ := fields["mutationCommitted"].(bool); committed {
		return false
	}
	switch status := fields["status"].(type) {
	case int:
		return status == http.StatusUnauthorized
	case json.Number:
		return status.String() == "401"
	}
	return false
}

// serveUserSession answers with a 401 challenge when SigNoz rejected the
// session. A tool error inside a 200 gives the client no signal to refresh.
// It relies on JSON response mode, where nothing is written until every call
// in the POST has finished.
func (m *MCPServer) serveUserSession(w http.ResponseWriter, r *http.Request, next http.Handler) {
	outcome := &sessionOutcome{}
	r = r.WithContext(context.WithValue(r.Context(), sessionOutcomeKey{}, outcome))
	next.ServeHTTP(&sessionChallengeWriter{
		ResponseWriter: w,
		outcome:        outcome,
		challenge: func() {
			m.logAuthFailure(r.Context(), r, http.StatusUnauthorized, authFailureRejectedSession, authModeOAuthUserSession, "SigNoz rejected the user session")
			m.setOAuthChallenge(w, `error="invalid_token", error_description="SigNoz rejected the session"`)
			http.Error(w, "SigNoz rejected the session", http.StatusUnauthorized)
		},
	}, r)
}

type sessionChallengeWriter struct {
	http.ResponseWriter
	outcome    *sessionOutcome
	challenge  func()
	started    bool
	challenged bool
}

// begin decides once, at the first write, which response goes out.
func (w *sessionChallengeWriter) begin() {
	if w.started {
		return
	}
	w.started = true
	if w.outcome.needsChallenge() {
		w.challenged = true
		w.challenge()
	}
}

func (w *sessionChallengeWriter) WriteHeader(status int) {
	w.begin()
	if !w.challenged {
		w.ResponseWriter.WriteHeader(status)
	}
}

func (w *sessionChallengeWriter) Write(data []byte) (int, error) {
	w.begin()
	if w.challenged {
		return len(data), nil
	}
	return w.ResponseWriter.Write(data)
}

// Unwrap lets http.ResponseController flush streamed responses.
func (w *sessionChallengeWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
