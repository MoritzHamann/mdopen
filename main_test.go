package main

import (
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

func TestWriteHTMLBesideMarkdown(t *testing.T) {
	dir := t.TempDir()
	mdPath := filepath.Join(dir, "notes.md")

	p0, err := writeHTMLBesideMarkdown(mdPath, "<h1>v0</h1>")
	if err != nil {
		t.Fatalf("first write failed: %v", err)
	}
	if p0 != filepath.Join(dir, "notes.html") {
		t.Errorf("got %q, want %q", p0, filepath.Join(dir, "notes.html"))
	}

	p1, err := writeHTMLBesideMarkdown(mdPath, "<h1>v1</h1>")
	if err != nil {
		t.Fatalf("second write failed: %v", err)
	}
	if p1 != filepath.Join(dir, "notes-1.html") {
		t.Errorf("got %q, want %q", p1, filepath.Join(dir, "notes-1.html"))
	}

	p2, err := writeHTMLBesideMarkdown(mdPath, "<h1>v2</h1>")
	if err != nil {
		t.Fatalf("third write failed: %v", err)
	}
	if p2 != filepath.Join(dir, "notes-2.html") {
		t.Errorf("got %q, want %q", p2, filepath.Join(dir, "notes-2.html"))
	}

	content, err := os.ReadFile(p2)
	if err != nil {
		t.Fatalf("reading output HTML: %v", err)
	}
	if string(content) != "<h1>v2</h1>" {
		t.Errorf("got %q, want %q", string(content), "<h1>v2</h1>")
	}

	// Extensionless markdown filename
	noExtPath := filepath.Join(dir, "README")
	pNoExt, err := writeHTMLBesideMarkdown(noExtPath, "<p>readme</p>")
	if err != nil {
		t.Fatalf("extensionless write failed: %v", err)
	}
	if pNoExt != filepath.Join(dir, "README.html") {
		t.Errorf("got %q, want %q", pNoExt, filepath.Join(dir, "README.html"))
	}
}

func TestIsFile(t *testing.T) {
	dir := t.TempDir()
	if err := isFile(dir); err == nil {
		t.Error("expected error for directory, got nil")
	}
	if err := isFile(filepath.Join(dir, "missing.md")); err == nil {
		t.Error("expected error for missing file, got nil")
	}

	file := filepath.Join(dir, "ok.md")
	if err := os.WriteFile(file, []byte("# ok"), 0o600); err != nil {
		t.Fatalf("writing test file: %v", err)
	}
	if err := isFile(file); err != nil {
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
