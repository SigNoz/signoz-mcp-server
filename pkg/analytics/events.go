package analytics

// The MCP prefix distinguishes these events from SigNoz events in shared destinations.
// Keep IDs in attributes to bound event name cardinality.
const (
	EventClientInitialized           = "MCP Client: Initialized"
	EventToolCalled                  = "MCP Tool: Called"
	EventPromptFetched               = "MCP Prompt: Fetched"
	EventResourceFetched             = "MCP Resource: Fetched"
	EventOAuthAuthorizationSubmitted = "MCP OAuth: Authorization submitted"
	EventOAuthTokenIssued            = "MCP OAuth: Token issued"
	EventFeedbackSubmitted           = "MCP Feedback: Submitted"
)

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
