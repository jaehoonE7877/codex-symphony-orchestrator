package workflow

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Document is the parsed workflow source of truth.
type Document struct {
	Path           string
	RawConfig      map[string]any
	PromptTemplate string
	Hash           string
	ModTime        time.Time
}

func Load(path string) (Document, error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return Document{}, fmt.Errorf("resolve workflow path: %w", err)
	}

	info, err := os.Stat(absPath)
	if err != nil {
		return Document{}, fmt.Errorf("stat workflow: %w", err)
	}

	raw, err := os.ReadFile(absPath)
	if err != nil {
		return Document{}, fmt.Errorf("read workflow: %w", err)
	}

	frontMatter, body, hasFrontMatter, err := SplitFrontMatter(string(raw))
	if err != nil {
		return Document{}, err
	}

	configMap := map[string]any{}
	if hasFrontMatter && strings.TrimSpace(frontMatter) != "" {
		if err := yaml.Unmarshal([]byte(frontMatter), &configMap); err != nil {
			return Document{}, fmt.Errorf("workflow front matter parse error: %w", err)
		}
		if configMap == nil {
			configMap = map[string]any{}
		}
	}

	sum := sha256.Sum256(raw)
	return Document{
		Path:           absPath,
		RawConfig:      configMap,
		PromptTemplate: strings.TrimSpace(body),
		Hash:           hex.EncodeToString(sum[:]),
		ModTime:        info.ModTime().UTC(),
	}, nil
}

// SplitFrontMatter parses optional YAML front matter from Markdown content.
func SplitFrontMatter(content string) (frontMatter string, body string, hasFrontMatter bool, err error) {
	lines := strings.SplitAfter(content, "\n")
	if len(lines) == 0 {
		return "", "", false, nil
	}

	if strings.TrimRight(lines[0], "\r\n") != "---" {
		return "", content, false, nil
	}

	var frontBuilder strings.Builder
	for index := 1; index < len(lines); index++ {
		line := lines[index]
		if strings.TrimRight(line, "\r\n") == "---" {
			return frontBuilder.String(), strings.Join(lines[index+1:], ""), true, nil
		}
		frontBuilder.WriteString(line)
	}

	return "", "", false, fmt.Errorf("workflow front matter parse error: unterminated front matter block")
}
