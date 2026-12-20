package mcp_server

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/SigNoz/signoz-mcp-server/internal/config"
	"github.com/SigNoz/signoz-mcp-server/internal/handler/tools"
	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

const skillsExtension = "io.modelcontextprotocol/skills"

func TestSkillsManifestsVerifyEveryRead(t *testing.T) {
	handler := pagedHTTPHandler(t, officialSDKPageSize)
	registered := func(kind, key string) map[string]bool {
		t.Helper()
		response := modernProductionCall(t, handler, 1, kind+"/list", "", nil)
		items := rpcResult(t, kind+"/list", response.wire)[kind].([]any)
		names := make(map[string]bool, len(items))
		for _, item := range items {
			names[item.(map[string]any)[key].(string)] = true
		}
		return names
	}
	guides := registered("resources", "uri")
	toolNames := registered("tools", "name")
	call := func(method, uri string) map[string]any {
		t.Helper()
		fields := map[string]any{}
		if uri != "" {
			fields["uri"] = uri
		}
		name := ""
		if method == "resources/read" {
			name = uri
		}
		response := modernProductionCall(t, handler, 1, method, name, fields)
		assertModernResultEnvelope(t, response, true)
		return rpcResult(t, method, response.wire)
	}

	seen := map[string]bool{}
	for _, item := range call("skills/list", "")["skills"].([]any) {
		skill := item.(map[string]any)
		uri := skill["uri"].(string)
		meta := skill["frontmatter"].(map[string]any)
		name := meta["name"].(string)
		require.True(t, strings.HasSuffix(uri, "/"+name+"/SKILL.md"), "skill name must match its directory: %s", uri)
		require.False(t, seen[name], "duplicate skill %s", name)
		seen[name] = true
		require.Equal(t, skill, call("skills/get", uri)["skill"], "direct discovery of %s", name)

		files := map[string]bool{}
		for _, raw := range skill["resources"].([]any) {
			file := raw.(map[string]any)
			path := file["uri"].(string)
			require.True(t, strings.HasPrefix(path, strings.TrimSuffix(uri, "SKILL.md")), "%s escapes %s", path, name)
			require.False(t, guides[path], "skill file leaked into resources/list: %s", path)
			require.False(t, files[path], "duplicate file %s", path)
			files[path] = true
			contents := call("resources/read", path)["contents"].([]any)
			require.Len(t, contents, 1, path)
			content := contents[0].(map[string]any)
			require.Equal(t, path, content["uri"])
			require.Equal(t, "text/markdown", content["mimeType"], path)
			text := content["text"].(string)
			require.Equal(t, file["size"], float64(len(text)), path)
			require.Equal(t, file["digest"], fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(text))), path)
			for _, tool := range advertisedToolNamePattern.FindAllString(text, -1) {
				require.True(t, toolNames[tool], "%s refers to an unavailable tool %s", path, tool)
			}
			for _, guide := range advertisedResourceURIs(text) {
				if guide != "signoz://" {
					require.True(t, guides[guide], "%s refers to an unavailable guide %s", path, guide)
				}
			}
			if path == uri {
				var header map[string]any
				parts := strings.SplitN(text, "---", 3)
				require.Len(t, parts, 3, path)
				require.NoError(t, yaml.Unmarshal([]byte(parts[1]), &header), path)
				require.Equal(t, header, meta, path)
			}
		}
		require.True(t, files[uri], "missing entry file for %s", name)
	}
	require.True(t, seen["signoz-generating-queries"], "direct users need the query workflow")
	for _, local := range []string{"signoz-mcp-setup", "signoz-migrating-datadog-dashboards", "signoz-migrating-datadog-monitors"} {
		require.False(t, seen[local], "%s requires local installation", local)
	}
}

