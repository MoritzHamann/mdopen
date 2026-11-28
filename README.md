# mdopen

Super small CLI tool to render GitHub-Flavored Markdown files into HTML and open them in the browser. CSS can be
changed via the provided `site.css`, which is embedded in the final executable. `FiraCode.ttf` is
also embedded and used to render monospace text.

Supports two modes:

- `mdopen myfile.md`: starts a loopback webserver on `http://localhost:8080`, opens it in the browser, and serves the rendered markdown file at `/` (along with local assets in the file's directory). Re-renders the markdown on each request so modifications are picked up immediately on refresh. Port can be changed via `-p` / `--port` (`-p 0` selects a random available port).
- `mdopen --render myfile.md` (or `-r`): renders the markdown file into an HTML file in the same directory (`myfile.html`, or `myfile-1.html`, `myfile-2.html`, ... if it already exists) and opens it in the browser.
