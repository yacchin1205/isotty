# Contributing

## Development Requirements

* Go
* `gcloud`
* `mutagen`

## Build

The file viewer shows PDFs with PDF.js, which is not kept in the repository. Fetch the version the build names once, and again when it changes:

```bash
go generate ./internal/isotty/host/open/pdfjs/
go build -o ./bin/isotty ./cmd/isotty
```

## Test

```bash
go test ./...
```

The viewer's and the browser relay's tests in a real browser need Chrome or its headless shell, and the viewer's a Japanese font on the machine (on Ubuntu, `fonts-ipafont-mincho`):

```bash
ISOTTY_TEST_CHROME=/path/to/chrome go test -tags browser ./internal/isotty/host/open/ ./internal/isotty/host/browser/
```

## Dependency Check

```bash
./bin/isotty version
```
