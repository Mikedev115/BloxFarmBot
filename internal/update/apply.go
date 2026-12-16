package update

import (
	"errors"
	"fmt"
	"io"
	"os"
	"time"
)

// Apply replaces exePath with newExe once wait() has returned (the old app has exited), then starts the new
// executable through start. On any failure the previous executable is put back in place. It is the body of the
// --apply-update helper; wait and start are injected so the swap logic can be tested without real processes.
func Apply(exePath, newExe string, wait func(), start func(string) error) error {
	if wait != nil {
		wait()
	}
	old := exePath + ".old"
	_ = os.Remove(old)
	if err := os.Rename(exePath, old); err != nil {
		return fmt.Errorf("เปลี่ยนชื่อไฟล์เดิมไม่ได้: %w", err)
	}
	if err := moveFile(newExe, exePath); err != nil {
		_ = os.Rename(old, exePath)
		return fmt.Errorf("วางไฟล์ใหม่ไม่ได้: %w", err)
	}
	if start != nil {
		if err := start(exePath); err != nil {
			_ = os.Remove(exePath)
			if rerr := os.Rename(old, exePath); rerr == nil {
				_ = start(exePath) // put the working build back in front of the user
			}
			return fmt.Errorf("เปิดโปรแกรมใหม่ไม่ได้: %w", err)
		}
	}
	return nil
}

// moveFile renames src onto dst, falling back to copy+remove when they are on different volumes (the download lives
// under %APPDATA%, the exe may live on D:).
func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(dst)
		return err
	}
	in.Close()
	return os.Remove(src)
}

// CleanOld removes the previous executable left behind by Apply once the helper process that ran from it has gone.
// It is safe to call at every start; the retry loop covers the few milliseconds the helper still needs to exit.
func CleanOld(exePath string) {
	if exePath == "" {
		return
	}
	old := exePath + ".old"
	remove := func() bool {
		if os.Remove(old) == nil {
			return true
		}
		_, err := os.Stat(old)
		return errors.Is(err, os.ErrNotExist)
	}
	if remove() {
		return
	}
	go func() {
		for i := 0; i < 25; i++ {
			time.Sleep(200 * time.Millisecond)
			if remove() {
				return
			}
		}
	}()
}
