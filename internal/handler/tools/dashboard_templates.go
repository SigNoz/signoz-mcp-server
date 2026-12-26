package tools

import (
	_ "embed"
	"encoding/json"
	"strings"
)

//go:embed dashboard_templates.json
var dashboardTemplateCatalogJSON []byte

type dashboardTemplateEntry struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Path        string   `json:"path"`
	Keywords    []string `json:"keywords"`
	Description string   `json:"description"`
	Category    string   `json:"category"`
}

var dashboardTemplateCatalog []dashboardTemplateEntry

func init() {
	if err := json.Unmarshal(dashboardTemplateCatalogJSON, &dashboardTemplateCatalog); err != nil {
		// A malformed embedded catalog must not prevent the tool from loading.
		dashboardTemplateCatalog = nil
	}
}

// Each word can scan the whole catalog, even with an unverified API key.
const maxTemplateSearchTextRunes = 2048

func searchDashboardTemplates(searchText string) []dashboardTemplateEntry {
	words := strings.Fields(strings.ToLower(searchText))
	out := make([]dashboardTemplateEntry, 0, len(dashboardTemplateCatalog))
	for _, entry := range dashboardTemplateCatalog {
		// Words contain no spaces, so a match cannot straddle two fields.
		text := strings.ToLower(strings.Join(append([]string{entry.ID, entry.Title, entry.Path, entry.Category, entry.Description}, entry.Keywords...), " "))
		if containsAllWords(text, words) {
			out = append(out, entry)
		}
	}
	return out
}

func containsAllWords(text string, words []string) bool {
	for _, word := range words {
		if !strings.Contains(text, word) {
			return false
		}
	}
	return true
}
