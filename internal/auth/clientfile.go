package auth

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/cheese-zj/agentdrive/internal/config"
)

type rawGoogleClientJSON struct {
	Installed *rawClientFields `json:"installed"`
	Web       *rawClientFields `json:"web"`
}

type rawClientFields struct {
	ClientID     string   `json:"client_id"`
	ClientSecret string   `json:"client_secret"`
	ProjectID    string   `json:"project_id"`
	AuthURI      string   `json:"auth_uri"`
	TokenURI     string   `json:"token_uri"`
	RedirectURIs []string `json:"redirect_uris"`
}

// ValidatedClient holds parsed fields from a Desktop App Google OAuth JSON file.
type ValidatedClient struct {
	ClientID     string
	ClientSecret string
	ProjectID    string
	RawBytes     []byte
}

// ParseDesktopClientJSON validates a downloaded Google Cloud client_secret_*.json file.
func ParseDesktopClientJSON(raw []byte) (*ValidatedClient, error) {
	var doc rawGoogleClientJSON
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("file is not valid JSON: %w", err)
	}
	if doc.Installed == nil {
		if doc.Web != nil {
			return nil, errors.New("this JSON is a 'Web application' OAuth client, not a 'Desktop app' client; create a 'Desktop app' OAuth client in Google Cloud Console and download its JSON instead")
		}
		return nil, errors.New("JSON does not contain an 'installed' Desktop App OAuth client block")
	}
	if strings.TrimSpace(doc.Installed.ClientID) == "" || strings.TrimSpace(doc.Installed.ClientSecret) == "" {
		return nil, errors.New("OAuth client JSON is missing client_id or client_secret")
	}
	return &ValidatedClient{
		ClientID:     strings.TrimSpace(doc.Installed.ClientID),
		ClientSecret: strings.TrimSpace(doc.Installed.ClientSecret),
		ProjectID:    strings.TrimSpace(doc.Installed.ProjectID),
		RawBytes:     raw,
	}, nil
}

// ImportClientJSON validates sourcePath and installs it under ~/.config/agentdrive/clients/<name>.json.
func ImportClientJSON(paths config.Paths, name, sourcePath string) (config.ClientEntry, error) {
	if err := config.ValidateName(name); err != nil {
		return config.ClientEntry{}, err
	}
	expanded, err := expandHomePath(sourcePath)
	if err != nil {
		return config.ClientEntry{}, err
	}
	raw, err := os.ReadFile(expanded)
	if err != nil {
		return config.ClientEntry{}, fmt.Errorf("read OAuth client file %s: %w", expanded, err)
	}
	parsed, err := ParseDesktopClientJSON(raw)
	if err != nil {
		return config.ClientEntry{}, err
	}
	if err := paths.EnsureDirs(); err != nil {
		return config.ClientEntry{}, err
	}

	dest := paths.ClientFile(name)
	if err := os.WriteFile(dest, parsed.RawBytes, 0o600); err != nil {
		return config.ClientEntry{}, fmt.Errorf("save OAuth client JSON: %w", err)
	}

	return config.ClientEntry{
		Name:       name,
		FilePath:   dest,
		ClientID:   parsed.ClientID,
		ProjectID:  parsed.ProjectID,
		ImportedAt: time.Now().UTC(),
	}, nil
}

// CandidateClientFile describes a detected client_secret_*.json file in ~/Downloads.
type CandidateClientFile struct {
	Path      string
	ModTime   time.Time
	ProjectID string
	ClientID  string
}

// FindClientSecretsInDownloads scans ~/Downloads for valid Desktop App client_secret_*.json files, newest first.
func FindClientSecretsInDownloads() []CandidateClientFile {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	return FindClientSecretsInDir(filepath.Join(home, "Downloads"))
}

// FindClientSecretsInDir scans dir for valid Desktop App client_secret_*.json files, newest first.
func FindClientSecretsInDir(dir string) []CandidateClientFile {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []CandidateClientFile
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasSuffix(name, ".json") || !strings.HasPrefix(name, "client_secret") {
			continue
		}
		full := filepath.Join(dir, name)
		raw, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		parsed, err := ParseDesktopClientJSON(raw)
		if err != nil {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, CandidateClientFile{
			Path:      full,
			ModTime:   info.ModTime(),
			ProjectID: parsed.ProjectID,
			ClientID:  parsed.ClientID,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].ModTime.After(out[j].ModTime)
	})
	return out
}

func expandHomePath(p string) (string, error) {
	p = strings.TrimSpace(p)
	// Strip single or double quotes often added when dragging a file into macOS Terminal.
	p = strings.Trim(p, `"'`)
	// Unescape backslash-escaped spaces from macOS drag-and-drop.
	p = strings.ReplaceAll(p, `\ `, " ")
	if p == "" {
		return "", errors.New("empty file path")
	}
	if strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		p = filepath.Join(home, p[2:])
	}
	return filepath.Abs(p)
}
