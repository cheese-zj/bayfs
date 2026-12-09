package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/cheese-zj/agentdrive/internal/app"
	"github.com/cheese-zj/agentdrive/internal/organize"
	"github.com/cheese-zj/agentdrive/internal/workspace"
)

const (
	ServerName      = "agentdrive"
	ProtocolVersion = "2024-11-05"
)

// ServerVersion is reported in MCP initialize serverInfo and synced with cli.Version.
var ServerVersion = "0.2.0"

// Server implements a JSON-RPC 2.0 MCP server over stdio.
type Server struct {
	app *app.App
}

// NewServer constructs an MCP server backed by a.
func NewServer(a *app.App) *Server {
	return &Server{app: a}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type toolDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

type toolCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type toolCallResult struct {
	Content []contentItem `json:"content"`
	IsError bool          `json:"isError,omitempty"`
}

type contentItem struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// ServeStdio reads newline-delimited JSON-RPC 2.0 requests from in and writes responses to out.
func (s *Server) ServeStdio(ctx context.Context, in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	enc := json.NewEncoder(out)

	for scanner.Scan() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal(line, &req); err != nil {
			_ = enc.Encode(rpcResponse{
				JSONRPC: "2.0",
				ID:      json.RawMessage("null"),
				Error:   &rpcError{Code: -32700, Message: "parse error: " + err.Error()},
			})
			continue
		}
		resp := s.HandleRequest(ctx, req)
		if resp != nil {
			if err := enc.Encode(resp); err != nil {
				return err
			}
		}
	}
	return scanner.Err()
}

// HandleRequest processes a single JSON-RPC 2.0 request. Returns nil for notifications.
func (s *Server) HandleRequest(ctx context.Context, req rpcRequest) *rpcResponse {
	// Notifications omit "id".
	isNotification := len(req.ID) == 0 || string(req.ID) == "null" && req.Method == "notifications/initialized"

	switch req.Method {
	case "initialize":
		proto := ProtocolVersion
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if len(req.Params) > 0 && json.Unmarshal(req.Params, &p) == nil && p.ProtocolVersion != "" {
			proto = p.ProtocolVersion
		}
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": proto,
				"capabilities": map[string]any{
					"tools": map[string]any{},
				},
				"serverInfo": map[string]any{
					"name":    ServerName,
					"version": ServerVersion,
				},
			},
		}

	case "notifications/initialized":
		return nil

	case "ping":
		if isNotification {
			return nil
		}
		return &rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}

	case "tools/list":
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"tools": toolCatalog(),
			},
		}

	case "tools/call":
		var params toolCallParams
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return &rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &rpcError{Code: -32602, Message: "invalid tool call params: " + err.Error()},
			}
		}
		res := s.callTool(ctx, params.Name, params.Arguments)
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  res,
		}

	default:
		if isNotification {
			return nil
		}
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32601, Message: fmt.Sprintf("method %q not found", req.Method)},
		}
	}
}

