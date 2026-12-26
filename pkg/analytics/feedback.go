package analytics

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strconv"
	"strings"
)

const (
	FeedbackEnabledEnv = "FEEDBACK_ENABLED"

	DeploymentCloud      = "cloud"
	DeploymentSelfHosted = "self_hosted"
)

// Release builds supply the fallback Segment key via ldflags.
var feedbackKey = "<unset>"

type FeedbackConfig struct {
	Enabled bool
	Segment SegmentConfig
}

// Treat a mistyped FEEDBACK_ENABLED as an opt-out.
func FeedbackConfigFromEnv(segmentKey string) FeedbackConfig {
	key := segmentKey
	if key == "" && feedbackKey != "<unset>" {
		key = feedbackKey
	}
	if key == "" {
		return FeedbackConfig{}
	}
	if value := strings.TrimSpace(os.Getenv(FeedbackEnabledEnv)); value != "" {
		if enabled, err := strconv.ParseBool(value); err != nil || !enabled {
			return FeedbackConfig{}
		}
	}
	return FeedbackConfig{Enabled: true, Segment: SegmentConfig{Key: key}}
}

// Scope feedback IDs to this server so the same org hashes differently across apps.
const anonymousIDSalt = "signoz-mcp-server"

func AnonymousID(orgID string) string {
	mac := hmac.New(sha256.New, []byte(anonymousIDSalt))
	mac.Write([]byte(orgID))
	return hex.EncodeToString(mac.Sum(nil))
}
