package adb

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fake adb: a .cmd that logs its arguments and answers like the real tool.
func fakeAdb(t *testing.T) (Client, string) {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "calls.txt")
	script := "@echo off\r\n" +
		"echo %* >> \"" + log + "\"\r\n" +
		"if \"%1\"==\"devices\" (\r\n" +
		"  echo List of devices attached\r\n" +
		"  echo 127.0.0.1:5555   device product:x model:SM_G973 device:y transport_id:1\r\n" +
		"  echo emulator-5554    offline\r\n" +
		"  exit /b 0\r\n)\r\n" +
		"echo %* | findstr /C:\"wm size\" >nul && (echo Physical size: 1080x1920& echo Override size: 720x1280& exit /b 0)\r\n" +
		"exit /b 0\r\n"
	p := filepath.Join(dir, "adb.cmd")
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return Client{Path: p}, log
}

func TestDevicesParsesTheListing(t *testing.T) {
	c, _ := fakeAdb(t)
	list, err := c.Devices()
	if err != nil || len(list) != 2 {
		t.Fatalf("%v %v", list, err)
	}
	if list[0].Serial != "127.0.0.1:5555" || list[0].State != "device" || list[0].Model != "SM_G973" || list[1].State != "offline" {
		t.Fatalf("%+v", list)
	}
}

func TestSizePrefersTheOverrideSize(t *testing.T) {
	c, _ := fakeAdb(t)
	w, h, err := c.Size("127.0.0.1:5555")
	if err != nil || w != 720 || h != 1280 {
		t.Fatalf("%d x %d %v", w, h, err)
	}
}

func TestInputCommandsAreBuiltForTheRightDevice(t *testing.T) {
	c, log := fakeAdb(t)
	if err := c.Tap("S1", 10, 20); err != nil {
		t.Fatal(err)
	}
	if err := c.Swipe("S1", 1, 2, 3, 4, 250); err != nil {
		t.Fatal(err)
	}
	if err := c.Key("S1", 29); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(log)
	got := string(raw)
	for _, want := range []string{"-s S1 shell input tap 10 20", "-s S1 shell input swipe 1 2 3 4 250", "-s S1 shell input keyevent 29"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
}

func TestMissingAdbGivesAHelpfulMessage(t *testing.T) {
	_, err := (Client{Path: `Z:\nope\adb.exe`}).Find()
	if err == nil || !strings.Contains(err.Error(), "ไม่พบ adb") {
		t.Fatal(err)
	}
}
