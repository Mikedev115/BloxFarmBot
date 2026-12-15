package winapi

import (
	"errors"
	"image"
	"syscall"
	"unsafe"
)

var (
	pPrivateExtractIconsW = user32.NewProc("PrivateExtractIconsW")
	pDestroyIcon          = user32.NewProc("DestroyIcon")
	pDrawIconEx           = user32.NewProc("DrawIconEx")
	pCreateDIBSection     = gdi32.NewProc("CreateDIBSection")
)

// ExeIcon extracts an executable's icon at size x size as a straight-alpha image.
//
// The icon is drawn twice, once on black and once on white; the difference gives the true alpha for every kind of
// icon (32-bit ARGB or old mask-based) without relying on how GDI treats the alpha channel.
func ExeIcon(path string, size int) (*image.NRGBA, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	var hicon uintptr
	n, _, _ := pPrivateExtractIconsW.Call(uintptr(unsafe.Pointer(p)), 0, uintptr(size), uintptr(size),
		uintptr(unsafe.Pointer(&hicon)), 0, 1, 0)
	if n == 0 || hicon == 0 || n == 0xFFFFFFFF {
		return nil, errors.New("icon: none found")
	}
	defer pDestroyIcon.Call(hicon)

	onBlack, err := drawIcon(hicon, size, 0x00)
	if err != nil {
		return nil, err
	}
	onWhite, err := drawIcon(hicon, size, 0xFF)
	if err != nil {
		return nil, err
	}
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for i := 0; i < size*size; i++ {
		var a [3]int
		sum := 0
		for c := 0; c < 3; c++ {
			a[c] = 255 - (int(onWhite[i*4+c]) - int(onBlack[i*4+c]))
			sum += a[c]
		}
		alpha := min(max(sum/3, 0), 255)
		img.Pix[i*4+3] = byte(alpha)
		if alpha > 0 { // onBlack = colour * alpha  ->  un-premultiply (GDI order is B,G,R)
			img.Pix[i*4+0] = byte(min(int(onBlack[i*4+2])*255/alpha, 255))
			img.Pix[i*4+1] = byte(min(int(onBlack[i*4+1])*255/alpha, 255))
			img.Pix[i*4+2] = byte(min(int(onBlack[i*4+0])*255/alpha, 255))
		}
	}
	return img, nil
}

func drawIcon(hicon uintptr, size int, fill byte) ([]byte, error) {
	hdc, _, _ := pGetDC.Call(0)
	defer pReleaseDC.Call(0, hdc)
	mem, _, _ := pCreateCompatibleDC.Call(hdc)
	if mem == 0 {
		return nil, errors.New("icon: DC")
	}
	defer pDeleteDC.Call(mem)
	bi := bitmapInfo{hdr: bitmapInfoHeader{size: uint32(unsafe.Sizeof(bitmapInfoHeader{})), width: int32(size),
		height: -int32(size), planes: 1, bits: 32}}
	var bits unsafe.Pointer // CreateDIBSection stores the address of the pixel memory here
	dib, _, _ := pCreateDIBSection.Call(mem, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if dib == 0 || bits == nil {
		return nil, errors.New("icon: DIB")
	}
	defer pDeleteObject.Call(dib)
	old, _, _ := pSelectObject.Call(mem, dib)
	defer pSelectObject.Call(mem, old)
	buf := unsafe.Slice((*byte)(bits), size*size*4)
	for i := range buf {
		buf[i] = fill
	}
	pDrawIconEx.Call(mem, 0, 0, hicon, uintptr(size), uintptr(size), 0, 0, 3 /*DI_NORMAL*/)
	out := make([]byte, len(buf))
	copy(out, buf)
	return out, nil
}
