package mapping

import (
	"testing"

	"arksync/internal/model"
)

func TestMatcher_ExactMatch(t *testing.T) {
	m := NewMatcher([]RomMGame{
		{RomID: 42, Platform: "snes", FileName: "Super Mario World.zip"},
	})
	id, loose, ok := m.Match("snes", "Super Mario World")
	if !ok || id != 42 || loose {
		t.Fatalf("Match = (%d, %v, %v), want (42, false, true)", id, loose, ok)
	}
}

func TestMatcher_PlatformScoped(t *testing.T) {
	m := NewMatcher([]RomMGame{
		{RomID: 1, Platform: "nes", FileName: "Metroid.zip"},
		{RomID: 2, Platform: "famicom", FileName: "Metroid.zip"},
	})
	id, _, ok := m.Match("nes", "Metroid")
	if !ok || id != 1 {
		t.Fatalf("nes match = (%d, %v)", id, ok)
	}
	id, _, ok = m.Match("famicom", "Metroid")
	if !ok || id != 2 {
		t.Fatalf("famicom match = (%d, %v)", id, ok)
	}
	if _, _, ok := m.Match("snes", "Metroid"); ok {
		t.Fatal("expected no match for a platform with no such game")
	}
}

func TestMatcher_HashSuffixedMegadriveSave(t *testing.T) {
	m := NewMatcher([]RomMGame{
		{RomID: 7, Platform: "genesis", FileName: "Advanced Military Commander.zip"},
	})
	save := model.Save{
		Platform: "genesis",
		MatchKey: "Advanced Military Commander", // already hash-stripped by MAP01.3's scanner
	}
	loose, ok := m.ResolveSave(&save)
	if !ok || loose {
		t.Fatalf("ResolveSave = (loose=%v, ok=%v), want (false, true)", loose, ok)
	}
	if save.RomID != 7 {
		t.Errorf("RomID = %d, want 7", save.RomID)
	}
}

func TestMatcher_ArcadeShortName(t *testing.T) {
	m := NewMatcher([]RomMGame{
		{RomID: 99, Platform: "arcade", FileName: "mslug.zip"},
	})
	id, _, ok := m.Match("arcade", "mslug")
	if !ok || id != 99 {
		t.Fatalf("Match = (%d, %v)", id, ok)
	}
}

func TestMatcher_LooseFallbackStripsRegionTags(t *testing.T) {
	m := NewMatcher([]RomMGame{
		{RomID: 5, Platform: "snes", FileName: "Chrono Trigger (USA).zip"},
	})
	id, loose, ok := m.Match("snes", "Chrono Trigger")
	if !ok {
		t.Fatal("expected a loose match stripping the region tag")
	}
	if !loose {
		t.Error("expected matchedLoosely=true for a region-tag-normalized match")
	}
	if id != 5 {
		t.Errorf("id = %d, want 5", id)
	}
}

func TestMatcher_NoMatch(t *testing.T) {
	m := NewMatcher(nil)
	if _, _, ok := m.Match("snes", "Anything"); ok {
		t.Fatal("expected no match against an empty matcher")
	}
}

func TestNewMatcher_SkipsGamesWithEmptyFileName(t *testing.T) {
	m := NewMatcher([]RomMGame{
		{RomID: 1, Platform: "snes", FileName: ""},
		{RomID: 2, Platform: "snes", FileName: "Real Game.zip"},
	})
	if _, _, ok := m.Match("snes", ""); ok {
		t.Fatal("a game with an empty FileName must not be indexed at all")
	}
	id, _, ok := m.Match("snes", "Real Game")
	if !ok || id != 2 {
		t.Fatalf("Match = (%d, %v), want (2, true)", id, ok)
	}
}

func TestMatcher_ResolveSave_NoMatch(t *testing.T) {
	m := NewMatcher([]RomMGame{{RomID: 1, Platform: "snes", FileName: "Game.zip"}})
	save := model.Save{Platform: "snes", MatchKey: "Nonexistent Game"}
	loose, ok := m.ResolveSave(&save)
	if ok || loose {
		t.Fatalf("ResolveSave = (loose=%v, ok=%v), want (false, false)", loose, ok)
	}
	if save.RomID != 0 {
		t.Errorf("RomID = %d, want unchanged (0)", save.RomID)
	}
}

func TestMatcher_ResolveSave_LooseMatch(t *testing.T) {
	m := NewMatcher([]RomMGame{{RomID: 9, Platform: "snes", FileName: "Chrono Trigger (USA).zip"}})
	save := model.Save{Platform: "snes", MatchKey: "Chrono Trigger"}
	loose, ok := m.ResolveSave(&save)
	if !ok || !loose {
		t.Fatalf("ResolveSave = (loose=%v, ok=%v), want (true, true)", loose, ok)
	}
	if save.RomID != 9 {
		t.Errorf("RomID = %d, want 9", save.RomID)
	}
}

func TestMatcher_ResolveSaveLeavesSlotUntouched(t *testing.T) {
	m := NewMatcher([]RomMGame{{RomID: 1, Platform: "snes", FileName: "Game.zip"}})
	save := model.Save{Platform: "snes", MatchKey: "Game", Slot: "preexisting"}
	if _, ok := m.ResolveSave(&save); !ok {
		t.Fatal("expected a match")
	}
	if save.Slot != "preexisting" {
		t.Errorf("Slot was modified to %q, ResolveSave must not touch it (PROVISIONAL, unresolved — see matcher.go)", save.Slot)
	}
}
