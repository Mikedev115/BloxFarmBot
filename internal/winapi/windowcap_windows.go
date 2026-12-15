package winapi

import (
	"errors"
	"image"
	"unsafe"
)

var pPrintWindow = user32.NewProc("PrintWindow")

const (
	pwClientOnly        = 0x1
	pwRenderFullContent = 0x2 // ask DWM for the composed window even if it is covered / on another desktop area
	// COLORONCOLOR (nearest) scales a 2560-wide window in <1 ms; HALFTONE looks a little smoother but costs ~10 ms
	// per frame (measured), which at 5 frames/s is the single biggest part of the stream's CPU.
	coloronColor = 3
)

// WindowCapturer grabs the client area of one window WITHOUT looking at the screen (PrintWindow through DWM), so the
// picture is correct even when another program covers the window. It keeps its bitmaps between frames — a live
// stream calls Grab several times a second and must not allocate.
type WindowCapturer struct {
	full, small       uintptr // memory DCs
	fullBmp, smallBmp uintptr
	oldFull, oldSmall uintptr
	fw, fh, sw, sh    int
	buf               []byte
}

func (c *WindowCapturer) Close() {
	c.free()
}

func (c *WindowCapturer) free() {
	if c.full != 0 {
		pSelectObject.Call(c.full, c.oldFull)
		pDeleteObject.Call(c.fullBmp)
		pDeleteDC.Call(c.full)
	}
	if c.small != 0 {
		pSelectObject.Call(c.small, c.oldSmall)
		pDeleteObject.Call(c.smallBmp)
		pDeleteDC.Call(c.small)
	}
	*c = WindowCapturer{}
}

func (c *WindowCapturer) ensure(fw, fh, sw, sh int) error {
	if c.full != 0 && c.fw == fw && c.fh == fh && c.sw == sw && c.sh == sh {
		return nil
	}
	c.free()
	screen, _, _ := pGetDC.Call(0)
	if screen == 0 {
		return errors.New("capture: GetDC failed")
	}
	defer pReleaseDC.Call(0, screen)
	c.full, _, _ = pCreateCompatibleDC.Call(screen)
	c.fullBmp, _, _ = pCreateCompatibleBmp.Call(screen, uintptr(fw), uintptr(fh))
	c.small, _, _ = pCreateCompatibleDC.Call(screen)
	c.smallBmp, _, _ = pCreateCompatibleBmp.Call(screen, uintptr(sw), uintptr(sh))
	if c.full == 0 || c.fullBmp == 0 || c.small == 0 || c.smallBmp == 0 {
		c.free()
		return errors.New("capture: out of GDI objects")
	}
	c.oldFull, _, _ = pSelectObject.Call(c.full, c.fullBmp)
	c.oldSmall, _, _ = pSelectObject.Call(c.small, c.smallBmp)
	pSetStretchBltMode.Call(c.small, coloronColor)
	c.fw, c.fh, c.sw, c.sh = fw, fh, sw, sh
	c.buf = make([]byte, sw*sh*4)
	return nil
}

// Grab draws hwnd's client area scaled to a width of dw pixels (height keeps the aspect ratio). It returns the
// pixels as RGBA, the client size, and whether the picture is identical to the previous call's.
func (c *WindowCapturer) Grab(hwnd uintptr, dw int, prev *image.RGBA) (img *image.RGBA, cw, ch int, same bool, err error) {
	var cr winRect
	if r, _, _ := pGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&cr))); r == 0 {
		return nil, 0, 0, false, errors.New("capture: window is gone")
	}
	cw, ch = int(cr.right), int(cr.bottom)
	if cw <= 0 || ch <= 0 {
		return nil, 0, 0, false, errors.New("capture: window has no area (minimized?)")
	}
	dw = min(max(dw, 160), cw)
	dh := max(1, dw*ch/cw)
	if err = c.ensure(cw, ch, dw, dh); err != nil {
		return nil, cw, ch, false, err
	}
	if r, _, _ := pPrintWindow.Call(hwnd, c.full, pwClientOnly|pwRenderFullContent); r == 0 {
		return nil, cw, ch, false, errors.New("capture: PrintWindow failed")
	}
	if r, _, _ := pStretchBlt.Call(c.small, 0, 0, uintptr(dw), uintptr(dh), c.full, 0, 0, uintptr(cw), uintptr(ch), srcCopy); r == 0 {
		return nil, cw, ch, false, errors.New("capture: StretchBlt failed")
	}
	bi := bitmapInfo{hdr: bitmapInfoHeader{size: uint32(unsafe.Sizeof(bitmapInfoHeader{})), width: int32(dw),
		height: -int32(dh), planes: 1, bits: 32}}
	if n, _, _ := pGetDIBits.Call(c.small, c.smallBmp, 0, uintptr(dh), uintptr(unsafe.Pointer(&c.buf[0])),
		uintptr(unsafe.Pointer(&bi)), 0); n == 0 {
		return nil, cw, ch, false, errors.New("capture: GetDIBits failed")
	}
	if prev != nil && prev.Rect.Dx() == dw && prev.Rect.Dy() == dh {
		same = true
		for i := 0; i < dw*dh; i++ { // BGRA vs RGBA: compare channel by channel, stop at the first difference
			p, b := prev.Pix[i*4:], c.buf[i*4:]
			if p[0] != b[2] || p[1] != b[1] || p[2] != b[0] {
				same = false
				break
			}
		}
		if same {
			return prev, cw, ch, true, nil
		}
	}
	if prev != nil && prev.Rect.Dx() == dw && prev.Rect.Dy() == dh {
		img = prev // reuse the backing array; the caller has finished with the previous frame
	} else {
		img = image.NewRGBA(image.Rect(0, 0, dw, dh))
	}
	for i := 0; i < dw*dh; i++ {
		img.Pix[i*4], img.Pix[i*4+1], img.Pix[i*4+2], img.Pix[i*4+3] = c.buf[i*4+2], c.buf[i*4+1], c.buf[i*4], 255
	}
	return img, cw, ch, false, nil
}
