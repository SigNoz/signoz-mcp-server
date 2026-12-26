package analytics

import (
	"context"

	"github.com/SigNoz/signoz-mcp-server/pkg/types/analyticstypes"
)

type Analytics interface {
	Enabled() bool
	// Start blocks until the analytics backend is stopped.
	Start(context.Context) error
	// Stop flushes pending events and closes the client.
	Stop(context.Context) error

	Send(context.Context, ...analyticstypes.Message)
	TrackUser(ctx context.Context, group string, user string, event string, properties map[string]any)

	// IdentifyUser links the user to the group when it sets the user's traits.
	IdentifyUser(ctx context.Context, group string, user string, traits map[string]any)
}
