package model

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestKeyToVK(t *testing.T) {
	cases := map[string]int{"A": 0x41, "f12": 0x7B, "space": 0x20, "5": 0x35, "F1": 0x70}
	for in, want := range cases {
		if got, ok := KeyToVK(in); !ok || got != want {
			t.Errorf("KeyToVK(%q) = %x,%v want %x", in, got, ok, want)
		}
	}
	if vk, ok := KeyToVK("f"); !ok || vk != 0x46 {
		t.Error("a lone 'f' is the letter F, not a function key")
	}
	for _, bad := range []string{"f13", "", "f0", "ab", "f01", "??"} {
		if _, ok := KeyToVK(bad); ok {
			t.Errorf("KeyToVK(%q) should be unknown", bad)
		}
	}
}

func TestStepAndPlanValidation(t *testing.T) {
	if errs := (Plan{}).Validate(); len(errs) == 0 || !strings.Contains(errs[0], "ยังไม่มีท่า") {
		t.Fatalf("empty plan should complain about steps, got %v", errs)
	}
	p := DefaultPlan()
	p.Steps = []Step{{Kind: "click", X: Ptr(5)}, {Kind: "key", Key: "??"}, {Kind: "hold", Key: "w", Ms: 0}, {Kind: "scroll"}}
	p.IntervalMs, p.JitterPct, p.ShortEvery = 0, 150, [2]int{4, 2}
	if n := len(p.Validate()); n < 7 {
		t.Fatalf("expected many problems, got %d", n)
	}
	if errs := DefaultPlan().Validate(); len(errs) != 0 {
		t.Fatalf("default plan must be valid: %v", errs)
	}
}

func TestTargetMatches(t *testing.T) {
	cases := []struct {
		t        Target
		prog, ti string
		want     bool
	}{
		{Target{Program: "Notepad.exe"}, "notepad.exe", "Untitled", true},
		{Target{Program: "notepad.exe"}, "calc.exe", "Untitled", false},
		{Target{Title: "roblox"}, "RobloxPlayerBeta.exe", "Roblox", true},
		{Target{Program: "a.exe", Title: "doc"}, "a.exe", "My Doc - A", true},
		{Target{Program: "a.exe", Title: "doc"}, "a.exe", "Other", false},
		{Target{}, "a.exe", "x", false},
	}
	for i, c := range cases {
		if got := c.t.Matches(c.prog, c.ti); got != c.want {
			t.Errorf("case %d: got %v want %v", i, got, c.want)
		}
	}
}

func job(id string, mutate func(*Job)) Job {
	j := DefaultJob(id, "Job "+id, "#fff")
	j.Target = Target{Program: id + ".exe"}
	j.Plan.Steps = []Step{{Kind: "click", X: Ptr(10), Y: Ptr(20)}}
	if mutate != nil {
		mutate(&j)
	}
	return j
}

func TestValidateJobsMultiRules(t *testing.T) {
	if errs := ValidateJobs([]Job{job("a", nil), job("b", nil)}); len(errs) != 0 {
		t.Fatalf("two plain jobs are fine: %v", errs)
	}
	hold := func(j *Job) { j.Plan.Steps = []Step{{Kind: "hold", Key: "w", Ms: 500}} }
	if errs := ValidateJobs([]Job{job("a", hold)}); len(errs) != 0 {
		t.Fatalf("hold alone is fine: %v", errs)
	}
	if errs := ValidateJobs([]Job{job("a", hold), job("b", nil)}); len(errs) == 0 {
		t.Fatal("hold + another job must be rejected")
	}
	if errs := ValidateJobs([]Job{job("a", hold), job("b", func(j *Job) { j.Enabled = false })}); len(errs) != 0 {
		t.Fatalf("a disabled second job does not count: %v", errs)
	}
	unguarded := func(j *Job) { j.Target, j.Unguarded = Target{}, true }
	if errs := ValidateJobs([]Job{job("a", unguarded), job("b", nil)}); len(errs) == 0 {
		t.Fatal("unguarded + another job must be rejected")
	}
	noTarget := func(j *Job) { j.Target = Target{} }
	if errs := ValidateJobs([]Job{job("a", noTarget)}); len(errs) == 0 || !strings.Contains(errs[0], "เลือกโปรแกรม") {
		t.Fatalf("missing target must be flagged, got %v", errs)
	}
	many := []Job{job("a", nil), job("b", nil), job("c", nil), job("d", nil), job("e", nil)}
	if errs := ValidateJobs(many); len(errs) == 0 {
		t.Fatal("more than MaxJobs must be rejected")
	}
	if errs := ValidateJobs([]Job{job("a", nil), job("a", nil)}); len(errs) == 0 {
		t.Fatal("duplicate ids must be rejected")
	}
}

