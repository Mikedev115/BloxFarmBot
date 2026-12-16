// Package update checks the public GitHub Releases of BloxFarmBot for a newer build, downloads and verifies it,
// and swaps the running executable for the new one through a detached helper process (started with --apply-update).
package update

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	Repo          = "Mikedev115/BloxFarmBot"
	AssetName     = "BloxFarmBot.exe"
	ChecksumAsset = "BloxFarmBot.exe.sha256"
	APIBase       = "https://api.github.com"
	maxDownload   = 200 << 20 // refuse anything larger than this (the app is ~14 MB)
)

// ErrUpToDate is returned by Prepare when the latest release is not newer than the running version.
var ErrUpToDate = errors.New("เป็นเวอร์ชันล่าสุดแล้ว")

// Result is what the UI shows after checking for an update.
type Result struct {
	Current   string `json:"current"`
	Latest    string `json:"latest"`
	Available bool   `json:"available"`
	Notes     string `json:"notes"`
	Size      int64  `json:"size"`
	Error     string `json:"error"`
}

// Download is a verified update executable waiting in Dir().
type Download struct {
	Version string
	Path    string
}

// Dir is where downloaded updates wait for the helper: <config dir>/update (e.g. %APPDATA%\BloxFarmBot\update).
func Dir(configDir string) string { return filepath.Join(configDir, "update") }

