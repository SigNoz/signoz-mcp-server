// Package skills serves the reviewed Agent Skills snapshot shipped with the server.
package skills

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"fmt"
	"io/fs"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

//go:embed all:assets
var assets embed.FS

const (
	ExtensionID = "io.modelcontextprotocol/skills"
	// Interoperability limits in the MCP Skills extension, per skill.
	maxFiles = 512
	maxBytes = 16 << 20
)

type Resource struct {
	URI    string `json:"uri"`
	Digest string `json:"digest"`
	Size   int    `json:"size"`
}

type Skill struct {
	URI         string         `json:"uri"`
	Frontmatter map[string]any `json:"frontmatter"`
	Resources   []Resource     `json:"resources"`
}

type Catalog struct {
	Skills []Skill
	files  map[string]string
}

// Embedded builds one immutable catalog for all requests and transports.
var Embedded = sync.OnceValues(func() (*Catalog, error) {
	root, err := fs.Sub(assets, "assets")
	if err != nil {
		return nil, err
	}
	return load(root)
})

func (c *Catalog) Get(uri string) (Skill, bool) {
	for _, skill := range c.Skills {
		if skill.URI == uri {
			return skill, true
		}
	}
	return Skill{}, false
}

// Read only resolves exact manifest URIs. No client path reaches the filesystem.
func (c *Catalog) Read(uri string) (string, bool) {
	text, ok := c.files[uri]
	return text, ok
}

func load(root fs.FS) (*Catalog, error) {
	dirs, err := fs.ReadDir(root, ".")
	if err != nil {
		return nil, err
	}
	c := &Catalog{files: make(map[string]string)}
	for _, dir := range dirs {
		if !dir.IsDir() {
			continue
		}
		skill, err := c.add(root, dir.Name())
		if err != nil {
			return nil, fmt.Errorf("skill %s: %w", dir.Name(), err)
		}
		c.Skills = append(c.Skills, skill)
	}
	if len(c.Skills) == 0 {
		return nil, fmt.Errorf("empty skills snapshot")
	}
	return c, nil
}

var (
	skillName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	fileName  = regexp.MustCompile(`^([a-zA-Z0-9_-]+/)*[a-zA-Z0-9_.-]+\.md$`)
)

func (c *Catalog) add(root fs.FS, name string) (Skill, error) {
	if len(name) > 64 || !skillName.MatchString(name) {
		return Skill{}, fmt.Errorf("invalid skill directory name")
	}
	var skill Skill
	var total int
	revision := sha256.New()
	files := make(map[string]string)
	err := fs.WalkDir(root, name, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		rel := strings.TrimPrefix(path, name+"/")
		if !fileName.MatchString(rel) || !entry.Type().IsRegular() {
			return fmt.Errorf("unsupported file %s", rel)
		}
		data, err := fs.ReadFile(root, path)
		if err != nil {
			return err
		}
		total += len(data)
		if len(files) >= maxFiles || total > maxBytes {
			return fmt.Errorf("exceeds %d files or %d bytes", maxFiles, maxBytes)
		}
		if len(data) == 0 || !utf8.Valid(data) {
			return fmt.Errorf("expected non-empty UTF-8 in %s", rel)
		}
		if rel == "SKILL.md" {
			skill.Frontmatter, err = frontmatter(name, data)
			if err != nil {
				return err
			}
		}
		digest := fmt.Sprintf("sha256:%x", sha256.Sum256(data))
		_, _ = fmt.Fprintf(revision, "%s\x00%s\n", rel, digest)
		skill.Resources = append(skill.Resources, Resource{URI: rel, Digest: digest, Size: len(data)})
		files[rel] = string(data)
		return nil
	})
	if err != nil {
		return Skill{}, err
	}
	if skill.Frontmatter == nil {
		return Skill{}, fmt.Errorf("missing SKILL.md")
	}

	// Changing one file invalidates only its skill. An old replica cannot
	// accidentally serve a different revision under a client's approved URI.
	prefix := fmt.Sprintf("skill://signoz/%x/%s/", revision.Sum(nil), name)
	skill.URI = prefix + "SKILL.md"
	for i, resource := range skill.Resources {
		uri := prefix + resource.URI
		skill.Resources[i].URI = uri
		c.files[uri] = files[resource.URI]
	}
	return skill, nil
}

func frontmatter(name string, data []byte) (map[string]any, error) {
	body, start := bytes.CutPrefix(data, []byte("---\n"))
	end := bytes.Index(body, []byte("\n---\n"))
	if !start || end < 0 {
		return nil, fmt.Errorf("missing SKILL.md frontmatter")
	}
	var fields map[string]any
	// Include the last newline so YAML folded and literal scalars preserve it.
	if err := yaml.Unmarshal(body[:end+1], &fields); err != nil {
		return nil, fmt.Errorf("parse SKILL.md frontmatter: %w", err)
	}
	description, _ := fields["description"].(string)
	if fields["name"] != name || strings.TrimSpace(description) == "" || utf8.RuneCountInString(description) > 1024 {
		return nil, fmt.Errorf("SKILL.md must match its directory and have a description of 1 to 1024 characters")
	}
	for key := range fields {
		switch key {
		case "name", "description":
		case "metadata":
			metadata, ok := fields[key].(map[string]any)
			if !ok {
				return nil, fmt.Errorf("SKILL.md metadata must be a mapping")
			}
			for k, v := range metadata {
				if _, ok := v.(string); !ok {
					return nil, fmt.Errorf("SKILL.md metadata.%s must be a string", k)
				}
			}
		default:
			return nil, fmt.Errorf("review unsupported SKILL.md field %q", key)
		}
	}
	return fields, nil
}
