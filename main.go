package main

import (
	"bytes"
	"encoding/base64"
	_ "embed"
	"flag"
	"fmt"
	"html/template"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
)

//go:embed site.css
var css string

//go:embed FiraCode.ttf
var firaCodeTTF []byte

var firaCodeFontFace string

var mdConverter = goldmark.New(
	goldmark.WithExtensions(extension.Table),
)

func init() {
	b64 := base64.StdEncoding.EncodeToString(firaCodeTTF)
	firaCodeFontFace = fmt.Sprintf(
		"@font-face{font-family:\"Fira Code\";src:url(data:font/truetype;base64,%s) format('truetype');font-weight:400;font-style:normal;}\n",
		b64,
	)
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
	serve := false
	flag.BoolVar(&serve, "serve", false, "Start a webserver instead of writing a file")
	flag.BoolVar(&serve, "s", false, "Shorthand for --serve")

	port := 8080
	flag.IntVar(&port, "port", 8080, "Port for the webserver")
	flag.IntVar(&port, "p", 8080, "Shorthand for --port")

	flag.Usage = usage
	flag.Parse()

	if flag.NArg() < 1 {
		usage()
		os.Exit(1)
	}

	filename := flag.Arg(0)

	if serve {
		runServer(filename, port)
		return
	}

	html, err := readAndRender(filename)
	if err != nil {
		os.Exit(1)
	}

	writeAndOpen(html)
}

func usage() {
	fmt.Fprintf(os.Stderr, "Usage: mdopen [flags] <markdown-file>\n\n")
	fmt.Fprintf(os.Stderr, "Flags:\n")
	flag.PrintDefaults()
}

func readAndRender(filename string) (string, error) {
	md, err := os.ReadFile(filename)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error reading %s: %v\n", filename, err)
		return "", fmt.Errorf("Unable to read file: %w", err)
	}

	html, err := convertAndRender(filename, md)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error rendering page: %v\n", err)
		return "", fmt.Errorf("Unable to convert and render file: %w", err)
	}
	
	return html, nil
}

func convertAndRender(filename string, md []byte) (string, error) {
	var buf bytes.Buffer
	if err := mdConverter.Convert(md, &buf); err != nil {
		return "", fmt.Errorf("converting markdown: %w", err)
	}

	var html bytes.Buffer
	err := pageTemplate.Execute(&html, pageData{
		Title: filepath.Base(filename),
		CSS:   template.CSS(firaCodeFontFace + css),
		Body:  template.HTML(buf.String()),
	})
	return html.String(), err
}

// writeAndOpen writes the HTML to a temp file and opens it in the browser.
func writeAndOpen(html string) {
	tmpFile, err := os.CreateTemp("", "mdopen-*.html")
	if err != nil {
		fmt.Fprintf(os.Stderr, "error creating temp file: %v\n", err)
		os.Exit(1)
	}
	defer tmpFile.Close()

	if _, err := tmpFile.WriteString(html); err != nil {
		fmt.Fprintf(os.Stderr, "error writing temp file: %v\n", err)
		os.Exit(1)
	}

	path := tmpFile.Name()
	fmt.Printf("Wrote %s\n", path)

	if err := openBrowser("file://" + path); err != nil {
		fmt.Fprintf(os.Stderr, "error opening browser: %v\n", err)
		os.Exit(1)
	}
}

// runServer starts an HTTP server that regenerates the page on every request.
func runServer(filename string, port int) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		html, err := readAndRender(filename)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(html))
	})

	addr := fmt.Sprintf(":%d", port)
	url := fmt.Sprintf("http://localhost:%d", port)

	fmt.Printf("Serving on %s\n", url)

	// Open browser after a short delay
	go func() {
		openBrowser(url)
	}()

	// Graceful shutdown on Ctrl+C
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	server := &http.Server{Addr: addr, Handler: mux}

	go func() {
		<-sigCh
		fmt.Println("\nShutting down...")
		server.Close()
	}()

	if err := server.ListenAndServe(); err != http.ErrServerClosed {
		fmt.Fprintf(os.Stderr, "server error: %v\n", err)
		os.Exit(1)
	}
}

// openBrowser opens the given URL in the system default browser.
func openBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "linux":
		cmd = exec.Command("xdg-open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		return fmt.Errorf("unsupported OS: %s", runtime.GOOS)
	}
	return cmd.Start()
}
