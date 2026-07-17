# DATA CONTRACTS

Fields of VESTIGIUM’s internal data contracts. Single source of field composition for the four shared structures (package `model`).

Type list and relationships — `ARCHITECTURE.md`, section 3. Fields only here.

Field status: `solid` — composition is fixed; `verify` — refined as implementation progresses. Go types, serialization, and validation are not specified here.

## 1. Failure context

Analysis input. Collected before the first model call.

| Field | Content | Status |
|---|---|---|
| Test command | User command string and arguments | `solid` |
| stdout | Standard output of the run | `solid` |
| stderr | Standard error of the run | `solid` |
| Exit code | Test-command exit code | `solid` |
| Recent commits | Recent git history | `solid` |
| Diff | Uncommitted changes against HEAD plus untracked files (diff from last green state is out of 0.1.0, fast-follow) | `solid` |
| Blame | Line authorship for affected files | `solid` |
| Affected files | Extracted by the model from output | `solid` |
| Error class | Extracted by the model from output | `solid` |
| Input source | Command run or stack trace via stdin | `solid` |

## 2. Hypothesis

Candidate failure cause with a bound experiment. Ranked in a list.

| Field | Content | Status |
|---|---|---|
| Identifier | In-cycle hypothesis reference (id from the model) | `solid` |
| Content key | Stable wording signature, assigned in Go; terminality tracking across cycles uses this instead of the model’s unstable id | `solid` |
| Statement | Suspected failure cause | `solid` |
| Rank | Position in the ranked list | `solid` |
| Experiment type | “run N times” / “git bisect”; machine values — `run_n` / `bisect` | `solid` |
| Experiment parameters | Run count N or commit range | `solid` |
| Differentiating criterion | What confirms or refutes the hypothesis | `solid` |
| Source | Role that proposed the hypothesis: A or B | `solid` |

## 3. Experiment result

Structured outcome of an experiment run in a temporary worktree.

| Field | Content | Status |
|---|---|---|
| Hypothesis | Reference to the hypothesis under test (model id and its content key) | `solid` |
| Experiment type | “run N times” / “git bisect”; machine values — `run_n` / `bisect` | `solid` |
| Parameters | Run count N or commit range | `solid` |
| Outcome | For `run_n` — failure count out of N (flake vs deterministic); for `bisect` — culprit commit | `solid` |
| Interpretation | Confirms or refutes the hypothesis (`confirms` / `refutes`) | `solid` |

## 4. Journal entry

Investigation outcome. One file per investigation: markdown with YAML frontmatter, append-only writes.

Frontmatter:

| Field | Content | Status |
|---|---|---|
| Identifier | Entry reference | `verify` |
| Date-time | Entry creation time | `solid` |
| Symptom signature | Normalized signature built by the model | `verify` |
| Error class | From failure context | `solid` |
| Affected files | From failure context | `solid` |
| Model roles | Vendors on roles A and B for this investigation | `solid` |
| Cycle count | How many loop cycles ran | `solid` |
| Status | Machine values in Latin: `solved` / `diverged` / `budget_exhausted` / `journal_match` / `advisory` (stdin without experiment, or deterministic non-bisect-able cause) / `no_failure` (command exited 0, early stop). `journal_match` and `no_failure` are not written into the journal entry — run status only. Localization is human-readable output only; entries and machine formats stay Latin | `solid` |
| Final verdict | Diagnosis on agreement; both positions on divergence; best hypothesis on budget exhaust or advisory | `verify` |

Body:

| Section | Content | Status |
|---|---|---|
| Failure context | Summary of investigation input | `solid` |
| Analysis | Hypotheses from A, challenge and re-ranking by B | `solid` |
| Experiments | Experiments run and their results | `solid` |
| Diagnosis | Final diagnosis, or both positions on divergence | `solid` |