func TestSettingsHotkeys(t *testing.T) {
	s := DefaultSettings()
	s.Jobs[0].Target = Target{Program: "x.exe"}
	s.Jobs[0].Plan.Steps = []Step{{Kind: "click", X: Ptr(10), Y: Ptr(20)}}
	if errs := s.Validate(); len(errs) != 0 {
		t.Fatalf("defaults + target should be valid: %v", errs)
	}
	s.HotkeyExit = "f8"
	if errs := s.Validate(); len(errs) == 0 {
		t.Fatal("duplicate hotkeys must be rejected")
	}
	s.HotkeyExit = "a"
	if errs := s.Validate(); len(errs) == 0 {
		t.Fatal("non F-key must be rejected")
	}
}

func TestDefaultSettingsNeedATarget(t *testing.T) {
	// not tied to any program: a fresh install must make the user choose
	if errs := DefaultSettings().Validate(); len(errs) == 0 {
		t.Fatal("default settings have no target and must not be runnable yet")
	}
}

func TestJSONRoundTripAndDefaults(t *testing.T) {
	s := DefaultSettings()
	s.Jobs = append(s.Jobs, job("b", func(j *Job) {
		j.Target.Monitor = Ptr(1)
		j.Plan.Steps = []Step{{Kind: "click", X: Ptr(-100), Y: Ptr(50), Button: "right"}, {Kind: "key", Key: "f5"}}
	}))
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var back Settings
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(s, back) {
		t.Fatalf("round trip differs:\n%+v\n%+v", s, back)
	}

	var partial Settings
	if err := json.Unmarshal([]byte(`{"jobs":[{"id":"x","name":"X","target":{"program":"a.exe"},"plan":{"intervalMs":50}}],"theme":"light"}`), &partial); err != nil {
		t.Fatal(err)
	}
	j := partial.Jobs[0]
	if j.Plan.IntervalMs != 50 || j.Speed != 1 || j.Space != SpaceWindow || len(j.Plan.Steps) != 1 || partial.HotkeyToggle != "f8" {
		t.Fatalf("missing fields must take defaults: %+v", partial)
	}
	if err := json.Unmarshal([]byte(`{"theme": 5}`), &partial); err == nil {
		t.Fatal("wrong-typed field must error so the caller can fall back to .bak")
	}
}

func TestTargetRate(t *testing.T) {
	p := DefaultPlan()
	p.IntervalMs = 200
	if r := p.TargetRate(); r < 4.99 || r > 5.01 {
		t.Fatalf("rate %v", r)
	}
	p.Steps = []Step{{Kind: "click"}, {Kind: "click"}}
	p.IntervalMs = 100
	if r := p.TargetRate(); r < 19.99 || r > 20.01 {
		t.Fatalf("rate %v", r)
	}
}

func TestTouchClickNeedsAPoint(t *testing.T) {
	noPoint := func(j *Job) { j.Plan.Steps = []Step{{Kind: "click"}} }
	if errs := ValidateJobs([]Job{job("a", noPoint)}); len(errs) == 0 || !strings.Contains(errs[0], "คลิกต้องมีจุด") {
		t.Fatalf("a touch job has no cursor to click at: %v", errs)
	}
	mouse := func(j *Job) { noPoint(j); j.Pointer = PointerMouse }
	if errs := ValidateJobs([]Job{job("a", mouse)}); len(errs) != 0 {
		t.Fatalf("the real-mouse mode may click at the current position: %v", errs)
	}
	if !job("a", nil).UsesTouch() {
		t.Fatal("touch must be the default pointer")
	}
	if job("a", func(j *Job) { j.Unguarded = true }).UsesTouch() {
		t.Fatal("unguarded jobs always use the mouse")
	}
}

