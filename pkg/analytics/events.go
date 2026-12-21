package analytics

// Events follow "MCP <Subsection>: <Action>". The "MCP" prefix keeps these
// distinct from main-app SigNoz events in shared destinations. IDs go in
// attributes, never in the event name — cardinality stays bounded.
const (
	EventClientInitialized           = "MCP Client: Initialized"
	EventToolCalled                  = "MCP Tool: Called"
	EventPromptFetched               = "MCP Prompt: Fetched"
	EventResourceFetched             = "MCP Resource: Fetched"
	EventOAuthAuthorizationSubmitted = "MCP OAuth: Authorization submitted"
	EventOAuthTokenIssued            = "MCP OAuth: Token issued"
	EventFeedbackSubmitted           = "MCP Feedback: Submitted"
)

// camelCase for analytics destinations. OTel span attrs use the dotted
// semantic-convention form and live in pkg/otel.
const (
	AttrOrgID                = "orgId"
	AttrPrincipal            = "principal"
	AttrName                 = "name"
	AttrEmail                = "email"
	AttrTenantURL            = "tenantUrl"
	AttrClientName           = "clientName"
	AttrClientVersion        = "clientVersion"
	AttrProtocolVersion      = "protocolVersion"
	AttrToolName             = "toolName"
	AttrToolIsError          = "toolIsError"
	AttrAIQueryUsed          = "aiQueryUsed"
	AttrDurationMs           = "durationMs"
	AttrPromptName           = "promptName"
	AttrResourceURI          = "resourceUri"
	AttrGrantType            = "grantType"
	AttrErrorType            = "errorType"
	AttrClientSource         = "clientSource"
	AttrClientApps           = "clientApps"
	AttrAssistantThreadID    = "assistantThreadId"
	AttrAssistantExecutionID = "assistantExecutionId"
	AttrFeedbackMessage      = "feedbackMessage"
	AttrFeedbackCategory     = "feedbackCategory"
	AttrFeedbackToolName     = "feedbackToolName"
	AttrFeedbackModel        = "feedbackModel"
	AttrFeedbackClient       = "feedbackClient"
	AttrServerVersion        = "serverVersion"
	AttrDeployment           = "deployment"
)