func TestSkillsRejectStaleOrUnlistedFiles(t *testing.T) {
	handler := pagedHTTPHandler(t, officialSDKPageSize)
	list := modernProductionCall(t, handler, 1, "skills/list", "", nil)
	item := rpcResult(t, "skills/list", list.wire)["skills"].([]any)[0].(map[string]any)
	uri := item["uri"].(string)
	stale := strings.Replace(uri, "skill://signoz/", "skill://signoz/old/", 1)
	response := modernProductionCall(t, handler, 2, "skills/list", "", map[string]any{"cursor": "invalid"})
	requireProtocolError(t, response, http.StatusBadRequest, 2, -32602, "cursor")
	for _, path := range []string{stale, uri + "?v=2", uri + "/../SKILL.md", strings.TrimSuffix(uri, "SKILL.md") + "evals/evals.json"} {
		get := modernProductionCall(t, handler, 3, "skills/get", "", map[string]any{"uri": path})
		requireProtocolError(t, get, http.StatusBadRequest, 3, -32602, "skills/list")
		read := modernProductionCall(t, handler, 4, "resources/read", path, map[string]any{"uri": path})
		requireProtocolError(t, read, http.StatusBadRequest, 4, -32602, "skills/list")
	}
}

func TestSkillsOptOutIsRequestScoped(t *testing.T) {
	handler := pagedHTTPHandler(t, officialSDKPageSize)
	list := modernProductionCall(t, handler, 1, "skills/list", "", nil)
	first := rpcResult(t, "skills/list", list.wire)["skills"].([]any)[0].(map[string]any)
	uri := first["uri"].(string)
	for _, optOut := range []string{"header", "query"} {
		t.Run(optOut, func(t *testing.T) {
			off := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if optOut == "header" {
					r.Header.Set("X-SigNoz-MCP-Skills", "off")
				} else {
					r.URL.RawQuery = "skills=false"
					r.Header.Set("X-SigNoz-MCP-Skills", "on")
				}
				handler.ServeHTTP(w, r)
			})
			for _, modern := range []bool{false, true} {
				client := httpDiscoveryClient{handler: off, modern: modern, caps: map[string]any{}}
				var discovery map[string]any
				if modern {
					discovery = client.post(t, "server/discover", "", map[string]any{})
				} else {
					discovery = client.post(t, "initialize", "", initializeParams(nil))
				}
				caps := discovery["capabilities"].(map[string]any)
				require.NotContains(t, caps["extensions"], skillsExtension)
				require.Contains(t, caps["extensions"], "io.modelcontextprotocol/ui")
			}
			for _, method := range []string{"skills/list", "skills/get"} {
				res := modernProductionCall(t, off, 2, method, "", map[string]any{"uri": uri})
				requireProtocolError(t, res, http.StatusNotFound, 2, -32601, method)
			}
			read := modernProductionCall(t, off, 3, "resources/read", uri, map[string]any{"uri": uri})
			requireProtocolError(t, read, http.StatusBadRequest, 3, -32602, "")
			tools := modernProductionCall(t, off, 4, "tools/list", "", nil)
			require.NotEmpty(t, rpcResult(t, "tools/list", tools.wire)["tools"])
			const guide = "signoz://alert/instructions"
			guideRead := modernProductionCall(t, off, 5, "resources/read", guide, map[string]any{"uri": guide})
			require.NotEmpty(t, rpcResult(t, "resources/read", guideRead.wire)["contents"])

			discover := modernProductionCall(t, handler, 6, "server/discover", "", nil)
			caps := rpcResult(t, "server/discover", discover.wire)["capabilities"].(map[string]any)
			require.Contains(t, caps["extensions"], skillsExtension)
			enabled := modernProductionCall(t, handler, 7, "skills/get", "", map[string]any{"uri": uri})
			require.Equal(t, first, rpcResult(t, "skills/get", enabled.wire)["skill"])
		})
	}
}

