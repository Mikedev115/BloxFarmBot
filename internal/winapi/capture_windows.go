package winapi

import (
	"errors"
	"image"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	gdi32                = windows.NewLazySystemDLL("gdi32.dll")
	pGetDC               = user32.NewProc("GetDC")
	pReleaseDC           = user32.NewProc("ReleaseDC")
	pCreateCompatibleDC  = gdi32.NewProc("CreateCompatibleDC")
	pCreateCompatibleBmp = gdi32.NewProc("CreateCompatibleBitmap")
	pSelectObject        = gdi32.NewProc("SelectObject")
	pDeleteObject        = gdi32.NewProc("DeleteObject")
	pDeleteDC            = gdi32.NewProc("DeleteDC")
	pSetStretchBltMode   = gdi32.NewProc("SetStretchBltMode")
	pStretchBlt          = gdi32.NewProc("StretchBlt")
	pGetDIBits           = gdi32.NewProc("GetDIBits")
)

const (
	srcCopy    = 0x00CC0020
	captureBlt = 0x40000000 // include layered (see-through) windows
	halftone   = 4
)

type bitmapInfoHeader struct {
	size          uint32
	width, height int32
	planes, bits  uint16
	compression   uint32
	sizeImage     uint32
	xPels, yPels  int32
	clrUsed       uint32
	clrImportant  uint32
}

type bitmapInfo struct {
	hdr    bitmapInfoHeader
	colors [3]uint32
}

// CaptureRect grabs a screen region (virtual-screen pixels) and scales it to w x h.
func CaptureRect(r Rect, w, h int) (*image.RGBA, error) {
	if r.W() <= 0 || r.H() <= 0 || w <= 0 || h <= 0 {
		return nil, errors.New("capture: empty rectangle")
	}
	hdc, _, _ := pGetDC.Call(0)
	if hdc == 0 {
		return nil, errors.New("capture: GetDC failed")
	}
	defer pReleaseDC.Call(0, hdc)
	mem, _, _ := pCreateCompatibleDC.Call(hdc)
	if mem == 0 {
		return nil, errors.New("capture: CreateCompatibleDC failed")
	}
	defer pDeleteDC.Call(mem)
	bmp, _, _ := pCreateCompatibleBmp.Call(hdc, uintptr(w), uintptr(h))
	if bmp == 0 {
		return nil, errors.New("capture: CreateCompatibleBitmap failed")
	}
	defer pDeleteObject.Call(bmp)
	old, _, _ := pSelectObject.Call(mem, bmp)
	defer pSelectObject.Call(mem, old)

	pSetStretchBltMode.Call(mem, halftone)
	ok, _, _ := pStretchBlt.Call(mem, 0, 0, uintptr(w), uintptr(h), hdc,
		uintptr(int32(r.L)), uintptr(int32(r.T)), uintptr(r.W()), uintptr(r.H()), srcCopy|captureBlt)
	if ok == 0 {
		return nil, errors.New("capture: StretchBlt failed")
	}

	bi := bitmapInfo{hdr: bitmapInfoHeader{size: uint32(unsafe.Sizeof(bitmapInfoHeader{})), width: int32(w),
		height: -int32(h), planes: 1, bits: 32}} // negative height = top-down rows
	buf := make([]byte, w*h*4)
	if n, _, _ := pGetDIBits.Call(mem, bmp, 0, uintptr(h), uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&bi)), 0); n == 0 {
		return nil, errors.New("capture: GetDIBits failed")
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < w*h; i++ { // BGRA -> RGBA, opaque
		img.Pix[i*4], img.Pix[i*4+1], img.Pix[i*4+2], img.Pix[i*4+3] = buf[i*4+2], buf[i*4+1], buf[i*4], 255
	}
	return img, nil
}
