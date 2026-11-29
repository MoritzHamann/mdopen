package main

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadAndRenderGFM(t *testing.T) {
	md := []byte(strings.Join([]string{
		"# Hello World",
		"",
		"- [x] Done task",
		"- [ ] Open task",
		"",
		"~~struck~~ and https://example.com",
		"",
		"| Col A | Col B |",
		"| --- | --- |",
		"| 1 | 2 |",
	}, "\n"))

	mdFile := filepath.Join(t.TempDir(), "doc <1>.md")
	if err := os.WriteFile(mdFile, md, 0o600); err != nil {
		t.Fatalf("writing markdown file: %v", err)
	}

	html, err := readAndRender(mdFile)
	if err != nil {
		t.Fatalf("readAndRender failed: %v", err)
	}

	checks := []string{
		"<title>doc &lt;1&gt;.md</title>",
		`id="hello-world"`,
		`<input checked="" disabled="" type="checkbox">`,
		`<del>struck</del>`,
		`<a href="https://example.com">https://example.com</a>`,
		"<table>",
		"data:font/truetype;base64,",
	}
	for _, want := range checks {
		if !strings.Contains(html, want) {
			t.Errorf("expected rendered HTML to contain %q", want)
		}
	}
}

func TestPathToFileURL(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "unix path",
			in:   "/tmp/mdopen-test.html",
			want: "file:///tmp/mdopen-test.html",
		},
		{
			name: "unix path with spaces and special chars",
			in:   "/tmp/my dir/a#b%20c.html",
			want: "file:///tmp/my%20dir/a%23b%2520c.html",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := pathToFileURL(tc.in)
			if err != nil {
				t.Fatalf("pathToFileURL(%q) returned error: %v", tc.in, err)
			}
			if got != tc.want {
				t.Errorf("pathToFileURL(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestFindAvailableFileName(t *testing.T) {
	dir := t.TempDir()

	tests := []struct {
		name string
		md   string
		want []string
	}{
		{
			name: "existing files get numbered names",
			md:   "notes.md",
			want: []string{"notes.html", "notes-1.html", "notes-2.html"},
		},
		{
			name: "extensionless markdown file",
			md:   "README",
			want: []string{"README.html", "README-1.html"},
		},
		{
			name: "dotfile markdown file",
			md:   ".md",
			want: []string{".md.html"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mdPath := filepath.Join(dir, tc.md)
			for i, want := range tc.want {
				wantPath := filepath.Join(dir, want)
				got, err := findAvailableFileName(mdPath)
				if err != nil {
					t.Fatalf("round %d: %v", i, err)
				}
				if got != wantPath {
					t.Errorf("round %d: got %q, want %q", i, got, wantPath)
				}
				// Occupy the name so that the next round picks the next one.
				if err := os.WriteFile(got, []byte("<h1>v</h1>"), 0o644); err != nil {
					t.Fatalf("round %d: occupying %s: %v", i, got, err)
				}
			}
		})
	}
}

type errWriter struct{ err error }

func (w errWriter) Write([]byte) (int, error) { return 0, w.err }

func TestWriteHTML(t *testing.T) {
	var buf bytes.Buffer
	if err := writeHTML(&buf, "<p>hi</p>"); err != nil {
		t.Fatalf("writeHTML failed: %v", err)
	}
	if got, want := buf.String(), "<p>hi</p>"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}

	sentinel := errors.New("disk full")
	if err := writeHTML(errWriter{err: sentinel}, "<p>hi</p>"); !errors.Is(err, sentinel) {
		t.Errorf("writeHTML error = %v, want %v", err, sentinel)
	}
}

func TestIsFile(t *testing.T) {
	dir := t.TempDir()
	if err := ensureIsFile(dir); err == nil {
		t.Error("expected error for directory, got nil")
	}
	if err := ensureIsFile(filepath.Join(dir, "missing.md")); err == nil {
		t.Error("expected error for missing file, got nil")
	}

	file := filepath.Join(dir, "ok.md")
	if err := os.WriteFile(file, []byte("# ok"), 0o600); err != nil {
		t.Fatalf("writing test file: %v", err)
	}
	if err := ensureIsFile(file); err != nil {
		t.Errorf("unexpected error for valid file: %v", err)
	}
}

func TestServerHandler(t *testing.T) {
	dir := t.TempDir()
	mdFile := filepath.Join(dir, "test.md")
	assetFile := filepath.Join(dir, "diagram.txt")

	if err := os.WriteFile(mdFile, []byte("# Version 1"), 0o600); err != nil {
		t.Fatalf("writing markdown file: %v", err)
	}
	if err := os.WriteFile(assetFile, []byte("asset-body"), 0o600); err != nil {
		t.Fatalf("writing asset file: %v", err)
	}

	handler, err := newServerHandler(mdFile)
	if err != nil {
		t.Fatalf("newServerHandler failed: %v", err)
	}

	// 1. Initial render of /
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Version 1") {
		t.Errorf("expected Version 1 in body, got %q", rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	if !strings.Contains(rec.Body.String(), "data:font/truetype;base64,") {
		t.Error("expected inlined base64 font in server mode response")
	}

	// 2. Live reload on edit
	if err := os.WriteFile(mdFile, []byte("# Version 2"), 0o600); err != nil {
		t.Fatalf("updating markdown file: %v", err)
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Version 2") {
		t.Errorf("expected live reload to render Version 2, status=%d", rec.Code)
	}

	// 3. HEAD request on /
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodHead, "/", nil))
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Errorf("HEAD / status=%d bodyLen=%d, want 200 and empty body", rec.Code, rec.Body.Len())
	}

	// 4. Local static asset in markdown directory
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/diagram.txt", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "asset-body" {
		t.Errorf("GET /diagram.txt status=%d body=%q", rec.Code, rec.Body.String())
	}

	// 5. Disallowed method on /
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST / status = %d, want 405", rec.Code)
	}

	// 6. Missing markdown file returns 404 for GET and HEAD
	if err := os.Remove(mdFile); err != nil {
		t.Fatalf("removing markdown file: %v", err)
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("GET / after file deletion status = %d, want 404", rec.Code)
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodHead, "/", nil))
	if rec.Code != http.StatusNotFound || rec.Body.Len() != 0 {
		t.Errorf("HEAD / after file deletion status=%d bodyLen=%d, want 404 and empty body", rec.Code, rec.Body.Len())
	}
}
