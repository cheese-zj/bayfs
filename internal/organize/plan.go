package organize

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cheese-zj/agentdrive/internal/config"
	"github.com/cheese-zj/agentdrive/internal/drive"
	"github.com/cheese-zj/agentdrive/internal/index"
)

const PlanVersion = 1

type OpType string

const (
	OpMkdir            OpType = "mkdir"
	OpMove             OpType = "move"
	OpTrashDuplicate   OpType = "trash_duplicate"
	OpTrashEmptyFolder OpType = "trash_empty_folder"
)

// Operation is a single declarative step in a Drive reorganisation plan.
type Operation struct {
	Op       OpType `json:"op"`
	Path     string `json:"path,omitempty"`      // for mkdir
	FileID   string `json:"file_id,omitempty"`   // for move, trash_duplicate, trash_empty_folder
	ToFolder string `json:"to_folder,omitempty"` // for move (e.g. "/Docs/Finance")
	Rename   string `json:"rename,omitempty"`    // optional new filename for move
	KeepID   string `json:"keep_id,omitempty"`   // required for trash_duplicate (verified identical MD5)
	Reason   string `json:"reason,omitempty"`
}

// Plan is a declarative reorganisation plan produced by an agent or human.
type Plan struct {
	Version    int         `json:"version"`
	Account    string      `json:"account"`
	Summary    string      `json:"summary,omitempty"`
	Operations []Operation `json:"operations"`
}

// ValidationReport summarises safety validation results before execution.
type ValidationReport struct {
	Valid              bool     `json:"valid"`
	Account            string   `json:"account"`
	Mkdirs             int      `json:"mkdirs"`
	Moves              int      `json:"moves"`
	Renames            int      `json:"renames"`
	TrashedDuplicates  int      `json:"trashed_duplicates"`
	TrashedEmptyDirs   int      `json:"trashed_empty_folders"`
	BytesReclaimed     int64    `json:"bytes_reclaimed"`
	Errors             []string `json:"errors,omitempty"`
	Warnings           []string `json:"warnings,omitempty"`
}

// JournalEntry records the exact inverse information needed to undo one applied operation.
type JournalEntry struct {
	Op               OpType `json:"op"`
	FileID           string `json:"file_id"`
	OrigParentID     string `json:"orig_parent_id,omitempty"`
	NewParentID      string `json:"new_parent_id,omitempty"`
	OrigName         string `json:"orig_name,omitempty"`
	NewName          string `json:"new_name,omitempty"`
	CreatedFolder    bool   `json:"created_folder,omitempty"`
	CreatedPath      string `json:"created_path,omitempty"`
	Reason           string `json:"reason,omitempty"`
}

// Journal persists reversible history for one applied plan.
type Journal struct {
	Version   int            `json:"version"`
	Account   string         `json:"account"`
	Summary   string         `json:"summary,omitempty"`
	AppliedAt time.Time      `json:"applied_at"`
	Entries   []JournalEntry `json:"entries"`
}

// ApplyResult summarises executing (or dry-running) a reorganisation plan.
type ApplyResult struct {
	DryRun      bool             `json:"dry_run"`
	JournalPath string           `json:"journal_path,omitempty"`
	Validation  ValidationReport `json:"validation"`
	Applied     int              `json:"applied"`
	Actions     []string         `json:"actions"`
}

// RollbackResult summarises reverting a journal.
type RollbackResult struct {
	DryRun   bool     `json:"dry_run"`
	Reverted int      `json:"reverted"`
	Actions  []string `json:"actions"`
}

// LoadPlan parses a declarative reorganisation plan strictly (rejecting unknown JSON fields).
func LoadPlan(path string) (*Plan, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read plan %s: %w", path, err)
	}
	return ParsePlanBytes(raw)
}