func TestSkillsRequireAuthenticationBeforeReadingPreferences(t *testing.T) {
	cfg := &config.Config{TransportMode: "http", URL: "https://example.invalid", MaxRequestBytes: 4 << 20}
	logger := logpkg.New("error")
	m := NewMCPServer(logger, tools.NewHandler(logger, cfg), cfg, nil, nil)
	handler := m.buildHTTP(m.newSDKServer()).Handler
	body := protocolRequestJSON(t, 1, "skills/list", modernParams(nil, nil))
	headers := modernHeaders("skills/list", "")
	headers.Set("X-SigNoz-MCP-Skills", "invalid")
	require.Equal(t, http.StatusUnauthorized, protocolPOST(t, handler, body, headers).status)
	headers.Set("SIGNOZ-API-KEY", "dummy-test-key")
	invalid := protocolPOST(t, handler, body, headers)
	require.Equal(t, http.StatusBadRequest, invalid.status)
	require.Contains(t, string(invalid.body), "X-SigNoz-MCP-Skills")
}

func TestSkillsProcessOptOutAppliesToStdio(t *testing.T) {
	t.Setenv("MCP_SKILLS_ENABLED", "false")
	cfg, err := config.LoadConfig()
	require.NoError(t, err)
	logger := logpkg.New("error")
	m := NewMCPServer(logger, tools.NewHandler(logger, cfg), cfg, nil, nil)
	s := m.newSDKServer()
	m.registerHandlers(s)
	session := newRawIOProtocolSession(t, s)
	discover := session.send(protocolRequestJSON(t, 1, "server/discover", modernParams(nil, nil)), true)
	caps := rpcResult(t, "server/discover", discover)["capabilities"].(map[string]any)
	require.NotContains(t, caps["extensions"], skillsExtension)
	list := session.send(protocolRequestJSON(t, 2, "skills/list", modernParams(nil, nil)), true)
	require.Equal(t, float64(-32601), list["error"].(map[string]any)["code"])
}

func TestSkillsDiscoveryAcrossTransports(t *testing.T) {
	m, s := seriesServer(t)
	handler := m.buildHTTP(s).Handler
	for _, modern := range []bool{false, true} {
		era := legacyProtocolVersion
		if modern {
			era = modernProtocolVersion
		}
		for _, transport := range []string{"stdio", "http"} {
			t.Run(transport+"/"+era, func(t *testing.T) {
				caps := map[string]any{}
				var call func(string, map[string]any) map[string]any
				var initialized func()
				if transport == "stdio" {
					c := newStdioDiscoveryClient(t, m, s, modern, caps)
					call = func(method string, fields map[string]any) map[string]any { return c.call(t, method, fields) }
					initialized = func() { c.session.send(`{"jsonrpc":"2.0","method":"notifications/initialized","params":{}}`, false) }
				} else {
					c := httpDiscoveryClient{handler: handler, modern: modern, caps: caps}
					call = func(method string, fields map[string]any) map[string]any {
						name := ""
						if method == "resources/read" {
							name = fields["uri"].(string)
						}
						return c.post(t, method, name, fields)
					}
					initialized = func() {
						r := protocolPOST(t, handler, `{"jsonrpc":"2.0","method":"notifications/initialized","params":{}}`, http.Header{"Mcp-Protocol-Version": {era}})
						require.Equal(t, http.StatusAccepted, r.status)
					}
				}
				var discover map[string]any
				if modern {
					discover = call("server/discover", map[string]any{})
				} else {
					discover = call("initialize", initializeParams(caps))
					initialized()
				}
				extensions := discover["capabilities"].(map[string]any)["extensions"].(map[string]any)
				require.Equal(t, map[string]any{}, extensions[skillsExtension], "skills must work before a client declares support")
				list := call("skills/list", map[string]any{})["skills"].([]any)
				require.NotEmpty(t, list)
				uri := list[0].(map[string]any)["uri"]
				get := call("skills/get", map[string]any{"uri": uri})
				require.Equal(t, list[0], get["skill"])
				read := call("resources/read", map[string]any{"uri": uri})
				require.NotEmpty(t, read["contents"].([]any)[0].(map[string]any)["text"])
			})
		}
	}
}