func TestDragAndScrollValidation(t *testing.T) {
	ok := Step{Kind: "drag", X: Ptr(1), Y: Ptr(2), X2: Ptr(3), Y2: Ptr(4)}
	if errs := ok.Validate("s"); len(errs) != 0 {
		t.Fatal(errs)
	}
	if errs := (Step{Kind: "drag", X: Ptr(1), Y: Ptr(2)}).Validate("s"); len(errs) == 0 {
		t.Fatal("a drag needs both ends")
	}
	if errs := (Step{Kind: "scroll", Steps: 2, X: Ptr(5)}).Validate("s"); len(errs) == 0 {
		t.Fatal("a scroll point needs both x and y")
	}
	if errs := (Step{Kind: "scroll", Steps: 2}).Validate("s"); len(errs) != 0 {
		t.Fatal("a scroll without a point is fine (middle of the window)")
	}
}

func TestParseHotkey(t *testing.T) {
	valid := map[string]Combo{
		"ctrl+1":           {VK: 0x31, Ctrl: true},
		"Ctrl+Shift+A":     {VK: 0x41, Ctrl: true, Shift: true},
		"f8":               {VK: 0x77},
		"alt+left":         {VK: 0x25, Alt: true},
		"shift+alt+ctrl+x": {VK: 0x58, Ctrl: true, Alt: true, Shift: true},
		"space":            {VK: 0x20},
	}
	for in, want := range valid {
		got, ok := ParseHotkey(in)
		if !ok || got != want {
			t.Errorf("ParseHotkey(%q) = %+v,%v want %+v", in, got, ok, want)
		}
	}
	for _, bad := range []string{"ctrl+", "ctrl+ctrl+a", "hyper+a", "shift", "a+b", "", "ctrl+shift", "+", "f13"} {
		if got, ok := ParseHotkey(bad); ok {
			t.Errorf("ParseHotkey(%q) should fail, got %+v", bad, got)
		}
	}
}

func TestComboStringAndNormalizeHotkey(t *testing.T) {
	cases := map[string]string{
		"CTRL+Shift+a":       "ctrl+shift+a",
		"Shift+Alt+Ctrl+1":   "ctrl+alt+shift+1",
		"F8":                 "f8",
		"alt+left":           "alt+left",
		"shift+space":        "shift+space",
		"ctrl+alt+shift+f12": "ctrl+alt+shift+f12",
	}
	for in, want := range cases {
		got, ok := NormalizeHotkey(in)
		if !ok || got != want {
			t.Errorf("NormalizeHotkey(%q) = %q,%v want %q", in, got, ok, want)
		}
		c, ok := ParseHotkey(want)
		if !ok || c.String() != want {
			t.Errorf("canonical %q must round-trip through ParseHotkey/String, got %q,%v", want, c.String(), ok)
		}
	}
	if got, ok := NormalizeHotkey(""); !ok || got != "" {
		t.Errorf("NormalizeHotkey(\"\") = %q,%v want \"\",true", got, ok)
	}
	if got, ok := NormalizeHotkey("ctrl+"); ok || got != "" {
		t.Errorf("NormalizeHotkey invalid = %q,%v", got, ok)
	}
}

func TestValidHotkey(t *testing.T) {
	valid := []string{"f1", "f8", "f12", "ctrl+a", "ctrl+1", "ctrl+f8", "alt+left", "shift+space"}
	for _, s := range valid {
		if !ValidHotkey(s) {
			t.Errorf("ValidHotkey(%q) should be true", s)
		}
	}
	invalid := []string{"a", "1", "space", "", "ctrl+", "shift", "f13", "ctrl+ctrl+a", "hyper+a"}
	for _, s := range invalid {
		if ValidHotkey(s) {
			t.Errorf("ValidHotkey(%q) should be false", s)
		}
	}
}

