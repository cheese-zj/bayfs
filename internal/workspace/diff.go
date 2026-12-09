package workspace

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// FileDiff holds the diff output for one changed file in a workspace.
type FileDiff struct {
	Path    string `json:"path"`
	Kind    string `json:"kind"` // added, modified, deleted, exported_modified
	Binary  bool   `json:"binary,omitempty"`
	Unified string `json:"unified,omitempty"`
	Summary string `json:"summary,omitempty"`
}

// Diff computes unified diffs between the workspace baseline and local files.
func Diff(ws *Workspace, entries []StatusEntry, filterPaths []string) ([]FileDiff, error) {
	out := []FileDiff{}
	for _, e := range entries {
		if len(filterPaths) > 0 && !matchesAnyFilter(e.Path, filterPaths) {
			continue
		}
		switch e.Kind {
		case StatusAdded:
			full := filepath.Join(ws.RootDir, filepath.FromSlash(e.Path))
			data, err := os.ReadFile(full)
			if err != nil {
				return nil, err
			}
			if isBinaryBytes(data) || int64(len(data)) > MaxBaselineSnapshotSize {
				out = append(out, FileDiff{
					Path:    e.Path,
					Kind:    string(e.Kind),
					Binary:  isBinaryBytes(data),
					Summary: fmt.Sprintf("new file (%d bytes)", len(data)),
				})
				continue
			}
			out = append(out, FileDiff{
				Path:    e.Path,
				Kind:    string(e.Kind),
				Unified: unifiedDiff("/dev/null", "b/"+e.Path, nil, splitLines(string(data))),
			})

		case StatusDeleted:
			oldBytes, err := os.ReadFile(ws.BaselinePath(e.Path))
			if err != nil || isBinaryBytes(oldBytes) {
				out = append(out, FileDiff{
					Path:    e.Path,
					Kind:    string(e.Kind),
					Binary:  err == nil && isBinaryBytes(oldBytes),
					Summary: "deleted file",
				})
				continue
			}
			out = append(out, FileDiff{
				Path:    e.Path,
				Kind:    string(e.Kind),
				Unified: unifiedDiff("a/"+e.Path, "/dev/null", splitLines(string(oldBytes)), nil),
			})

		case StatusModified, StatusConflict, StatusExportedModified:
			full := filepath.Join(ws.RootDir, filepath.FromSlash(e.Path))
			newBytes, err := os.ReadFile(full)
			if err != nil {
				return nil, err
			}
			oldBytes, oldErr := os.ReadFile(ws.BaselinePath(e.Path))
			if oldErr != nil || isBinaryBytes(oldBytes) || isBinaryBytes(newBytes) || int64(len(newBytes)) > MaxBaselineSnapshotSize {
				out = append(out, FileDiff{
					Path:    e.Path,
					Kind:    string(e.Kind),
					Binary:  isBinaryBytes(newBytes) || (oldErr == nil && isBinaryBytes(oldBytes)),
					Summary: fmt.Sprintf("modified (%d bytes)", len(newBytes)),
				})
				continue
			}
			out = append(out, FileDiff{
				Path:    e.Path,
				Kind:    string(e.Kind),
				Unified: unifiedDiff("a/"+e.Path, "b/"+e.Path, splitLines(string(oldBytes)), splitLines(string(newBytes))),
			})
		}
	}
	return out, nil
}

func isBinaryBytes(b []byte) bool {
	if len(b) == 0 {
		return false
	}
	sample := b
	if len(sample) > 8192 {
		sample = sample[:8192]
	}
	if bytes.IndexByte(sample, 0) >= 0 {
		return true
	}
	return !utf8.Valid(sample)
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	lines := strings.Split(s, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

type diffOp struct {
	kind byte // ' ', '-', '+'
	text string
}

// unifiedDiff computes a compact LCS-based unified diff with 3 lines of context.
func unifiedDiff(oldLabel, newLabel string, a, b []string) string {
	ops := computeLineDiff(a, b)
	hasChanges := false
	for _, op := range ops {
		if op.kind != ' ' {
			hasChanges = true
			break
		}
	}
	if !hasChanges {
		return ""
	}

	var out strings.Builder
	fmt.Fprintf(&out, "--- %s\n+++ %s\n", oldLabel, newLabel)

	const ctxLines = 3
	n := len(ops)
	i := 0
	for i < n {
		// Advance to next changed op.
		for i < n && ops[i].kind == ' ' {
			i++
		}
		if i >= n {
			break
		}
		start := i - ctxLines
		if start < 0 {
			start = 0
		}
		end := i
		for end < n {
			if ops[end].kind != ' ' {
				end++
				continue
			}
			// Check if another change occurs within 2*ctxLines.
			nextChange := end
			for nextChange < n && nextChange-end <= 2*ctxLines && ops[nextChange].kind == ' ' {
				nextChange++
			}
			if nextChange < n && ops[nextChange].kind != ' ' {
				end = nextChange
			} else {
				end += ctxLines
				if end > n {
					end = n
				}
				break
			}
		}

		oldStart, newStart := 1, 1
		for k := 0; k < start; k++ {
			if ops[k].kind != '+' {
				oldStart++
			}
			if ops[k].kind != '-' {
				newStart++
			}
		}
		oldCount, newCount := 0, 0
		for k := start; k < end; k++ {
			if ops[k].kind != '+' {
				oldCount++
			}
			if ops[k].kind != '-' {
				newCount++
			}
		}
		fmt.Fprintf(&out, "@@ -%d,%d +%d,%d @@\n", oldStart, oldCount, newStart, newCount)
		for k := start; k < end; k++ {
			fmt.Fprintf(&out, "%c%s\n", ops[k].kind, ops[k].text)
		}
		i = end
	}
	return out.String()
}

func computeLineDiff(a, b []string) []diffOp {
	// Cap DP table for very large files to stay O(1) memory/time in pathological cases.
	if len(a)*len(b) > 4_000_000 {
		ops := make([]diffOp, 0, len(a)+len(b))
		for _, l := range a {
			ops = append(ops, diffOp{kind: '-', text: l})
		}
		for _, l := range b {
			ops = append(ops, diffOp{kind: '+', text: l})
		}
		return ops
	}

	m, n := len(a), len(b)
	dp := make([][]int, m+1)
	for i := range dp {
		dp[i] = make([]int, n+1)
	}
	for i := m - 1; i >= 0; i-- {
		for j := n - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}

	var ops []diffOp
	i, j := 0, 0
	for i < m && j < n {
		if a[i] == b[j] {
			ops = append(ops, diffOp{kind: ' ', text: a[i]})
			i++
			j++
		} else if dp[i+1][j] >= dp[i][j+1] {
			ops = append(ops, diffOp{kind: '-', text: a[i]})
			i++
		} else {
			ops = append(ops, diffOp{kind: '+', text: b[j]})
			j++
		}
	}
	for ; i < m; i++ {
		ops = append(ops, diffOp{kind: '-', text: a[i]})
	}
	for ; j < n; j++ {
		ops = append(ops, diffOp{kind: '+', text: b[j]})
	}
	return ops
}
