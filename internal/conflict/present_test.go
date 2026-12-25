package conflict

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"arksync/internal/model"
)

// errReader is an io.Reader that always fails with a non-EOF error, used to
// exercise TerminalPrompt's scanner.Err() != nil branch -- distinct from
// TestTerminalPrompt_EOFReturnsError, which exhausts input cleanly (Scan()
// returns false with Err() == nil, since bufio.Scanner treats io.EOF as a
// normal end rather than surfacing it from Err()).
type errReader struct {
	err error
}

func (r errReader) Read(p []byte) (int, error) {
	return 0, r.err
}

func sampleInfo() ConflictInfo {
	return ConflictInfo{
		Game:             "Super Metroid",
		Platform:         "snes",
		LocalModifiedAt:  time.Date(2026, 10, 20, 18, 30, 0, 0, time.UTC),
		RemoteModifiedAt: time.Date(2026, 10, 21, 9, 15, 0, 0, time.UTC),
	}
}

func TestDescribeConflict_NoJargon(t *testing.T) {
	out := DescribeConflict(sampleInfo())

	if !strings.Contains(out, "Super Metroid") || !strings.Contains(out, "snes") {
		t.Errorf("expected the game and platform to be named, got: %s", out)
	}
	if !strings.Contains(out, "played on both") {
		t.Errorf("expected the TODO-CONTEXT.md phrasing ('played on both ... since the last sync'), got: %s", out)
	}

	lower := strings.ToLower(out)
	for _, jargon := range []string{"hash", "content_hash", "decision", "conflict:", "rom_id"} {
		if strings.Contains(lower, jargon) {
			t.Errorf("DescribeConflict output contains technical jargon %q: %s", jargon, out)
		}
	}
}

func TestDescribeConflict_ZeroTime(t *testing.T) {
	info := sampleInfo()
	info.RemoteModifiedAt = time.Time{}
	out := DescribeConflict(info)
	if !strings.Contains(out, "unknown") {
		t.Errorf("expected a zero time to render as 'unknown', got: %s", out)
	}
}

func TestNewConflictInfo(t *testing.T) {
	action := newConflictAction("Zelda", 1, "default")
	info := NewConflictInfo(action)
	if info.Game != "Zelda" || info.Platform != "snes" {
		t.Errorf("unexpected info: %+v", info)
	}
	if !info.LocalModifiedAt.Equal(action.Conflict.LocalSave.ModifiedAt) {
		t.Errorf("LocalModifiedAt mismatch: %v vs %v", info.LocalModifiedAt, action.Conflict.LocalSave.ModifiedAt)
	}
	if !info.RemoteModifiedAt.Equal(action.Conflict.RemoteModifiedAt) {
		t.Errorf("RemoteModifiedAt mismatch")
	}
}

func TestTerminalPrompt_ValidChoices(t *testing.T) {
	cases := map[string]model.ConflictResolution{
		"1\n": model.ResolutionKeepLocal,
		"2\n": model.ResolutionKeepRemote,
		"3\n": model.ResolutionSkip,
	}
	for input, want := range cases {
		var out bytes.Buffer
		prompt := TerminalPrompt(strings.NewReader(input), &out)
		got, err := prompt(sampleInfo())
		if err != nil {
			t.Fatalf("input %q: unexpected error: %v", input, err)
		}
		if got != want {
			t.Errorf("input %q: got %v, want %v", input, got, want)
		}
		if !strings.Contains(out.String(), "Super Metroid") {
			t.Errorf("expected the prompt text to be written to out, got: %s", out.String())
		}
	}
}

func TestTerminalPrompt_ReprromptsOnInvalidInput(t *testing.T) {
	var out bytes.Buffer
	prompt := TerminalPrompt(strings.NewReader("banana\n\n2\n"), &out)
	got, err := prompt(sampleInfo())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != model.ResolutionKeepRemote {
		t.Errorf("got %v, want ResolutionKeepRemote", got)
	}
	if strings.Count(out.String(), "Please enter 1, 2, or 3.") != 2 {
		t.Errorf("expected two re-prompts for the two invalid lines, got: %s", out.String())
	}
}

func TestTerminalPrompt_EOFReturnsError(t *testing.T) {
	var out bytes.Buffer
	prompt := TerminalPrompt(strings.NewReader(""), &out)
	if _, err := prompt(sampleInfo()); err == nil {
		t.Fatal("expected an error when input is exhausted without a valid answer")
	}
}

func TestTerminalPrompt_ReadErrorReturnsError(t *testing.T) {
	var out bytes.Buffer
	wantErr := errors.New("boom: device disconnected")
	prompt := TerminalPrompt(errReader{err: wantErr}, &out)
	_, err := prompt(sampleInfo())
	if err == nil {
		t.Fatal("expected an error when the underlying reader fails")
	}
	if !strings.Contains(err.Error(), "boom: device disconnected") {
		t.Errorf("expected the underlying read error to be wrapped, got: %v", err)
	}
}
