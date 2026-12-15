package config

import (
	"os"
	"path/filepath"
	"testing"

	"bloxfarmbot/internal/model"
)

func tmp(t *testing.T) string { return filepath.Join(t.TempDir(), "sub", "settings.json") }

func TestMissingFileGivesDefaults(t *testing.T) {
	s, notes := Load(tmp(t))
	if len(notes) != 0 || len(s.Jobs) != 1 || s.HotkeyToggle != "f8" {
		t.Fatalf("defaults expected, got %+v %v", s, notes)
	}
}

func TestRoundTrip(t *testing.T) {
	p := tmp(t)
	s := model.DefaultSettings()
	s.Theme = "light"
	s.Jobs[0].Target = model.Target{Program: "notepad.exe", Monitor: model.Ptr(1)}
	s.Jobs[0].Plan.Steps = []model.Step{{Kind: "click", X: model.Ptr(-100), Y: model.Ptr(50)}}
	if err := Save(s, p); err != nil {
		t.Fatal(err)
	}
	got, notes := Load(p)
	if len(notes) != 0 || got.Theme != "light" || got.Jobs[0].Target.Program != "notepad.exe" ||
		*got.Jobs[0].Plan.Steps[0].X != -100 || *got.Jobs[0].Target.Monitor != 1 {
		t.Fatalf("round trip lost data: %+v", got)
	}
}

func TestBakUsedWhenMainCorrupt(t *testing.T) {
	p := tmp(t)
	a, b := model.DefaultSettings(), model.DefaultSettings()
	a.Theme, b.Theme = "first", "second"
	Save(a, p)
	Save(b, p)
	if s, _ := Load(p); s.Theme != "second" {
		t.Fatal("latest save must win")
	}
	os.WriteFile(p, []byte("{not json"), 0o644)
	s, notes := Load(p)
	if s.Theme != "first" || len(notes) == 0 {
		t.Fatalf("expected .bak fallback with a note, got theme=%q notes=%v", s.Theme, notes)
	}
	Save(b, p) // saving over a corrupt file must keep the good .bak
	bak, _ := read(p + ".bak")
	if bak.Theme != "first" {
		t.Fatalf(".bak was overwritten by a corrupt file: %q", bak.Theme)
	}
}

func TestBothCorruptFallsBackToDefaults(t *testing.T) {
	p := tmp(t)
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, []byte("x"), 0o644)
	os.WriteFile(p+".bak", []byte("y"), 0o644)
	s, notes := Load(p)
	if len(notes) == 0 || len(s.Jobs) != 1 {
		t.Fatal("defaults + a note expected")
	}
}

func TestNoTempFileLeftBehind(t *testing.T) {
	p := tmp(t)
	Save(model.DefaultSettings(), p)
	if _, err := os.Stat(p + ".tmp"); !os.IsNotExist(err) {
		t.Fatal("temp file should be renamed away")
	}
}
