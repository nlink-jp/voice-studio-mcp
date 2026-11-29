package tools

import (
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/mcptool"
	"github.com/nlink-jp/mcptool/workdir"
	"github.com/nlink-jp/pathguard"
	pgwd "github.com/nlink-jp/pathguard/workdir"

	"github.com/nlink-jp/voice-studio-mcp/internal/config"
	"github.com/nlink-jp/voice-studio-mcp/internal/engine"
	"github.com/nlink-jp/voice-studio-mcp/internal/engine/enginetest"
	"github.com/nlink-jp/voice-studio-mcp/internal/synth"
	"github.com/nlink-jp/voice-studio-mcp/internal/workspace"
)

// testHarness spins up a registered server over in-memory pipes and returns
// a call helper plus the mock engine.
type testHarness struct {
	t    *testing.T
	deps *Deps
	mock *enginetest.Mock
	// root is a directory standing in for the caller's work directory: every
	// call names one, and the server has no default (organization ADR-021).
	root string
}

func newHarness(t *testing.T) *testHarness {
	t.Helper()
	mock := enginetest.New()
	t.Cleanup(mock.Close)

	cfg := config.Default()
	root := t.TempDir()
	client := engine.NewClient(mock.URL(), 5*time.Second)
	resolver := testResolver(t.TempDir())
	deps := &Deps{
		Cfg:    cfg,
		Client: client,
		Synth: &synth.Synthesizer{
			Client:        client,
			Cfg:           cfg.Synthesis,
			EngineVersion: "1.1.0-mock",
		},
		WS:      workspace.NewManager(resolver.CheckBeneath, whyOf(resolver)),
		WorkDir: resolver,
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	return &testHarness{t: t, deps: deps, mock: mock, root: root}
}

// server is the production registry over the harness's deps.
func (h *testHarness) server(t testing.TB) *mcptool.Server {
	ms, err := mcptool.New(mcptool.Info{Name: "voice-studio-mcp", Version: "test", Instructions: Instructions},
		mcptool.Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	if err := Register(ms, h.deps); err != nil {
		t.Fatal(err)
	}
	return ms
}

// testResolver is the production resolver with serverDir as this server's
// own directory.
func testResolver(serverDir string) workdir.Resolver {
	return workdir.New(pgwd.Options{Protected: []pathguard.Place{pathguard.ServerDir(serverDir, "")},
		RequiredHint: "Results come back as paths, and a path you cannot open is worth nothing."})
}

// whyOf is the judgement workspace takes: the reason's sentence alone.
func whyOf(r workdir.Resolver) func(raw, resolved string) string {
	return func(raw, resolved string) string {
		_, why := r.LocalPath(raw, resolved)
		return why
	}
}

// toolsTakingWorkDir are the tools that address a workspace, and therefore
// name the caller's work directory on every call (organization ADR-021).
var toolsTakingWorkDir = map[string]bool{
	"synthesize_script": true, "synthesize_line": true,
	"register_dictionary": true, "master": true,
}

// callTool drives a full MCP round-trip for one tools/call, through
// nlink-jp/mcp's client, and returns the first content block plus the
// isError flag.
func (h *testHarness) callTool(name string, args any) (json.RawMessage, bool) {
	h.t.Helper()
	// Tests that are not about the work directory say nothing about it and
	// get the one the harness prepared; tests that are about it pass their
	// own value, which wins.
	if m, ok := args.(map[string]any); ok && toolsTakingWorkDir[name] {
		if _, set := m["work_dir"]; !set {
			m["work_dir"] = h.root
		}
	}
	argJSON, err := json.Marshal(args)
	if err != nil {
		h.t.Fatal(err)
	}
	cl := openServer(h.t, h.server)
	text, isErr := callText(h.t, cl, name, string(argJSON))
	return json.RawMessage(text), isErr
}

// errCode extracts the structured code from an isError result body.
func errCode(t *testing.T, body json.RawMessage) string {
	t.Helper()
	var e struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(body, &e); err != nil {
		t.Fatalf("parse error body: %v (%s)", err, body)
	}
	return e.Code
}

func TestListSpeakers(t *testing.T) {
	h := newHarness(t)
	// Register license metadata for one of the two mock speakers.
	h.deps.Cfg.SpeakerMetadata = []config.SpeakerMetadata{{
		SpeakerUUID:   "00000000-0000-0000-0000-0000000000aa",
		Name:          "MockNarrator",
		License:       "ACML 1.0",
		Credit:        "AivisSpeech:MockNarrator",
		CommercialUse: true,
	}}

	body, isErr := h.callTool("list_speakers", map[string]any{})
	if isErr {
		t.Fatalf("unexpected tool error: %s", body)
	}
	var out struct {
		Engine   map[string]string `json:"engine"`
		Speakers []struct {
			Name        string `json:"name"`
			SpeakerUUID string `json:"speaker_uuid"`
			Styles      []struct {
				ID   int    `json:"id"`
				Name string `json:"name"`
			} `json:"styles"`
			License struct {
				Status        string `json:"status"`
				Credit        string `json:"credit"`
				CommercialUse bool   `json:"commercial_use"`
			} `json:"license"`
		} `json:"speakers"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("parse: %v\n%s", err, body)
	}
	if out.Engine["version"] != "1.1.0-mock" {
		t.Errorf("engine: %v", out.Engine)
	}
	if len(out.Speakers) != 2 {
		t.Fatalf("speakers: %d", len(out.Speakers))
	}
	// Config entry wins over the manifest declaration.
	if out.Speakers[0].License.Status != "verified" || out.Speakers[0].License.Credit != "AivisSpeech:MockNarrator" {
		t.Errorf("registered speaker license: %+v", out.Speakers[0].License)
	}
	// No config entry, but the mock heroine model declares license text in
	// its AIVM manifest.
	if out.Speakers[1].License.Status != "declared" {
		t.Errorf("unregistered speaker license: %+v", out.Speakers[1].License)
	}
	if len(out.Speakers[0].Styles) != 2 || out.Speakers[0].Styles[0].ID != enginetest.StyleNarratorNormal {
		t.Errorf("styles: %+v", out.Speakers[0].Styles)
	}
}

// TestListSpeakersDeclaredFromManifest checks the declared-status join when
// no config metadata exists at all.
func TestListSpeakersDeclaredFromManifest(t *testing.T) {
	h := newHarness(t)
	body, isErr := h.callTool("list_speakers", map[string]any{})
	if isErr {
		t.Fatalf("unexpected tool error: %s", body)
	}
	var out struct {
		Speakers []struct {
			Name    string `json:"name"`
			License struct {
				Status string `json:"status"`
				Name   string `json:"name"`
				Credit string `json:"credit"`
				Notes  string `json:"notes"`
			} `json:"license"`
		} `json:"speakers"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	narr := out.Speakers[0].License
	if narr.Status != "declared" || narr.Name != "Aivis Common Model License (ACML) 1.0" {
		t.Errorf("narrator declared license: %+v", narr)
	}
	if narr.Credit != "AivisSpeech: MockNarrator" {
		t.Errorf("narrator credit extraction: %q", narr.Credit)
	}
	if !strings.Contains(narr.Notes, "licenses --full") {
		t.Errorf("notes should point at the licenses subcommand: %q", narr.Notes)
	}
	// Free-form terms (no heading) still surface as declared with the first line.
	hero := out.Speakers[1].License
	if hero.Status != "declared" || !strings.Contains(hero.Name, "example.com/terms") {
		t.Errorf("heroine declared license: %+v", hero)
	}
	if hero.Credit != "" {
		t.Errorf("heroine has no credit pattern, got %q", hero.Credit)
	}
}

// TestListSpeakersSurvivesMissingAivmEndpoint pins the best-effort behavior:
// a failing /aivm_models must not fail the tool.
func TestListSpeakersSurvivesMissingAivmEndpoint(t *testing.T) {
	h := newHarness(t)
	h.mock.FailNext("/aivm_models", 404)
	body, isErr := h.callTool("list_speakers", map[string]any{})
	if isErr {
		t.Fatalf("tool must not fail when /aivm_models is unavailable: %s", body)
	}
	var out struct {
		Speakers []struct {
			License struct {
				Status string `json:"status"`
			} `json:"license"`
		} `json:"speakers"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	if out.Speakers[0].License.Status != "unverified" {
		t.Errorf("expected unverified fallback: %+v", out.Speakers[0].License)
	}
}

func TestListSpeakersRejectsUnknownArgs(t *testing.T) {
	h := newHarness(t)
	body, isErr := h.callTool("list_speakers", map[string]any{"bogus": 1})
	if !isErr {
		t.Fatalf("expected error, got %s", body)
	}
	if errCode(t, body) != "invalid_arguments" {
		t.Errorf("code: %s", body)
	}
}