type asset struct {
	Name               string `json:"name"`
	Size               int64  `json:"size"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

type release struct {
	TagName string  `json:"tag_name"`
	Body    string  `json:"body"`
	Assets  []asset `json:"assets"`
}

type releaseInfo struct {
	version, notes, assetURL, checksumURL string
	size                                  int64
}

// Client is the GitHub Releases client. The zero value uses the real repo/API; tests set BaseURL and HTTP.
type Client struct {
	BaseURL string       // default https://api.github.com
	HTTP    *http.Client // default http.DefaultClient (callers pass a context deadline)
}

func (c *Client) base() string {
	if c.BaseURL != "" {
		return strings.TrimRight(c.BaseURL, "/")
	}
	return APIBase
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}

func withTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if dl, ok := ctx.Deadline(); ok && time.Until(dl) < d {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, d)
}

func (c *Client) fetch(ctx context.Context) (releaseInfo, error) {
	url := c.base() + "/repos/" + Repo + "/releases/latest"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return releaseInfo{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "BloxFarmBot")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return releaseInfo{}, fmt.Errorf("ติดต่อ GitHub ไม่ได้: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		msg := strings.TrimSpace(string(snippet))
		if resp.StatusCode == http.StatusNotFound {
			msg = "ไม่พบ Release ล่าสุด — repo ต้องเป็น public และมี Release"
		} else if msg == "" {
			msg = resp.Status
		}
		return releaseInfo{}, fmt.Errorf("GitHub ตอบ %d: %s", resp.StatusCode, msg)
	}
	var rel release
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rel); err != nil {
		return releaseInfo{}, fmt.Errorf("อ่านคำตอบ GitHub ไม่ได้: %w", err)
	}
	ver, err := normalizeVersion(rel.TagName)
	if err != nil {
		return releaseInfo{}, err
	}
	info := releaseInfo{version: ver, notes: strings.TrimSpace(rel.Body)}
	for _, a := range rel.Assets {
		switch a.Name {
		case AssetName:
			info.assetURL, info.size = a.BrowserDownloadURL, a.Size
		case ChecksumAsset:
			info.checksumURL = a.BrowserDownloadURL
		}
	}
	if info.assetURL == "" || info.checksumURL == "" {
		return releaseInfo{}, fmt.Errorf("Release v%s ไม่มีไฟล์ %s กับ %s ครบ", ver, AssetName, ChecksumAsset)
	}
	return info, nil
}

// Check asks GitHub for the latest release and compares it with current. Never fails: problems come back in Error.
func (c *Client) Check(ctx context.Context, current string) Result {
	out := Result{Current: current}
	ctx, cancel := withTimeout(ctx, 20*time.Second)
	defer cancel()
	info, err := c.fetch(ctx)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	out.Latest, out.Notes, out.Size = info.version, info.notes, info.size
	newer, err := Newer(current, info.version)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	out.Available = newer
	return out
}

// Prepare checks for a newer release, downloads its exe and checksum file into dir, verifies size, sha256 and the
// PE header, and returns the verified file ready for the --apply-update helper. Nothing is overwritten on failure.
func (c *Client) Prepare(ctx context.Context, current, dir string) (Download, error) {
	ctx, cancel := withTimeout(ctx, 5*time.Minute)
	defer cancel()
	info, err := c.fetch(ctx)
	if err != nil {
		return Download{}, err
	}
	newer, err := Newer(current, info.version)
	if err != nil {
		return Download{}, err
	}
	if !newer {
		return Download{}, ErrUpToDate
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Download{}, errors.New("เตรียมโฟลเดอร์อัปเดตไม่ได้: " + err.Error())
	}
	final := filepath.Join(dir, "BloxFarmBot-"+info.version+".exe")
	part := final + ".part"
	_ = os.Remove(part)
	cleanup := func() { _ = os.Remove(part) }
	n, err := c.download(ctx, info.assetURL, part)
	if err != nil {
		cleanup()
		return Download{}, fmt.Errorf("ดาวน์โหลดไฟล์อัปเดตไม่ได้: %w", err)
	}
	if info.size > 0 && n != info.size {
		cleanup()
		return Download{}, fmt.Errorf("ไฟล์ที่ดาวน์โหลดขนาดไม่ตรง (ได้ %d จาก %d ไบต์)", n, info.size)
	}
	sum, err := c.checksum(ctx, info.checksumURL)
	if err != nil {
		cleanup()
		return Download{}, fmt.Errorf("ตรวจสอบไฟล์อัปเดตไม่ได้: %w", err)
	}
	got, err := fileSHA256(part)
	if err != nil {
		cleanup()
		return Download{}, errors.New("อ่านไฟล์อัปเดตไม่ได้: " + err.Error())
	}
	if subtle.ConstantTimeCompare([]byte(got), []byte(sum)) != 1 {
		cleanup()
		return Download{}, errors.New("sha256 ของไฟล์อัปเดตไม่ตรงกับที่ประกาศไว้ — ยกเลิกการอัปเดต")
	}
	if err := checkPE(part); err != nil {
		cleanup()
		return Download{}, err
	}
	_ = os.Remove(final)
	if err := os.Rename(part, final); err != nil {
		cleanup()
		return Download{}, errors.New("เก็บไฟล์อัปเดตไม่ได้: " + err.Error())
	}
	return Download{Version: info.version, Path: final}, nil
}

func (c *Client) download(ctx context.Context, url, dst string) (int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", "BloxFarmBot")
	req.Header.Set("Accept", "application/octet-stream")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("GitHub ตอบ %d", resp.StatusCode)
	}
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(f, io.LimitReader(resp.Body, maxDownload+1))
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return 0, err
	}
	if n > maxDownload {
		return 0, errors.New("ไฟล์อัปเดตใหญ่เกินกว่าที่รับได้")
	}
	return n, nil
}

func (c *Client) checksum(ctx context.Context, url string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "BloxFarmBot")
	req.Header.Set("Accept", "application/octet-stream")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GitHub ตอบ %d สำหรับไฟล์ sha256", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return "", err
	}
	return parseChecksum(b)
}

func parseChecksum(b []byte) (string, error) {
	fields := strings.Fields(string(b))
	if len(fields) == 0 {
		return "", errors.New("ไฟล์ sha256 ว่างเปล่า")
	}
	h := strings.ToLower(fields[0])
	if len(h) != 64 {
		return "", errors.New("ไฟล์ sha256 ไม่ถูกต้อง")
	}
	if _, err := hex.DecodeString(h); err != nil {
		return "", errors.New("ไฟล์ sha256 ไม่ถูกต้อง")
	}
	return h, nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func checkPE(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	var mz [2]byte
	if _, err := io.ReadFull(f, mz[:]); err != nil || mz[0] != 'M' || mz[1] != 'Z' {
		return errors.New("ไฟล์ที่ดาวน์โหลดไม่ใช่โปรแกรม Windows (.exe)")
	}
	return nil
}

func normalizeVersion(s string) (string, error) {
	v, err := parseVersion(s)
	if err != nil {
		return "", fmt.Errorf("เลขเวอร์ชันไม่ถูกต้อง (%q)", s)
	}
	return fmt.Sprintf("%d.%d.%d", v[0], v[1], v[2]), nil
}

func parseVersion(s string) ([3]int, error) {
	var v [3]int
	raw := strings.TrimSpace(s)
	raw = strings.TrimPrefix(strings.TrimPrefix(raw, "v"), "V")
	if i := strings.IndexAny(raw, "-+ "); i >= 0 {
		raw = raw[:i]
	}
	parts := strings.Split(raw, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return v, fmt.Errorf("bad version %q", s)
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return v, fmt.Errorf("bad version %q", s)
		}
		v[i] = n
	}
	return v, nil
}

// Newer reports whether latest is a newer release than current (dotted numeric versions, optional leading v).
func Newer(current, latest string) (bool, error) {
	a, err := parseVersion(current)
	if err != nil {
		return false, fmt.Errorf("เวอร์ชันปัจจุบันไม่ถูกต้อง: %w", err)
	}
	b, err := parseVersion(latest)
	if err != nil {
		return false, fmt.Errorf("เวอร์ชันจาก GitHub ไม่ถูกต้อง: %w", err)
	}
	for i := 0; i < 3; i++ {
		if b[i] != a[i] {
			return b[i] > a[i], nil
		}
	}
	return false, nil
}