func TestJobTriggerRules(t *testing.T) {
	hotkey := func(j *Job) { j.Trigger, j.Hotkey = TriggerHotkey, "ctrl+1" }
	once := func(j *Job) { j.Trigger, j.Hotkey = TriggerOnce, "ctrl+2" }
	global := func(j *Job) { j.Trigger = TriggerGlobal }
	if errs := ValidateJobs([]Job{job("a", nil), job("b", global)}); len(errs) != 0 {
		t.Fatalf("empty and global triggers with no hotkey are valid: %v", errs)
	}
	if errs := ValidateJobs([]Job{job("a", hotkey), job("b", once)}); len(errs) != 0 {
		t.Fatalf("valid hotkey/once jobs: %v", errs)
	}
	badTrigger := func(j *Job) { j.Trigger = "bogus" }
	if errs := ValidateJobs([]Job{job("a", badTrigger)}); len(errs) == 0 || !strings.Contains(errs[0], "โหมดการทำงานไม่รู้จัก (bogus)") {
		t.Fatalf("unknown trigger must be rejected: %v", errs)
	}
	missingHotkey := func(j *Job) { j.Trigger = TriggerHotkey }
	if errs := ValidateJobs([]Job{job("a", missingHotkey)}); len(errs) == 0 || !strings.Contains(errs[0], "โหมดปุ่มลัดต้องตั้งปุ่มลัดของงานนี้ก่อน") {
		t.Fatalf("hotkey trigger needs a hotkey: %v", errs)
	}
	missingOnce := func(j *Job) { j.Trigger = TriggerOnce }
	if errs := ValidateJobs([]Job{job("a", missingOnce)}); len(errs) == 0 || !strings.Contains(errs[0], "โหมดปุ่มลัดต้องตั้งปุ่มลัดของงานนี้ก่อน") {
		t.Fatalf("once trigger needs a hotkey: %v", errs)
	}
	globalWithKey := func(j *Job) { j.Hotkey = "ctrl+1" }
	if errs := ValidateJobs([]Job{job("a", globalWithKey)}); len(errs) == 0 || !strings.Contains(errs[0], "โหมดเริ่มพร้อมปุ่มเริ่มทั้งหมดใช้ปุ่มลัดไม่ได้") {
		t.Fatalf("global trigger with hotkey must be rejected: %v", errs)
	}
	globalExplicit := func(j *Job) { j.Trigger, j.Hotkey = TriggerGlobal, "f8" }
	if errs := ValidateJobs([]Job{job("a", globalExplicit)}); len(errs) == 0 || !strings.Contains(errs[0], "โหมดเริ่มพร้อมปุ่มเริ่มทั้งหมดใช้ปุ่มลัดไม่ได้") {
		t.Fatalf("explicit global trigger with hotkey must be rejected: %v", errs)
	}
	badHotkey := func(j *Job) { j.Trigger, j.Hotkey = TriggerHotkey, "a" }
	if errs := ValidateJobs([]Job{job("a", badHotkey)}); len(errs) == 0 || !strings.Contains(errs[0], "ปุ่มลัดไม่ถูกต้อง") {
		t.Fatalf("single non-F key must be rejected: %v", errs)
	}
	if job("a", nil).TriggerValue() != TriggerGlobal {
		t.Fatal("empty trigger must read as global")
	}
	if job("a", hotkey).TriggerValue() != TriggerHotkey || job("a", once).TriggerValue() != TriggerOnce {
		t.Fatal("TriggerValue must return the explicit trigger")
	}
}

func TestJobNormalizeHotkey(t *testing.T) {
	j := job("a", func(j *Job) { j.Hotkey = "CTRL+Shift+a" })
	if !j.Normalize() || j.Hotkey != "ctrl+shift+a" {
		t.Fatalf("Normalize must canonicalize hotkey: %q", j.Hotkey)
	}
	if j.Trigger != "" {
		t.Fatalf("Normalize must not write global into an empty trigger: %q", j.Trigger)
	}
	bad := job("a", func(j *Job) { j.Hotkey = "hyper+a" })
	if bad.Normalize() || bad.Hotkey != "hyper+a" {
		t.Fatalf("invalid hotkey should be left for Validate: %q", bad.Hotkey)
	}
}

