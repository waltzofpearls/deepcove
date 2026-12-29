package session

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestHandleFsList(t *testing.T) {
	// Scope the home root to a temp dir so the listing is deterministic and confined.
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, d := range []string{"Dev", "Documents", ".hidden"} {
		if err := os.MkdirAll(filepath.Join(home, d), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, "note.txt"), []byte("x"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(home, "Dev", "myapp"), 0o755); err != nil {
		t.Fatalf("mkdir nested: %v", err)
	}

	svc := &Service{}

	tests := []struct {
		name       string
		path       string // "" = no ?path param (defaults to home)
		wantStatus int
		wantPath   string   // checked on 200 only; "" = skip
		wantParent string   // checked on 200 only
		wantNames  []string // checked on 200 only; directories, sorted
	}{
		{
			name:       "home root lists directories only, no parent",
			path:       "",
			wantStatus: http.StatusOK,
			wantPath:   home,
			wantParent: "",
			wantNames:  []string{".hidden", "Dev", "Documents"}, // note.txt excluded
		},
		{
			name:       "subdir lists children with parent set",
			path:       filepath.Join(home, "Dev"),
			wantStatus: http.StatusOK,
			wantParent: home,
			wantNames:  []string{"myapp"},
		},
		{
			name:       "the root offers the way to home, named for what you typed",
			path:       "/",
			wantStatus: http.StatusOK,
			wantPath:   "/",
			wantNames:  []string{strings.TrimPrefix(home, "/")},
		},
		{
			name:       "a folder on the way offers the rest of the road",
			path:       filepath.Dir(home),
			wantStatus: http.StatusOK,
			wantNames:  []string{filepath.Base(home)},
		},
		{
			name:       "path outside home is forbidden",
			path:       "/etc",
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "nonexistent path is 404",
			path:       filepath.Join(home, "nope"),
			wantStatus: http.StatusNotFound,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			url := "/api/fs/list"
			if tc.path != "" {
				url += "?path=" + tc.path
			}
			rec := httptest.NewRecorder()
			svc.handleFsList(rec, httptest.NewRequest(http.MethodGet, url, nil))
			if rec.Code != tc.wantStatus {
				t.Fatalf("status: want %d, got %d (%s)", tc.wantStatus, rec.Code, rec.Body.String())
			}
			if tc.wantStatus != http.StatusOK {
				return
			}
			var body FsListResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode: %v (body=%s)", err, rec.Body.String())
			}
			if tc.wantPath != "" && body.Path != tc.wantPath {
				t.Errorf("path: want %q, got %q", tc.wantPath, body.Path)
			}
			if body.Parent != tc.wantParent {
				t.Errorf("parent: want %q, got %q", tc.wantParent, body.Parent)
			}
			var names []string
			for _, e := range body.Entries {
				names = append(names, e.Name)
			}
			if !slices.Equal(names, tc.wantNames) {
				t.Errorf("entries: want %v, got %v", tc.wantNames, names)
			}
		})
	}
}

func TestPathRules_onTheWayTo(t *testing.T) {
	posix := pathRules{separator: "/"}
	windows := pathRules{separator: `\`, ignoresCase: true}
	cases := []struct {
		name  string
		rules pathRules
		home  string
		dir   string
		want  bool
	}{
		{name: "the root", rules: posix, home: "/Users/rollie", dir: "/", want: true},
		{name: "a folder above home", rules: posix, home: "/Users/rollie", dir: "/Users", want: true},
		{name: "home itself is listed normally", rules: posix, home: "/Users/rollie", dir: "/Users/rollie"},
		{name: "a folder beside the way", rules: posix, home: "/Users/rollie", dir: "/etc"},
		{name: "another user", rules: posix, home: "/Users/rollie", dir: "/Users/someone"},
		{name: "below home is listed normally", rules: posix, home: "/Users/rollie", dir: "/Users/rollie/Dev"},
		{name: "another case is another folder", rules: posix, home: "/Users/rollie", dir: "/users"},
		{name: "a windows drive root", rules: windows, home: `C:\Users\ana`, dir: `C:\`, want: true},
		{name: "a windows drive root typed in lower case", rules: windows, home: `C:\Users\ana`, dir: `c:\`, want: true},
		{name: "a windows folder above home", rules: windows, home: `C:\Users\ana`, dir: `C:\Users`, want: true},
		{name: "a windows folder above home in another case", rules: windows, home: `C:\Users\ana`, dir: `c:\USERS`, want: true},
		{name: "windows home itself", rules: windows, home: `C:\Users\ana`, dir: `C:\Users\ana`},
		{name: "windows home itself in another case", rules: windows, home: `C:\Users\ana`, dir: `c:\users\ANA`},
		{name: "another windows drive", rules: windows, home: `C:\Users\ana`, dir: `D:\`},
		{name: "a windows name that only starts the same", rules: windows, home: `C:\Users\ana`, dir: `C:\Use`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.rules.onTheWayTo(tc.home, tc.dir); got != tc.want {
				t.Errorf("onTheWayTo(%q, %q) = %v, want %v", tc.home, tc.dir, got, tc.want)
			}
		})
	}
}

func TestPathRules_isOrIsUnder(t *testing.T) {
	posix := pathRules{separator: "/"}
	windows := pathRules{separator: `\`, ignoresCase: true}
	cases := []struct {
		name  string
		rules pathRules
		home  string
		path  string
		want  bool
	}{
		{name: "home itself", rules: posix, home: "/Users/rollie", path: "/Users/rollie", want: true},
		{name: "a folder in home", rules: posix, home: "/Users/rollie", path: "/Users/rollie/Dev", want: true},
		{name: "a name that only starts the same", rules: posix, home: "/Users/rollie", path: "/Users/rollie2"},
		{name: "home in another case is another folder", rules: posix, home: "/Users/rollie", path: "/users/rollie/Dev"},
		{name: "above home", rules: posix, home: "/Users/rollie", path: "/Users"},
		{name: "windows home itself in another case", rules: windows, home: `C:\Users\ana`, path: `c:\users\ANA`, want: true},
		{name: "a windows folder in home, typed in another case", rules: windows, home: `C:\Users\ana`,
			path: `c:\users\ana\Dev`, want: true},
		{name: "a windows name that only starts the same", rules: windows, home: `C:\Users\ana`, path: `C:\Users\anabel`},
		{name: "above windows home", rules: windows, home: `C:\Users\ana`, path: `C:\Users`},
		{name: "a windows folder spelled with the kelvin sign is another folder", rules: windows,
			home: `C:\Users\kim`, path: "C:\\Users\\\u212Aim"},
		{name: "a windows folder with a letter that has no upper case", rules: windows,
			home: `C:\Users\straße`, path: `C:\Users\STRAßE\Dev`, want: true},
		{name: "a windows folder with a dotted capital i is another folder", rules: windows,
			home: `C:\Users\ilk`, path: "C:\\Users\\\u0130lk\\Dev"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.rules.isOrIsUnder(tc.home, tc.path); got != tc.want {
				t.Errorf("isOrIsUnder(%q, %q) = %v, want %v", tc.home, tc.path, got, tc.want)
			}
		})
	}
}
