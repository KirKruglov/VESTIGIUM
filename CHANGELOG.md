# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [0.1.0] — 2026-07-17

First public release.

### Added

- `vestigium debug -- <test-command>` — the investigation loop. It collects the
  failure context, looks for a matching past investigation, runs a cross-vendor
  analysis, and tests the resulting hypotheses with experiments, cycling
  analysis→experiment until a verdict or the budget runs out. A stack trace can
  be piped in over stdin instead of running a command.
- Cross-vendor analysis: one vendor proposes ranked hypotheses with a
  differentiating experiment for each, the other attacks and re-ranks them.
  Agreement yields a single diagnosis; disagreement shows both positions.
  Roles A and B default to `claude` and `codex` and are set in the config.
- Investigation journal in `.vestigium/journal/` — one markdown file with YAML
  frontmatter per investigation, tracked by git by default. A repeat symptom is
  matched against past records and returns the earlier diagnosis without
  re-running the loop.
- Experiments run in a temporary git worktree, never in your working tree:
  `run_n` (repeat a test N times to separate flakiness from a deterministic
  failure) and `bisect` (find the commit that introduced a regression, using
  your test command as the criterion). The worktree is removed afterwards,
  including on error and on Ctrl+C.
- `vestigium doctor` — checks that `claude` and `codex` are present and
  responding and that the current directory is a git repository, with a fix
  instruction for anything missing. Runs automatically on the first `debug`.
- `vestigium init` — creates `.vestigium/` with an example config. Otherwise
  `.vestigium/` is created lazily on the first `debug`.
- `vestigium version` — prints the build version.
- Flags: `--budget` (cap the number of analysis→experiment cycles), `--verbose`,
  `--quiet`, and `--output-format text|json`. Colour is disabled automatically
  when the output is piped.
- Optional configuration file with defaults for model roles, budget, and journal
  git tracking.
- Installation via `curl | sh` — a single static binary, no Go toolchain
  required. Release archives ship `LICENSE` and `NOTICE` alongside the binary.

[0.1.0]: https://github.com/KirKruglov/vestigium/releases/tag/v0.1.0
