package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"html/template"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
)

//go:embed site.css
var css string

//go:embed FiraCode.ttf
var firaCodeTTF []byte

var (
	combinedCSS template.CSS
	mdConverter = goldmark.New(
		goldmark.WithExtensions(extension.GFM),
		goldmark.WithParserOptions(parser.WithAutoHeadingID()),
	)
)

func init() {
	b64 := base64.StdEncoding.EncodeToString(firaCodeTTF)
	fontFace := fmt.Sprintf(
		"@font-face{font-family:\"Fira Code\";src:url(data:font/truetype;base64,%s) format('truetype');font-weight:400;font-style:normal;}\n",
		b64,
	)
	combinedCSS = template.CSS(fontFace + css)
}

var pageTemplate = template.Must(template.New("page").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}}</title>
<style>
{{.CSS}}
</style>
</head>
<body>
{{.Body}}
</body>
</html>`))

type pageData struct {
	Title string
	CSS   template.CSS
	Body  template.HTML
}

func main() {
	render := false
	flag.BoolVar(&render, "render", false, "Render HTML to a file next to the markdown file instead of starting a server")
	flag.BoolVar(&render, "r", false, "Shorthand for --render")

	port := 8080
	flag.IntVar(&port, "port", 8080, "Port for the webserver (0 for random available port)")
	flag.IntVar(&port, "p", 8080, "Shorthand for --port")

	flag.Usage = usage
	flag.Parse()

	if flag.NArg() < 1 {
		usage()
		os.Exit(1)
	}
	if flag.NArg() > 1 {
		fmt.Fprintf(os.Stderr, "error: expected a single markdown file, got %d arguments (flags must precede the filename)\n\n", flag.NArg())
		usage()
		os.Exit(1)
	}
	if port < 0 || port > 65535 {
		fmt.Fprintf(os.Stderr, "error: invalid port %d (must be between 0 and 65535)\n", port)
		os.Exit(1)
	}

	filename := flag.Arg(0)

	if render {
		if err := renderToFileAndOpen(filename); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if err := runServer(filename, port); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintf(os.Stderr, "Usage: mdopen [flags] <markdown-file>\n\n")
	fmt.Fprintln(os.Stderr, "Flags:")
	flag.PrintDefaults()
}

func ensureIsFile(filename string) error {
	info, err := os.Stat(filename)
	if err != nil {
		return fmt.Errorf("reading %s: %w", filename, err)
	}
	if info.IsDir() {
		return fmt.Errorf("%s is a directory, expected a markdown file", filename)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", filename)
	}
	return nil
}

func pathToFileURL(path string) (string, error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	slashPath := filepath.ToSlash(absPath)
	if !strings.HasPrefix(slashPath, "/") {
		slashPath = "/" + slashPath
	}
	u := &url.URL{
		Scheme: "file",
		Path:   slashPath,
	}
	return u.String(), nil
}

func readAndRender(filename string) (string, error) {
	md, err := os.ReadFile(filename)
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", filename, err)
	}

	var buf bytes.Buffer
	if err := mdConverter.Convert(md, &buf); err != nil {
		return "", fmt.Errorf("converting %s: %w", filename, err)
	}

	var html bytes.Buffer
	if err := pageTemplate.Execute(&html, pageData{
		Title: filepath.Base(filename),
		CSS:   combinedCSS,
		Body:  template.HTML(buf.String()),
	}); err != nil {
		return "", fmt.Errorf("rendering %s: %w", filename, err)
	}

	return html.String(), nil
}

func renderToFileAndOpen(filename string) error {
	if err := ensureIsFile(filename); err != nil {
		return err
	}

	html, err := readAndRender(filename)
	if err != nil {
		return err
	}

	outPath, err := findAvailableFileName(filename)
	if err != nil {
		return err
	}

	out, err := os.OpenFile(outPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return fmt.Errorf("creating %s: %w", outPath, err)
	}

	// Remove the file again if the write or the close fails: a partial HTML
	// file next to the Markdown file is worse than no file.
	committed := false
	defer func() {
		if !committed {
			_ = out.Close()
			_ = os.Remove(outPath)
		}
	}()

	if err := writeHTML(out, html); err != nil {
		return fmt.Errorf("writing %s: %w", outPath, err)
	}
	if err := out.Close(); err != nil {
		return fmt.Errorf("closing %s: %w", outPath, err)
	}
	committed = true

	fmt.Printf("Wrote %s\n", outPath)

	targetURL, err := pathToFileURL(outPath)
	if err != nil {
		return fmt.Errorf("building file URL: %w", err)
	}

	if err := openBrowser(targetURL); err != nil {
		return fmt.Errorf("opening browser: %w", err)
	}
	return nil
}

// findAvailableFileName returns <dir>/<stem>.html, or <dir>/<stem>-N.html if
// the file already exists. It does not create the file.
func findAvailableFileName(originalName string) (string, error) {
	baseDir := filepath.Dir(originalName)
	fullFileName := filepath.Base(originalName)
	fileName := strings.TrimSuffix(fullFileName, filepath.Ext(fullFileName))
	if fileName == "" {
		// Dotfiles like ".md" have Ext == base; keep base so we write ".md.html" instead of ".html".
		fileName = fullFileName
	}

	for n := 0; ; n++ {
		name := fileName + ".html"
		if n > 0 {
			name = fmt.Sprintf("%s-%d.html", fileName, n)
		}
		candidate := filepath.Join(baseDir, name)
		_, err := os.Stat(candidate)
		if errors.Is(err, os.ErrNotExist) {
			return candidate, nil
		}
		if err != nil {
			return "", fmt.Errorf("checking %s: %w", candidate, err)
		}
	}
}

// writeHTML writes html to w. It does not close w.
func writeHTML(w io.Writer, html string) error {
	if _, err := io.WriteString(w, html); err != nil {
		return err
	}
	return nil
}

func newServerHandler(filename string) (http.Handler, error) {
	absFile, err := filepath.Abs(filename)
	if err != nil {
		return nil, fmt.Errorf("resolving %s: %w", filename, err)
	}

	fileServer := http.FileServer(http.Dir(filepath.Dir(absFile)))

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			fileServer.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}

		if err := ensureIsFile(absFile); err != nil {
			fmt.Fprintf(os.Stderr, "error accessing %s: %v\n", absFile, err)
			status := http.StatusInternalServerError
			msg := "failed to access markdown file"
			if errors.Is(err, os.ErrNotExist) {
				status = http.StatusNotFound
				msg = "markdown file not found"
			}
			if r.Method == http.MethodHead {
				w.WriteHeader(status)
				return
			}
			http.Error(w, msg, status)
			return
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusOK)
			return
		}

		html, err := readAndRender(absFile)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error rendering %s: %v\n", absFile, err)
			if errors.Is(err, os.ErrNotExist) {
				http.Error(w, "markdown file not found", http.StatusNotFound)
				return
			}
			http.Error(w, "failed to render markdown file", http.StatusInternalServerError)
			return
		}

		if _, err := io.WriteString(w, html); err != nil {
			fmt.Fprintf(os.Stderr, "error writing response: %v\n", err)
		}
	})

	return mux, nil
}

// runServer starts a loopback HTTP server that regenerates the page on every request.
func runServer(filename string, port int) error {
	if err := ensureIsFile(filename); err != nil {
		return err
	}

	handler, err := newServerHandler(filename)
	if err != nil {
		return err
	}

	addr := fmt.Sprintf("127.0.0.1:%d", port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listening on %s: %w", addr, err)
	}

	actualPort := ln.Addr().(*net.TCPAddr).Port
	serverURL := fmt.Sprintf("http://127.0.0.1:%d", actualPort)
	fmt.Printf("Serving %s on %s\n", filename, serverURL)

	go func() {
		if err := openBrowser(serverURL); err != nil {
			fmt.Fprintf(os.Stderr, "warning: could not open browser: %v\n", err)
		}
	}()

	server := &http.Server{
		Handler: handler,
	}

	// sigCtx.Done() will fire if Ctrl-c was pressed
	sigCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// srvCtx.Done() will also fire when Ctrl-c was pressed.
	srvCtx, srvCancel := context.WithCancel(sigCtx)
	defer srvCancel()

	shutdownDone := make(chan struct{})

	// this goroutine will wait till either ctrl-c is pressed or the server already
	// exits. If Ctrl-c was pressed (sigCtx.Err() != nil), it starts a 5s graceful
	// shutdown, otherwise just returns (server already stopped).
	go func() {
		defer close(shutdownDone)
		<-srvCtx.Done()
		if sigCtx.Err() == nil {
			return
		}
		fmt.Println("\nShutting down...")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		// calling Shutdown() will stop Serve() immediately
		if err := server.Shutdown(shutdownCtx); err != nil {
			fmt.Fprintf(os.Stderr, "shutdown error: %v\n", err)
		}
	}()

	err = server.Serve(ln)
	// if the server exits unexpectedly, this will stop the goroutine.
	// in the case of ctrl-c, the goroutine has already stopped, but it
	// will clean up the context
	srvCancel()

	// waits till the goroutine stopped
	<-shutdownDone

	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("server error: %w", err)
	}
	return nil
}

// openBrowser opens the given URL in the system default browser.
func openBrowser(targetURL string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", targetURL)
	case "linux":
		cmd = exec.Command("xdg-open", targetURL)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", targetURL)
	default:
		return fmt.Errorf("unsupported OS: %s", runtime.GOOS)
	}
	// redirecting cmd's stderr own's stderr
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return err
	}
	return nil
}
