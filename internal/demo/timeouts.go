package demo

import (
	"fmt"
	"time"

	"github.com/bdobrica/ThinkPixelTG/internal/adapters/mcp"
	"github.com/bdobrica/ThinkPixelTG/internal/config"
	"github.com/bdobrica/ThinkPixelTG/internal/domain"
)

const defaultToolDeadline = 5 * time.Second

type demoTimeouts struct {
	dispatch, authorize, github, githubHeaders, readDeadline time.Duration
	readVersion                                              domain.SemanticVersion
}

func loadDemoTimeouts(lookup func(string) (string, bool)) (demoTimeouts, error) {
	var budget demoTimeouts
	settings := []struct {
		name        string
		destination *time.Duration
	}{
		{"TPTG_DEMO_AG_TIMEOUT", &budget.authorize},
		{"TPTG_DEMO_GITHUB_TIMEOUT", &budget.github},
		{"TPTG_DEMO_READ_DEADLINE", &budget.readDeadline},
	}
	for _, setting := range settings {
		value, err := config.DurationEnv(lookup, setting.name, defaultToolDeadline, time.Second, 2*time.Minute)
		if err != nil {
			return budget, err
		}
		*setting.destination = value
	}
	dispatch, err := mcp.RequestTimeoutFromEnv(lookup)
	if err != nil {
		return budget, err
	}
	budget.dispatch = dispatch
	budget.githubHeaders = 4 * time.Second
	if _, set := lookup("TPTG_DEMO_GITHUB_TIMEOUT"); set {
		budget.githubHeaders = budget.github
	}
	if budget.authorize > budget.readDeadline || budget.dispatch < budget.authorize+budget.github {
		return budget, fmt.Errorf("MCP request timeout must cover AG and GitHub budgets, and AG timeout must fit the published read deadline")
	}
	defaultVersion, _ := domain.ParseSemanticVersion(toolVersion)
	budget.readVersion = defaultVersion
	if version, set := lookup("TPTG_DEMO_READ_VERSION"); set {
		parsed, err := domain.ParseSemanticVersion(version)
		if err != nil || version != toolVersion && parsed.Compare(defaultVersion) <= 0 {
			return budget, fmt.Errorf("TPTG_DEMO_READ_VERSION must be %s or a newer semantic version", toolVersion)
		}
		budget.readVersion = parsed
	}
	if budget.readVersion.String() == toolVersion && budget.readDeadline != defaultToolDeadline {
		return budget, fmt.Errorf("changing the published read deadline requires a new TPTG_DEMO_READ_VERSION")
	}
	return budget, nil
}
