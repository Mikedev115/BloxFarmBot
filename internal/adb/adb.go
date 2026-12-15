// Package adb drives an Android emulator (BlueStacks, LDPlayer, MuMu, ...) through the Android Debug Bridge.
//
// This is the bot's only way to act with its OWN pointer: the touches are injected inside the emulator, so the user's
// mouse, keyboard focus and windows are never involved — the emulator window may be covered or minimised.
package adb

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const createNoWindow = 0x08000000

// Client runs adb.exe. Path "" = look for it (PATH, then the usual emulator / platform-tools folders).
type Client struct{ Path string }

type Device struct {
	Serial string `json:"serial"`
	State  string `json:"state"` // device | offline | unauthorized
	Model  string `json:"model"`
}

// candidates are where emulators and the Android SDK keep adb.exe.
func candidates() []string {
	pf, pf86, local := os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("LOCALAPPDATA")
	var out []string
	for _, root := range []string{pf, pf86, `C:\`, `D:\`} {
		if root == "" {
			continue
		}
		out = append(out,
			filepath.Join(root, "BlueStacks_nxt", "HD-Adb.exe"),
			filepath.Join(root, "BlueStacks", "HD-Adb.exe"),
			filepath.Join(root, "LDPlayer", "LDPlayer9", "adb.exe"),
			filepath.Join(root, "LDPlayer9", "adb.exe"),
			filepath.Join(root, "LDPlayer", "adb.exe"),
			filepath.Join(root, "Netease", "MuMuPlayer-12.0", "shell", "adb.exe"),
			filepath.Join(root, "Microvirt", "MEmu", "adb.exe"),
			filepath.Join(root, "Nox", "bin", "adb.exe"),
			filepath.Join(root, "platform-tools", "adb.exe"),
		)
	}
	if local != "" {
		out = append(out, filepath.Join(local, "Android", "Sdk", "platform-tools", "adb.exe"))
	}
	return out
}

// Find returns the adb executable to use.
func (c Client) Find() (string, error) {
	if c.Path != "" {
		if _, err := os.Stat(c.Path); err != nil {
			return "", fmt.Errorf("ไม่พบ adb ที่ %s", c.Path)
		}
		return c.Path, nil
	}
	if p, err := exec.LookPath("adb"); err == nil {
		return p, nil
	}
	for _, p := range candidates() {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", errors.New("ไม่พบ adb — ติดตั้งโปรแกรมจำลอง Android (BlueStacks / LDPlayer / MuMu) แล้วเปิด “ADB debugging” หรือใส่ path ของ adb.exe ในตั้งค่า")
}

func (c Client) run(timeout time.Duration, args ...string) ([]byte, error) {
	path, err := c.Find()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return out.Bytes(), errors.New("adb: " + msg)
	}
	return out.Bytes(), nil
}

var devLine = regexp.MustCompile(`^(\S+)\s+(device|offline|unauthorized|bootloader|recovery)\b(.*)$`)
var modelRe = regexp.MustCompile(`model:(\S+)`)

// Devices lists the connected devices / emulators.
func (c Client) Devices() ([]Device, error) {
	out, err := c.run(8*time.Second, "devices", "-l")
	if err != nil {
		return nil, err
	}
	var list []Device
	for _, ln := range strings.Split(strings.ReplaceAll(string(out), "\r", ""), "\n") {
		if m := devLine.FindStringSubmatch(strings.TrimSpace(ln)); m != nil {
			d := Device{Serial: m[1], State: m[2]}
			if mm := modelRe.FindStringSubmatch(m[3]); mm != nil {
				d.Model = mm[1]
			}
			list = append(list, d)
		}
	}
	return list, nil
}

// Connect attaches a network emulator (e.g. BlueStacks at 127.0.0.1:5555).
func (c Client) Connect(addr string) error {
	_, err := c.run(8*time.Second, "connect", addr)
	return err
}

var sizeRe = regexp.MustCompile(`(\d+)x(\d+)`)

// Size is the device screen size in pixels (the "Override size" when one is set).
func (c Client) Size(serial string) (int, int, error) {
	out, err := c.run(6*time.Second, "-s", serial, "shell", "wm", "size")
	if err != nil {
		return 0, 0, err
	}
	text := string(out)
	if i := strings.LastIndex(text, "Override size:"); i >= 0 {
		text = text[i:]
	}
	m := sizeRe.FindStringSubmatch(text)
	if m == nil {
		return 0, 0, fmt.Errorf("adb: ขนาดหน้าจอไม่ทราบ (%q)", strings.TrimSpace(string(out)))
	}
	w, _ := strconv.Atoi(m[1])
	h, _ := strconv.Atoi(m[2])
	return w, h, nil
}

func (c Client) Tap(serial string, x, y int) error {
	_, err := c.run(6*time.Second, "-s", serial, "shell", "input", "tap", strconv.Itoa(x), strconv.Itoa(y))
	return err
}

func (c Client) Swipe(serial string, x1, y1, x2, y2, ms int) error {
	_, err := c.run(time.Duration(ms)*time.Millisecond+6*time.Second, "-s", serial, "shell", "input", "swipe",
		strconv.Itoa(x1), strconv.Itoa(y1), strconv.Itoa(x2), strconv.Itoa(y2), strconv.Itoa(ms))
	return err
}

func (c Client) Key(serial string, keycode int) error {
	_, err := c.run(6*time.Second, "-s", serial, "shell", "input", "keyevent", strconv.Itoa(keycode))
	return err
}

// Screencap returns the screen as PNG bytes.
func (c Client) Screencap(serial string) ([]byte, error) {
	return c.run(10*time.Second, "-s", serial, "exec-out", "screencap", "-p")
}
