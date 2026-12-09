package index

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cheese-zj/agentdrive/internal/drive"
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

CREATE INDEX IF NOT EXISTS idx_file_parents_acct_parent_file
	ON file_parents(account, parent_id, file_id);

CREATE INDEX IF NOT EXISTS idx_files_name
	ON files(account, trashed, name COLLATE NOCASE);

CREATE INDEX IF NOT EXISTS idx_files_name_bin
	ON files(account, trashed, name);
`

// Store wraps the local SQLite metadata index with a concurrent WAL reader pool,
// a serialised writer connection, and a dedicated single-connection PRAGMA data_version
// observer so external CLI/MCP mutations are detected accurately without pool bouncing.
type Store struct {
	writeDB  *sql.DB
	readDB   *sql.DB
	verDB    *sql.DB
	verMu    sync.Mutex
	isMemory bool
	localMod atomic.Int64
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

func sqliteFileURI(dbPath, rawQuery string) string {
	u := &url.URL{
		Scheme:   "file",
		Path:     dbPath,
		RawQuery: rawQuery,
	}
	return u.String()
}

// Open opens (or creates) the SQLite index database at dbPath.
func Open(dbPath string) (*Store, error) {
	isMemory := dbPath == ":memory:"
	if !isMemory {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
			return nil, fmt.Errorf("create index dir: %w", err)
		}
	}

	writeDSN := dbPath
	if !isMemory {
		writeDSN = sqliteFileURI(dbPath, "_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_pragma=synchronous(NORMAL)&_pragma=temp_store(MEMORY)&_pragma=cache_size(-32000)&_pragma=mmap_size(134217728)")
	}
	writeDB, err := sql.Open("sqlite", writeDSN)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", dbPath, err)
	}
	writeDB.SetMaxOpenConns(1)
	writeDB.SetMaxIdleConns(1)

	if _, err := writeDB.Exec(schemaSQL); err != nil {
		_ = writeDB.Close()
		return nil, fmt.Errorf("initialise sqlite schema: %w", err)
	}

	readDB := writeDB
	var verDB *sql.DB
	if !isMemory {
		readDSN := sqliteFileURI(dbPath, "_pragma=busy_timeout(10000)&_pragma=query_only(1)&_pragma=temp_store(MEMORY)&_pragma=cache_size(-32000)&_pragma=mmap_size(134217728)")
		rdb, err := sql.Open("sqlite", readDSN)
		if err != nil {
			_ = writeDB.Close()
			return nil, fmt.Errorf("open sqlite reader pool %s: %w", dbPath, err)
		}
		rdb.SetMaxOpenConns(16)
		rdb.SetMaxIdleConns(8)
		readDB = rdb

		// Dedicated persistent 1-conn DB for PRAGMA data_version (which is per-connection in SQLite).
		verDSN := sqliteFileURI(dbPath, "_pragma=busy_timeout(5000)&_pragma=query_only(1)")
		vdb, err := sql.Open("sqlite", verDSN)
		if err != nil {
			_ = rdb.Close()
			_ = writeDB.Close()
			return nil, fmt.Errorf("open sqlite version observer %s: %w", dbPath, err)
		}
		vdb.SetMaxOpenConns(1)
		vdb.SetMaxIdleConns(1)
		vdb.SetConnMaxLifetime(0)
		vdb.SetConnMaxIdleTime(0)
		verDB = vdb
	}

	return &Store{
		writeDB:  writeDB,
		readDB:   readDB,
		verDB:    verDB,
		isMemory: isMemory,
	}, nil
}

func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	var firstErr error
	if s.verDB != nil {
		if err := s.verDB.Close(); err != nil {
			firstErr = err
		}
	}
	if s.readDB != nil && s.readDB != s.writeDB {
		if err := s.readDB.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if s.writeDB != nil {
		if err := s.writeDB.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// ChangeVersion returns (localWriteSeq, sqliteDataVersion) so caches can detect
// both in-process mutations and external CLI/MCP writes to index.db in microseconds.
func (s *Store) ChangeVersion() (int64, int64) {
	if s == nil {
		return 0, 0
	}
	local := s.localMod.Load()
	if s.verDB == nil || s.isMemory {
		return local, 0
	}
	s.verMu.Lock()
	defer s.verMu.Unlock()
	var dv int64
	_ = s.verDB.QueryRow(`PRAGMA data_version`).Scan(&dv)
	return local, dv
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
	tx, err := s.writeDB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := upsertFileTx(tx, account, f); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.localMod.Add(1)
	return nil
}

// MarkTrashed updates a file (and any folder descendants) as trashed in SQLite immediately after Trash().
func (s *Store) MarkTrashed(account, id string) error {
	_, err := s.writeDB.Exec(`
		WITH RECURSIVE sub(fid) AS (
			SELECT ?
			UNION
			SELECT fp.file_id
			FROM file_parents fp
			INNER JOIN sub ON fp.parent_id = sub.fid
			WHERE fp.account = ?
		)
		UPDATE files SET trashed = 1
		WHERE account = ? AND id IN (SELECT fid FROM sub)
	`, id, account, account)
	if err == nil {
		s.localMod.Add(1)
	}
	return err
}

// PurgeAccount deletes all indexed metadata and sync state for an account in one transaction,
// returning the number of deleted rows from the files table.
func (s *Store) PurgeAccount(account string) (int64, error) {
	tx, err := s.writeDB.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`DELETE FROM file_parents WHERE account = ?`, account); err != nil {
		return 0, err
	}
	res, err := tx.Exec(`DELETE FROM files WHERE account = ?`, account)
	if err != nil {
		return 0, err
	}
	deletedFiles, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	if _, err := tx.Exec(`DELETE FROM accounts_state WHERE account = ?`, account); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	s.localMod.Add(1)
	return deletedFiles, nil
}

// GetAccountState loads the sync state for an account. Returns nil, nil if not synced yet.
func (s *Store) GetAccountState(account string) (*AccountState, error) {
	row := s.readDB.QueryRow(`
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
	err := s.readDB.QueryRow(`SELECT COUNT(*) FROM files WHERE account = ? AND trashed = 0`, account).Scan(&n)
	return n, err
}

