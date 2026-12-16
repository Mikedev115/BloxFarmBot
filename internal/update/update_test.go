package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sumHex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func TestNewerComparesVersions(t *testing.T) {
	cases := []struct {
		cur, latest string
		want        bool
	}{
		{"2.2.0", "2.2.0", false}, {"2.2.0", "v2.2.0", false}, {"2.2.0", "2.2.1", true},
		{"2.2.0", "v2.3.0", true}, {"2.9.9", "2.10.0", true}, {"2.2.0", "2.1.9", false},
		{"2.2.0", "2.2.0-beta", false}, {"2.0", "2.0.0", false}, {"1.0", "v2.2.1", true},
	}
	for _, c := range cases {
		got, err := Newer(c.cur, c.latest)
		if err != nil || got != c.want {
			t.Errorf("Newer(%q,%q) = %v,%v want %v", c.cur, c.latest, got, err, c.want)
		}
	}
	for _, bad := range [][2]string{{"2.2.0", "nope"}, {"x", "2.0.0"}, {"2.2", "2.2.0.1"}, {"2.2.0", ""}} {
		if _, err := Newer(bad[0], bad[1]); err == nil {
			t.Errorf("Newer(%q,%q): expected an error", bad[0], bad[1])
		}
	}
}

func TestParseChecksum(t *testing.T) {
	h := strings.Repeat("ab", 32)
	if got, err := parseChecksum([]byte(h + "  BloxFarmBot.exe\n")); err != nil || got != h {
		t.Fatalf("parseChecksum = %q, %v", got, err)
	}
	for _, bad := range []string{"", "zz", strings.Repeat("a", 63), strings.Repeat("g", 64)} {
		if _, err := parseChecksum([]byte(bad)); err == nil {
			t.Errorf("parseChecksum(%q): expected an error", bad)
		}
	}
}

func releaseServer(t *testing.T, tag string, exe []byte, sum string) *httptest.Server {
	t.Helper()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/" + Repo + "/releases/latest":
			if r.Header.Get("User-Agent") != "BloxFarmBot" {
				t.Errorf("missing User-Agent on the API request: %q", r.Header.Get("User-Agent"))
			}
			rel := release{TagName: tag, Body: "notes here", Assets: []asset{
				{Name: AssetName, Size: int64(len(exe)), BrowserDownloadURL: srv.URL + "/dl/exe"},
			}}
			if sum != "" {
				rel.Assets = append(rel.Assets, asset{Name: ChecksumAsset, Size: int64(len(sum)), BrowserDownloadURL: srv.URL + "/dl/sum"})
			}
			_ = json.NewEncoder(w).Encode(rel)
		case "/dl/exe":
			_, _ = w.Write(exe)
		case "/dl/sum":
			_, _ = w.Write([]byte(sum))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestCheckAndPrepareDownloadVerify(t *testing.T) {
	exe := append([]byte("MZ"), []byte("fake-update-binary")...)
	sum := sumHex(exe) + "  BloxFarmBot.exe\n"
	srv := releaseServer(t, "v2.3.0", exe, sum)
	c := Client{BaseURL: srv.URL, HTTP: srv.Client()}

	res := c.Check(context.Background(), "2.2.0")
	if res.Error != "" || !res.Available || res.Latest != "2.3.0" || res.Current != "2.2.0" || res.Size != int64(len(exe)) || res.Notes != "notes here" {
		t.Fatalf("Check = %+v", res)
	}
	if up := c.Check(context.Background(), "2.3.0"); up.Available || up.Error != "" || up.Latest != "2.3.0" {
		t.Fatalf("up-to-date Check = %+v", up)
	}

	dir := t.TempDir()
	dl, err := c.Prepare(context.Background(), "2.2.0", dir)
	if err != nil {
		t.Fatal(err)
	}
	if dl.Version != "2.3.0" || filepath.Base(dl.Path) != "BloxFarmBot-2.3.0.exe" {
		t.Fatalf("Prepare = %+v", dl)
	}
	got, err := os.ReadFile(dl.Path)
	if err != nil || string(got) != string(exe) {
		t.Fatalf("downloaded file mismatch: %v (len %d)", err, len(got))
	}
	if _, err := os.Stat(dl.Path + ".part"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf(".part file left behind: %v", err)
	}
	if _, err := c.Prepare(context.Background(), "2.3.0", dir); !errors.Is(err, ErrUpToDate) {
		t.Fatalf("up-to-date Prepare error = %v, want ErrUpToDate", err)
	}
}

func TestCheckReportsMissingAssetsAndHttpErrors(t *testing.T) {
	srv := releaseServer(t, "v2.3.0", []byte("MZxx"), "")
	c := Client{BaseURL: srv.URL, HTTP: srv.Client()}
	res := c.Check(context.Background(), "2.2.0")
	if res.Available || !strings.Contains(res.Error, "sha256") {
		t.Fatalf("missing checksum asset: %+v", res)
	}

	notFound := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) }))
	defer notFound.Close()
	nc := Client{BaseURL: notFound.URL, HTTP: notFound.Client()}
	res = nc.Check(context.Background(), "2.2.0")
	if res.Available || !strings.Contains(res.Error, "Release") {
		t.Fatalf("404 check: %+v", res)
	}
}

