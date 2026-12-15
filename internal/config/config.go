// Package config loads and saves settings: %APPDATA%\BloxFarmBot\settings.json, written atomically with one .bak.
package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"bloxfarmbot/internal/model"
)

func Dir() string {
	base := os.Getenv("APPDATA")
	if base == "" {
		base, _ = os.UserHomeDir()
	}
	return filepath.Join(base, "BloxFarmBot")
}

func Path() string { return filepath.Join(Dir(), "settings.json") }

func read(path string) (model.Settings, error) {
	var s model.Settings
	b, err := os.ReadFile(path)
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal(b, &s)
}

// Load returns the settings plus notes (Thai) about anything that went wrong. It never fails:
// a corrupt file falls back to the .bak, then to defaults.
func Load(path string) (model.Settings, []string) {
	if path == "" {
		path = Path()
	}
	_, e1 := os.Stat(path)
	_, e2 := os.Stat(path + ".bak")
	if errors.Is(e1, os.ErrNotExist) && errors.Is(e2, os.ErrNotExist) {
		return model.DefaultSettings(), nil
	}
	if s, err := read(path); err == nil {
		return s, nil
	}
	if s, err := read(path + ".bak"); err == nil {
		return s, []string{"ไฟล์ตั้งค่าเสีย — ใช้ไฟล์สำรอง (.bak)"}
	}
	return model.DefaultSettings(), []string{"ไฟล์ตั้งค่าเสียและไม่มีไฟล์สำรอง — ใช้ค่าเริ่มต้น"}
}

// Save writes atomically (temp file + rename) and keeps the previous good file as .bak.
func Save(s model.Settings, path string) error {
	if path == "" {
		path = Path()
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	if _, err := read(path); err == nil { // never overwrite a good .bak with a corrupt file
		if old, rerr := os.ReadFile(path); rerr == nil {
			_ = os.WriteFile(path+".bak", old, 0o644)
		}
	}
	return os.Rename(tmp, path)
}
