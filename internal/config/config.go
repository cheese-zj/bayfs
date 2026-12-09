package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	CurrentVersion = 1

	EnvConfigDir = "AGENTDRIVE_CONFIG_DIR"
	EnvDataDir   = "AGENTDRIVE_DATA_DIR"
	EnvCacheDir  = "AGENTDRIVE_CACHE_DIR"

	DefaultRootFolderName = "AgentDrive"
)

// ScopeMode controls which Google Drive OAuth scope an account requests.
type ScopeMode string

const (
	// ModeAgentDisk uses drive.file (non-sensitive scope, isolated to app-created files/folders).
	ModeAgentDisk ScopeMode = "agent-disk"
	// ModeReadOnly uses drive.readonly (read entire existing Drive).
	ModeReadOnly ScopeMode = "readonly"
	// ModeFull uses full drive scope (read/write entire existing Drive, still guarded locally).
	ModeFull ScopeMode = "full"
)

// AccessMode enforces local read-only vs read-write policy regardless of OAuth scope.
type AccessMode string

const (
	AccessRW AccessMode = "rw"
	AccessRO AccessMode = "ro"
)

// ClientEntry represents an imported Google Desktop App OAuth client JSON file.
type ClientEntry struct {
	Name       string    `json:"name"`
	FilePath   string    `json:"file_path"`
	ClientID   string    `json:"client_id"`
	ProjectID  string    `json:"project_id,omitempty"`
	ImportedAt time.Time `json:"imported_at"`
}

// Account represents a connected Google Drive profile.
type Account struct {
	Name           string     `json:"name"`
	Email          string     `json:"email,omitempty"`
	ClientName     string     `json:"client_name"`
	Mode           ScopeMode  `json:"mode"`
	Access         AccessMode `json:"access"`
	RootFolderID   string     `json:"root_folder_id,omitempty"`
	RootFolderName string     `json:"root_folder_name,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
}

// Config is persisted in <configDir>/config.json.
type Config struct {
	Version        int                    `json:"version"`
	DefaultAccount string                 `json:"default_account,omitempty"`
	DefaultClient  string                 `json:"default_client,omitempty"`
	Clients        map[string]ClientEntry `json:"clients"`
	Accounts       map[string]Account     `json:"accounts"`
}

// Paths holds resolved XDG/override directories for agentdrive.
type Paths struct {
	ConfigDir string
	DataDir   string
	CacheDir  string
}

var namePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,47}$`)

// DefaultPaths resolves configuration and data directories respecting env overrides and XDG conventions.
func DefaultPaths() (Paths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Paths{}, fmt.Errorf("resolve home directory: %w", err)
	}

	cfgDir := strings.TrimSpace(os.Getenv(EnvConfigDir))
	if cfgDir == "" {
		if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
			cfgDir = filepath.Join(xdg, "agentdrive")
		} else {
			cfgDir = filepath.Join(home, ".config", "agentdrive")
		}
	}

	dataDir := strings.TrimSpace(os.Getenv(EnvDataDir))
	if dataDir == "" {
		if xdg := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdg != "" {
			dataDir = filepath.Join(xdg, "agentdrive")
		} else {
			dataDir = filepath.Join(home, ".local", "share", "agentdrive")
		}
	}

	cacheDir := strings.TrimSpace(os.Getenv(EnvCacheDir))
	if cacheDir == "" {
		if xdg := strings.TrimSpace(os.Getenv("XDG_CACHE_HOME")); xdg != "" {
			cacheDir = filepath.Join(xdg, "agentdrive")
		} else if userCache, err := os.UserCacheDir(); err == nil && userCache != "" {
			cacheDir = filepath.Join(userCache, "agentdrive")
		} else {
			cacheDir = filepath.Join(home, ".cache", "agentdrive")
		}
	}

	return Paths{
		ConfigDir: cfgDir,
		DataDir:   dataDir,
		CacheDir:  cacheDir,
	}, nil
}

func (p Paths) ConfigFile() string {
	return filepath.Join(p.ConfigDir, "config.json")
}

func (p Paths) ClientsDir() string {
	return filepath.Join(p.ConfigDir, "clients")
}

func (p Paths) ClientFile(name string) string {
	return filepath.Join(p.ClientsDir(), name+".json")
}

func (p Paths) TokensDir() string {
	return filepath.Join(p.ConfigDir, "tokens")
}

func (p Paths) TokenFile(account string) string {
	return filepath.Join(p.TokensDir(), account+".json")
}

func (p Paths) FileProviderTokenFile() string {
	return filepath.Join(p.ConfigDir, "fp-bridge.token")
}

func (p Paths) IndexDB() string {
	return filepath.Join(p.DataDir, "index.db")
}

func (p Paths) JournalsDir() string {
	return filepath.Join(p.DataDir, "journals")
}

func (p Paths) MountCacheDir() string {
	if strings.TrimSpace(p.CacheDir) != "" {
		return filepath.Join(p.CacheDir, "mount")
	}
	return filepath.Join(p.DataDir, "mount-cache")
}

