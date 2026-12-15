package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"bloxfarmbot/internal/engine"
	"bloxfarmbot/internal/model"
	"bloxfarmbot/internal/winapi"
)

// The preview is a live MJPEG stream of the target window, served on a random localhost port and shown by a plain
// <img>: the browser decodes it natively, so the page spends no JavaScript on it. (Wails' own asset server buffers a
// whole response, so it cannot stream; a tiny dedicated server can.)
//
// Cost control — this app is meant to idle at ~0% CPU:
//   - frames are only produced while an <img> is connected (the page disconnects when the tab is left / hidden),
//   - at most 5 frames/s, and a frame identical to the previous one is not re-encoded or re-sent,
//   - the window is captured with PrintWindow into reused bitmaps, so it also works while another program covers it.
//
// The URL carries a random token: any other local program or web page that guesses the port still gets a 404.
const (
	streamFPS      = 5
	streamMaxWidth = 1280
	jpegQuality    = 68
)

type streamer struct {
	app    *App
	token  string
	port   int
	srv    *http.Server
	mu     sync.Mutex
	cancel context.CancelFunc // the one active stream; a newer request replaces it
}

func (a *App) startStream() {
	var b [12]byte
	_, _ = rand.Read(b[:])
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		a.log("เปิดสตรีมภาพไม่ได้: " + err.Error())
		return
	}
	st := &streamer{app: a, token: hex.EncodeToString(b[:]), port: ln.Addr().(*net.TCPAddr).Port}
	mux := http.NewServeMux()
	mux.HandleFunc("/s/", st.handle)
	st.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	a.stream = st
	if os.Getenv("BFB_DEBUG_STREAM") != "" { // developer aid: write a ready-to-open URL (with its token) to the log
		a.log("DEBUG stream: " + st.url("job1", 960))
	}
	go func() { _ = st.srv.Serve(ln) }()
}

func (s *streamer) close() {
	s.mu.Lock()
	if s.cancel != nil {
		s.cancel()
	}
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = s.srv.Shutdown(ctx)
}

func (s *streamer) url(jobID string, width int) string {
	return fmt.Sprintf("http://127.0.0.1:%d/s/%s/%s?w=%d", s.port, s.token, jobID, width)
}

// target says what to capture for a job right now.
type streamTarget struct {
	hwnd   uintptr // window capture when != 0
	screen winapi.Rect
	isScr  bool
	client winapi.Rect
	title  string
	err    string
	color  string // the job's colour (bot cursor)
	adb    string // Android device serial: the picture comes from adb screencap
}

// previewTarget resolves the job's window (or monitor for an unguarded job). Cheap enough for ~1 Hz.
func (a *App) previewTarget(jobID string) streamTarget {
	a.mu.Lock()
	var job *model.Job
	for i := range a.settings.Jobs {
		if a.settings.Jobs[i].ID == jobID {
			j := a.settings.Jobs[i]
			job = &j
		}
	}
	a.mu.Unlock()
	if job == nil {
		return streamTarget{err: "ไม่พบงานนี้"}
	}
	t := a.previewTargetFor(job)
	t.color = job.Color
	return t
}

