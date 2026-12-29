package demo

import (
	"strings"
	"testing"
	"time"

	"github.com/bdobrica/ThinkPixelTG/internal/adapters/connectors/github"
)

func TestSlowReadProfileKeepsPublishedWriteLimits(t *testing.T) {
	t.Parallel()
	values := map[string]string{
		"TPTG_MCP_REQUEST_TIMEOUT": "40s",
		"TPTG_DEMO_AG_TIMEOUT":     "20s",
		"TPTG_DEMO_GITHUB_TIMEOUT": "8s",
		"TPTG_DEMO_READ_VERSION":   "1.0.1",
		"TPTG_DEMO_READ_DEADLINE":  "25s",
	}
	budget, err := loadDemoTimeouts(func(key string) (string, bool) { value, ok := values[key]; return value, ok })
	if err != nil {
		t.Fatal(err)
	}
	read := githubTool(github.PullGet, budget)
	write := githubTool(github.PullComment, budget)
	if budget.dispatch != 40*time.Second || budget.authorize != 20*time.Second || budget.github != 8*time.Second ||
		read.Version.String() != "1.0.1" || read.Limits.Deadline != 25*time.Second ||
		write.Version.String() != "1.0.0" || write.Limits.Deadline != 5*time.Second {
		t.Fatalf("unexpected demo limits: %+v, read %v, write %v", budget, read.Limits, write.Limits)
	}
}

func TestDemoTimeoutsRejectUnusableProfiles(t *testing.T) {
	t.Parallel()
	for _, trial := range []struct {
		key, value, want string
	}{
		{"TPTG_MCP_REQUEST_TIMEOUT", "0s", "TPTG_MCP_REQUEST_TIMEOUT"},
		{"TPTG_MCP_REQUEST_TIMEOUT", "9s", "MCP request timeout"},
		{"TPTG_DEMO_AG_TIMEOUT", "6s", "published read deadline"},
		{"TPTG_DEMO_READ_DEADLINE", "25s", "requires a new"},
		{"TPTG_DEMO_READ_VERSION", "1.0.0+fork", "newer semantic version"},
	} {
		t.Run(trial.key+"="+trial.value, func(t *testing.T) {
			_, err := loadDemoTimeouts(func(key string) (string, bool) { return trial.value, key == trial.key })
			if err == nil || !strings.Contains(err.Error(), trial.want) {
				t.Fatalf("want %q, got %v", trial.want, err)
			}
		})
	}
}
