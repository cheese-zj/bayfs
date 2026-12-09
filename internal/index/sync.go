package index

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cheese-zj/agentdrive/internal/drive"
	"google.golang.org/api/googleapi"
)

// SyncStats summarises what happened during an index sync.
type SyncStats struct {
	Account      string    `json:"account"`
	Mode         string    `json:"mode"` // "full" or "incremental"
	FilesIndexed int       `json:"files_indexed"`
	ChangesCount int       `json:"changes_count"`
	SyncedAt     time.Time `json:"synced_at"`
}

// SyncAccount refreshes SQLite metadata for an account using full bootstrap or incremental Changes API.
// Network I/O always completes before opening the SQLite write transaction so concurrent readers
// (e.g. macOS Finder WebDAV mounts) are never stalled on network latency.
func (s *Store) SyncAccount(ctx context.Context, account, rootFolderID, rootFolderName string, backend drive.Backend, fullReset bool) (*SyncStats, error) {
	state, err := s.GetAccountState(account)
	if err != nil {
		return nil, err
	}

	quota, err := backend.About(ctx)
	if err != nil {
		return nil, fmt.Errorf("fetch account quota: %w", err)
	}

	if fullReset || state == nil || state.ChangeToken == "" {
		return s.fullSyncAccount(ctx, account, rootFolderID, rootFolderName, backend, quota)
	}

	// Collect all incremental change pages over the network BEFORE starting the SQLite write tx.
	pageToken := state.ChangeToken
	newStartToken := state.ChangeToken
	var collected []drive.Change

	for {
		res, err := backend.ListChanges(ctx, pageToken)
		if err != nil {
			if isInvalidChangeTokenErr(err) {
				// Expired/invalid Drive change token: cleanly recover via full sync.
				return s.fullSyncAccount(ctx, account, rootFolderID, rootFolderName, backend, quota)
			}
			return nil, fmt.Errorf("list changes: %w", err)
		}
		collected = append(collected, res.Changes...)
		if res.NewStartPageToken != "" {
			newStartToken = res.NewStartPageToken
		}
		if res.NextPageToken == "" {
			break
		}
		pageToken = res.NextPageToken
	}

	now := time.Now().UTC()
	tx, err := s.writeDB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	if len(collected) > 0 {
		batch, err := prepareBatchWriter(tx)
		if err != nil {
			return nil, err
		}
		defer batch.Close()

		for _, ch := range collected {
			if ch.Removed || ch.File == nil {
				if err := batch.delete(account, ch.FileID); err != nil {
					return nil, err
				}
			} else {
				if err := batch.upsert(account, ch.File); err != nil {
					return nil, err
				}
			}
		}
	}

	if err := upsertAccountStateTx(tx, &AccountState{
		Account:         account,
		Email:           quota.Email,
		RootFolderID:    rootFolderID,
		RootFolderName:  rootFolderName,
		ChangeToken:     newStartToken,
		LastSyncAt:      now,
		QuotaLimit:      quota.Limit,
		QuotaUsage:      quota.Usage,
		QuotaDriveUsage: quota.UsageInDrive,
		QuotaTrashUsage: quota.UsageInDriveTrash,
	}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.localMod.Add(1)

	activeCount, _ := s.CountFiles(account)
	return &SyncStats{
		Account:      account,
		Mode:         "incremental",
		FilesIndexed: activeCount,
		ChangesCount: len(collected),
		SyncedAt:     now,
	}, nil
}

func (s *Store) fullSyncAccount(ctx context.Context, account, rootFolderID, rootFolderName string, backend drive.Backend, quota *drive.Quota) (*SyncStats, error) {
	startToken, err := backend.GetStartPageToken(ctx)
	if err != nil {
		return nil, fmt.Errorf("get start page token: %w", err)
	}
	files, err := backend.ListAllFiles(ctx)
	if err != nil {
		return nil, fmt.Errorf("list all files: %w", err)
	}

	// Ensure the root folder metadata itself is present in SQLite.
	hasRoot := false
	for _, f := range files {
		if f.ID == rootFolderID {
			hasRoot = true
			break
		}
	}
	if !hasRoot && rootFolderID != "" {
		if rootMeta, err := backend.GetFile(ctx, rootFolderID); err == nil && rootMeta != nil {
			files = append(files, rootMeta)
		}
	}

	now := time.Now().UTC()
	tx, err := s.writeDB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`DELETE FROM file_parents WHERE account = ?`, account); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`DELETE FROM files WHERE account = ?`, account); err != nil {
		return nil, err
	}

	batch, err := prepareBatchWriter(tx)
	if err != nil {
		return nil, err
	}
	defer batch.Close()

	for _, f := range files {
		if err := batch.upsert(account, f); err != nil {
			return nil, err
		}
	}
	if err := upsertAccountStateTx(tx, &AccountState{
		Account:         account,
		Email:           quota.Email,
		RootFolderID:    rootFolderID,
		RootFolderName:  rootFolderName,
		ChangeToken:     startToken,
		LastSyncAt:      now,
		QuotaLimit:      quota.Limit,
		QuotaUsage:      quota.Usage,
		QuotaDriveUsage: quota.UsageInDrive,
		QuotaTrashUsage: quota.UsageInDriveTrash,
	}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.localMod.Add(1)

	activeCount, _ := s.CountFiles(account)
	return &SyncStats{
		Account:      account,
		Mode:         "full",
		FilesIndexed: activeCount,
		ChangesCount: len(files),
		SyncedAt:     now,
	}, nil
}