func TestPrepareRejectsBadChecksumAndNonExe(t *testing.T) {
	exe := append([]byte("MZ"), []byte("payload")...)
	badSum := strings.Repeat("0", 64) + "  BloxFarmBot.exe\n"
	srv := releaseServer(t, "v2.3.0", exe, badSum)
	dir := t.TempDir()
	c := Client{BaseURL: srv.URL, HTTP: srv.Client()}
	if _, err := c.Prepare(context.Background(), "2.2.0", dir); err == nil || !strings.Contains(err.Error(), "sha256") {
		t.Fatalf("bad checksum error = %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("files left behind after a bad checksum: %v", entries)
	}

	notPE := []byte("not-a-windows-exe")
	srv2 := releaseServer(t, "v2.3.0", notPE, sumHex(notPE)+"  BloxFarmBot.exe\n")
	c2 := Client{BaseURL: srv2.URL, HTTP: srv2.Client()}
	if _, err := c2.Prepare(context.Background(), "2.2.0", t.TempDir()); err == nil || !strings.Contains(err.Error(), "Windows") {
		t.Fatalf("non-exe error = %v", err)
	}
}

func TestApplySwapsExecutableAndStartsIt(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "BloxFarmBot.exe")
	newExe := filepath.Join(dir, "BloxFarmBot-2.3.0.exe")
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newExe, []byte("new"), 0o755); err != nil {
		t.Fatal(err)
	}
	waited := false
	var started string
	err := Apply(exe, newExe, func() { waited = true }, func(p string) error { started = p; return nil })
	if err != nil {
		t.Fatal(err)
	}
	if !waited || started != exe {
		t.Fatalf("waited=%v started=%q", waited, started)
	}
	if got, _ := os.ReadFile(exe); string(got) != "new" {
		t.Fatalf("exe = %q, want new", got)
	}
	if got, _ := os.ReadFile(exe + ".old"); string(got) != "old" {
		t.Fatalf("old backup = %q, want old", got)
	}
	if _, err := os.Stat(newExe); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("downloaded file should have moved into place: %v", err)
	}
}

func TestApplyRollsBackWhenTheDownloadIsGone(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "BloxFarmBot.exe")
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	var started string
	err := Apply(exe, filepath.Join(dir, "missing.exe"), nil, func(p string) error { started = p; return nil })
	if err == nil || !strings.Contains(err.Error(), "วางไฟล์ใหม่ไม่ได้") {
		t.Fatalf("err = %v", err)
	}
	if got, _ := os.ReadFile(exe); string(got) != "old" {
		t.Fatalf("exe must be restored, got %q", got)
	}
	if started != "" {
		t.Fatalf("must not start anything when the swap failed, started %q", started)
	}
}

func TestApplyRollsBackWhenRestartFails(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "BloxFarmBot.exe")
	newExe := filepath.Join(dir, "new.exe")
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newExe, []byte("new"), 0o755); err != nil {
		t.Fatal(err)
	}
	calls := 0
	err := Apply(exe, newExe, nil, func(p string) error { calls++; return errors.New("no start") })
	if err == nil || !strings.Contains(err.Error(), "เปิดโปรแกรมใหม่ไม่ได้") {
		t.Fatalf("err = %v", err)
	}
	if got, _ := os.ReadFile(exe); string(got) != "old" {
		t.Fatalf("exe must be rolled back, got %q", got)
	}
	if calls != 2 {
		t.Fatalf("start calls = %d, want 2 (new then rollback)", calls)
	}
}

func TestCleanOldRemovesLeftoverBackup(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "BloxFarmBot.exe")
	if err := os.WriteFile(exe, []byte("new"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe+".old", []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	CleanOld(exe)
	if _, err := os.Stat(exe + ".old"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("backup still there: %v", err)
	}
	CleanOld("") // must not panic
}
