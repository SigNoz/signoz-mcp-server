// Package notificationchannel serves the provider reference and examples generated
// from the SigNoz OpenAPI spec at signoz://notification-channel/examples.
package notificationchannel

import _ "embed"

//go:embed examples.generated.md
var generatedExamples string

var Examples = examplesPreamble + generatedExamples

const examplesPreamble = `# Notification Channel Reference and Examples

The create examples are signoz_create_notification_channel arguments. The replace examples are full replacement bodies: pass their "config" object as the config argument of signoz_update_notification_channel, with "id" beside it. Webhook URLs, tokens, and keys are placeholders: use the values the user provides, never invent them. name is an immutable DNS-1123 label and alert routing references displayName, so pick a displayName the user will recognize in alert rules.

`
