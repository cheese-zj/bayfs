package config

import (
	"fmt"
	"path"
	"strings"
)

// Target represents a parsed remote address such as:
//   - "personal:/datasets/report.csv"
//   - "personal:id:1AbCdEf"
//   - "/datasets/report.csv" (uses default account)
//   - "id:1AbCdEf" (uses default account)
//   - "personal:" or "personal:/" (account root)
type Target struct {
	Account string
	FileID  string
	Path    string // normalised slash path without leading slash; "" means root
}

// ParseTarget parses a remote target specification.
func ParseTarget(raw string, defaultAccount string) (Target, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return Target{Account: defaultAccount, Path: ""}, nil
	}

	// Explicit ID without account prefix: "id:<fileID>"
	if strings.HasPrefix(s, "id:") {
		id := strings.TrimSpace(strings.TrimPrefix(s, "id:"))
		if id == "" {
			return Target{}, fmt.Errorf("empty file ID in %q", raw)
		}
		return Target{Account: defaultAccount, FileID: id}, nil
	}

	// Check for "<account>:<rest>" syntax where account contains no slashes.
	if idx := strings.IndexByte(s, ':'); idx > 0 {
		prefix := s[:idx]
		rest := s[idx+1:]
		if !strings.ContainsAny(prefix, `/\`) {
			if strings.HasPrefix(rest, "id:") {
				id := strings.TrimSpace(strings.TrimPrefix(rest, "id:"))
				if id == "" {
					return Target{}, fmt.Errorf("empty file ID in %q", raw)
				}
				return Target{Account: prefix, FileID: id}, nil
			}
			return Target{Account: prefix, Path: CleanRemotePath(rest)}, nil
		}
	}

	return Target{Account: defaultAccount, Path: CleanRemotePath(s)}, nil
}

// CleanRemotePath normalises a Drive path to forward-slash relative form ("" for root).
func CleanRemotePath(p string) string {
	p = strings.ReplaceAll(strings.TrimSpace(p), `\`, "/")
	if p == "" || p == "/" || p == "." {
		return ""
	}
	cleaned := path.Clean("/" + p)
	cleaned = strings.TrimPrefix(cleaned, "/")
	if cleaned == "." {
		return ""
	}
	return cleaned
}

// Display returns a canonical human-readable remote target string.
func (t Target) Display() string {
	acct := t.Account
	if acct == "" {
		acct = "<default>"
	}
	if t.FileID != "" {
		return fmt.Sprintf("%s:id:%s", acct, t.FileID)
	}
	if t.Path == "" {
		return acct + ":/"
	}
	return fmt.Sprintf("%s:/%s", acct, t.Path)
}
