package session

import (
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// FsEntry is a single subdirectory in an FsListResponse.
type FsEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// FsListResponse is the GET /api/fs/list payload: the directories the host-path
// picker/autocomplete shows. Parent is "" when Path is the home root (no "up").
type FsListResponse struct {
	Path    string    `json:"path"`
	Parent  string    `json:"parent"`
	Entries []FsEntry `json:"entries"`
}

// handleFsList lists the subdirectories of a host path so the New Session form can
// offer host-path autocomplete + a Browse modal. GET /api/fs/list?path=/abs/path
//
// Scope: the user's home directory subtree only. This mirrors the sandbox host path
// allowed root ($HOME) wired in start.go, so the picker can only reach folders that are
// actually shareable. Paths are cleaned (so "../" can't walk out at the string level)
// and prefix-checked against home before any read. Owner-only, local-trust model; a
// symlink inside home that points elsewhere is followed by ReadDir, which is acceptable
// here since the owner could share such a path directly anyway.
func (s *Service) handleFsList(w http.ResponseWriter, r *http.Request) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		writeErrorCode(w, http.StatusInternalServerError, codeInternal, "cannot resolve home directory")
		return
	}
	home = filepath.Clean(home)

	path := r.URL.Query().Get("path")
	if path == "" {
		path = home
	} else if !filepath.IsAbs(path) {
		path = filepath.Join(home, path)
	}
	path = filepath.Clean(path)

	// Confine to the home subtree. Allow home itself and anything beneath it.
	rules := hostPathRules()
	if !rules.isOrIsUnder(home, path) {
		// A folder on the way to home points at home instead of refusing. Typing "/" or "/Users" then
		// suggests the one place listing is allowed, rather than a 403 per keystroke.
		if rules.onTheWayTo(home, path) {
			// Named relative to what was typed, so the client's own prefix filter still matches it.
			// Building it by trimming a prefix broke at "/", where the prefix is "//" and nothing
			// matches, leaving the whole path as the name.
			name, err := filepath.Rel(path, home)
			if err != nil {
				name = home
			}
			writeJSON(w, http.StatusOK, FsListResponse{Path: path, Entries: []FsEntry{{
				Name: name,
				Path: home,
			}}})
			return
		}
		writeError(w, http.StatusForbidden, "path is outside the allowed home directory")
		return
	}

	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		writeError(w, http.StatusNotFound, "directory not found")
		return
	}
	if err != nil {
		writeErrorCode(w, http.StatusInternalServerError, codeInternal, "cannot read path")
		return
	}
	if !info.IsDir() {
		writeError(w, http.StatusBadRequest, "path is not a directory")
		return
	}

	dirents, err := os.ReadDir(path)
	if err != nil {
		writeError(w, http.StatusForbidden, "cannot list directory (permission denied?)")
		return
	}
	entries := make([]FsEntry, 0, len(dirents))
	for _, de := range dirents {
		if !de.IsDir() {
			continue
		}
		entries = append(entries, FsEntry{Name: de.Name(), Path: filepath.Join(path, de.Name())})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })

	parent := ""
	if !rules.same(path, home) {
		parent = filepath.Dir(path)
	}
	writeJSON(w, http.StatusOK, FsListResponse{Path: path, Parent: parent, Entries: entries})
}

type pathRules struct {
	separator   string
	ignoresCase bool
}

func hostPathRules() pathRules {
	return pathRules{separator: string(os.PathSeparator), ignoresCase: runtime.GOOS == "windows"}
}

// comparable is path in the form two paths are compared in. Windows compares names in upper case, one
// letter at a time, which is what strings.ToUpper does and strings.EqualFold does not.
func (r pathRules) comparable(path string) string {
	if r.ignoresCase {
		return strings.ToUpper(path)
	}
	return path
}

func (r pathRules) same(first, second string) bool {
	return r.comparable(first) == r.comparable(second)
}

func (r pathRules) isUnder(dir, path string) bool {
	dir, path = r.comparable(dir), r.comparable(path)
	if !strings.HasSuffix(dir, r.separator) {
		dir += r.separator
	}
	return len(path) > len(dir) && strings.HasPrefix(path, dir)
}

func (r pathRules) isOrIsUnder(dir, path string) bool {
	return r.same(dir, path) || r.isUnder(dir, path)
}

// onTheWayTo reports whether dir is an ancestor of target, such as "/" or "/Users" for a home under
// "/Users/you".
func (r pathRules) onTheWayTo(target, dir string) bool {
	return r.isUnder(dir, target)
}
