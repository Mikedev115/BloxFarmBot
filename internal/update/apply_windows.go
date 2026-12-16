package update

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const createNoWindow = 0x08000000

// LaunchHelper starts a detached copy of the running app with --apply-update so it can take over after this
// process has quit. newExe is the verified download; pid is this process.
func LaunchHelper(exePath, newExe string, pid int) error {
	cmd := exec.Command(exePath, "--apply-update", newExe, fmt.Sprintf("%d", pid))
	cmd.Dir = filepath.Dir(exePath)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = cmd.Process.Release()
	return nil
}

// RunHelper is the --apply-update entry point: wait for the old app to exit, swap the executable for the verified
// download and start it again. There is no window here, so a failure is logged and shown in a native message box
// (and the old build is started back up if it is still on disk).
func RunHelper(newExe string, pid int) {
	exe, err := os.Executable()
	var applyErr error
	if err != nil {
		applyErr = fmt.Errorf("หา path ของตัวเองไม่พบ: %w", err)
	} else {
		applyErr = Apply(exe, newExe, func() { waitExit(pid) }, startDetached)
	}
	if applyErr == nil {
		return
	}
	if exe != "" {
		if _, statErr := os.Stat(exe); statErr == nil {
			_ = startDetached(exe) // never leave the user without the old working build
		}
	}
	writeHelperError(applyErr)
	messageBox("อัปเดต BloxFarmBot ไม่สำเร็จ: " + applyErr.Error() + "\n\nลองกด “ตรวจหาอัปเดต” ในหน้าตั้งค่าอีกครั้ง")
}

func startDetached(path string) error {
	cmd := exec.Command(path)
	cmd.Dir = filepath.Dir(path)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = cmd.Process.Release()
	return nil
}

// waitExit blocks until process pid has exited (or 30 s pass, so a stuck old app cannot hang the helper forever).
func waitExit(pid int) {
	if pid <= 0 {
		return
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return // already gone
	}
	defer windows.CloseHandle(h)
	_, _ = windows.WaitForSingleObject(h, 30000)
}

func writeHelperError(err error) {
	base := os.Getenv("APPDATA")
	if base == "" {
		base, _ = os.UserConfigDir()
	}
	if base == "" {
		return
	}
	dir := filepath.Join(base, "BloxFarmBot", "logs")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "update-error.txt"), []byte(err.Error()+"\n"), 0o644)
}

var pMessageBoxW = windows.NewLazySystemDLL("user32.dll").NewProc("MessageBoxW")

func messageBox(text string) {
	title, _ := windows.UTF16PtrFromString("BloxFarmBot — อัปเดต")
	msg, err := windows.UTF16PtrFromString(text)
	if err != nil {
		return
	}
	pMessageBoxW.Call(0, uintptr(unsafe.Pointer(msg)), uintptr(unsafe.Pointer(title)), 0x10) // MB_ICONERROR
}