// ListNonTrashedIDs returns all distinct non-trashed item IDs indexed for an account.
func (s *Store) ListNonTrashedIDs(account string) ([]string, error) {
	rows, err := s.readDB.Query(`SELECT id FROM files WHERE account = ? AND trashed = 0`, account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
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
	row := s.readDB.QueryRow(`SELECT `+fileSelectCols+` FROM files f WHERE f.account = ? AND f.id = ?`, account, id)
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
		FROM file_parents fp
		CROSS JOIN files f ON f.account = fp.account AND f.id = fp.file_id
		WHERE fp.account = ? AND fp.parent_id = ?
	`
	if !includeTrashed {
		query += ` AND f.trashed = 0`
	}
	query += ` ORDER BY f.is_folder DESC, f.name COLLATE NOCASE ASC, f.id ASC LIMIT ?`

	rows, err := s.readDB.Query(query, account, parentID, limit)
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

// ListChildrenAll returns all non-trashed direct children of parentID with no row cap.
// Ordered folders-first, then most-recently-modified first for deterministic duplicate disambiguation.
func (s *Store) ListChildrenAll(account, parentID string) ([]*drive.File, error) {
	rows, err := s.readDB.Query(`
		SELECT `+fileSelectCols+`
		FROM file_parents fp
		CROSS JOIN files f ON f.account = fp.account AND f.id = fp.file_id
		WHERE fp.account = ? AND fp.parent_id = ? AND f.trashed = 0
		ORDER BY f.is_folder DESC, f.modified_time DESC, f.id ASC
	`, account, parentID)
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
		rows, err := s.readDB.Query(`
			SELECT `+fileSelectCols+`
			FROM file_parents fp
			CROSS JOIN files f ON f.account = fp.account AND f.id = fp.file_id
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
		rows, err := s.readDB.Query(`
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

		children, err := s.ListChildrenAll(account, cur.id)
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