// ParsePlanBytes decodes a Plan JSON payload with DisallowUnknownFields so misspelled keys fail fast.
func ParsePlanBytes(raw []byte) (*Plan, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var p Plan
	if err := dec.Decode(&p); err != nil {
		return nil, fmt.Errorf("parse plan JSON (strict schema): %w (run `agentdrive plan schema` for exact field names)", err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return nil, errors.New("parse plan JSON: unexpected trailing content after JSON object")
	}
	return &p, nil
}

// PlanSchemaJSON returns a self-contained JSON Schema + example describing plan.json.
func PlanSchemaJSON() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []string{"version", "account", "operations"},
		"properties": map[string]any{
			"version": map[string]any{"type": "integer", "const": 1},
			"account": map[string]any{"type": "string", "description": "Target writable account name"},
			"summary": map[string]any{"type": "string", "description": "Short human-readable summary of the reorganisation"},
			"operations": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"required":             []string{"op"},
					"properties": map[string]any{
						"op":        map[string]any{"type": "string", "enum": []string{"mkdir", "move", "trash_duplicate", "trash_empty_folder"}},
						"path":      map[string]any{"type": "string", "description": "For mkdir: folder path like '/Finance/2026'"},
						"file_id":   map[string]any{"type": "string", "description": "For move, trash_duplicate, trash_empty_folder: Drive item ID"},
						"to_folder": map[string]any{"type": "string", "description": "For move: destination folder path like '/Finance/2026' (required if rename is omitted)"},
						"rename":    map[string]any{"type": "string", "description": "For move: optional new filename (no slashes)"},
						"keep_id":   map[string]any{"type": "string", "description": "For trash_duplicate: Drive ID of the identical-MD5 file to keep"},
						"reason":    map[string]any{"type": "string", "description": "Rationale for human auditability"},
					},
				},
			},
		},
	}
}

// LoadJournal parses a rollback journal from JSON.
func LoadJournal(path string) (*Journal, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read journal %s: %w", path, err)
	}
	var j Journal
	if err := json.Unmarshal(raw, &j); err != nil {
		return nil, fmt.Errorf("parse journal JSON: %w", err)
	}
	return &j, nil
}

