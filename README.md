<div align="center">

# VESTIGIUM

**English** · [Русский](README.ru.md)

*Latin **vestigium** — a footprint, a trace left behind.*

A local CLI engine that retains knowledge of how your repository behaves:
what breaks in it, why, and how it ended last time.

[![License](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)
[![CI](https://github.com/KirKruglov/vestigium/actions/workflows/ci.yml/badge.svg)](https://github.com/KirKruglov/vestigium/actions/workflows/ci.yml)
[![Platform](https://img.shields.io/badge/platform-macOS%20%7C%20Linux-lightgrey.svg)](#requirements)

</div>

## Why

A coding agent reproduces a failure right there in the session and fixes it on the spot. A red test in front of you is work for Claude Code or Cursor, and they handle it.

Some failures don't get caught that way. The test is green 9 runs out of 10. The build fails in CI and passes locally. A regression landed somewhere in the last 40 commits. The stacktrace came from production and the repository isn't yours.

Failures like these yield to an experiment: run the test 20 times and count the failures, hand 40 commits to `git bisect` with your test command, isolate the environment from your working tree. An agent can do all of it — once, by hand, with you watching. Close the session and the result leaves with it; six months later the same test fails again and the investigation starts from zero.

VESTIGIUM runs the experiment itself and leaves a journal entry behind — in your own repository, next to the code. The second time around, the answer takes one call.

## Two models, two vendors, no second chat

A model is a poor judge of its own hypothesis. Checking it against another vendor's model works, and it's usually done by hand: a second chat, paste the trace, paste the answer back, reconcile two opinions in your head.

VESTIGIUM does that in one call. Role A (`claude`) proposes ranked hypotheses; role B (`codex`) refutes and re-ranks them. What follows is an experiment, not more conversation: a hypothesis is either confirmed by a run or it drops out. Agreement between the roles is the exit condition; when the models don't converge, both positions are handed to you along with what they disagree on. Which vendor takes which role is a config key.

**No API keys.** VESTIGIUM runs `claude` and `codex` as subprocesses — the ones already installed on your machine and already signed in. It has no auth of its own, stores and proxies no keys, adds no subscription, requires no sign-up. Work runs under your account and your quota; VESTIGIUM sends nothing anywhere except through those two CLIs.

## When to run `debug`

| Situation | What VESTIGIUM does |
|---|---|
| **A flaky test** — fails every other run, won't reproduce in session | Runs the test N times in an isolated worktree, separating flakiness from a deterministic failure |
| **Environment trouble** — fails in CI or production, green locally | Collects the failure context and has two models from different vendors take it apart |
| **A regression in history** — worked at the last release, broken now | Drives `git bisect` with your test command and names the culprit commit |
| **Someone else's code, or a production trace** — no test command, just a stack | Takes the trace on stdin and returns ranked hypotheses |

For a red test in your current session VESTIGIUM is unnecessary — fix it with the agent you already have open.

## Quick start

```sh
curl -fsSL https://raw.githubusercontent.com/KirKruglov/vestigium/main/install.sh | sh
```

The script puts a static binary in `~/.local/bin` and the license texts in `~/.local/share/vestigium`. To verify the install:

```sh
vestigium version
vestigium doctor
```

Investigating a flaky test:

```sh
$ vestigium debug -- pytest tests/test_orders.py::test_totals
Status: solved
Root cause: The test asserts on dict ordering that CPython only guarantees per-process; under
xdist the orders arrive shuffled and the assertion fails on roughly one run in three.
Confirming experiment: run_n 5 → 2/5
```

Investigating a regression:

```sh
$ vestigium debug -- go test ./internal/billing/...
Status: solved
Root cause: Commit 9f2c1ab changed the rounding mode in Amount.Scale from half-even to
half-up; the billing golden files still encode half-even.
Confirming experiment: bisect v1.4.0..HEAD → 9f2c1ab
```

A production trace, when there is no test command to run:

```sh
vestigium debug < trace.txt
```

### Requirements

- **git** — VESTIGIUM only works inside a git repository: history is what `bisect` searches, worktrees are where experiments run.
- **claude** and **codex** — the official CLIs of both vendors, installed and signed in. The analysis is cross-vendor, so both are needed; no API keys are.
- macOS or Linux, `amd64` or `arm64`.

`vestigium doctor` checks all of the above and tells you what's missing.

## Configuration

The config is optional: without one, the defaults apply. `vestigium init` creates `.vestigium/` and writes an example there.

`.vestigium/config.yaml` in the repository root, shown with its default values:

```yaml
models:
  a: claude   # role A — proposes hypotheses
  b: codex    # role B — refutes and re-ranks them
budget: 5     # cap on analysis→experiment cycles per investigation
journal:
  track: true # keep .vestigium/journal under git
```

The vendors accepted for a role are `claude` and `codex`; putting the same one on both roles is allowed, but then the analysis is no longer cross-vendor. `budget` is zero or a positive integer, overridable per run with `--budget`. `journal.track: false` adds the journal to `.gitignore`, keeping the knowledge local instead of pushing it to a shared repository.

Keys you set overlay the defaults; keys you omit keep them.

## Exit codes

| Code | Meaning |
|---|---|
| `0` | Success: a verdict, a journal answer, `advisory`, or `no_failure` |
| `1` | Internal error — a bug in VESTIGIUM |
| `2` | Usage error: unknown flag, malformed config, no failure source given |
| `3` | Environment error: `claude`, `codex`, or a git repository is missing |
| `4` | The provider layer failed during the loop |
| `5` | Budget exhausted without a verdict; the best result is still printed to stdout |

`--output-format json` prints the result in machine-readable form: `status`, `cycles`, `budget`, `verdict`, `hypotheses`, `experiments`, `journal_file`, and the warning flags. Exit codes are unchanged.

## What happens inside

1. **Collect.** Your test command runs; its output and exit code are captured, along with git context: recent commits, working-tree diff, blame on the affected files.
2. **Journal lookup.** If this failure has been investigated before, the answer comes from the journal and the paid loop never starts.
3. **Cross-vendor analysis.** Roles A and B, with an experiment attached to every hypothesis.
4. **Experiment.** The hypothesis is tested by a run: `run_n` for flakiness, `bisect` for a regression. Everything executes in a temporary git worktree that is created and removed for you.
5. **Record.** The outcome lands in `.vestigium/journal/` — markdown with YAML frontmatter, one investigation per file, under git.

An investigation ends in one of: `solved` (cause confirmed by an experiment), `journal_match` (answer from the journal), `advisory` (there is a conclusion, no experiment confirmed it), `diverged` (the models didn't converge; both positions go to you), `budget_exhausted`, `no_failure`.

For the internals see [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md); for the data-contract fields, [`docs/data-contracts.md`](docs/data-contracts.md).

## Principles

**Your working tree is untouchable.** Experiments run in a temporary worktree. VESTIGIUM makes no commits, switches no branches, touches none of your files. Models are invoked read-only.

**Storage is git-native.** The journal is plain markdown files in your repository. No server, no database, no cloud. The knowledge outlives a change of machine, editor, or model vendor, because it travels with the repository.

**Conclusions are earned by a run.** A hypothesis with no confirming experiment stays a hypothesis and is labelled `advisory`. The `solved` status is reserved for a cause an experiment actually confirmed.

## Contributing

Pull requests are welcome. The terms and the `Signed-off-by` (DCO) requirement are in [CONTRIBUTING.md](CONTRIBUTING.md).

## License

Apache-2.0 — [LICENSE](LICENSE). Third-party notices — [NOTICE](NOTICE).

VESTIGIUM is a trademark of Kirill Kruglov. The Apache-2.0 license grants rights to the code; it grants no rights to the name (§6).
