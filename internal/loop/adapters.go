package loop

import (
	"context"
	"os"

	"github.com/KirKruglov/vestigium/internal/analyze"
	"github.com/KirKruglov/vestigium/internal/collect"
	"github.com/KirKruglov/vestigium/internal/config"
	"github.com/KirKruglov/vestigium/internal/git"
	"github.com/KirKruglov/vestigium/internal/journal"
	"github.com/KirKruglov/vestigium/internal/model"
	"github.com/KirKruglov/vestigium/internal/provider"
	"github.com/KirKruglov/vestigium/internal/worktree"
)

// Compile-time proof that *provider.Layer is the live implementation behind every
// model-facing seam of the loop packages. The asserts move from the consumer
// tests into production here, where the top-level provider.New call appears.
var (
	_ analyze.RoleInvoker  = (*provider.Layer)(nil)
	_ collect.CheapInvoker = (*provider.Layer)(nil)
	_ journal.CheapInvoker = (*provider.Layer)(nil)
)

// Input carries everything the loop needs, resolved by the debug command: the
// repository, the model layer, the loaded config, the failure source, the test
// command for experiments, the resolved budget, the progress sink, and whether
// output is JSON (which suppresses the budget notice).
type Input struct {
	Repo     *git.Repo
	Root     string
	Layer    *provider.Layer
	Config   config.Config
	Source   collect.Source
	TestCmd  []string
	Budget   int
	Progress Progress
	JSONMode bool
}

// Run wires the real adapters over Input and drives one investigation. It is the
// top-level production entry where the concrete *provider.Layer is bound to the
// consumer-side seams asserted above.
func Run(ctx context.Context, in Input) (Result, error) {
	s := steps{
		collector:    realCollector{repo: in.Repo, cheap: in.Layer},
		searcher:     realSearcher{root: in.Root, cheap: in.Layer},
		recorder:     realRecorder{root: in.Root},
		analyzer:     realAnalyzer{roles: in.Layer},
		experimenter: realExperimenter{root: in.Root},
		progress:     in.Progress,
	}
	p := runParams{
		source:           in.Source,
		testCmd:          in.TestCmd,
		budget:           in.Budget,
		roles:            model.ModelRoles{A: in.Config.Models.A, B: in.Config.Models.B},
		journalTrack:     in.Config.Journal.Track,
		firstDebug:       !workspaceExists(in.Root),
		showBudgetNotice: !in.JSONMode,
	}
	return run(ctx, s, p)
}

// workspaceExists reports whether .vestigium/ already exists at root — the
// criterion for "not the first debug".
func workspaceExists(root string) bool {
	_, err := os.Stat(config.Dir(root))
	return err == nil
}

type realCollector struct {
	repo  *git.Repo
	cheap collect.CheapInvoker
}

func (c realCollector) Collect(ctx context.Context, src collect.Source) (model.FailureContext, error) {
	return collect.Collect(ctx, c.repo, src, c.cheap)
}

type realSearcher struct {
	root  string
	cheap journal.CheapInvoker
}

func (s realSearcher) Search(ctx context.Context, fc model.FailureContext) (journal.Match, string, error) {
	return journal.Search(ctx, s.root, s.cheap, fc)
}

type realRecorder struct {
	root string
}

func (r realRecorder) SetTracking(track bool) error {
	return journal.SetTracking(r.root, track)
}

func (r realRecorder) Write(entry model.JournalEntry) (string, error) {
	return journal.Write(r.root, entry)
}

type realAnalyzer struct {
	roles analyze.RoleInvoker
}

func (a realAnalyzer) Analyze(ctx context.Context, fc model.FailureContext, prior []model.ExperimentResult) (analyze.Result, error) {
	return analyze.Analyze(ctx, a.roles, fc, prior)
}

type realExperimenter struct {
	root string
}

func (x realExperimenter) Run(ctx context.Context, h model.Hypothesis, testCmd []string, deterministicConfirmed bool) (worktree.Report, error) {
	return worktree.Run(ctx, x.root, h, testCmd, deterministicConfirmed)
}
