package master

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/mcptool"

	"github.com/nlink-jp/voice-studio-mcp/internal/config"
	"github.com/nlink-jp/voice-studio-mcp/internal/engine/enginetest"
	"github.com/nlink-jp/voice-studio-mcp/internal/script"
	"github.com/nlink-jp/voice-studio-mcp/internal/synth"
	"github.com/nlink-jp/voice-studio-mcp/internal/toolerr"
	"github.com/nlink-jp/voice-studio-mcp/internal/workspace"
)

// fakeRunner records ffmpeg invocations and materializes each command's
// output file (the last argument) so subsequent steps find it.
type fakeRunner struct {
	cmds     [][]string
	failAt   int // 1-based index of the call that should fail; 0 = never
	exitCode int
	stderr   string
	// inputs holds the text of every file an ffmpeg call read with -i, keyed
	// by base name, as it was at the call — the master works in a private
	// directory that is gone afterwards.
	inputs map[string]string
	// afterCall runs after the n-th call (1-based) has done its work: a
	// test cancels there.
	afterCall func(n int)
}

func (f *fakeRunner) Run(ctx context.Context, name string, args []string) ([]byte, []byte, int, error) {
	f.cmds = append(f.cmds, append([]string{name}, args...))
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "-i" {
			if b, err := os.ReadFile(args[i+1]); err == nil {
				if f.inputs == nil {
					f.inputs = map[string]string{}
				}
				f.inputs[filepath.Base(args[i+1])] = string(b)
			}
		}
	}
	if f.failAt > 0 && len(f.cmds) == f.failAt {
		return nil, []byte(f.stderr), f.exitCode, errors.New("exit status")
	}
	out := args[len(args)-1]
	_ = os.WriteFile(out, []byte("fake-output"), 0o644)
	if f.afterCall != nil {
		f.afterCall(len(f.cmds))
	}
	return nil, nil, 0, nil
}

// testPrivateRoot stands in for the user cache directory, so a test run leaves
// nothing there and a test can look at what a master left behind.
var testPrivateRoot string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "voice-studio-master-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	testPrivateRoot = filepath.Join(dir, "master")
	privateRoot = func() (string, error) { return testPrivateRoot, nil }
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func intp(v int) *int { return &v }

var testCastingTable = &script.Casting{Characters: map[string]script.CastEntry{
	"narrator": {SpeakerUUID: "uuid-n", StyleID: 100, Credit: "AivisSpeech:MockNarrator", LicenseChecked: true},
	"美咲":       {SpeakerUUID: "uuid-h", StyleID: 200, Credit: "AivisSpeech:MockHeroine"},
}}

