package workspace

import (
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

const (
	MetaDirName      = ".agentdrive"
	ManifestFileName = "workspace.json"
	BaselinesDirName = "baselines"
	ManifestVersion  = 1

	DefaultMaxPullBytes     int64 = 250 * 1024 * 1024 // 250 MB safety guard
	MaxBaselineSnapshotSize int64 = 2 * 1024 * 1024   // 2 MB text diff baseline cap
)

// TrackedFile records the synced baseline of a single file in a local workspace.
type TrackedFile struct {
	RemoteID     string    `json:"remote_id"`
	RemoteName   string    `json:"remote_name"`
	MimeType     string    `json:"mime_type"`
	ExportedMime string    `json:"exported_mime,omitempty"`
	ReadOnly     bool      `json:"read_only,omitempty"`
	RemoteMD5    string    `json:"remote_md5,omitempty"`
	RemoteMod    time.Time `json:"remote_mod,omitempty"`
	LocalSHA256  string    `json:"local_sha256,omitempty"`
	LocalMD5     string    `json:"local_md5,omitempty"`
	LocalSize    int64     `json:"local_size"`
	LocalMod     time.Time `json:"local_mod,omitempty"`
}

// Manifest is persisted at <workspace>/.agentdrive/workspace.json.
type Manifest struct {
	Version      int                    `json:"version"`
	Account      string                 `json:"account"`
	RemoteRootID string                 `json:"remote_root_id"`
	RemotePath   string                 `json:"remote_path"`
	UpdatedAt    time.Time              `json:"updated_at"`
	Files        map[string]TrackedFile `json:"files"`
}

// Workspace represents a bound local directory and its manifest.
type Workspace struct {
	RootDir  string
	Manifest *Manifest
}

func (w *Workspace) MetaDir() string {
	return filepath.Join(w.RootDir, MetaDirName)
}

func (w *Workspace) ManifestPath() string {
	return filepath.Join(w.MetaDir(), ManifestFileName)
}

func (w *Workspace) BaselinesDir() string {
	return filepath.Join(w.MetaDir(), BaselinesDirName)
}

func (w *Workspace) BaselinePath(relPath string) string {
	sum := sha256.Sum256([]byte(relPath))
	return filepath.Join(w.BaselinesDir(), hex.EncodeToString(sum[:16]))
}

// Bind initialises a local directory as an agentdrive workspace bound to a remote folder.
func Bind(dir, account, remoteRootID, remotePath string, force bool) (*Workspace, error) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(absDir, 0o755); err != nil {
		return nil, fmt.Errorf("create workspace dir: %w", err)
	}

	ws := &Workspace{
		RootDir: absDir,
		Manifest: &Manifest{
			Version:      ManifestVersion,
			Account:      account,
			RemoteRootID: remoteRootID,
			RemotePath:   remotePath,
			UpdatedAt:    time.Now().UTC(),
			Files:        make(map[string]TrackedFile),
		},
	}

	if !force {
		if _, err := os.Stat(ws.ManifestPath()); err == nil {
			return nil, fmt.Errorf("directory %s is already bound to a workspace (pass --force to rebind)", absDir)
		}
	}
	if err := ws.Save(); err != nil {
		return nil, err
	}
	return ws, nil
}

// Load reads a workspace manifest directly from dir.
func Load(dir string) (*Workspace, error) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	manifestPath := filepath.Join(absDir, MetaDirName, ManifestFileName)
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		return nil, fmt.Errorf("read workspace manifest %s: %w", manifestPath, err)
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("parse workspace manifest: %w", err)
	}
	if m.Files == nil {
		m.Files = make(map[string]TrackedFile)
	}
	return &Workspace{
		RootDir:  absDir,
		Manifest: &m,
	}, nil
}

// Discover walks upward from startDir to find the nearest bound agentdrive workspace.
func Discover(startDir string) (*Workspace, error) {
	curr, err := filepath.Abs(startDir)
	if err != nil {
		return nil, err
	}
	for {
		candidate := filepath.Join(curr, MetaDirName, ManifestFileName)
		if _, err := os.Stat(candidate); err == nil {
			return Load(curr)
		}
		parent := filepath.Dir(curr)
		if parent == curr {
			return nil, errors.New("not inside an agentdrive workspace; run `agentdrive workspace bind <account>:/<folder>` first")
		}
		curr = parent
	}
}

// Save writes .agentdrive/workspace.json atomically.
func (w *Workspace) Save() error {
	if err := os.MkdirAll(w.BaselinesDir(), 0o700); err != nil {
		return fmt.Errorf("create workspace metadata dir: %w", err)
	}
	w.Manifest.Version = ManifestVersion
	w.Manifest.UpdatedAt = time.Now().UTC()
	data, err := json.MarshalIndent(w.Manifest, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := w.ManifestPath() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, w.ManifestPath()); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// SaveBaselineSnapshot stores a copy of a small file for offline unified diffs.
func (w *Workspace) SaveBaselineSnapshot(relPath string, data []byte) error {
	if int64(len(data)) > MaxBaselineSnapshotSize {
		_ = os.Remove(w.BaselinePath(relPath))
		return nil
	}
	if err := os.MkdirAll(w.BaselinesDir(), 0o700); err != nil {
		return err
	}
	return os.WriteFile(w.BaselinePath(relPath), data, 0o600)
}

func hashFile(path string) (shaHex string, md5Hex string, size int64, modTime time.Time, err error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", "", 0, time.Time{}, err
	}
	f, err := os.Open(path)
	if err != nil {
		return "", "", 0, time.Time{}, err
	}
	defer f.Close()

	hSHA := sha256.New()
	hMD5 := md5.New()
	n, err := io.Copy(io.MultiWriter(hSHA, hMD5), f)
	if err != nil {
		return "", "", 0, time.Time{}, err
	}
	return hex.EncodeToString(hSHA.Sum(nil)), hex.EncodeToString(hMD5.Sum(nil)), n, info.ModTime().UTC(), nil
}