func (a *App) previewTargetFor(job *model.Job) streamTarget {
	jobID := job.ID
	if job.UsesADB() {
		w, h, err := a.adbClient().Size(job.Target.ADB)
		if err != nil {
			return streamTarget{err: "อุปกรณ์ Android ไม่พร้อม — " + err.Error(), title: "Android " + job.Target.ADB}
		}
		return streamTarget{adb: job.Target.ADB, client: winapi.Rect{R: w, B: h}, title: "Android " + job.Target.ADB}
	}
	mons := winapi.Monitors()
	if job.Unguarded {
		if len(mons) == 0 {
			return streamTarget{err: "ไม่พบจอ"}
		}
		idx := 0
		if job.Target.Monitor != nil && *job.Target.Monitor < len(mons) {
			idx = *job.Target.Monitor
		}
		return streamTarget{isScr: true, screen: mons[idx].Rect, client: mons[idx].Rect, title: fmt.Sprintf("จอ %d", idx+1)}
	}
	if job.Target.Empty() {
		return streamTarget{err: "ยังไม่ได้เลือกโปรแกรมเป้าหมาย"}
	}
	// prefer the window the running scheduler already resolved (same HWND the clicks go to)
	var hwnd uintptr
	var title string
	for _, st := range a.sched.Snapshot() {
		if st.ID == jobID && st.HWND != 0 && winapi.IsWindow(st.HWND) {
			hwnd, title = st.HWND, st.Window
		}
	}
	if hwnd == 0 {
		w, ok := engine.PickWindow(winapi.Windows(), mons, job.Target, winapi.OwnPID(), nil, winapi.ForegroundHWND(), 0)
		if !ok {
			return streamTarget{err: "ไม่พบหน้าต่างเป้าหมาย — เปิดโปรแกรมนี้ก่อน"}
		}
		hwnd, title = w.HWND, w.Title
	}
	cr, ok := winapi.ClientRect(hwnd)
	if !ok || cr.W() <= 0 || cr.H() <= 0 {
		return streamTarget{err: "หน้าต่างถูกย่อไว้ — เปิดขึ้นมาก่อน", title: title}
	}
	return streamTarget{hwnd: hwnd, client: cr, title: title}
}

func (s *streamer) handle(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/s/"), "/")
	if len(parts) != 2 || parts[0] != s.token {
		http.NotFound(w, r)
		return
	}
	jobID := parts[1]
	width, _ := strconv.Atoi(r.URL.Query().Get("w"))
	width = min(max(width, 320), streamMaxWidth)

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	s.mu.Lock()
	if s.cancel != nil {
		s.cancel() // one viewer at a time: drop the stale connection
	}
	s.cancel = cancel
	s.mu.Unlock()

	fl, _ := w.(http.Flusher)
	w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary=frame")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Connection", "close")

	var capt winapi.WindowCapturer
	defer capt.Close()
	var prev *image.RGBA
	var buf bytes.Buffer
	var tgt streamTarget
	var tgtAt time.Time
	var scratch *image.RGBA
	var lastCur [2]int
	var lastHave bool
	period := time.Second / streamFPS
	if tgt.adb != "" {
		period = 500 * time.Millisecond // adb screencap is slow: ~2 frames/s
	}

	for ctx.Err() == nil {
		began := time.Now()
		if tgt.hwnd == 0 && !tgt.isScr || time.Since(tgtAt) > 1500*time.Millisecond || (tgt.hwnd != 0 && !winapi.IsWindow(tgt.hwnd)) {
			tgt, tgtAt = s.app.previewTarget(jobID), time.Now()
		}
		var img *image.RGBA
		same := false
		var err error
		switch {
		case tgt.err != "":
			time.Sleep(500 * time.Millisecond)
			continue
		case tgt.adb != "":
			var raw []byte
			if raw, err = s.app.adbClient().Screencap(tgt.adb); err == nil {
				img, err = decodeScaled(raw, width)
			}
		case tgt.isScr:
			var pic *image.RGBA
			pic, err = winapi.CaptureRect(tgt.screen, width, max(1, width*tgt.screen.H()/tgt.screen.W()))
			img = pic
		default:
			img, _, _, same, err = capt.Grab(tgt.hwnd, width, prev)
		}
		if err != nil {
			tgtAt = time.Time{} // re-resolve next round (window closed / minimised)
			time.Sleep(400 * time.Millisecond)
			continue
		}
		cur, haveCur := s.app.botCursor(jobID)
		curChanged := haveCur != lastHave || cur != lastCur
		if !same || curChanged {
			out := img
			if haveCur && (tgt.hwnd != 0 || tgt.adb != "") && tgt.client.W() > 0 {
				// the bot's own cursor, drawn on a copy so `prev` stays the clean capture used for change detection
				px := (cur[0] - tgt.client.L) * img.Rect.Dx() / tgt.client.W()
				py := (cur[1] - tgt.client.T) * img.Rect.Dy() / tgt.client.H()
				if px >= -4 && py >= -4 && px < img.Rect.Dx() && py < img.Rect.Dy() {
					if scratch == nil || scratch.Rect != img.Rect {
						scratch = image.NewRGBA(img.Rect)
					}
					copy(scratch.Pix, img.Pix)
					drawBotCursor(scratch, px, py, tgt.color)
					out = scratch
				}
			}
			lastCur, lastHave = cur, haveCur
			buf.Reset()
			if jpeg.Encode(&buf, out, &jpeg.Options{Quality: jpegQuality}) != nil {
				return
			}
			prev = img
			if _, err := fmt.Fprintf(w, "--frame\r\nContent-Type: image/jpeg\r\nContent-Length: %d\r\n\r\n", buf.Len()); err != nil {
				return
			}
			if _, err := w.Write(buf.Bytes()); err != nil {
				return
			}
			if _, err := w.Write([]byte("\r\n")); err != nil {
				return
			}
			if fl != nil {
				fl.Flush()
			}
		}
		if rest := period - time.Since(began); rest > 0 {
			select {
			case <-ctx.Done():
			case <-time.After(rest):
			}
		}
	}
}

