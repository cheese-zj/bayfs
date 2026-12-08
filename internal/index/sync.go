package index

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/jameszhao/agentdrive/internal/drive"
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
func (s *Store) SyncAccount(ctx context.Context, account, rootFolderID, rootFolderName string, backend drive.Backend, fullReset bool) (*SyncStats, error) {
	state, err := s.GetAccountState(account)
	if err != nil {
		return nil, err
	}

	quota, err := backend.About(ctx)
	if err != nil {
		return nil, fmt.Errorf("fetch account quota: %w", err)
	}

	now := time.Now().UTC()

	// Full sync when first time, forced reset, or missing change token.
	if fullReset || state == nil || state.ChangeToken == "" {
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

		tx, err := s.db.Begin()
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
		for _, f := range files {
			if err := upsertFileTx(tx, account, f); err != nil {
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

		activeCount, _ := s.CountFiles(account)
		return &SyncStats{
			Account:      account,
			Mode:         "full",
			FilesIndexed: activeCount,
			ChangesCount: len(files),
			SyncedAt:     now,
		}, nil
	}

	// Incremental sync via Changes API.
	pageToken := state.ChangeToken
	newStartToken := state.ChangeToken
	totalChanges := 0

	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	for {
		res, err := backend.ListChanges(ctx, pageToken)
		if err != nil {
			return nil, fmt.Errorf("list changes: %w", err)
		}
		for _, ch := range res.Changes {
			totalChanges++
			if ch.Removed || ch.File == nil {
				if err := deleteFileTx(tx, account, ch.FileID); err != nil {
					return nil, err
				}
			} else {
				if err := upsertFileTx(tx, account, ch.File); err != nil {
					return nil, err
				}
			}
		}
		if res.NewStartPageToken != "" {
			newStartToken = res.NewStartPageToken
		}
		if res.NextPageToken == "" {
			break
		}
		pageToken = res.NextPageToken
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

	activeCount, _ := s.CountFiles(account)
	return &SyncStats{
		Account:      account,
		Mode:         "incremental",
		FilesIndexed: activeCount,
		ChangesCount: totalChanges,
		SyncedAt:     now,
	}, nil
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
