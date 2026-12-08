package index

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/jameszhao/agentdrive/internal/drive"
	_ "modernc.org/sqlite"
)

const schemaSQL = `
CREATE TABLE IF NOT EXISTS accounts_state (
	account            TEXT PRIMARY KEY,
	email              TEXT NOT NULL DEFAULT '',
	root_folder_id     TEXT NOT NULL DEFAULT '',
	root_folder_name   TEXT NOT NULL DEFAULT '',
	change_token       TEXT NOT NULL DEFAULT '',
	last_sync_at       TEXT NOT NULL DEFAULT '',
	quota_limit        INTEGER NOT NULL DEFAULT 0,
	quota_usage        INTEGER NOT NULL DEFAULT 0,
	quota_drive_usage  INTEGER NOT NULL DEFAULT 0,
	quota_trash_usage  INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS files (
	account        TEXT NOT NULL,
	id             TEXT NOT NULL,
	name           TEXT NOT NULL,
	mime_type      TEXT NOT NULL,
	size           INTEGER NOT NULL DEFAULT 0,
	md5            TEXT NOT NULL DEFAULT '',
	modified_time  TEXT NOT NULL DEFAULT '',
	trashed        INTEGER NOT NULL DEFAULT 0,
	is_folder      INTEGER NOT NULL DEFAULT 0,
	parents_json   TEXT NOT NULL DEFAULT '[]',
	web_view_link  TEXT NOT NULL DEFAULT '',
	shared         INTEGER NOT NULL DEFAULT 0,
	owned_by_me    INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (account, id)
);

CREATE TABLE IF NOT EXISTS file_parents (
	account    TEXT NOT NULL,
	file_id    TEXT NOT NULL,
	parent_id  TEXT NOT NULL,
	PRIMARY KEY (account, file_id, parent_id)
);

CREATE INDEX IF NOT EXISTS idx_file_parents_lookup
	ON file_parents(account, parent_id);

CREATE INDEX IF NOT EXISTS idx_files_name
	ON files(account, trashed, name COLLATE NOCASE);
`

// Store wraps the local SQLite metadata index.
type Store struct {
	db *sql.DB
}

// AccountState stores sync checkpoint and cached quota info for an account.
type AccountState struct {
	Account         string    `json:"account"`
	Email           string    `json:"email,omitempty"`
	RootFolderID    string    `json:"root_folder_id,omitempty"`
	RootFolderName  string    `json:"root_folder_name,omitempty"`
	ChangeToken     string    `json:"change_token,omitempty"`
	LastSyncAt      time.Time `json:"last_sync_at,omitempty"`
	QuotaLimit      int64     `json:"quota_limit"`
	QuotaUsage      int64     `json:"quota_usage"`
	QuotaDriveUsage int64     `json:"quota_drive_usage"`
	QuotaTrashUsage int64     `json:"quota_trash_usage"`
}

// IndexedItem enriches a Drive file with account and resolved relative path.
type IndexedItem struct {
	Account string      `json:"account"`
	Path    string      `json:"path"`
	File    *drive.File `json:"file"`
}

// AmbiguousPathError is returned when two or more Drive siblings share the same filename.
type AmbiguousPathError struct {
	Account string
	Path    string
	Matches []*drive.File
}

func (e *AmbiguousPathError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "ambiguous path %s:/%s (%d files share this name); address by ID instead:\n", e.Account, e.Path, len(e.Matches))
	for _, m := range e.Matches {
		fmt.Fprintf(&b, "  - %s:id:%s  (%s, %d bytes, modified %s)\n",
			e.Account, m.ID, m.MimeType, m.Size, m.ModifiedTime.Format(time.RFC3339))
	}
	return strings.TrimRight(b.String(), "\n")
}

