package analyticstest

import (
	"context"

	"github.com/SigNoz/signoz-mcp-server/pkg/types/analyticstypes"
)

type Provider struct {
	stopC chan struct{}
}

func New() *Provider {
	return &Provider{stopC: make(chan struct{})}
}

func (p *Provider) Enabled() bool                                                 { return false }
func (p *Provider) Start(_ context.Context) error                                 { <-p.stopC; return nil }
func (p *Provider) Stop(_ context.Context) error                                  { close(p.stopC); return nil }
func (p *Provider) Send(_ context.Context, _ ...analyticstypes.Message)           {}
func (p *Provider) TrackUser(_ context.Context, _, _, _ string, _ map[string]any) {}
func (p *Provider) IdentifyUser(_ context.Context, _, _ string, _ map[string]any) {}