func TestDuplicateJobHotkeys(t *testing.T) {
	set := func(hk, trigger string, enabled bool) func(*Job) {
		return func(j *Job) { j.Hotkey, j.Trigger, j.Enabled = hk, trigger, enabled }
	}
	if errs := ValidateJobs([]Job{job("a", set("ctrl+1", TriggerHotkey, true)), job("b", set("ctrl+2", TriggerOnce, true))}); len(errs) != 0 {
		t.Fatalf("distinct hotkeys are fine: %v", errs)
	}
	// disabled jobs count too, and canonical forms collide
	errs := ValidateJobs([]Job{job("a", set("ctrl+1", TriggerHotkey, true)), job("b", set("CTRL+1", TriggerHotkey, false))})
	if len(errs) != 1 || !strings.Contains(errs[0], "ปุ่มลัด ctrl+1 ถูกใช้ซ้ำ") || !strings.Contains(errs[0], "Job a") || !strings.Contains(errs[0], "Job b") {
		t.Fatalf("duplicate canonical job hotkey must be reported once with both labels: %v", errs)
	}
	// label falls back to the job ID when the name is blank
	errs = ValidateJobs([]Job{
		job("a", func(j *Job) { j.Name = ""; j.Hotkey, j.Trigger = "f8", TriggerHotkey }),
		job("b", set("f8", TriggerHotkey, true)),
	})
	if len(errs) != 1 || !strings.Contains(errs[0], "(a, Job b)") {
		t.Fatalf("blank name must fall back to ID: %v", errs)
	}
}

func TestSettingsHotkeyValidation(t *testing.T) {
	base := func() Settings {
		s := DefaultSettings()
		s.Jobs[0].Target = Target{Program: "x.exe"}
		s.Jobs[0].Plan.Steps = []Step{{Kind: "click", X: Ptr(10), Y: Ptr(20)}}
		s.HotkeyToggle, s.HotkeyExit, s.HotkeyPick = "ctrl+1", "ctrl+2", "ctrl+3"
		return s
	}
	if errs := base().Validate(); len(errs) != 0 {
		t.Fatalf("ctrl+1/ctrl+2/ctrl+3 globals should be valid: %v", errs)
	}
	s := base()
	s.HotkeyToggle = ""
	if errs := s.Validate(); len(errs) == 0 || !strings.Contains(errs[0], "ปุ่มลัดต้องเป็น F1–F12 หรือคีย์ผสมที่มี Ctrl/Alt/Shift (เช่น ctrl+1)") {
		t.Fatalf("empty global hotkey must be rejected: %v", errs)
	}
	s = base()
	s.HotkeyExit = "Ctrl+1"
	if errs := s.Validate(); len(errs) == 0 || !strings.Contains(errs[0], "ปุ่มลัดทั้งสามต้องไม่ซ้ำกัน") {
		t.Fatalf("duplicate globals in different case must be rejected: %v", errs)
	}
	s = base()
	s.Jobs[0].Hotkey = "CTRL+1"
	s.Jobs[0].Trigger = TriggerHotkey
	errs := s.Validate()
	if len(errs) != 1 || !strings.Contains(errs[0], "ปุ่มลัด ctrl+1 ซ้ำกับงานที่ 1") {
		t.Fatalf("job hotkey clashing with a global hotkey must be rejected: %v", errs)
	}
}

func TestJobHotkeyTriggerLegacyJSON(t *testing.T) {
	var j Job
	if err := json.Unmarshal([]byte(`{"id":"x","name":"X","enabled":true,"target":{"program":"a.exe"},"plan":{"intervalMs":50}}`), &j); err != nil {
		t.Fatal(err)
	}
	if j.Hotkey != "" || j.Trigger != "" || j.TriggerValue() != TriggerGlobal {
		t.Fatalf("old JSON must leave hotkey/trigger empty and read as global: %+v", j)
	}
}

func TestJobHotkeyTriggerJSONRoundTrip(t *testing.T) {
	s := DefaultSettings()
	s.Jobs[0].Target = Target{Program: "x.exe"}
	s.Jobs[0].Plan.Steps[0].X = Ptr(10)
	s.Jobs[0].Plan.Steps[0].Y = Ptr(20)
	s.Jobs[0].Hotkey = "ctrl+1"
	s.Jobs[0].Trigger = TriggerOnce
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var back Settings
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(s, back) || back.Jobs[0].Hotkey != "ctrl+1" || back.Jobs[0].Trigger != TriggerOnce {
		t.Fatalf("new fields must round-trip:\n%+v\n%+v", s, back)
	}
	plain, err := json.Marshal(job("b", nil))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(plain), `"hotkey"`) || strings.Contains(string(plain), `"trigger"`) {
		t.Fatalf("empty hotkey/trigger should be omitted from JSON: %s", plain)
	}
}
