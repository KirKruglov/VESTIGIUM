# Development

Building and developing `vestigium`. The product ships as a single static binary; development needs a Go toolchain and a linter.

## Requirements

- **Go** — version from `go.mod` (`go` directive), currently `1.26`. Install: <https://go.dev/dl/>.
- **golangci-lint** `2.x` — linter and formatter.
  ```sh
  brew install golangci-lint
  ```
  Or see <https://golangci-lint.run/welcome/install/>.

## Commands

From the repository root:

```sh
go build ./...            # build all packages
go run ./cmd/vestigium    # run from source
go test ./...             # tests
golangci-lint run ./...   # linter (config — .golangci.yml)
gofmt -w .                # format
```

Entry point is `cmd/vestigium`; package layout is described in `ARCHITECTURE.md`.

## Branching

- **`main`** — stable releases only. Tags `vX.Y.Z` and final releases land here.
- **`staging`** — permanent integration branch. Main development line; pre-release builds for verification before a release come from here.
- **`feature/*`, `fix/*`** — short-lived task branches; branch off `staging` and merge back into `staging`.
- **`release/X.Y.Z`** — temporary stabilization branch. Created from `staging` before a release, accepts only stabilizing fixes, merges into `main` with a tag, then is deleted.

Commits are in English, Conventional Commits format.