// drawBotCursor paints the bot's arrow (tip at x,y) in the job's colour with a dark outline.
var botArrow = [][2]float64{{0, 0}, {0, 22}, {5, 17}, {9, 26}, {13, 24}, {9, 16}, {16, 16}}

func drawBotCursor(img *image.RGBA, x, y int, hex string) {
	r, g, b := uint8(0x8F), uint8(0xB8), uint8(0xAE)
	if len(hex) == 7 && hex[0] == '#' {
		if v, err := strconv.ParseUint(hex[1:], 16, 32); err == nil {
			r, g, b = uint8(v>>16), uint8(v>>8), uint8(v)
		}
	}
	inside := func(pts [][2]float64, px, py float64) bool { // even-odd
		in := false
		for i, j := 0, len(pts)-1; i < len(pts); j, i = i, i+1 {
			if (pts[i][1] > py) != (pts[j][1] > py) && px < (pts[j][0]-pts[i][0])*(py-pts[i][1])/(pts[j][1]-pts[i][1])+pts[i][0] {
				in = !in
			}
		}
		return in
	}
	inner := make([][2]float64, len(botArrow))
	for i, p := range botArrow {
		inner[i] = [2]float64{5.5 + (p[0]-5.5)*0.66, 14 + (p[1]-14)*0.66 + 1.5}
	}
	for dy := 0; dy < 28; dy++ {
		for dx := 0; dx < 18; dx++ {
			px, py := x+dx, y+dy
			if !(image.Point{X: px, Y: py}).In(img.Rect) {
				continue
			}
			fx, fy := float64(dx)+0.5, float64(dy)+0.5
			if !inside(botArrow, fx, fy) {
				continue
			}
			i := img.PixOffset(px, py)
			if inside(inner, fx, fy) {
				img.Pix[i], img.Pix[i+1], img.Pix[i+2] = r, g, b
			} else {
				img.Pix[i], img.Pix[i+1], img.Pix[i+2] = 0x0f, 0x1a, 0x22
			}
		}
	}
}

// decodeScaled decodes a PNG screenshot and scales it (nearest neighbour) to the given width.
func decodeScaled(raw []byte, width int) (*image.RGBA, error) {
	src, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	b := src.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return nil, fmt.Errorf("screencap: empty picture")
	}
	dw := min(width, b.Dx())
	dh := max(1, dw*b.Dy()/b.Dx())
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < dh; y++ {
		sy := b.Min.Y + y*b.Dy()/dh
		for x := 0; x < dw; x++ {
			sx := b.Min.X + x*b.Dx()/dw
			r, g, bl, _ := src.At(sx, sy).RGBA()
			i := dst.PixOffset(x, y)
			dst.Pix[i], dst.Pix[i+1], dst.Pix[i+2], dst.Pix[i+3] = uint8(r>>8), uint8(g>>8), uint8(bl>>8), 255
		}
	}
	return dst, nil
}
