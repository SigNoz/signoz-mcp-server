package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// These values come exclusively from the operator's server configuration.
type KeyHandoff struct {
	Command  string
	Instance string
}

var (
	ErrHandoffUnavailable = errors.New("an approved secret handoff is unavailable for this instance")
	ErrHandoffFailed      = errors.New("the secret store did not confirm the key handoff")
)

type keyDelivery struct {
	OrgID            string `json:"orgId"`
	ActorID          string `json:"actorId"`
	Kind             string `json:"kind"`
	ServiceAccountID string `json:"serviceAccountId,omitempty"`
	ID               string `json:"id"`
	Value            string `json:"value"`
}

func (s *SigNoz) prepareKeyDelivery(ctx context.Context, sink KeyHandoff, kind, accountID string) (keyDelivery, error) {
	if sink.Instance == "" || strings.TrimRight(sink.Instance, "/") != strings.TrimRight(s.baseURL, "/") || !filepath.IsAbs(sink.Command) {
		return keyDelivery{}, ErrHandoffUnavailable
	}
	if info, err := os.Stat(sink.Command); err != nil || !info.Mode().IsRegular() {
		return keyDelivery{}, ErrHandoffUnavailable
	}
	if _, err := exec.LookPath(sink.Command); err != nil {
		return keyDelivery{}, ErrHandoffUnavailable
	}
	// The store scopes delivery by the current authenticated actor. Never take
	// this identity from a tool argument or the analytics cache.
	actor, err := s.fetchAnalyticsIdentity(ctx)
	if err != nil {
		return keyDelivery{}, safeManagementError(err)
	}
	if !ValidManagementID(actor.OrgID) || !ValidManagementID(actor.UserID) {
		s.logger.WarnContext(ctx, "Missing key handoff identity from SigNoz")
		return keyDelivery{}, ErrHandoffUnavailable
	}
	return keyDelivery{Kind: kind, ServiceAccountID: accountID, OrgID: actor.OrgID, ActorID: actor.UserID}, nil
}

func (s *SigNoz) deliverKey(ctx context.Context, sink KeyHandoff, delivery keyDelivery) (string, error) {
	if !ValidManagementID(delivery.ID) || delivery.Value == "" {
		s.logger.WarnContext(ctx, "SigNoz accepted key creation without returning a usable credential")
		if ValidManagementID(delivery.ID) {
			return delivery.ID, ErrWriteResponse
		}
		return "", ErrWriteResponse
	}
	body, err := json.Marshal(delivery)
	if err != nil {
		return delivery.ID, ErrHandoffFailed
	}
	// After commit, client cancellation must not strand a one-time key.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, sink.Command)
	cmd.Env = []string{}
	cmd.Stdin = bytes.NewReader(body)
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		s.logger.WarnContext(ctx, "Credential handoff was not confirmed")
		return delivery.ID, ErrHandoffFailed
	}
	return delivery.ID, nil
}