// Open opens (or creates) the SQLite index database at dbPath.
func Open(dbPath string) (*Store, error) {
	if dbPath != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
			return nil, fmt.Errorf("create index dir: %w", err)
		}
	}

	dsn := dbPath
	if dbPath != ":memory:" {
		dsn = fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)", dbPath)
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", dbPath, err)
	}
	db.SetMaxOpenConns(1)

	if _, err := db.Exec(schemaSQL); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("initialise sqlite schema: %w", err)
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func upsertFileTx(tx *sql.Tx, account string, f *drive.File) error {
	parentsJSON, err := json.Marshal(f.Parents)
	if err != nil {
		return err
	}
	modTime := ""
	if !f.ModifiedTime.IsZero() {
		modTime = f.ModifiedTime.UTC().Format(time.RFC3339Nano)
	}

	_, err = tx.Exec(`
		INSERT INTO files (
			account, id, name, mime_type, size, md5, modified_time,
			trashed, is_folder, parents_json, web_view_link, shared, owned_by_me
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(account, id) DO UPDATE SET
			name = excluded.name,
			mime_type = excluded.mime_type,
			size = excluded.size,
			md5 = excluded.md5,
			modified_time = excluded.modified_time,
			trashed = excluded.trashed,
			is_folder = excluded.is_folder,
			parents_json = excluded.parents_json,
			web_view_link = excluded.web_view_link,
			shared = excluded.shared,
			owned_by_me = excluded.owned_by_me
	`,
		account, f.ID, f.Name, f.MimeType, f.Size, f.MD5, modTime,
		boolToInt(f.Trashed), boolToInt(f.IsFolder()), string(parentsJSON),
		f.WebViewLink, boolToInt(f.Shared), boolToInt(f.OwnedByMe),
	)
	if err != nil {
		return err
	}

	if _, err := tx.Exec(`DELETE FROM file_parents WHERE account = ? AND file_id = ?`, account, f.ID); err != nil {
		return err
	}
	for _, p := range f.Parents {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO file_parents (account, file_id, parent_id) VALUES (?, ?, ?)`, account, f.ID, p); err != nil {
			return err
		}
	}
	return nil
}

func deleteFileTx(tx *sql.Tx, account, id string) error {
	if _, err := tx.Exec(`DELETE FROM file_parents WHERE account = ? AND file_id = ?`, account, id); err != nil {
		return err
	}
	_, err := tx.Exec(`DELETE FROM files WHERE account = ? AND id = ?`, account, id)
	return err
}

// UpsertFile writes a single file update to SQLite (used immediately after mutations).
func (s *Store) UpsertFile(account string, f *drive.File) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := upsertFileTx(tx, account, f); err != nil {
		return err
	}
	return tx.Commit()
}

// MarkTrashed updates a file's trashed flag in SQLite immediately after Trash().
func (s *Store) MarkTrashed(account, id string) error {
	_, err := s.db.Exec(`UPDATE files SET trashed = 1 WHERE account = ? AND id = ?`, account, id)
	return err
}

// GetAccountState loads the sync state for an account. Returns nil, nil if not synced yet.
func (s *Store) GetAccountState(account string) (*AccountState, error) {
	row := s.db.QueryRow(`
		SELECT account, email, root_folder_id, root_folder_name, change_token, last_sync_at,
		       quota_limit, quota_usage, quota_drive_usage, quota_trash_usage
		FROM accounts_state WHERE account = ?
	`, account)

	var st AccountState
	var lastSync string
	err := row.Scan(
		&st.Account, &st.Email, &st.RootFolderID, &st.RootFolderName, &st.ChangeToken, &lastSync,
		&st.QuotaLimit, &st.QuotaUsage, &st.QuotaDriveUsage, &st.QuotaTrashUsage,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if lastSync != "" {
		st.LastSyncAt, _ = time.Parse(time.RFC3339Nano, lastSync)
	}
	return &st, nil
}

// CountFiles returns the count of non-trashed indexed files for an account.
func (s *Store) CountFiles(account string) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM files WHERE account = ? AND trashed = 0`, account).Scan(&n)
	return n, err
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanFile(sc rowScanner) (*drive.File, error) {
	var (
		f           drive.File
		modTime     string
		trashed     int
		isFolder    int
		parentsJSON string
		shared      int
		ownedByMe   int
	)
	err := sc.Scan(
		&f.ID, &f.Name, &f.MimeType, &f.Size, &f.MD5, &modTime,
		&trashed, &isFolder, &parentsJSON, &f.WebViewLink, &shared, &ownedByMe,
	)
	if err != nil {
		return nil, err
	}
	f.Trashed = trashed != 0
	f.Shared = shared != 0
	f.OwnedByMe = ownedByMe != 0
	if modTime != "" {
		f.ModifiedTime, _ = time.Parse(time.RFC3339Nano, modTime)
	}
	if parentsJSON != "" {
		_ = json.Unmarshal([]byte(parentsJSON), &f.Parents)
	}
	return &f, nil
}

const fileSelectCols = `f.id, f.name, f.mime_type, f.size, f.md5, f.modified_time, f.trashed, f.is_folder, f.parents_json, f.web_view_link, f.shared, f.owned_by_me`

// GetFile fetches a single indexed file by account and Drive ID.
func (s *Store) GetFile(account, id string) (*drive.File, error) {
	row := s.db.QueryRow(`SELECT `+fileSelectCols+` FROM files f WHERE f.account = ? AND f.id = ?`, account, id)
	f, err := scanFile(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("file %s:id:%s not found in local index (try `agentdrive sync %s`)", account, id, account)
	}
	return f, err
}

// ListChildren returns direct children of parentID, sorted folders-first then name.
func (s *Store) ListChildren(account, parentID string, includeTrashed bool, limit int) ([]*drive.File, error) {
	if limit <= 0 {
		limit = 200
	}
	query := `
		SELECT ` + fileSelectCols + `
		FROM files f
		INNER JOIN file_parents fp ON fp.account = f.account AND fp.file_id = f.id
		WHERE fp.account = ? AND fp.parent_id = ?
	`
	if !includeTrashed {
		query += ` AND f.trashed = 0`
	}
	query += ` ORDER BY f.is_folder DESC, f.name COLLATE NOCASE ASC, f.id ASC LIMIT ?`

	rows, err := s.db.Query(query, account, parentID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*drive.File
	for rows.Next() {
		f, err := scanFile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// ResolvePath resolves a slash-delimited relative path under rootID.
// Returns AmbiguousPathError if duplicate filenames exist at any path segment.
func (s *Store) ResolvePath(account, rootID, relPath string) (*drive.File, error) {
	relPath = strings.Trim(relPath, "/")
	if relPath == "" {
		f, err := s.GetFile(account, rootID)
		if err != nil {
			// Root folder itself might not be returned by drive.file list; synthesise metadata if known.
			return &drive.File{
				ID:       rootID,
				Name:     "/",
				MimeType: drive.MimeFolder,
			}, nil
		}
		return f, nil
	}

	segments := strings.Split(relPath, "/")
	currentID := rootID
	var walked []string

	for i, seg := range segments {
		if seg == "" || seg == "." {
			continue
		}
		walked = append(walked, seg)
		rows, err := s.db.Query(`
			SELECT `+fileSelectCols+`
			FROM files f
			INNER JOIN file_parents fp ON fp.account = f.account AND fp.file_id = f.id
			WHERE fp.account = ? AND fp.parent_id = ? AND f.name = ? AND f.trashed = 0
			ORDER BY f.modified_time DESC, f.id ASC
		`, account, currentID, seg)
		if err != nil {
			return nil, err
		}
		var matches []*drive.File
		for rows.Next() {
			m, err := scanFile(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			matches = append(matches, m)
		}
		rows.Close()

		if len(matches) == 0 {
			return nil, fmt.Errorf("path not found: %s:/%s", account, strings.Join(walked, "/"))
		}
		if len(matches) > 1 {
			return nil, &AmbiguousPathError{
				Account: account,
				Path:    strings.Join(walked, "/"),
				Matches: matches,
			}
		}
		match := matches[0]
		if i < len(segments)-1 && !match.IsFolder() {
			return nil, fmt.Errorf("%s:/%s is a file, not a folder", account, strings.Join(walked, "/"))
		}
		currentID = match.ID
		if i == len(segments)-1 {
			return match, nil
		}
	}

	return s.GetFile(account, currentID)
}

// BuildPath reconstructs the path of fileID relative to rootID (cycle-safe).
func (s *Store) BuildPath(account, rootID, fileID string) (string, error) {
	if fileID == rootID {
		return "/", nil
	}
	var parts []string
	seen := make(map[string]bool)
	curr := fileID

	for curr != "" && curr != rootID {
		if seen[curr] {
			break
		}
		seen[curr] = true

		f, err := s.GetFile(account, curr)
		if err != nil {
			break
		}
		parts = append(parts, f.Name)
		if len(f.Parents) == 0 {
			break
		}
		curr = f.Parents[0]
	}

	// Reverse parts.
	for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
		parts[i], parts[j] = parts[j], parts[i]
	}
	if len(parts) == 0 {
		return "/", nil
	}
	return "/" + strings.Join(parts, "/"), nil
}

// FindLocal performs a fast case-insensitive local filename substring search in SQLite.
func (s *Store) FindLocal(accounts []string, rootIDs map[string]string, query string, limit int) ([]*IndexedItem, error) {
	if limit <= 0 {
		limit = 50
	}
	needle := "%" + strings.TrimSpace(query) + "%"

	var out []*IndexedItem
	for _, acct := range accounts {
		rows, err := s.db.Query(`
			SELECT `+fileSelectCols+`
			FROM files f
			WHERE f.account = ? AND f.trashed = 0 AND f.name LIKE ? COLLATE NOCASE
			ORDER BY f.modified_time DESC, f.name ASC
			LIMIT ?
		`, acct, needle, limit)
		if err != nil {
			return nil, err
		}
		var matched []*drive.File
		for rows.Next() {
			f, err := scanFile(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			if f.ID == rootIDs[acct] {
				continue
			}
			matched = append(matched, f)
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
		for _, f := range matched {
			p, _ := s.BuildPath(acct, rootIDs[acct], f.ID)
			out = append(out, &IndexedItem{
				Account: acct,
				Path:    p,
				File:    f,
			})
		}
	}

	sort.Slice(out, func(i, j int) bool {
		return out[i].File.ModifiedTime.After(out[j].File.ModifiedTime)
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// ListSubtree returns all non-trashed files and folders beneath folderID with relative paths.
func (s *Store) ListSubtree(account, folderID string) ([]*IndexedItem, error) {
	type queueItem struct {
		id     string
		prefix string
	}
	queue := []queueItem{{id: folderID, prefix: ""}}
	visited := map[string]bool{folderID: true}
	var out []*IndexedItem

	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]

		children, err := s.ListChildren(account, cur.id, false, 10000)
		if err != nil {
			return nil, err
		}
		for _, ch := range children {
			rel := ch.Name
			if cur.prefix != "" {
				rel = cur.prefix + "/" + ch.Name
			}
			out = append(out, &IndexedItem{
				Account: account,
				Path:    rel,
				File:    ch,
			})
			if ch.IsFolder() && !visited[ch.ID] {
				visited[ch.ID] = true
				queue = append(queue, queueItem{id: ch.ID, prefix: rel})
			}
		}
	}
	return out, nil
}