// seed prepares a workspace with synthesized WAVs (1s each at 44100Hz) for
// the given lines.
func seed(t *testing.T, lines []script.Line) *workspace.Workspace {
	t.Helper()
	ws, err := workspace.NewManager(func(string) error { return nil }, func(string, string) string { return "" }).EnsureUnder(t.TempDir(), "ep1")
	if err != nil {
		t.Fatal(err)
	}
	for _, ln := range lines {
		if err := os.WriteFile(synth.WavPath(ws, ln.ID), enginetest.WAV(44100, 1000), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return ws
}

func newMaster(r Runner) *Master {
	cfg := config.Default().Master
	cfg.FFmpegPath = "/bin/ls" // exists; fakeRunner never actually executes it
	return &Master{Runner: r, Cfg: cfg}
}

var testLines = []script.Line{
	{ID: 1, Scene: 1, Speaker: "narrator", Text: "a", PauseAfterMS: intp(800)},
	{ID: 2, Scene: 1, Speaker: "美咲", Text: "b"},
	{ID: 3, Scene: 2, Speaker: "narrator", Text: "c", PauseAfterMS: intp(800)},
}

func TestBuildMP3(t *testing.T) {
	ws := seed(t, testLines)
	fr := &fakeRunner{}
	m := newMaster(fr)

	res, err := m.Build(context.Background(), ws, "ep1", testLines, testCastingTable, Options{Format: "mp3", Chapters: true})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if filepath.Base(res.MasterPath) != "ep1.mp3" || res.LinesIncluded != 3 {
		t.Errorf("result: %+v", res)
	}
	// mp3 never gets chapters.
	if res.Chapters != 0 {
		t.Errorf("chapters on mp3: %d", res.Chapters)
	}
	// Duration = 3×1000ms audio + 2×800ms pauses.
	if res.DurationSeconds < 4.5 || res.DurationSeconds > 4.7 {
		t.Errorf("duration: %v", res.DurationSeconds)
	}

	// Invocations: 1 distinct silence (800ms reused) + 1 final encode.
	if len(fr.cmds) != 2 {
		t.Fatalf("ffmpeg calls: %d\n%v", len(fr.cmds), fr.cmds)
	}
	silence := strings.Join(fr.cmds[0], " ")
	if !strings.Contains(silence, "anullsrc=r=44100:cl=mono") || !strings.Contains(silence, "-t 0.800") {
		t.Errorf("silence args: %s", silence)
	}
	final := strings.Join(fr.cmds[1], " ")
	for _, want := range []string{"-f concat", "-safe 0", "loudnorm=I=-18:TP=-1.5:LRA=11", "-c:a libmp3lame", "-b:a 192k"} {
		if !strings.Contains(final, want) {
			t.Errorf("final args missing %q: %s", want, final)
		}
	}
	if strings.Contains(final, "map_metadata") {
		t.Errorf("mp3 must not reference chapter metadata: %s", final)
	}

	// The master was placed in the workspace.
	if fi, err := os.Lstat(ws.Path(workspace.DirMaster, "ep1.mp3")); err != nil || !fi.Mode().IsRegular() {
		t.Errorf("master not placed as a regular file: %v %v", fi, err)
	}

	// Concat list interleaves audio and silences in script order.
	list, ok := fr.inputs["concat.txt"]
	if !ok {
		t.Fatal("the final call read no concat list")
	}
	var entries []string // the file lines; each is followed by its format option
	for _, line := range strings.Split(strings.TrimSpace(string(list)), "\n") {
		if strings.HasPrefix(line, "file ") {
			entries = append(entries, line)
		}
	}
	if len(entries) != 5 { // 1.wav, silence, 2.wav, 3.wav, silence
		t.Errorf("concat entries: %v", entries)
	}
	if !strings.Contains(entries[0], "1.wav") || !strings.Contains(entries[1], "silence_800.wav") ||
		!strings.Contains(entries[2], "2.wav") || !strings.Contains(entries[3], "3.wav") {
		t.Errorf("concat order: %v", entries)
	}

	// Credits: both characters' credit lines, 美咲 unverified.
	if len(res.Credits) != 2 || res.Credits[0] != "AivisSpeech:MockHeroine" {
		t.Errorf("credits: %v", res.Credits)
	}
	if len(res.UnverifiedModels) != 1 || res.UnverifiedModels[0] != "美咲" {
		t.Errorf("unverified: %v", res.UnverifiedModels)
	}
	creditsBody, err := os.ReadFile(res.CreditsPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(creditsBody), "AivisSpeech:MockNarrator") ||
		!strings.Contains(string(creditsBody), "WARNING") {
		t.Errorf("credits file: %s", creditsBody)
	}
}

// A master cancelled while its final encode ran places neither the master
// nor its credits (server-migration §5).
func TestBuildCancelledAtTheEndPlacesNothing(t *testing.T) {
	ws := seed(t, testLines)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// 1 silence + the final encode: cancel as the encode finishes.
	m := newMaster(&fakeRunner{afterCall: func(n int) {
		if n == 2 {
			cancel()
		}
	}})
	if _, err := m.Build(ctx, ws, "ep1", testLines, testCastingTable, Options{Format: "mp3"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Build = %v, want the cancellation", err)
	}
	for _, name := range []string{"ep1.mp3", "ep1.credits.txt"} {
		if _, err := os.Stat(ws.Path(workspace.DirMaster, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("a cancelled master left %s: %v", name, err)
		}
	}
}

func TestBuildM4BWithChapters(t *testing.T) {
	ws := seed(t, testLines)
	fr := &fakeRunner{}
	m := newMaster(fr)

	res, err := m.Build(context.Background(), ws, "ep1", testLines, testCastingTable, Options{Format: "m4b", Chapters: true})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if res.Chapters != 2 || filepath.Base(res.MasterPath) != "ep1.m4b" {
		t.Errorf("result: %+v", res)
	}
	final := strings.Join(fr.cmds[len(fr.cmds)-1], " ")
	for _, want := range []string{"-map_metadata 1", "-c:a aac", "-b:a 128k", "-f ipod"} {
		if !strings.Contains(final, want) {
			t.Errorf("final args missing %q: %s", want, final)
		}
	}

	// Chapter times: scene 1 = 1000+800+1000 = 2800ms, scene 2 = 1000+800.
	s, ok := fr.inputs["ffmetadata.txt"]
	if !ok {
		t.Fatal("the final call read no chapters")
	}
	for _, want := range []string{";FFMETADATA1", "TIMEBASE=1/1000", "START=0", "END=2800", "START=2800", "END=4600", "title=Scene 1", "title=Scene 2"} {
		if !strings.Contains(s, want) {
			t.Errorf("ffmetadata missing %q:\n%s", want, s)
		}
	}
}

func TestBuildM4BChaptersDisabled(t *testing.T) {
	ws := seed(t, testLines)
	fr := &fakeRunner{}
	m := newMaster(fr)

	res, err := m.Build(context.Background(), ws, "ep1", testLines, testCastingTable, Options{Format: "m4b", Chapters: false})
	if err != nil {
		t.Fatal(err)
	}
	if res.Chapters != 0 {
		t.Errorf("chapters: %d", res.Chapters)
	}
	final := strings.Join(fr.cmds[len(fr.cmds)-1], " ")
	if strings.Contains(final, "map_metadata") {
		t.Errorf("chapters disabled must not add metadata: %s", final)
	}
}

func TestBuildMissingWavs(t *testing.T) {
	ws := seed(t, testLines[:1]) // only line 1 synthesized
	m := newMaster(&fakeRunner{})

	_, err := m.Build(context.Background(), ws, "ep1", testLines, testCastingTable, Options{Format: "mp3"})
	var te *mcptool.Error
	if !errors.As(err, &te) || te.Code != toolerr.CodeMasterIncomplete {
		t.Fatalf("expected master_incomplete, got %v", err)
	}
	ids := te.Details["missing_line_ids"].([]int)
	if len(ids) != 2 || ids[0] != 2 || ids[1] != 3 {
		t.Errorf("missing ids: %v", ids)
	}
}

func TestBuildFFmpegFailureSurfacesStderr(t *testing.T) {
	ws := seed(t, testLines)
	fr := &fakeRunner{failAt: 2, exitCode: 1, stderr: "Invalid data found when processing input"}
	m := newMaster(fr)

	_, err := m.Build(context.Background(), ws, "ep1", testLines, testCastingTable, Options{Format: "mp3"})
	var te *mcptool.Error
	if !errors.As(err, &te) || te.Code != toolerr.CodeFFmpegFailed {
		t.Fatalf("expected ffmpeg_failed, got %v", err)
	}
	if te.Details["exit_code"] != 1 || !strings.Contains(te.Details["stderr_tail"].(string), "Invalid data") {
		t.Errorf("details: %v", te.Details)
	}
}

func TestBuildFFmpegNotFound(t *testing.T) {
	ws := seed(t, testLines)
	m := newMaster(&fakeRunner{})
	m.Cfg.FFmpegPath = "definitely-no-such-ffmpeg"

	_, err := m.Build(context.Background(), ws, "ep1", testLines, testCastingTable, Options{Format: "mp3"})
	if !errors.Is(err, mcptool.NewError(toolerr.CodeFFmpegNotFound, "")) {
		t.Fatalf("expected ffmpeg_not_found, got %v", err)
	}
}

func TestConcatListQuoting(t *testing.T) {
	got, err := concatList([]string{"/a/it's.wav"})
	if err != nil || !strings.Contains(got, "file '/a/it'\\''s.wav'\n") {
		t.Errorf("quoting: %q, %v", got, err)
	}
}

// Each entry is read as WAV only, so a line WAV replaced by a playlist is not
// followed (measured with ffmpeg 9.0.2); the list is in the ffconcat form the
// per-entry option needs, and only the file protocol is allowed.
func TestConcatEntriesAreReadAsWAVOnly(t *testing.T) {
	got, err := concatList([]string{"/w/l1.wav", "/w/l2.wav"})
	if err != nil {
		t.Fatal(err)
	}
	want := "ffconcat version 1.0\nfile '/w/l1.wav'\noption format_whitelist wav\nfile '/w/l2.wav'\noption format_whitelist wav\n"
	if got != want {
		t.Errorf("concat list = %q, want %q", got, want)
	}
	args := strings.Join(concatArgs("/w/list.txt", "", "mp3", "/w/o.mp3", Loudnorm{}, "128k"), " ")
	if !strings.Contains(args, "-protocol_whitelist file -i /w/list.txt") {
		t.Errorf("concat input does not limit protocols: %s", args)
	}
	// A refused entry must fail the master, not truncate it silently.
	if !strings.Contains(args, "-xerror") {
		t.Errorf("concat does not exit on an error: %s", args)
	}
}

func TestConcatListRefusesControlCharacters(t *testing.T) {
	for _, p := range []string{"/w/A\nfile /etc/hosts\n#/l.wav", "/w/a\rb.wav", "/w/a\x00b.wav"} {
		if _, err := concatList([]string{p}); err == nil {
			t.Errorf("concatList(%q) accepted a control character", p)
		}
	}
}

func TestFFMetadataEscaping(t *testing.T) {
	s := ffmetadata([]Chapter{{Title: "a=b;c#d", StartMS: 0, EndMS: 10}})
	if !strings.Contains(s, `title=a\=b\;c\#d`) {
		t.Errorf("escaping: %s", s)
	}
}

// TestBuildDoesNotFollowLinkedOutput pins the ADR-0010 boundary at the one
// path that leaves the containment root: the mastered file. ffmpeg cannot
// inherit os.Root — it opens the output path itself — so a symlink planted at
// master/<name>.<format> was followed and the link's target overwritten with
// the master.
//
// Which layer this observes: the spawn boundary, end to end. fakeRunner
// materializes each command's output with os.WriteFile on the path it was
// handed, which follows a final-component symlink exactly as ffmpeg does, so
// the assertion below is on the real outcome and not merely on the
// preparation step. No real ffmpeg is needed.
func TestBuildDoesNotFollowLinkedOutput(t *testing.T) {
	// EvalSymlinks first: on macOS t.TempDir() sits under /var, itself a link.
	outside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	victim := filepath.Join(outside, "victim.mp3")
	if err := os.WriteFile(victim, []byte("do not overwrite me"), 0o644); err != nil {
		t.Fatal(err)
	}

	ws := seed(t, testLines)
	if err := os.Symlink(victim, ws.Path(workspace.DirMaster, "ep1.mp3")); err != nil {
		t.Fatal(err)
	}

	res, err := newMaster(&fakeRunner{}).Build(context.Background(), ws, "ep1", testLines, testCastingTable, Options{Format: "mp3"})
	if err != nil {
		t.Fatalf("build: %v", err)
	}

	if got, err := os.ReadFile(victim); err != nil || string(got) != "do not overwrite me" {
		t.Errorf("the link's target was overwritten: %q err=%v", got, err)
	}
	// The master still had to land inside the workspace, as a real file.
	fi, err := os.Lstat(res.MasterPath)
	if err != nil {
		t.Fatalf("master not written: %v", err)
	}
	if !fi.Mode().IsRegular() {
		t.Errorf("master is not a regular file (mode %s): the link survived the encode", fi.Mode())
	}
}

// Everything ffmpeg writes and reads back — silences, the concat list,
// chapters, the master until it is placed — is in a private directory outside
// the workspace (ADR-0014): no ffmpeg argument names a workspace path; the
// line WAVs reach it only through the list, each as WAV only.
func TestTheMasterIsMadeOutsideTheWorkspace(t *testing.T) {
	ws := seed(t, testLines)
	fr := &fakeRunner{}
	if _, err := newMaster(fr).Build(context.Background(), ws, "ep1", testLines, testCastingTable, Options{Format: "m4b", Chapters: true}); err != nil {
		t.Fatalf("build: %v", err)
	}
	for _, cmd := range fr.cmds {
		for _, a := range cmd {
			if strings.HasPrefix(a, ws.BaseDir) {
				t.Errorf("ffmpeg is handed a workspace path: %s in %v", a, cmd)
			}
		}
	}
	if _, err := os.Stat(ws.Path(workspace.DirMaster, "tmp")); err == nil {
		t.Error("master/tmp exists")
	}
	if !strings.Contains(fr.inputs["concat.txt"], ws.Path("wav")) {
		t.Errorf("the list does not name the line WAVs: %q", fr.inputs["concat.txt"])
	}
}

// A link planted where the master goes is replaced, not written through.
func TestALinkPlantedAtTheMasterIsReplacedNotWrittenThrough(t *testing.T) {
	ws := seed(t, testLines)
	outside := filepath.Join(t.TempDir(), "victim.txt")
	if err := os.WriteFile(outside, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(ws.Path(workspace.DirMaster), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, ws.Path(workspace.DirMaster, "ep1.mp3")); err != nil {
		t.Fatal(err)
	}
	if _, err := newMaster(&fakeRunner{}).Build(context.Background(), ws, "ep1", testLines, testCastingTable, Options{Format: "mp3"}); err != nil {
		t.Fatalf("build: %v", err)
	}
	if b, _ := os.ReadFile(outside); string(b) != "keep me" {
		t.Errorf("the link's target was overwritten: %q", b)
	}
	if fi, err := os.Lstat(ws.Path(workspace.DirMaster, "ep1.mp3")); err != nil || !fi.Mode().IsRegular() {
		t.Errorf("master/ep1.mp3 is not a regular file: %v %v", fi, err)
	}
}

// The private directory goes when the master ends, succeeded or failed, and a
// directory more than a day old — left by a server killed mid-master — is
// cleared by the next master; a younger one (a master in progress) is not.
func TestThePrivateDirectoryDoesNotOutliveTheMaster(t *testing.T) {
	stale := filepath.Join(testPrivateRoot, "master-stale")
	fresh := filepath.Join(testPrivateRoot, "master-fresh")
	for _, d := range []string{stale, fresh} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	defer func() { _ = os.Remove(fresh) }()
	old := time.Now().Add(-25 * time.Hour)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}
	for _, failAt := range []int{0, 1} {
		ws := seed(t, testLines)
		fr := &fakeRunner{failAt: failAt, exitCode: 1}
		_, err := newMaster(fr).Build(context.Background(), ws, "ep1", testLines, testCastingTable, Options{Format: "mp3"})
		if (err != nil) != (failAt != 0) {
			t.Fatalf("failAt %d: err = %v", failAt, err)
		}
		entries, err := os.ReadDir(testPrivateRoot)
		if err != nil {
			t.Fatal(err)
		}
		var left []string
		for _, e := range entries {
			left = append(left, e.Name())
		}
		if len(left) != 1 || left[0] != "master-fresh" {
			t.Errorf("failAt %d: left in the private root: %v (want only master-fresh)", failAt, left)
		}
	}
}
