package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/bdobrica/ThinkPixelTG/internal/canonicaljson"
	"github.com/bdobrica/ThinkPixelTG/internal/domain"
	"github.com/bdobrica/ThinkPixelTG/internal/ports"
	"github.com/bdobrica/ThinkPixelTG/internal/schema"
)

const maxRecordingBytes = 256 << 10

type recording struct {
	digest    string
	arguments []byte
	result    json.RawMessage
}

func loadRecording(path string, tool domain.ToolVersionDefinition, validator *schema.Validator) (*recording, error) {
	invalid := errors.New("invalid or unavailable one-call read-only recording")
	if !filepath.IsAbs(path) || tool.SideEffect || tool.Risk != domain.RiskRead {
		return nil, invalid
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, invalid
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxRecordingBytes+1))
	if err != nil || len(raw) > maxRecordingBytes {
		return nil, invalid
	}
	if _, err := canonicaljson.Parse(raw, canonicaljson.Limits{MaxBytes: maxRecordingBytes}); err != nil {
		return nil, invalid
	}
	var doc struct {
		Version string `json:"schema_version"`
		Scope   struct {
			Organization string `json:"organization_id"`
			Project      string `json:"project_id"`
			Environment  string `json:"environment_id"`
		} `json:"scope"`
		Dataset      string `json:"dataset_digest"`
		Scenario     string `json:"scenario_id"`
		Interactions []struct {
			Tool      string          `json:"tool_id"`
			Version   string          `json:"tool_version"`
			Arguments json.RawMessage `json:"arguments"`
			Result    json.RawMessage `json:"response"`
		} `json:"interactions"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&doc) != nil || doc.Version != "1.2.0" || doc.Scope.Organization == "" ||
		doc.Scope.Project == "" || doc.Scope.Environment == "" || doc.Scenario == "" || !validRecordingDigest(doc.Dataset) ||
		len(doc.Interactions) != 1 {
		return nil, invalid
	}
	step := doc.Interactions[0]
	if step.Tool != string(tool.ToolID) || step.Version != tool.Version.String() ||
		len(step.Arguments) == 0 || step.Arguments[0] != '{' || len(step.Result) == 0 || step.Result[0] != '{' ||
		int64(len(step.Result)) > tool.Limits.ResultBytes {
		return nil, invalid
	}
	input, err := validator.Compile(tool.InputSchema)
	if err != nil || input.ValidateJSON(step.Arguments) != nil {
		return nil, invalid
	}
	output, err := validator.Compile(tool.OutputSchema)
	if err != nil || output.ValidateJSON(step.Result) != nil {
		return nil, invalid
	}
	arguments, err := canonicaljson.Canonicalize(step.Arguments, canonicaljson.Limits{MaxBytes: int(tool.Limits.RequestBytes)})
	if err != nil {
		return nil, invalid
	}
	return &recording{digest: "sha256:" + domain.DigestBytes(raw).String(), arguments: arguments, result: step.Result}, nil
}

func validRecordingDigest(value string) bool {
	if len(value) != 71 || value[:7] != "sha256:" {
		return false
	}
	digest, err := domain.ParseDigest(value[7:])
	return err == nil && "sha256:"+digest.String() == value
}

type playback struct {
	recording *recording
	mu        sync.Mutex
	served    bool
	diverged  bool
}

func (p *playback) Digest() string { return p.recording.digest }

func (p *playback) Miss() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.diverged = true
}

func (p *playback) Status() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case p.diverged:
		return "diverged"
	case p.served:
		return "matched"
	default:
		return "unconsumed"
	}
}

func (p *playback) Execute(ctx context.Context, call ports.ConnectorRequest) (ports.ConnectorResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return ports.ConnectorResult{}, err
	}
	if p.diverged || p.served || !bytes.Equal(call.CanonicalArguments, p.recording.arguments) {
		p.diverged = true
		return ports.ConnectorResult{Classification: "not_sent"}, nil
	}
	if int64(len(p.recording.result)) > call.Decision.Constraints.MaxResultBytes {
		return ports.ConnectorResult{Classification: "not_sent"}, nil
	}
	p.served = true
	return ports.ConnectorResult{Classification: "confirmed_success", Result: bytes.Clone(p.recording.result)}, nil
}
