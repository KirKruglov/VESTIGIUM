# ARCHITECTURE

Technical design of VESTIGIUM: stack, package layout, and how the pieces fit together. Reference document for development.

Element status: `settled` — decision is final and does not change without an architecture review; `provisional` — refined as implementation progresses.
Contract field lists live in `data-contracts.md`. Output formats, command flags, exit codes, and field schemas are not duplicated here.

## 1. Technology stack

| Element | Value | Status |
|---|---|---|
| Language | Go | `settled` |
| Delivery | Single static binary, cross-platform builds | `settled` |
| Install | `curl \| sh` into `~/.local/bin`, no Go toolchain on the user machine; `go install` is not used | `settled` |
| Toolchain version | Go 1.26.4 (`go` directive in `go.mod`) | `settled` |
| CLI framework | cobra (`github.com/spf13/cobra`) | `settled` |
| Linter, formatter | golangci-lint v2 (config `.golangci.yml`, formatters `gofmt` + `goimports`) | `settled` |

Command layout (root command and subcommands) barely depends on the framework choice; see section 2.

## 2. Go package layout

Layout is domain-oriented; detail evolves with the CLI surface.

```
cli/
├── cmd/
│   └── vestigium/        # entry point, main
├── internal/
│   ├── command/          # root command, subcommand routing
│   ├── output/           # output levels, color when piped, unified error handling
│   ├── config/           # config load, defaults
│   ├── model/            # shared internal data contracts (section 3)
│   ├── provider/         # claude/codex wrapper, headless invoke, roles A/B
│   ├── collect/          # failure context: test command run, git context
│   ├── git/              # thin git CLI wrapper: repo root, read-only queries
│   ├── journal/          # write and search investigations in .vestigium/journal
│   ├── worktree/         # temporary git worktree, experiments
│   ├── analyze/          # cross-vendor analysis A→B→agreement
│   ├── doctor/           # environment checks (claude/codex/git) for doctor
│   ├── loop/             # debug loop orchestrator
│   └── textutil/         # shared text helpers (JSON parse, stream truncation)
└── docs/
    └── ARCHITECTURE.md
```

| Package | Responsibility |
|---|---|
| `command` | Root command and routing for `debug`, `doctor`, `version`, `init` |
| `output` | Output layer: levels, color when piped, unified error handling |
| `config` | Optional config file; valid defaults when the file is missing |
| `model` | Shared types used by the other packages |
| `provider` | Single model interface over official vendor CLIs |
| `collect` | Run the user test command, capture output and exit code, git context |
| `git` | Thin git CLI wrapper: repo root detection and read-only queries (recent commits, working-tree diff, blame) for context collection |
| `journal` | Investigation store and search over past entries |
| `worktree` | Create and tear down a temporary worktree; run experiments |
| `analyze` | Cross-vendor analysis: role A proposes hypotheses, role B challenges and re-ranks, exit rule (agreement / divergence) |
| `doctor` | Environment checks (presence and response of `claude`/`codex`, git repository) for `doctor` and auto-run before `debug` |
| `loop` | Orchestrates the debug cycle on top of the other packages |
| `textutil` | Shared text helpers: tolerant first-JSON-object parse from model output and UTF-8-safe stream truncation in prompts |

## 3. Internal data contracts

Shared type layer (package `model`) used by the loop packages. This section fixes which types exist and how they relate; fields are in `data-contracts.md`.

| Type | Purpose |
|---|---|
| **Failure context** | Analysis input: test-command run (output, exit code), git context, model-extracted affected files and error class |
| **Hypothesis** | Candidate cause with a differentiating experiment; ranked |
| **Experiment result** | Structured outcome of an experiment run in a temporary worktree |
| **Journal entry** | Investigation outcome, serialized as markdown with YAML frontmatter |

Relationships:
- Failure context feeds analysis and produces a set of hypotheses.
- Each hypothesis is tested by an experiment that yields an experiment result.
- The outcome is written as a journal entry.

## 4. Provider layer

| Requirement | Status |
|---|---|
| Models are invoked by running the official `claude` and `codex` tools as non-interactive (headless) subprocesses | `settled` |
| Single provider interface — a vendor wrapper; adding a vendor means a new wrapper | `settled` |
| Roles A and B: A emits ranked hypotheses, B challenges and re-ranks. Default A = `claude`, B = `codex`, overridable in config | `settled` |
| Model choice is hidden in the wrapper via call tier: reasoning (roles A/B) — vendor default model; cheap (context extract, journal match) — cheap tier of role A’s vendor with fallback to default; not exposed in config | `settled` |
| Sub-agent is reasoning-only; it does not modify the working tree | `settled` |
| No product-side auth; API keys are not stored; subscription credentials are not proxied | `settled` |
| Headless flags and external-tool output parsing | `provisional`, see section 7 |

## 5. Configuration

Config is optional; valid defaults apply when the file is missing.

| Parameter | Content | Status |
|---|---|---|
| Model roles | Vendors assigned to roles A and B | `settled` (values — section 4) |
| Budget | Cap on loop cycle count | `settled` (as a parameter) |
| Journal tracking | Repo-level override for git-tracking of `.vestigium/journal` | `settled` (as a parameter) |
| Format, location, key names, schema | — | `provisional` |

## 6. `.vestigium/` storage

| Requirement | Status |
|---|---|
| `.vestigium/` directory at the repository root, created lazily on first journal write during `debug` | `settled` |
| `.vestigium/journal/` — one investigation per file, markdown with YAML frontmatter, append-only writes | `settled` |
| Directory is git-tracked by default; override is per repository | `settled` |
| No derived index and no corpus distillation | `settled` (release boundary) |
| Experiments run in a temporary git worktree that the tool creates and removes; the working tree stays untouched; a git repository is required | `settled` |

## 7. Open technical questions

The items below were verified live against the tools and are closed for 0.1.0; rows are kept as a historical trail and a revisit point when vendor CLI versions change.

| Question | Resolution |
|---|---|
| Non-interactive (headless) flags for `claude` and `codex`, and their output format | Verified: `claude -p --output-format json` returns one JSON object; `codex exec --json` emits JSON Lines. Read-only for `claude` is held with `--allowedTools` plus `--setting-sources ""` (allow-list alone is not enough); for `codex` — `--sandbox read-only`. Prompt is fed to both via stdin |
| Model aliases by tier (reasoning/cheap) for `claude` and `codex` | Verified: cheap tier for `claude` is the `haiku` alias; `codex` has no separate cheap tier and falls back to default. Values may change with CLI versions |