type batchWriter struct {
	upsertFileStmt *sql.Stmt
	delParentsStmt *sql.Stmt
	insParentStmt  *sql.Stmt
	delFileStmt    *sql.Stmt
}

func prepareBatchWriter(tx *sql.Tx) (*batchWriter, error) {
	upsertFileStmt, err := tx.Prepare(`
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
	`)
	if err != nil {
		return nil, err
	}
	delParentsStmt, err := tx.Prepare(`DELETE FROM file_parents WHERE account = ? AND file_id = ?`)
	if err != nil {
		_ = upsertFileStmt.Close()
		return nil, err
	}
	insParentStmt, err := tx.Prepare(`INSERT OR IGNORE INTO file_parents (account, file_id, parent_id) VALUES (?, ?, ?)`)
	if err != nil {
		_ = upsertFileStmt.Close()
		_ = delParentsStmt.Close()
		return nil, err
	}
	delFileStmt, err := tx.Prepare(`DELETE FROM files WHERE account = ? AND id = ?`)
	if err != nil {
		_ = upsertFileStmt.Close()
		_ = delParentsStmt.Close()
		_ = insParentStmt.Close()
		return nil, err
	}
	return &batchWriter{
		upsertFileStmt: upsertFileStmt,
		delParentsStmt: delParentsStmt,
		insParentStmt:  insParentStmt,
		delFileStmt:    delFileStmt,
	}, nil
}

func (b *batchWriter) Close() {
	if b.upsertFileStmt != nil {
		_ = b.upsertFileStmt.Close()
	}
	if b.delParentsStmt != nil {
		_ = b.delParentsStmt.Close()
	}
	if b.insParentStmt != nil {
		_ = b.insParentStmt.Close()
	}
	if b.delFileStmt != nil {
		_ = b.delFileStmt.Close()
	}
}

func (b *batchWriter) upsert(account string, f *drive.File) error {
	parentsJSON, err := json.Marshal(f.Parents)
	if err != nil {
		return err
	}
	modTime := ""
	if !f.ModifiedTime.IsZero() {
		modTime = f.ModifiedTime.UTC().Format(time.RFC3339Nano)
	}
	if _, err := b.upsertFileStmt.Exec(
		account, f.ID, f.Name, f.MimeType, f.Size, f.MD5, modTime,
		boolToInt(f.Trashed), boolToInt(f.IsFolder()), string(parentsJSON),
		f.WebViewLink, boolToInt(f.Shared), boolToInt(f.OwnedByMe),
	); err != nil {
		return err
	}
	if _, err := b.delParentsStmt.Exec(account, f.ID); err != nil {
		return err
	}
	for _, p := range f.Parents {
		if _, err := b.insParentStmt.Exec(account, f.ID, p); err != nil {
			return err
		}
	}
	return nil
}

func (b *batchWriter) delete(account, id string) error {
	if _, err := b.delParentsStmt.Exec(account, id); err != nil {
		return err
	}
	_, err := b.delFileStmt.Exec(account, id)
	return err
}

func isInvalidChangeTokenErr(err error) bool {
	if err == nil {
		return false
	}
	var gerr *googleapi.Error
	if errors.As(err, &gerr) && (gerr.Code == 400 || gerr.Code == 410) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "invalid change token") || strings.Contains(msg, "invalid start page token")
}

func upsertAccountStateTx(tx *sql.Tx, st *AccountState) error {
	lastSync := ""
	if !st.LastSyncAt.IsZero() {
		lastSync = st.LastSyncAt.UTC().Format(time.RFC3339Nano)
	}
	_, err := tx.Exec(`
		INSERT INTO accounts_state (
			account, email, root_folder_id, root_folder_name, change_token, last_sync_at,
			quota_limit, quota_usage, quota_drive_usage, quota_trash_usage
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(account) DO UPDATE SET
			email = excluded.email,
			root_folder_id = excluded.root_folder_id,
			root_folder_name = excluded.root_folder_name,
			change_token = excluded.change_token,
			last_sync_at = excluded.last_sync_at,
			quota_limit = excluded.quota_limit,
			quota_usage = excluded.quota_usage,
			quota_drive_usage = excluded.quota_drive_usage,
			quota_trash_usage = excluded.quota_trash_usage
	`,
		st.Account, st.Email, st.RootFolderID, st.RootFolderName, st.ChangeToken, lastSync,
		st.QuotaLimit, st.QuotaUsage, st.QuotaDriveUsage, st.QuotaTrashUsage,
	)
	return err
}
