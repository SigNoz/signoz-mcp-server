package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/SigNoz/signoz-mcp-server/internal/docs"
)

const output = "assets/redirects.json"

func main() {
	snapshot, err := docs.LoadEmbeddedCorpus()
	if err != nil {
		log.Fatal(err)
	}

	// Recheck old links even after the website updates its internal references.
	data, err := os.ReadFile(output)
	if err != nil {
		log.Fatal(err)
	}
	var candidates map[string]string
	if err := json.Unmarshal(data, &candidates); err != nil {
		log.Fatal(err)
	}
	indexed := make(map[string]string)
	link := regexp.MustCompile(`\]\(((?:https://signoz\.io)?/docs/[a-zA-Z0-9_./-]+)(?:[?#][^)]*)?\)`)
	for _, page := range snapshot.Pages {
		indexed[htmlURL(page.URL)] = page.URL
		for _, match := range link.FindAllStringSubmatch(page.BodyMarkdown, -1) {
			candidates[htmlURL(match[1])] = ""
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	redirects := make(map[string]string)
	for source := range candidates {
		if source == "" || indexed[source] != "" || htmlURL(source) != source {
			continue
		}
		target, err := resolve(ctx, source)
		if err != nil {
			log.Fatal(err)
		}
		if page := indexed[target]; page != "" {
			redirects[source] = page
		} else {
			log.Printf("WARN: no permanent redirect to an indexed document for %s", source)
		}
	}
	data, err = json.MarshalIndent(redirects, "", "  ")
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(output, append(data, '\n'), 0o644); err != nil {
		log.Fatal(err)
	}
}

func htmlURL(raw string) string {
	u, ok := docs.CanonicalDocURL(raw)
	if !ok || !strings.HasPrefix(u, "https://signoz.io/docs/") {
		return ""
	}
	return strings.TrimSuffix(strings.TrimSuffix(u, ".md"), "/") + "/"
}

func resolve(ctx context.Context, source string) (string, error) {
	client := http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			status := req.Response.StatusCode
			if len(via) >= 5 || htmlURL(req.URL.String()) == "" ||
				(status != http.StatusMovedPermanently && status != http.StatusPermanentRedirect) {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, source, nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	_ = resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		return htmlURL(resp.Request.URL.String()), nil
	case http.StatusNotFound, http.StatusGone:
		return "", nil
	default:
		return "", fmt.Errorf("checking %s: %s", source, resp.Status)
	}
}
