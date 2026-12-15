package winapi

import (
	"errors"
	"sync"
	"unsafe"
)

// Touch injection is the bot's own "mouse": a synthetic touch contact is a separate input device, so tapping a window
// never moves, hides or captures the user's real cursor (verified against Roblox: the tap lands, GetCursorPos does
// not change). The contact is routed by screen position, so the target window must be the one on top at that point.

var (
	pInitTouch       = user32.NewProc("InitializeTouchInjection")
	pInjectTouch     = user32.NewProc("InjectTouchInput")
	pWindowFromPoint = user32.NewProc("WindowFromPoint")
	pGetAncestor     = user32.NewProc("GetAncestor")
)

const (
	ptTouch = 2

	pfInRange   = 0x2
	pfInContact = 0x4
	pfDown      = 0x10000
	pfUpdate    = 0x20000
	pfUp        = 0x40000

	touchMaskContact, touchMaskOrientation, touchMaskPressure = 1, 2, 4
	touchFeedbackNone                                         = 3
	gaRoot                                                    = 2
)

// pointerTouchInfo mirrors POINTER_TOUCH_INFO on amd64 (144 bytes).
type pointerTouchInfo struct {
	pointerType, pointerID, frameID, flags uint32
	sourceDevice, hwndTarget               uintptr
	px, py                                 int32
	himX, himY                             int32
	rawX, rawY                             int32
	rawHimX, rawHimY                       int32
	time, history                          uint32
	inputData                              int32
	keyStates                              uint32
	perfCount                              uint64
	buttonChange                           int32
	_                                      int32
	touchFlags, touchMask                  uint32
	cl, ct, cr, cb                         int32
	rl, rt, rr, rb                         int32
	orientation, pressure                  uint32
}

var (
	touchOnce sync.Once
	touchErr  error
)

// TouchInit prepares touch injection (once per process).
func TouchInit() error {
	touchOnce.Do(func() {
		if r, _, e := pInitTouch.Call(1, touchFeedbackNone); r == 0 {
			touchErr = errors.New("InitializeTouchInjection failed: " + e.Error())
		}
	})
	return touchErr
}

func injectTouch(x, y int, flags uint32) error {
	if err := TouchInit(); err != nil {
		return err
	}
	t := pointerTouchInfo{pointerType: ptTouch, flags: flags, px: int32(x), py: int32(y),
		touchMask: touchMaskContact | touchMaskOrientation | touchMaskPressure,
		cl:        int32(x - 3), ct: int32(y - 3), cr: int32(x + 3), cb: int32(y + 3), orientation: 90, pressure: 32000}
	if r, _, e := pInjectTouch.Call(1, uintptr(unsafe.Pointer(&t))); r == 0 {
		return errors.New("InjectTouchInput failed: " + e.Error())
	}
	return nil
}

// TouchDown puts a finger down at a virtual-screen pixel; TouchUp lifts it.
func TouchDown(x, y int) error { return injectTouch(x, y, pfDown|pfInRange|pfInContact) }
func TouchUp(x, y int) error   { return injectTouch(x, y, pfUp) }

// TouchMove drags the finger that is down to a new pixel.
func TouchMove(x, y int) error { return injectTouch(x, y, pfUpdate|pfInRange|pfInContact) }

// RootWindowAt is the top-level window that would receive input at a screen pixel (0 = none).
func RootWindowAt(x, y int) uintptr {
	pt := uintptr(uint32(int32(x))) | uintptr(uint32(int32(y)))<<32
	h, _, _ := pWindowFromPoint.Call(pt)
	if h == 0 {
		return 0
	}
	root, _, _ := pGetAncestor.Call(h, gaRoot)
	return root
}