// ValidatePlan verifies every invariant of plan against the local SQLite index before touching Drive.
func ValidatePlan(plan *Plan, acct config.Account, store *index.Store) *ValidationReport {
	rep := &ValidationReport{
		Valid:   true,
		Account: acct.Name,
	}

	addErr := func(msg string) {
		rep.Valid = false
		rep.Errors = append(rep.Errors, msg)
	}

	if err := acct.RequireWrite(); err != nil {
		addErr(err.Error())
	}
	if plan.Account != "" && plan.Account != acct.Name {
		addErr(fmt.Sprintf("plan targets account %q, but resolved account is %q", plan.Account, acct.Name))
	}
	if len(plan.Operations) == 0 {
		addErr("plan has zero operations")
		return rep
	}

	plannedFolders := map[string]bool{"": true}
	targetedFiles := make(map[string]OpType)
	trashedSet := make(map[string]bool)

	// Pass 1: collect mkdir paths and trashed IDs, validate basic fields.
	for i, op := range plan.Operations {
		switch op.Op {
		case OpMkdir:
			clean := config.CleanRemotePath(op.Path)
			if clean == "" {
				addErr(fmt.Sprintf("op[%d]: mkdir path cannot be empty or root", i))
				continue
			}
			rep.Mkdirs++
			// Record every ancestor folder created.
			parts := strings.Split(clean, "/")
			built := ""
			for _, seg := range parts {
				if seg == "" || seg == "." || seg == ".." {
					addErr(fmt.Sprintf("op[%d]: invalid folder segment %q in %q", i, seg, op.Path))
					break
				}
				if built == "" {
					built = seg
				} else {
					built += "/" + seg
				}
				plannedFolders[built] = true
			}

		case OpMove:
			if strings.TrimSpace(op.FileID) == "" {
				addErr(fmt.Sprintf("op[%d]: move requires file_id", i))
				continue
			}
			if strings.TrimSpace(op.ToFolder) == "" && strings.TrimSpace(op.Rename) == "" {
				addErr(fmt.Sprintf("op[%d]: move must specify to_folder and/or rename (did you misspell to_folder or rename?)", i))
				continue
			}
			if op.FileID == acct.RootFolderID {
				addErr(fmt.Sprintf("op[%d]: cannot move account root folder", i))
				continue
			}
			if prev, dup := targetedFiles[op.FileID]; dup {
				addErr(fmt.Sprintf("op[%d]: file_id %s is targeted multiple times (already %s)", i, op.FileID, prev))
				continue
			}
			targetedFiles[op.FileID] = op.Op
			if op.Rename != "" {
				if strings.ContainsAny(op.Rename, `/\`) || op.Rename == "." || op.Rename == ".." {
					addErr(fmt.Sprintf("op[%d]: invalid rename %q", i, op.Rename))
				}
				rep.Renames++
			}
			rep.Moves++

		case OpTrashDuplicate:
			if strings.TrimSpace(op.FileID) == "" || strings.TrimSpace(op.KeepID) == "" {
				addErr(fmt.Sprintf("op[%d]: trash_duplicate requires both file_id and keep_id", i))
				continue
			}
			if op.FileID == acct.RootFolderID {
				addErr(fmt.Sprintf("op[%d]: cannot trash account root folder", i))
				continue
			}
			if op.FileID == op.KeepID {
				addErr(fmt.Sprintf("op[%d]: trash_duplicate file_id and keep_id cannot be identical (%s)", i, op.FileID))
				continue
			}
			if prev, dup := targetedFiles[op.FileID]; dup {
				addErr(fmt.Sprintf("op[%d]: file_id %s is targeted multiple times (already %s)", i, op.FileID, prev))
				continue
			}
			targetedFiles[op.FileID] = op.Op
			trashedSet[op.FileID] = true
			rep.TrashedDuplicates++

		case OpTrashEmptyFolder:
			if strings.TrimSpace(op.FileID) == "" {
				addErr(fmt.Sprintf("op[%d]: trash_empty_folder requires file_id", i))
				continue
			}
			if op.FileID == acct.RootFolderID {
				addErr(fmt.Sprintf("op[%d]: cannot trash account root folder", i))
				continue
			}
			if prev, dup := targetedFiles[op.FileID]; dup {
				addErr(fmt.Sprintf("op[%d]: file_id %s is targeted multiple times (already %s)", i, op.FileID, prev))
				continue
			}
			targetedFiles[op.FileID] = op.Op
			trashedSet[op.FileID] = true
			rep.TrashedEmptyDirs++

		default:
			addErr(fmt.Sprintf("op[%d]: unsupported op %q (allowed: mkdir, move, trash_duplicate, trash_empty_folder)", i, op.Op))
		}
	}

	// Track which items will vacate their current parent (via move or trash) so we can validate trash_empty_folder accurately!
	vacatedItems := make(map[string]bool)
	for id, opKind := range targetedFiles {
		if opKind == OpMove || opKind == OpTrashDuplicate || opKind == OpTrashEmptyFolder {
			vacatedItems[id] = true
		}
	}
	movedIntoFolderID := make(map[string]bool)

	// Build simulated final folder occupancy to catch collisions.
	// key: "<folderCleanPath>/<name>" -> fileID
	simulatedTargets := make(map[string]string)

	// Pass 2: validate against SQLite index state.
	for i, op := range plan.Operations {
		switch op.Op {
		case OpMove:
			if op.FileID == "" || (strings.TrimSpace(op.ToFolder) == "" && strings.TrimSpace(op.Rename) == "") {
				continue
			}
			f, err := store.GetFile(acct.Name, op.FileID)
			if err != nil {
				addErr(fmt.Sprintf("op[%d]: %v", i, err))
				continue
			}
			if f.Trashed {
				addErr(fmt.Sprintf("op[%d]: file %s (%s) is already trashed", i, f.ID, f.Name))
				continue
			}

			var destClean string
			if strings.TrimSpace(op.ToFolder) == "" {
				// Rename-in-place: keep current parent folder!
				origPath, _ := store.BuildPath(acct.Name, acct.RootFolderID, f.ID)
				origClean := config.CleanRemotePath(origPath)
				if idx := strings.LastIndex(origClean, "/"); idx >= 0 {
					destClean = origClean[:idx]
				}
			} else {
				destClean = config.CleanRemotePath(op.ToFolder)
			}

			// Verify destination either exists in SQLite or is created by a mkdir op.
			if destClean != "" && !plannedFolders[destClean] {
				destMeta, derr := store.ResolvePath(acct.Name, acct.RootFolderID, destClean)
				if derr != nil {
					rep.Warnings = append(rep.Warnings, fmt.Sprintf("op[%d]: destination /%s is not in an explicit mkdir op (will be created on apply)", i, destClean))
				} else if !destMeta.IsFolder() {
					addErr(fmt.Sprintf("op[%d]: destination /%s is a file, not a folder", i, destClean))
					continue
				} else {
					movedIntoFolderID[destMeta.ID] = true
				}
			} else if destClean != "" {
				if destMeta, derr := store.ResolvePath(acct.Name, acct.RootFolderID, destClean); derr == nil {
					movedIntoFolderID[destMeta.ID] = true
				}
			}

			// Cycle check when moving a folder.
			if f.IsFolder() {
				origPath, _ := store.BuildPath(acct.Name, acct.RootFolderID, f.ID)
				origClean := config.CleanRemotePath(origPath)
				if origClean != "" && (destClean == origClean || strings.HasPrefix(destClean, origClean+"/")) {
					addErr(fmt.Sprintf("op[%d]: cycle detected — cannot move folder /%s into /%s", i, origClean, destClean))
					continue
				}
			}

			finalName := f.Name
			if op.Rename != "" {
				finalName = op.Rename
			}
			destDisplay := "/" + finalName
			if destClean != "" {
				destDisplay = "/" + destClean + "/" + finalName
			}
			destKey := destClean + "/" + strings.ToLower(finalName)
			if otherID, clash := simulatedTargets[destKey]; clash && otherID != f.ID {
				addErr(fmt.Sprintf("op[%d]: destination collision — both %s and %s map to %s", i, otherID, f.ID, destDisplay))
			} else {
				simulatedTargets[destKey] = f.ID
			}

		case OpTrashDuplicate:
			if op.FileID == "" || op.KeepID == "" {
				continue
			}
			if trashedSet[op.KeepID] {
				addErr(fmt.Sprintf("op[%d]: keep_id %s is also scheduled to be trashed in this plan", i, op.KeepID))
				continue
			}
			victim, err := store.GetFile(acct.Name, op.FileID)
			if err != nil {
				addErr(fmt.Sprintf("op[%d]: file_id %v", i, err))
				continue
			}
			keeper, err := store.GetFile(acct.Name, op.KeepID)
			if err != nil {
				addErr(fmt.Sprintf("op[%d]: keep_id %v", i, err))
				continue
			}
			if victim.Trashed || keeper.Trashed {
				addErr(fmt.Sprintf("op[%d]: duplicate victim or keeper is already trashed", i))
				continue
			}
			if victim.IsFolder() || keeper.IsFolder() {
				addErr(fmt.Sprintf("op[%d]: trash_duplicate only supports regular files, not folders", i))
				continue
			}
			if victim.MD5 == "" || keeper.MD5 == "" {
				addErr(fmt.Sprintf("op[%d]: cannot verify duplicate without MD5 checksum (victim=%q, keeper=%q)", i, victim.MD5, keeper.MD5))
				continue
			}
			if victim.MD5 != keeper.MD5 || victim.Size != keeper.Size {
				addErr(fmt.Sprintf("op[%d]: MD5/size mismatch between %s (%s, %dB) and keep_id %s (%s, %dB)",
					i, victim.ID, victim.MD5, victim.Size, keeper.ID, keeper.MD5, keeper.Size))
				continue
			}
			rep.BytesReclaimed += victim.Size

		case OpTrashEmptyFolder:
			if op.FileID == "" {
				continue
			}
			fld, err := store.GetFile(acct.Name, op.FileID)
			if err != nil {
				addErr(fmt.Sprintf("op[%d]: %v", i, err))
				continue
			}
			if fld.Trashed {
				addErr(fmt.Sprintf("op[%d]: folder %s (%s) is already trashed", i, fld.ID, fld.Name))
				continue
			}
			if !fld.IsFolder() {
				addErr(fmt.Sprintf("op[%d]: trash_empty_folder target %s (%s) is a file, not a folder", i, fld.ID, fld.Name))
				continue
			}
			if movedIntoFolderID[fld.ID] {
				addErr(fmt.Sprintf("op[%d]: folder %s (%s) receives files in this plan and will not be empty", i, fld.ID, fld.Name))
				continue
			}
			// Verify all current non-trashed children are vacated by move/trash operations in this plan.
			children, _ := store.ListChildren(acct.Name, fld.ID, false, 1000)
			for _, ch := range children {
				if !vacatedItems[ch.ID] {
					addErr(fmt.Sprintf("op[%d]: folder %s (%s) is not empty (still contains %s %q)", i, fld.ID, fld.Name, ch.ID, ch.Name))
					break
				}
			}
		}
	}

	return rep
}

// ApplyPlan validates and executes a reorganisation plan, writing a rollback journal on live runs.
func ApplyPlan(ctx context.Context, plan *Plan, acct config.Account, store *index.Store, backend drive.Backend, journalsDir string, dryRun bool) (*ApplyResult, error) {
	val := ValidatePlan(plan, acct, store)
	res := &ApplyResult{
		DryRun:     dryRun,
		Validation: *val,
		Actions:    []string{},
	}
	if !val.Valid {
		noun := "errors"
		if len(val.Errors) == 1 {
			noun = "error"
		}
		return res, fmt.Errorf("plan failed validation (%d %s): %s", len(val.Errors), noun, strings.Join(val.Errors, "; "))
	}

	if dryRun {
		for _, op := range plan.Operations {
			switch op.Op {
			case OpMkdir:
				res.Actions = append(res.Actions, fmt.Sprintf("[dry-run] mkdir /%s", config.CleanRemotePath(op.Path)))
			case OpMove:
				f, _ := store.GetFile(acct.Name, op.FileID)
				name := op.FileID
				if f != nil {
					name = f.Name
				}
				if strings.TrimSpace(op.ToFolder) == "" {
					res.Actions = append(res.Actions, fmt.Sprintf("[dry-run] rename %s (%s) -> %s", op.FileID, name, op.Rename))
				} else {
					dest := "/" + config.CleanRemotePath(op.ToFolder)
					if op.Rename != "" {
						res.Actions = append(res.Actions, fmt.Sprintf("[dry-run] move %s (%s) -> %s/%s", op.FileID, name, strings.TrimRight(dest, "/"), op.Rename))
					} else {
						res.Actions = append(res.Actions, fmt.Sprintf("[dry-run] move %s (%s) -> %s", op.FileID, name, dest))
					}
				}
			case OpTrashDuplicate:
				f, _ := store.GetFile(acct.Name, op.FileID)
				name := op.FileID
				if f != nil {
					name = f.Name
				}
				res.Actions = append(res.Actions, fmt.Sprintf("[dry-run] trash_duplicate %s (%s), keeping %s", op.FileID, name, op.KeepID))
			case OpTrashEmptyFolder:
				f, _ := store.GetFile(acct.Name, op.FileID)
				name := op.FileID
				if f != nil {
					name = f.Name
				}
				res.Actions = append(res.Actions, fmt.Sprintf("[dry-run] trash_empty_folder %s (%s)", op.FileID, name))
			}
		}
		return res, nil
	}

	journal := &Journal{
		Version:   PlanVersion,
		Account:   acct.Name,
		Summary:   plan.Summary,
		AppliedAt: time.Now().UTC(),
	}

	saveJournal := func() (string, error) {
		if len(journal.Entries) == 0 {
			return "", nil
		}
		if err := os.MkdirAll(journalsDir, 0o700); err != nil {
			return "", err
		}
		fname := fmt.Sprintf("%s-%s.json", journal.AppliedAt.Format("20060102-150405"), acct.Name)
		jPath := filepath.Join(journalsDir, fname)
		data, err := json.MarshalIndent(journal, "", "  ")
		if err != nil {
			return "", err
		}
		data = append(data, '\n')
		if err := os.WriteFile(jPath, data, 0o600); err != nil {
			return "", err
		}
		return jPath, nil
	}

	folderCache := map[string]string{"": acct.RootFolderID}
	ensureFolderPath := func(clean string) (string, error) {
		if id, ok := folderCache[clean]; ok {
			return id, nil
		}
		currID := acct.RootFolderID
		built := ""
		for _, seg := range strings.Split(clean, "/") {
			if seg == "" {
				continue
			}
			if built == "" {
				built = seg
			} else {
				built += "/" + seg
			}
			if id, ok := folderCache[built]; ok {
				currID = id
				continue
			}
			// Check whether it already existed in SQLite so journal only marks newly created folders.
			_, existedErr := store.ResolvePath(acct.Name, acct.RootFolderID, built)
			fld, err := backend.EnsureFolder(ctx, currID, seg)
			if err != nil {
				return "", err
			}
			_ = store.UpsertFile(acct.Name, fld)
			folderCache[built] = fld.ID
			currID = fld.ID
			if existedErr != nil {
				journal.Entries = append(journal.Entries, JournalEntry{
					Op:            OpMkdir,
					FileID:        fld.ID,
					CreatedFolder: true,
					CreatedPath:   "/" + built,
				})
			}
		}
		return currID, nil
	}

	var runErr error

	// Execute mkdirs first so folder cache is warm.
	for _, op := range plan.Operations {
		if op.Op != OpMkdir {
			continue
		}
		clean := config.CleanRemotePath(op.Path)
		id, err := ensureFolderPath(clean)
		if err != nil {
			runErr = fmt.Errorf("mkdir /%s: %w", clean, err)
			break
		}
		res.Applied++
		res.Actions = append(res.Actions, fmt.Sprintf("mkdir /%s (id:%s)", clean, id))
	}

	// Execute moves and duplicate trashes before empty-folder cleanup so vacated folders become empty first.
	if runErr == nil {
		for _, op := range plan.Operations {
			switch op.Op {
			case OpMove:
				live, err := backend.GetFile(ctx, op.FileID)
				if err != nil {
					runErr = fmt.Errorf("fetch live file %s: %w", op.FileID, err)
					break
				}
				origParent := ""
				if len(live.Parents) > 0 {
					origParent = live.Parents[0]
				}
				destID := origParent
				destDisplay := ""
				if strings.TrimSpace(op.ToFolder) != "" {
					destClean := config.CleanRemotePath(op.ToFolder)
					destID, err = ensureFolderPath(destClean)
					if err != nil {
						runErr = fmt.Errorf("ensure destination /%s: %w", destClean, err)
						break
					}
					destDisplay = "/" + destClean
				}
				updated, err := backend.Move(ctx, live.ID, destID, origParent, op.Rename)
				if err != nil {
					runErr = err
					break
				}
				_ = store.UpsertFile(acct.Name, updated)
				journal.Entries = append(journal.Entries, JournalEntry{
					Op:           OpMove,
					FileID:       live.ID,
					OrigParentID: origParent,
					NewParentID:  destID,
					OrigName:     live.Name,
					NewName:      updated.Name,
					Reason:       op.Reason,
				})
				res.Applied++
				if destDisplay == "" {
					res.Actions = append(res.Actions, fmt.Sprintf("rename %s (%s -> %s)", live.ID, live.Name, updated.Name))
				} else {
					res.Actions = append(res.Actions, fmt.Sprintf("move %s (%s -> %s/%s)", live.ID, live.Name, strings.TrimRight(destDisplay, "/"), updated.Name))
				}

			case OpTrashDuplicate:
				liveVictim, err := backend.GetFile(ctx, op.FileID)
				if err != nil {
					runErr = fmt.Errorf("verify live duplicate %s: %w", op.FileID, err)
					break
				}
				liveKeeper, err := backend.GetFile(ctx, op.KeepID)
				if err != nil {
					runErr = fmt.Errorf("verify live keeper %s: %w", op.KeepID, err)
					break
				}
				if liveKeeper.Trashed || liveVictim.MD5 == "" || liveVictim.MD5 != liveKeeper.MD5 {
					runErr = fmt.Errorf("live duplicate check failed for %s vs keep_id %s (refusing to trash)", op.FileID, op.KeepID)
					break
				}
				if err := backend.Trash(ctx, liveVictim.ID); err != nil {
					runErr = err
					break
				}
				_ = store.MarkTrashed(acct.Name, liveVictim.ID)
				journal.Entries = append(journal.Entries, JournalEntry{
					Op:       OpTrashDuplicate,
					FileID:   liveVictim.ID,
					OrigName: liveVictim.Name,
					Reason:   op.Reason,
				})
				res.Applied++
				res.Actions = append(res.Actions, fmt.Sprintf("trash_duplicate %s (%s), kept %s", liveVictim.ID, liveVictim.Name, liveKeeper.ID))
			}
			if runErr != nil {
				break
			}
		}
	}

	// Execute trash_empty_folder last (deepest folders first so nested empty folders clear cleanly).
	if runErr == nil {
		for _, op := range plan.Operations {
			if op.Op != OpTrashEmptyFolder {
				continue
			}
			children, _ := store.ListChildren(acct.Name, op.FileID, false, 1)
			if len(children) > 0 {
				runErr = fmt.Errorf("folder %s still has active child %s (%s); refusing to trash", op.FileID, children[0].ID, children[0].Name)
				break
			}
			liveFld, err := backend.GetFile(ctx, op.FileID)
			if err != nil {
				runErr = fmt.Errorf("fetch folder %s: %w", op.FileID, err)
				break
			}
			if err := backend.Trash(ctx, liveFld.ID); err != nil {
				runErr = err
				break
			}
			_ = store.MarkTrashed(acct.Name, liveFld.ID)
			journal.Entries = append(journal.Entries, JournalEntry{
				Op:       OpTrashEmptyFolder,
				FileID:   liveFld.ID,
				OrigName: liveFld.Name,
				Reason:   op.Reason,
			})
			res.Applied++
			res.Actions = append(res.Actions, fmt.Sprintf("trash_empty_folder %s (%s)", liveFld.ID, liveFld.Name))
		}
	}

	jPath, jErr := saveJournal()
	if jErr != nil && runErr == nil {
		runErr = fmt.Errorf("save rollback journal: %w", jErr)
	}
	res.JournalPath = jPath
	return res, runErr
}

// RollbackJournal reverses an applied plan journal in strict reverse order.
func RollbackJournal(ctx context.Context, journal *Journal, acct config.Account, store *index.Store, backend drive.Backend, dryRun bool) (*RollbackResult, error) {
	if err := acct.RequireWrite(); err != nil {
		return nil, err
	}
	if journal.Account != "" && journal.Account != acct.Name {
		return nil, fmt.Errorf("journal belongs to account %q, not %q", journal.Account, acct.Name)
	}
	if len(journal.Entries) == 0 {
		return nil, errors.New("journal contains no entries to roll back")
	}

	res := &RollbackResult{DryRun: dryRun, Actions: []string{}}
	// Track items simulated as moved out / trashed during dry-run so folder emptiness checks are accurate!
	dryVacatedFromParent := make(map[string]map[string]bool) // parentID -> set of fileIDs leaving it
	markDryVacated := func(parentID, fileID string) {
		if parentID == "" || fileID == "" {
			return
		}
		if dryVacatedFromParent[parentID] == nil {
			dryVacatedFromParent[parentID] = make(map[string]bool)
		}
		dryVacatedFromParent[parentID][fileID] = true
	}

	for i := len(journal.Entries) - 1; i >= 0; i-- {
		e := journal.Entries[i]
		switch e.Op {
		case OpTrashEmptyFolder, OpTrashDuplicate:
			if dryRun {
				res.Actions = append(res.Actions, fmt.Sprintf("[dry-run] untrash %s (%s)", e.FileID, e.OrigName))
				continue
			}
			restored, err := backend.Untrash(ctx, e.FileID)
			if err != nil {
				return res, err
			}
			_ = store.UpsertFile(acct.Name, restored)
			res.Reverted++
			res.Actions = append(res.Actions, fmt.Sprintf("untrash %s (%s)", e.FileID, restored.Name))

		case OpMove:
			if dryRun {
				if e.NewParentID != e.OrigParentID {
					markDryVacated(e.NewParentID, e.FileID)
				}
				res.Actions = append(res.Actions, fmt.Sprintf("[dry-run] restore %s -> parent:%s name:%s", e.FileID, e.OrigParentID, e.OrigName))
				continue
			}
			restored, err := backend.Move(ctx, e.FileID, e.OrigParentID, e.NewParentID, e.OrigName)
			if err != nil {
				return res, err
			}
			_ = store.UpsertFile(acct.Name, restored)
			res.Reverted++
			res.Actions = append(res.Actions, fmt.Sprintf("restore %s -> parent:%s name:%s", e.FileID, e.OrigParentID, restored.Name))

		case OpMkdir:
			if !e.CreatedFolder {
				continue
			}
			children, _ := store.ListChildren(acct.Name, e.FileID, false, 1000)
			remaining := 0
			for _, ch := range children {
				if dryRun && dryVacatedFromParent[e.FileID][ch.ID] {
					continue
				}
				remaining++
			}
			if remaining > 0 {
				res.Actions = append(res.Actions, fmt.Sprintf("keep non-empty folder %s (%s)", e.FileID, e.CreatedPath))
				continue
			}
			if dryRun {
				// Record this folder itself as leaving its parent so parent dry-run check sees it clear too!
				if fld, err := store.GetFile(acct.Name, e.FileID); err == nil && len(fld.Parents) > 0 {
					markDryVacated(fld.Parents[0], e.FileID)
				}
				res.Actions = append(res.Actions, fmt.Sprintf("[dry-run] trash empty created folder %s (%s)", e.FileID, e.CreatedPath))
				continue
			}
			if err := backend.Trash(ctx, e.FileID); err != nil {
				return res, err
			}
			_ = store.MarkTrashed(acct.Name, e.FileID)
			res.Reverted++
			res.Actions = append(res.Actions, fmt.Sprintf("trash empty created folder %s (%s)", e.FileID, e.CreatedPath))
		}
	}

	return res, nil
}
