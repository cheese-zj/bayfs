package workspace

import (
	"bufio"
	"os"
	"path"
	"path/filepath"
	"strings"
)

var defaultIgnorePatterns = []string{
	".agentdrive",
	".agentdriveignore",
	".git",
	".DS_Store",
	"._*",
	".Spotlight-V100",
	".Trashes",
	"node_modules",
	"__pycache__",
	"*.tmp",
}

// IgnoreMatcher checks whether a workspace-relative path should be ignored.
type IgnoreMatcher struct {
	patterns []string
}

// LoadIgnoreMatcher loads built-in defaults plus optional .agentdriveignore rules.
func LoadIgnoreMatcher(rootDir string) *IgnoreMatcher {
	m := &IgnoreMatcher{
		patterns: append([]string(nil), defaultIgnorePatterns...),
	}
	f, err := os.Open(filepath.Join(rootDir, ".agentdriveignore"))
	if err != nil {
		return m
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimSuffix(line, "/")
		m.patterns = append(m.patterns, line)
	}
	return m
}

// Match returns true if relPath (slash-separated, relative to workspace root) matches an ignore rule.
func (m *IgnoreMatcher) Match(relPath string) bool {
	relPath = strings.Trim(filepath.ToSlash(relPath), "/")
	if relPath == "" {
		return false
	}
	segments := strings.Split(relPath, "/")
	for _, pat := range m.patterns {
		if strings.Contains(pat, "/") {
			if ok, _ := path.Match(pat, relPath); ok {
				return true
			}
			if strings.HasPrefix(relPath, pat+"/") || relPath == pat {
				return true
			}
			continue
		}
		for _, seg := range segments {
			if ok, _ := path.Match(pat, seg); ok {
				return true
			}
		}
	}
	return false
}
