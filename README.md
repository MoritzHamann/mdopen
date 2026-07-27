# mdopen

Super small CLI tool to render markdown files into HTML and open them in the browser. CSS can be
changed via the provided `site.css`, which is embedded in the final executable. `FiraCode.ttf` is
also embedded and used to render monospace text.

Supports two modes:

- `mdopen myfile.md`: render the markdown file into a /tmp location and then opens the browser to the location
- `mdopen -s myfile.md`: starts a webserver on http://localhost:8080 and serves the rendered markdown file at `/`. Will
  render the markdown new on each request, so that modifications are picked up immediately. Port can
  be changed via a `-p` parameter.