func (s *Server) callTool(ctx context.Context, name string, rawArgs json.RawMessage) toolCallResult {
	if len(rawArgs) == 0 {
		rawArgs = json.RawMessage("{}")
	}

	switch name {
	case "drive_accounts":
		accts, err := s.app.ListAccounts()
		return encodeToolResult(accts, err)

	case "drive_sync":
		var args struct {
			Account string `json:"account"`
			All     bool   `json:"all"`
			Full    bool   `json:"full"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errToolResult(err)
		}
		res, err := s.app.Sync(ctx, args.Account, args.All, args.Full)
		return encodeToolResult(res, err)

	case "drive_ls":
		var args struct {
			Target  string `json:"target"`
			Limit   int    `json:"limit"`
			Refresh bool   `json:"refresh"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errToolResult(err)
		}
		res, err := s.app.List(ctx, args.Target, args.Limit, args.Refresh)
		return encodeToolResult(res, err)

	case "drive_tree":
		var args struct {
			Target   string `json:"target"`
			MaxDepth int    `json:"max_depth"`
			Limit    *int   `json:"limit"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errToolResult(err)
		}
		if args.Target == "" {
			args.Target = "/"
		}
		limit := 500
		if args.Limit != nil {
			limit = *args.Limit
		}
		res, err := s.app.Tree(ctx, args.Target, args.MaxDepth, limit)
		return encodeToolResult(res, err)

	case "drive_stat":
		var args struct {
			Target string `json:"target"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errToolResult(err)
		}
		res, err := s.app.ResolveTarget(ctx, args.Target, true)
		if err != nil {
			return errToolResult(err)
		}
		return encodeToolResult(map[string]any{
			"account": res.Account.Name,
			"path":    res.Path,
			"file":    res.File,
		}, nil)

	case "drive_search":
		var args struct {
			Query   string `json:"query"`
			Account string `json:"account"`
			All     bool   `json:"all"`
			Local   bool   `json:"local"`
			Limit   int    `json:"limit"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errToolResult(err)
		}
		res, err := s.app.Search(ctx, args.Query, args.Account, args.All, !args.Local, args.Limit)
		return encodeToolResult(res, err)

	case "drive_read":
		var args struct {
			Target   string `json:"target"`
			MaxBytes int64  `json:"max_bytes"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errToolResult(err)
		}
		res, err := s.app.Read(ctx, args.Target, args.MaxBytes)
		return encodeToolResult(res, err)

	case "drive_mkdir":
		var args struct {
			Target string `json:"target"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errToolResult(err)
		}
		res, err := s.app.Mkdir(ctx, args.Target)
		if err != nil {
			return errToolResult(err)
		}
		return encodeToolResult(map[string]any{
			"account": res.Account.Name,
			"path":    res.Path,
			"id":      res.File.ID,
		}, nil)

	case "drive_upload":
		var args struct {
			LocalPath string `json:"local_path"`
			Target    string `json:"target"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errToolResult(err)
		}
		res, err := s.app.Upload(ctx, args.LocalPath, args.Target)
		if err != nil {
			return errToolResult(err)
		}
		return encodeToolResult(map[string]any{
			"account": res.Account.Name,
			"path":    res.Path,
			"id":      res.File.ID,
			"size":    res.File.Size,
		}, nil)

	case "drive_trash":
		var args struct {
			Target string `json:"target"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errToolResult(err)
		}
		res, err := s.app.Trash(ctx, args.Target)
		if err != nil {
			return errToolResult(err)
		}
		return encodeToolResult(map[string]any{
			"trashed": true,
			"account": res.Account.Name,
			"path":    res.Path,
			"id":      res.File.ID,
		}, nil)

	case "drive_workspace_pull":
		var args struct {
			Dir          string   `json:"dir"`
			Filters      []string `json:"filters"`
			MaxFileBytes int64    `json:"max_file_bytes"`
			Force        bool     `json:"force"`
			NoRefresh    bool     `json:"no_refresh"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errToolResult(err)
		}
		if args.Dir == "" {
			args.Dir = "."
		}
		res, err := s.app.WorkspacePull(ctx, args.Dir, workspace.PullOptions{
			FilterPaths:  args.Filters,
			MaxFileBytes: args.MaxFileBytes,
			Force:        args.Force,
			RefreshIndex: !args.NoRefresh,
		})
		return encodeToolResult(res, err)

	case "drive_workspace_status":
		var args struct {
			Dir     string `json:"dir"`
			Refresh bool   `json:"refresh"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errToolResult(err)
		}
		if args.Dir == "" {
			args.Dir = "."
		}
		ws, entries, err := s.app.WorkspaceStatus(ctx, args.Dir, args.Refresh)
		if err != nil {
			return errToolResult(err)
		}
		return encodeToolResult(map[string]any{
			"workspace_root": ws.RootDir,
			"account":        ws.Manifest.Account,
			"remote_path":    ws.Manifest.RemotePath,
			"entries":        entries,
		}, nil)

	case "drive_workspace_diff":
		var args struct {
			Dir     string   `json:"dir"`
			Filters []string `json:"filters"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errToolResult(err)
		}
		if args.Dir == "" {
			args.Dir = "."
		}
		res, err := s.app.WorkspaceDiff(ctx, args.Dir, args.Filters)
		return encodeToolResult(res, err)

	case "drive_workspace_push":
		var args struct {
			Dir         string   `json:"dir"`
			Filters     []string `json:"filters"`
			DryRun      bool     `json:"dry_run"`
			AllowDelete bool     `json:"allow_delete"`
			Force       bool     `json:"force"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errToolResult(err)
		}
		if args.Dir == "" {
			args.Dir = "."
		}
		res, err := s.app.WorkspacePush(ctx, args.Dir, workspace.PushOptions{
			FilterPaths: args.Filters,
			DryRun:      args.DryRun,
			AllowDelete: args.AllowDelete,
			Force:       args.Force,
		})
		return encodeToolResult(res, err)

	case "drive_audit":
		var args struct {
			Target   string `json:"target"`
			MaxItems int    `json:"max_items"`
			Refresh  bool   `json:"refresh"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errToolResult(err)
		}
		if args.Target == "" {
			args.Target = "/"
		}
		res, err := s.app.Audit(ctx, args.Target, args.MaxItems, args.Refresh)
		return encodeToolResult(res, err)

	case "drive_plan_validate":
		var args struct {
			Plan    json.RawMessage `json:"plan"`
			Account string          `json:"account"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errToolResult(err)
		}
		plan, err := organize.ParsePlanBytes(args.Plan)
		if err != nil {
			return errToolResult(err)
		}
		res, err := s.app.ValidatePlan(plan, args.Account)
		return encodeToolResult(res, err)

	case "drive_plan_apply":
		var args struct {
			Plan    json.RawMessage `json:"plan"`
			Account string          `json:"account"`
			DryRun  bool            `json:"dry_run"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errToolResult(err)
		}
		plan, err := organize.ParsePlanBytes(args.Plan)
		if err != nil {
			return errToolResult(err)
		}
		res, err := s.app.ApplyPlan(ctx, plan, args.Account, args.DryRun)
		return encodeToolResult(res, err)

	case "drive_plan_rollback":
		var args struct {
			JournalPath string `json:"journal_path"`
			Account     string `json:"account"`
			DryRun      bool   `json:"dry_run"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errToolResult(err)
		}
		j, err := organize.LoadJournal(args.JournalPath)
		if err != nil {
			return errToolResult(err)
		}
		res, err := s.app.RollbackJournal(ctx, j, args.Account, args.DryRun)
		return encodeToolResult(res, err)

	default:
		return errToolResult(fmt.Errorf("unknown tool %q", name))
	}
}

func encodeToolResult(v any, err error) toolCallResult {
	if err != nil {
		return errToolResult(err)
	}
	b, merr := json.MarshalIndent(v, "", "  ")
	if merr != nil {
		return errToolResult(merr)
	}
	return toolCallResult{
		Content: []contentItem{{Type: "text", Text: string(b)}},
	}
}

func errToolResult(err error) toolCallResult {
	return toolCallResult{
		IsError: true,
		Content: []contentItem{{Type: "text", Text: err.Error()}},
	}
}

func toolCatalog() []toolDefinition {
	return []toolDefinition{
		{
			Name:        "drive_accounts",
			Description: "List connected Google Drive accounts, their isolation mode (agent-disk/readonly/full), local access policy (rw/ro), indexed file count, and free storage quota.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "drive_sync",
			Description: "Sync remote Drive metadata into the local SQLite index using the incremental Drive Changes API.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"account": map[string]any{"type": "string", "description": "Account name (omit for default account)"},
					"all":     map[string]any{"type": "boolean", "description": "Sync all connected accounts"},
					"full":    map[string]any{"type": "boolean", "description": "Force a full metadata rebuild"},
				},
			},
		},
		{
			Name:        "drive_ls",
			Description: "List contents of a remote Google Drive folder from the local SQLite index (instant, zero blob downloads). Target format: '<account>:/path', '<account>:id:<id>', or '/path'.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"target":  map[string]any{"type": "string", "description": "Folder path or ID (e.g. 'personal:/datasets' or '/')"},
					"limit":   map[string]any{"type": "integer", "description": "Max items to return (default 200)"},
					"refresh": map[string]any{"type": "boolean", "description": "Refresh incremental index before listing"},
				},
			},
		},
		{
			Name:        "drive_tree",
			Description: "Return a recursive folder tree from the local SQLite index in one call (instant, zero API calls).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"target":    map[string]any{"type": "string", "description": "Root folder target (default '/')"},
					"max_depth": map[string]any{"type": "integer", "description": "Maximum depth (0 = unlimited)"},
					"limit":     map[string]any{"type": "integer", "description": "Maximum items (default 500; 0 = unlimited)"},
				},
			},
		},
		{
			Name:        "drive_stat",
			Description: "Return detailed metadata for a remote Drive file or folder (ID, MIME type, size, MD5, modified time, web link).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"target"},
				"properties": map[string]any{
					"target": map[string]any{"type": "string", "description": "Remote file path or ID"},
				},
			},
		},
		{
			Name:        "drive_search",
			Description: "Search Google Drive using server-side full-text search (default) or instant local SQLite filename search (local=true), without downloading files.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"query"},
				"properties": map[string]any{
					"query":   map[string]any{"type": "string", "description": "Search query text"},
					"account": map[string]any{"type": "string", "description": "Account name (omit for default)"},
					"all":     map[string]any{"type": "boolean", "description": "Search across all configured accounts"},
					"local":   map[string]any{"type": "boolean", "description": "Search local SQLite index only (instant, offline)"},
					"limit":   map[string]any{"type": "integer", "description": "Max hits to return (default 30)"},
				},
			},
		},
		{
			Name:        "drive_read",
			Description: "Read a text file or auto-exported Google Doc (Markdown), Sheet (CSV), or Slides (text) with a strict byte limit to protect context windows.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"target"},
				"properties": map[string]any{
					"target":    map[string]any{"type": "string", "description": "Remote file path or ID"},
					"max_bytes": map[string]any{"type": "integer", "description": "Max bytes to return (default 65536)"},
				},
			},
		},
		{
			Name:        "drive_mkdir",
			Description: "Create a remote folder path in a writable account.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"target"},
				"properties": map[string]any{
					"target": map[string]any{"type": "string", "description": "Folder path to create (e.g. 'personal:/datasets/2026')"},
				},
			},
		},
		{
			Name:        "drive_upload",
			Description: "Upload a single local file to a remote path or folder in a writable account.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"local_path", "target"},
				"properties": map[string]any{
					"local_path": map[string]any{"type": "string", "description": "Absolute or relative local file path"},
					"target":     map[string]any{"type": "string", "description": "Remote folder or destination file path"},
				},
			},
		},
		{
			Name:        "drive_trash",
			Description: "Move a remote file or folder to Google Drive Trash (reversible; never permanently deletes).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"target"},
				"properties": map[string]any{
					"target": map[string]any{"type": "string", "description": "Remote file path or ID to move to Trash"},
				},
			},
		},
		{
			Name:        "drive_workspace_pull",
			Description: "Pull remote files from a bound agentdrive workspace into the local directory with size guards and conflict protection.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"dir":            map[string]any{"type": "string", "description": "Local workspace directory (default '.')"},
					"filters":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional relative paths or globs to pull selectively"},
					"max_file_bytes": map[string]any{"type": "integer", "description": "Max bytes per file (default 262144000)"},
					"force":          map[string]any{"type": "boolean", "description": "Overwrite locally modified files"},
					"no_refresh":     map[string]any{"type": "boolean", "description": "Skip refreshing index before pulling"},
				},
			},
		},
		{
			Name:        "drive_workspace_status",
			Description: "Inspect local additions, modifications, deletions, remote updates, and conflicts in a bound workspace.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"dir":     map[string]any{"type": "string", "description": "Local workspace directory (default '.')"},
					"refresh": map[string]any{"type": "boolean", "description": "Refresh remote index before checking status"},
				},
			},
		},
		{
			Name:        "drive_workspace_diff",
			Description: "Return unified text diffs of local edits against the last pulled workspace baseline.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"dir":     map[string]any{"type": "string", "description": "Local workspace directory (default '.')"},
					"filters": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional relative paths to diff"},
				},
			},
		},
		{
			Name:        "drive_workspace_push",
			Description: "Push local workspace changes back to Google Drive safely (supports dry_run, conflict checks, trash-only deletes).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"dir":          map[string]any{"type": "string", "description": "Local workspace directory (default '.')"},
					"filters":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional relative paths to push"},
					"dry_run":      map[string]any{"type": "boolean", "description": "Preview planned operations without modifying Drive"},
					"allow_delete": map[string]any{"type": "boolean", "description": "Move remotely deleted local files to Drive Trash"},
					"force":        map[string]any{"type": "boolean", "description": "Override remote conflict checks"},
				},
			},
		},
		{
			Name:        "drive_audit",
			Description: "Run an instant SQLite Drive health & messiness audit: exact MD5 duplicates, name collisions, root loose files, clutter patterns, empty folders, and largest files.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"target":    map[string]any{"type": "string", "description": "Account/folder target (default '/')"},
					"max_items": map[string]any{"type": "integer", "description": "Cap items per section (default 50)"},
					"refresh":   map[string]any{"type": "boolean", "description": "Refresh remote index before auditing"},
				},
			},
		},
		{
			Name:        "drive_plan_validate",
			Description: "Validate a declarative Drive reorganisation plan (mkdir, move, trash_duplicate, trash_empty_folder) offline against SQLite safety invariants before execution.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"plan"},
				"properties": map[string]any{
					"plan":    organize.PlanSchemaJSON(),
					"account": map[string]any{"type": "string", "description": "Optional account override"},
				},
			},
		},
		{
			Name:        "drive_plan_apply",
			Description: "Apply (or dry-run) a validated Drive reorganisation plan and write an atomic rollback journal.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"plan"},
				"properties": map[string]any{
					"plan":    organize.PlanSchemaJSON(),
					"account": map[string]any{"type": "string", "description": "Optional account override"},
					"dry_run": map[string]any{"type": "boolean", "description": "Preview planned operations without touching Drive"},
				},
			},
		},
		{
			Name:        "drive_plan_rollback",
			Description: "Undo an applied Drive reorganisation plan cleanly using its saved rollback journal.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"journal_path"},
				"properties": map[string]any{
					"journal_path": map[string]any{"type": "string", "description": "Path to saved rollback journal JSON"},
					"account":      map[string]any{"type": "string", "description": "Optional account override"},
					"dry_run":      map[string]any{"type": "boolean", "description": "Preview rollback operations without touching Drive"},
				},
			},
		},
	}
}
