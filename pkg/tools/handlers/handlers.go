package handlers

import (
	"github.com/cneill/smoke/pkg/tools"
	"github.com/cneill/smoke/pkg/tools/handlers/ask"
	"github.com/cneill/smoke/pkg/tools/handlers/edit"
	gitdiff "github.com/cneill/smoke/pkg/tools/handlers/git/diff"
	"github.com/cneill/smoke/pkg/tools/handlers/gofumpt"
	"github.com/cneill/smoke/pkg/tools/handlers/goimports"
	"github.com/cneill/smoke/pkg/tools/handlers/golint"
	"github.com/cneill/smoke/pkg/tools/handlers/gotest"
	"github.com/cneill/smoke/pkg/tools/handlers/grep"
	"github.com/cneill/smoke/pkg/tools/handlers/ls"
	"github.com/cneill/smoke/pkg/tools/handlers/mkdir"
	planadd "github.com/cneill/smoke/pkg/tools/handlers/plan/add"
	plancompletion "github.com/cneill/smoke/pkg/tools/handlers/plan/completion"
	planread "github.com/cneill/smoke/pkg/tools/handlers/plan/read"
	planupdate "github.com/cneill/smoke/pkg/tools/handlers/plan/update"
	"github.com/cneill/smoke/pkg/tools/handlers/readfile"
	activate_skill "github.com/cneill/smoke/pkg/tools/handlers/skills"
)

func AllTools() []tools.Initializer {
	return []tools.Initializer{
		activate_skill.New,
		ask.New,
		// ddg.New,
		edit.New,
		gitdiff.New,
		gofumpt.New,
		goimports.New,
		golint.New,
		gotest.New,
		grep.New,
		ls.New,
		mkdir.New,
		planadd.New,
		plancompletion.New,
		planread.New,
		planupdate.New,
		// playwright.New,
		readfile.New,
	}
}

func WorkTools() []tools.Initializer {
	return AllTools()
}

func PlanningTools() []tools.Initializer {
	return []tools.Initializer{
		activate_skill.New,
		ask.New,
		// ddg.New,
		gitdiff.New,
		golint.New,
		gotest.New,
		grep.New,
		ls.New,
		planadd.New,
		plancompletion.New,
		planread.New,
		planupdate.New,
		// playwright.New,
		readfile.New,
	}
}

func ReviewTools() []tools.Initializer {
	return []tools.Initializer{
		activate_skill.New,
		ask.New,
		// ddg.New,
		gitdiff.New,
		golint.New,
		gotest.New,
		grep.New,
		ls.New,
		planadd.New,
		plancompletion.New,
		planread.New,
		planupdate.New,
		// playwright.New,
		readfile.New,
	}
}

func ResearchTools() []tools.Initializer {
	return []tools.Initializer{
		activate_skill.New,
		ask.New,
		planadd.New,
		plancompletion.New,
		planread.New,
		planupdate.New,
	}
}

// OneShotTools returns the tool set used for non-interactive one-shot prompts (no writes / edits).
func OneShotTools() []tools.Initializer {
	return []tools.Initializer{
		gitdiff.New,
		golint.New,
		gotest.New,
		grep.New,
		ls.New,
		readfile.New,
	}
}

func SummarizeTools() []tools.Initializer {
	return []tools.Initializer{
		planread.New,
	}
}

func RankingTools() []tools.Initializer {
	return []tools.Initializer{}
}
