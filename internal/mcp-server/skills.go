package mcp_server

import (
	"context"
	"net/http"
	"strings"

	"github.com/SigNoz/signoz-mcp-server/internal/skills"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type skillsDisabledKey struct{}

// Stateless requests from the same client or tenant may have different preferences.
func withSkillPreference(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			values := append(r.URL.Query()["skills"], r.Header.Values("X-SigNoz-MCP-Skills")...)
			for _, value := range values {
				switch strings.ToLower(strings.TrimSpace(value)) {
				case "off", "false":
					r = r.WithContext(context.WithValue(r.Context(), skillsDisabledKey{}, true))
				case "on", "true":
				default:
					http.Error(w, "Set skills to true or false, or X-SigNoz-MCP-Skills to on or off.", http.StatusBadRequest)
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

type listSkillsParams struct {
	mcp.ParamsBase
	Cursor string `json:"cursor,omitempty"`
}

type getSkillParams struct {
	mcp.ParamsBase
	URI string `json:"uri"`
}

// Custom methods and reads handled directly by middleware bypass the SDK's
// built-in resultType and cache defaults.
type skillResponse struct {
	mcp.ResultBase
	mcp.Cacheable
	ResultType string `json:"resultType"`
}

type listSkillsResult struct {
	skillResponse
	Skills []skills.Skill `json:"skills"`
}

type getSkillResult struct {
	skillResponse
	Skill skills.Skill `json:"skill"`
}

type readSkillFileResult struct {
	skillResponse
	Contents []*mcp.ResourceContents `json:"contents"`
}

func registerSkills(s *mcp.Server, catalog *skills.Catalog) error {
	complete := skillResponse{ResultType: "complete", Cacheable: mcp.Cacheable{CacheScope: cacheScopePrivate}}
	err := mcp.AddReceivingCustomMethod(s, "skills/list", func(_ context.Context, _ *mcp.ServerSession, p *listSkillsParams) (*listSkillsResult, error) {
		if p != nil && p.Cursor != "" {
			return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "Unknown skills cursor. Call skills/list without cursor."}
		}
		return &listSkillsResult{skillResponse: complete, Skills: catalog.Skills}, nil
	})
	if err != nil {
		return err
	}
	err = mcp.AddReceivingCustomMethod(s, "skills/get", func(_ context.Context, _ *mcp.ServerSession, p *getSkillParams) (*getSkillResult, error) {
		if p != nil {
			if skill, ok := catalog.Get(p.URI); ok {
				return &getSkillResult{skillResponse: complete, Skill: skill}, nil
			}
		}
		return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "Unknown skill URI. Use a SKILL.md URI from skills/list."}
	})
	if err != nil {
		return err
	}
	s.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if disabled, _ := ctx.Value(skillsDisabledKey{}).(bool); disabled {
				if method == "skills/list" || method == "skills/get" {
					return nil, &jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound, Message: "Skills are disabled for this connection."}
				}
				return next(ctx, method, req)
			}
			// The Skills extension has its own listing. Registering individual
			// resources would put every supporting file in resources/list.
			if p, ok := req.GetParams().(*mcp.ReadResourceParams); ok && p != nil && strings.HasPrefix(p.URI, "skill://") {
				text, found := catalog.Read(p.URI)
				if !found {
					return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "Unknown skill file URI. Refresh skills/list and use a listed resource URI."}
				}
				return &readSkillFileResult{
					skillResponse: complete,
					Contents:      []*mcp.ResourceContents{{URI: p.URI, MIMEType: "text/markdown", Text: text}},
				}, nil
			}
			result, err := next(ctx, method, req)
			if err != nil {
				return nil, err
			}
			// The SDK gives each discovery response its own capabilities copy.
			// Hosts may discover skills before declaring extension support.
			switch r := result.(type) {
			case *mcp.DiscoverResult:
				r.Capabilities.AddExtension(skills.ExtensionID, nil)
			case *mcp.InitializeResult:
				r.Capabilities.AddExtension(skills.ExtensionID, nil)
			}
			return result, nil
		}
	})
	return nil
}