func (p Paths) EnsureDirs() error {
	dirs := []struct {
		path string
		perm os.FileMode
	}{
		{p.ConfigDir, 0o700},
		{p.ClientsDir(), 0o700},
		{p.TokensDir(), 0o700},
		{p.DataDir, 0o700},
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d.path, d.perm); err != nil {
			return fmt.Errorf("create directory %s: %w", d.path, err)
		}
	}
	return nil
}

// ValidateName checks that an account or OAuth client alias is safe for filenames and CLI flags.
func ValidateName(name string) error {
	if !namePattern.MatchString(name) {
		return fmt.Errorf("invalid name %q: use 1-48 letters, digits, hyphens, or underscores (starting with a letter or digit)", name)
	}
	return nil
}

// ParseScopeMode validates and normalises a ScopeMode flag value.
func ParseScopeMode(raw string) (ScopeMode, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", string(ModeAgentDisk):
		return ModeAgentDisk, nil
	case string(ModeReadOnly), "ro":
		return ModeReadOnly, nil
	case string(ModeFull):
		return ModeFull, nil
	default:
		return "", fmt.Errorf("unknown mode %q: expected agent-disk, readonly, or full", raw)
	}
}

// DefaultAccessForMode returns the safe default local access policy for a scope mode.
func DefaultAccessForMode(mode ScopeMode) AccessMode {
	if mode == ModeReadOnly {
		return AccessRO
	}
	return AccessRW
}

// OAuthScopesForMode returns the Google Drive OAuth2 scopes required for the given mode.
func OAuthScopesForMode(mode ScopeMode) ([]string, error) {
	switch mode {
	case ModeAgentDisk:
		return []string{"https://www.googleapis.com/auth/drive.file"}, nil
	case ModeReadOnly:
		return []string{"https://www.googleapis.com/auth/drive.readonly"}, nil
	case ModeFull:
		return []string{"https://www.googleapis.com/auth/drive"}, nil
	default:
		return nil, fmt.Errorf("unsupported mode %q", mode)
	}
}

// NewEmpty returns an initialised empty Config.
func NewEmpty() *Config {
	return &Config{
		Version:  CurrentVersion,
		Clients:  make(map[string]ClientEntry),
		Accounts: make(map[string]Account),
	}
}

// Load reads config.json from paths, returning an empty Config if it does not exist yet.
func Load(paths Paths) (*Config, error) {
	data, err := os.ReadFile(paths.ConfigFile())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return NewEmpty(), nil
		}
		return nil, fmt.Errorf("read config: %w", err)
	}
	cfg := NewEmpty()
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", paths.ConfigFile(), err)
	}
	if cfg.Clients == nil {
		cfg.Clients = make(map[string]ClientEntry)
	}
	if cfg.Accounts == nil {
		cfg.Accounts = make(map[string]Account)
	}
	if cfg.Version == 0 {
		cfg.Version = CurrentVersion
	}
	return cfg, nil
}

// Save writes config.json atomically with 0600 permissions.
func Save(paths Paths, cfg *Config) error {
	if err := paths.EnsureDirs(); err != nil {
		return err
	}
	cfg.Version = CurrentVersion
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	data = append(data, '\n')

	f, err := os.CreateTemp(filepath.Dir(paths.ConfigFile()), ".config-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp config: %w", err)
	}
	tmp := f.Name()
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return fmt.Errorf("chmod temp config: %w", err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return fmt.Errorf("write temp config: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("close temp config: %w", err)
	}
	if err := os.Rename(tmp, paths.ConfigFile()); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("replace config: %w", err)
	}
	return nil
}

// ResolveAccount returns the requested account or falls back to DefaultAccount.
func (c *Config) ResolveAccount(name string) (Account, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = c.DefaultAccount
	}
	if name == "" {
		if len(c.Accounts) == 1 {
			for _, acct := range c.Accounts {
				return acct, nil
			}
		}
		return Account{}, errors.New("no account specified and no default account configured; run `agentdrive auth login <name>`")
	}
	acct, ok := c.Accounts[name]
	if !ok {
		return Account{}, fmt.Errorf("account %q not found; run `agentdrive accounts` to see configured accounts", name)
	}
	return acct, nil
}

// ResolveClient returns the requested OAuth client or falls back to DefaultClient.
func (c *Config) ResolveClient(name string) (ClientEntry, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = c.DefaultClient
	}
	if name == "" {
		if len(c.Clients) == 1 {
			for _, cl := range c.Clients {
				return cl, nil
			}
		}
		return ClientEntry{}, errors.New("no OAuth client configured; run `agentdrive auth setup` first")
	}
	cl, ok := c.Clients[name]
	if !ok {
		return ClientEntry{}, fmt.Errorf("OAuth client %q not found; run `agentdrive auth setup`", name)
	}
	return cl, nil
}

// SortedAccountNames returns configured account names in deterministic alphabetical order.
func (c *Config) SortedAccountNames() []string {
	names := make([]string, 0, len(c.Accounts))
	for k := range c.Accounts {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

// RequireWrite verifies that an account permits mutating operations.
func (a Account) RequireWrite() error {
	if a.Access != AccessRW || a.Mode == ModeReadOnly {
		return fmt.Errorf("account %q is read-only (mode=%s, access=%s); refusing mutating operation", a.Name, a.Mode, a.Access)
	}
	return nil
}
