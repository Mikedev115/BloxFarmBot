"""Thin ctypes wrapper over the Windows API — no third-party dependencies.

Provides: SendInput (mouse/keyboard), absolute cursor moves across the whole
virtual desktop, per-monitor DPI awareness, monitor enumeration, window lookup,
a high-resolution timer, and GDI screen capture encoded as PNG.

Coordinate rule: every x/y in this module is in *virtual-screen physical pixels*
(origin = top-left of the primary monitor, negative values allowed for monitors
left of / above it). Call `set_dpi_aware()` before creating any window.
"""

from __future__ import annotations

import base64
import contextlib
import ctypes
import struct
import zlib
from ctypes import wintypes
from dataclasses import dataclass
from typing import Iterator, Optional

user32 = ctypes.WinDLL("user32", use_last_error=True)
gdi32 = ctypes.WinDLL("gdi32", use_last_error=True)
winmm = ctypes.WinDLL("winmm", use_last_error=True)

# ---------------------------------------------------------------- constants
INPUT_MOUSE = 0
INPUT_KEYBOARD = 1

MOVE, ABSOLUTE, VIRTUALDESK = 0x0001, 0x8000, 0x4000
LEFTDOWN, LEFTUP = 0x0002, 0x0004
RIGHTDOWN, RIGHTUP = 0x0008, 0x0010
MIDDLEDOWN, MIDDLEUP = 0x0020, 0x0040
WHEEL = 0x0800
WHEEL_DELTA = 120
KEYUP = 0x0002
KEYEVENTF_EXTENDEDKEY = 0x0001
KEYEVENTF_SCANCODE = 0x0008

SRCCOPY = 0x00CC0020
DIB_RGB_COLORS = 0

SM_CXSCREEN, SM_CYSCREEN = 0, 1
SM_XVIRTUALSCREEN, SM_YVIRTUALSCREEN = 76, 77
SM_CXVIRTUALSCREEN, SM_CYVIRTUALSCREEN = 78, 79
MONITORINFOF_PRIMARY = 1

ULONG_PTR = ctypes.c_ulonglong if ctypes.sizeof(ctypes.c_void_p) == 8 else ctypes.c_ulong

Rect = tuple[int, int, int, int]  # left, top, right, bottom (right/bottom exclusive)


class MOUSEINPUT(ctypes.Structure):
    _fields_ = [("dx", wintypes.LONG), ("dy", wintypes.LONG), ("mouseData", wintypes.DWORD),
                ("dwFlags", wintypes.DWORD), ("time", wintypes.DWORD), ("dwExtraInfo", ULONG_PTR)]


class KEYBDINPUT(ctypes.Structure):
    _fields_ = [("wVk", wintypes.WORD), ("wScan", wintypes.WORD), ("dwFlags", wintypes.DWORD),
                ("time", wintypes.DWORD), ("dwExtraInfo", ULONG_PTR)]


class HARDWAREINPUT(ctypes.Structure):
    _fields_ = [("uMsg", wintypes.DWORD), ("wParamL", wintypes.WORD), ("wParamH", wintypes.WORD)]


class _UNION(ctypes.Union):
    _fields_ = [("mi", MOUSEINPUT), ("ki", KEYBDINPUT), ("hi", HARDWAREINPUT)]


class INPUT(ctypes.Structure):
    _anonymous_ = ("u",)
    _fields_ = [("type", wintypes.DWORD), ("u", _UNION)]


class BITMAPINFOHEADER(ctypes.Structure):
    _fields_ = [("biSize", wintypes.DWORD), ("biWidth", wintypes.LONG), ("biHeight", wintypes.LONG),
                ("biPlanes", wintypes.WORD), ("biBitCount", wintypes.WORD),
                ("biCompression", wintypes.DWORD), ("biSizeImage", wintypes.DWORD),
                ("biXPelsPerMeter", wintypes.LONG), ("biYPelsPerMeter", wintypes.LONG),
                ("biClrUsed", wintypes.DWORD), ("biClrImportant", wintypes.DWORD)]


class BITMAPINFO(ctypes.Structure):
    _fields_ = [("bmiHeader", BITMAPINFOHEADER), ("bmiColors", wintypes.DWORD * 3)]


class MONITORINFO(ctypes.Structure):
    _fields_ = [("cbSize", wintypes.DWORD), ("rcMonitor", wintypes.RECT),
                ("rcWork", wintypes.RECT), ("dwFlags", wintypes.DWORD)]


_MONITORENUMPROC = ctypes.WINFUNCTYPE(wintypes.BOOL, wintypes.HANDLE, wintypes.HDC,
                                      ctypes.POINTER(wintypes.RECT), wintypes.LPARAM)
_WNDENUMPROC = ctypes.WINFUNCTYPE(wintypes.BOOL, wintypes.HWND, wintypes.LPARAM)

# ---------------------------------------------------------------- prototypes
user32.SendInput.argtypes = (wintypes.UINT, ctypes.POINTER(INPUT), ctypes.c_int)
user32.SendInput.restype = wintypes.UINT
user32.MapVirtualKeyW.argtypes = (wintypes.UINT, wintypes.UINT)
user32.MapVirtualKeyW.restype = wintypes.UINT
user32.GetAsyncKeyState.argtypes = (ctypes.c_int,)
user32.GetAsyncKeyState.restype = ctypes.c_short
user32.GetForegroundWindow.restype = wintypes.HWND
user32.GetWindowTextW.argtypes = (wintypes.HWND, wintypes.LPWSTR, ctypes.c_int)
user32.GetWindowTextW.restype = ctypes.c_int
user32.GetCursorPos.argtypes = (ctypes.POINTER(wintypes.POINT),)
user32.GetCursorPos.restype = wintypes.BOOL
user32.GetSystemMetrics.argtypes = (ctypes.c_int,)
user32.GetSystemMetrics.restype = ctypes.c_int
user32.GetDC.argtypes = (wintypes.HWND,)
user32.GetDC.restype = wintypes.HDC
user32.ReleaseDC.argtypes = (wintypes.HWND, wintypes.HDC)
user32.EnumDisplayMonitors.argtypes = (wintypes.HDC, ctypes.POINTER(wintypes.RECT),
                                       _MONITORENUMPROC, wintypes.LPARAM)
user32.EnumDisplayMonitors.restype = wintypes.BOOL
user32.GetMonitorInfoW.argtypes = (wintypes.HANDLE, ctypes.POINTER(MONITORINFO))
user32.GetMonitorInfoW.restype = wintypes.BOOL
user32.EnumWindows.argtypes = (_WNDENUMPROC, wintypes.LPARAM)
user32.EnumWindows.restype = wintypes.BOOL
user32.IsWindowVisible.argtypes = (wintypes.HWND,)
user32.IsWindowVisible.restype = wintypes.BOOL
user32.GetWindowRect.argtypes = (wintypes.HWND, ctypes.POINTER(wintypes.RECT))
user32.GetWindowRect.restype = wintypes.BOOL

gdi32.CreateCompatibleDC.argtypes = (wintypes.HDC,)
gdi32.CreateCompatibleDC.restype = wintypes.HDC
gdi32.CreateCompatibleBitmap.argtypes = (wintypes.HDC, ctypes.c_int, ctypes.c_int)
gdi32.CreateCompatibleBitmap.restype = wintypes.HBITMAP
gdi32.SelectObject.argtypes = (wintypes.HDC, wintypes.HGDIOBJ)
gdi32.SelectObject.restype = wintypes.HGDIOBJ
gdi32.DeleteObject.argtypes = (wintypes.HGDIOBJ,)
gdi32.DeleteDC.argtypes = (wintypes.HDC,)
gdi32.SetStretchBltMode.argtypes = (wintypes.HDC, ctypes.c_int)
gdi32.StretchBlt.argtypes = (wintypes.HDC, ctypes.c_int, ctypes.c_int, ctypes.c_int, ctypes.c_int,
                             wintypes.HDC, ctypes.c_int, ctypes.c_int, ctypes.c_int, ctypes.c_int,
                             wintypes.DWORD)
gdi32.StretchBlt.restype = wintypes.BOOL
gdi32.GetDIBits.argtypes = (wintypes.HDC, wintypes.HBITMAP, wintypes.UINT, wintypes.UINT,
                            ctypes.c_void_p, ctypes.POINTER(BITMAPINFO), wintypes.UINT)
gdi32.GetDIBits.restype = ctypes.c_int

winmm.timeBeginPeriod.argtypes = (wintypes.UINT,)
winmm.timeEndPeriod.argtypes = (wintypes.UINT,)


# ---------------------------------------------------------------- DPI
def set_dpi_aware() -> bool:
    """Make the process per-monitor-v2 DPI aware. Must run before any Tk window exists."""
    try:
        user32.SetProcessDpiAwarenessContext.argtypes = (wintypes.HANDLE,)
        if user32.SetProcessDpiAwarenessContext(ctypes.c_void_p(-4)):  # PER_MONITOR_AWARE_V2
            return True
    except (AttributeError, OSError):
        pass
    try:
        if ctypes.WinDLL("shcore").SetProcessDpiAwareness(2) == 0:  # PROCESS_PER_MONITOR_DPI_AWARE
            return True
    except (AttributeError, OSError):
        pass
    try:
        return bool(user32.SetProcessDPIAware())
    except (AttributeError, OSError):
        return False


# ---------------------------------------------------------------- monitors
@dataclass(frozen=True)
class Monitor:
    index: int
    left: int
    top: int
    right: int
    bottom: int
    primary: bool

    @property
    def rect(self) -> Rect:
        return (self.left, self.top, self.right, self.bottom)

    @property
    def width(self) -> int:
        return self.right - self.left

    @property
    def height(self) -> int:
        return self.bottom - self.top


def list_monitors() -> list[Monitor]:
    """Connected monitors, primary first, then left-to-right / top-to-bottom. Index is stable per layout."""
    found: list[tuple[Rect, bool]] = []

    def cb(hmon, _hdc, _rc, _lp):
        info = MONITORINFO()
        info.cbSize = ctypes.sizeof(MONITORINFO)
        if user32.GetMonitorInfoW(hmon, ctypes.byref(info)):
            r = info.rcMonitor
            found.append(((r.left, r.top, r.right, r.bottom), bool(info.dwFlags & MONITORINFOF_PRIMARY)))
        return True

    user32.EnumDisplayMonitors(None, None, _MONITORENUMPROC(cb), 0)
    found.sort(key=lambda m: (not m[1], m[0][0], m[0][1]))
    return [Monitor(i, *rect, primary) for i, (rect, primary) in enumerate(found)]


def virtual_screen_rect() -> Rect:
    x = user32.GetSystemMetrics(SM_XVIRTUALSCREEN)
    y = user32.GetSystemMetrics(SM_YVIRTUALSCREEN)
    return (x, y, x + user32.GetSystemMetrics(SM_CXVIRTUALSCREEN),
            y + user32.GetSystemMetrics(SM_CYVIRTUALSCREEN))


def screen_size() -> tuple[int, int]:
    """Primary monitor size in pixels."""
    return user32.GetSystemMetrics(SM_CXSCREEN), user32.GetSystemMetrics(SM_CYSCREEN)


def point_in_rect(x: int, y: int, rect: Rect) -> bool:
    return rect[0] <= x < rect[2] and rect[1] <= y < rect[3]


def to_absolute(x: int, y: int, vrect: Rect) -> tuple[int, int]:
    """Map a virtual-screen pixel to SendInput's 0..65535 absolute range over the virtual desktop."""
    w, h = max(vrect[2] - vrect[0] - 1, 1), max(vrect[3] - vrect[1] - 1, 1)
    nx = round((x - vrect[0]) * 65535 / w)
    ny = round((y - vrect[1]) * 65535 / h)
    return max(0, min(65535, nx)), max(0, min(65535, ny))


# ---------------------------------------------------------------- input
def _send(inp: INPUT) -> None:
    if user32.SendInput(1, ctypes.byref(inp), ctypes.sizeof(INPUT)) != 1:
        raise ctypes.WinError(ctypes.get_last_error())


def move_to(x: int, y: int) -> None:
    """Absolute move via SendInput, valid on any monitor (including negative coordinates)."""
    nx, ny = to_absolute(int(x), int(y), virtual_screen_rect())
    inp = INPUT(type=INPUT_MOUSE)
    inp.mi = MOUSEINPUT(nx, ny, 0, MOVE | ABSOLUTE | VIRTUALDESK, 0, 0)
    _send(inp)


def mouse_button(button: str = "left", down: bool = True) -> None:
    table = {"left": (LEFTDOWN, LEFTUP), "right": (RIGHTDOWN, RIGHTUP), "middle": (MIDDLEDOWN, MIDDLEUP)}
    on, off = table.get(button, (LEFTDOWN, LEFTUP))
    inp = INPUT(type=INPUT_MOUSE)
    inp.mi = MOUSEINPUT(0, 0, 0, on if down else off, 0, 0)
    _send(inp)


def wheel(delta_steps: int) -> None:
    inp = INPUT(type=INPUT_MOUSE)
    inp.mi = MOUSEINPUT(0, 0, delta_steps * WHEEL_DELTA, WHEEL, 0, 0)
    _send(inp)


_EXTENDED_VKS = {0x21, 0x22, 0x23, 0x24, 0x25, 0x26, 0x27, 0x28, 0x2D, 0x2E}  # nav cluster + arrows


def _key_input(vk: int, up: bool) -> INPUT:
    # Fill the hardware scan code too: some games ignore SendInput events that carry only a VK.
    flags = (KEYUP if up else 0) | (KEYEVENTF_EXTENDEDKEY if vk in _EXTENDED_VKS else 0)
    inp = INPUT(type=INPUT_KEYBOARD)
    inp.ki = KEYBDINPUT(vk, user32.MapVirtualKeyW(vk, 0), flags, 0, 0)
    return inp


def key_down(vk: int) -> None:
    _send(_key_input(vk, up=False))


def key_up(vk: int) -> None:
    _send(_key_input(vk, up=True))


def cursor_pos() -> tuple[int, int]:
    pt = wintypes.POINT()
    user32.GetCursorPos(ctypes.byref(pt))
    return pt.x, pt.y


def key_pressed(vk: int) -> bool:
    return bool(user32.GetAsyncKeyState(vk) & 0x8000)


# ---------------------------------------------------------------- windows
def foreground_title() -> str:
    hwnd = user32.GetForegroundWindow()
    if not hwnd:
        return ""
    buf = ctypes.create_unicode_buffer(512)
    user32.GetWindowTextW(hwnd, buf, 512)
    return buf.value


def window_rect(title: str) -> Optional[Rect]:
    """Rect of the first visible top-level window whose title contains `title` (case-insensitive)."""
    needle = title.lower()
    hit: list[Rect] = []

    def cb(hwnd, _lp):
        if not user32.IsWindowVisible(hwnd):
            return True
        buf = ctypes.create_unicode_buffer(512)
        user32.GetWindowTextW(hwnd, buf, 512)
        if buf.value and needle in buf.value.lower():
            r = wintypes.RECT()
            if user32.GetWindowRect(hwnd, ctypes.byref(r)):
                hit.append((r.left, r.top, r.right, r.bottom))
                return False
        return True

    user32.EnumWindows(_WNDENUMPROC(cb), 0)
    return hit[0] if hit else None


# ---------------------------------------------------------------- overlay windows
GWL_EXSTYLE = -20
WS_EX_TOPMOST, WS_EX_TRANSPARENT, WS_EX_TOOLWINDOW = 0x8, 0x20, 0x80
WS_EX_LAYERED, WS_EX_NOACTIVATE = 0x80000, 0x08000000
WDA_EXCLUDEFROMCAPTURE = 0x11
SWP_NOSIZE, SWP_NOMOVE, SWP_NOACTIVATE, SWP_FRAMECHANGED = 0x1, 0x2, 0x10, 0x20

user32.GetAncestor.argtypes = (wintypes.HWND, wintypes.UINT)
user32.GetAncestor.restype = wintypes.HWND
user32.GetWindowLongPtrW.argtypes = (wintypes.HWND, ctypes.c_int)
user32.GetWindowLongPtrW.restype = ctypes.c_ssize_t
user32.SetWindowLongPtrW.argtypes = (wintypes.HWND, ctypes.c_int, ctypes.c_ssize_t)
user32.SetWindowLongPtrW.restype = ctypes.c_ssize_t
user32.SetWindowPos.argtypes = (wintypes.HWND, wintypes.HWND, ctypes.c_int, ctypes.c_int, ctypes.c_int,
                                ctypes.c_int, wintypes.UINT)
user32.SetWindowPos.restype = wintypes.BOOL
user32.SetWindowDisplayAffinity.argtypes = (wintypes.HWND, wintypes.DWORD)
user32.SetWindowDisplayAffinity.restype = wintypes.BOOL


def make_overlay(hwnd: int, exclude_capture: bool = True) -> bool:
    """Turn a (Tk) window into a click-through, never-activating, topmost overlay.

    Mouse clicks and keys pass straight through to whatever is underneath, it never takes
    focus (so the foreground-window guard is unaffected), and it is hidden from Alt-Tab.
    `exclude_capture` also hides it from screen capture so our own preview stays clean.
    """
    root = user32.GetAncestor(hwnd, 2) or hwnd   # GA_ROOT: Tk's visible toplevel is the parent of winfo_id()
    style = user32.GetWindowLongPtrW(root, GWL_EXSTYLE)
    style |= WS_EX_LAYERED | WS_EX_TRANSPARENT | WS_EX_NOACTIVATE | WS_EX_TOOLWINDOW | WS_EX_TOPMOST
    user32.SetWindowLongPtrW(root, GWL_EXSTYLE, style)
    user32.SetWindowPos(root, ctypes.c_void_p(-1), 0, 0, 0, 0,
                        SWP_NOMOVE | SWP_NOSIZE | SWP_NOACTIVATE | SWP_FRAMECHANGED)
    if exclude_capture:
        user32.SetWindowDisplayAffinity(root, WDA_EXCLUDEFROMCAPTURE)   # Win10 2004+, silently ignored if not
    return True


# ---------------------------------------------------------------- timer
@contextlib.contextmanager
def high_resolution_timer(ms: int = 1) -> Iterator[None]:
    """Raise the system timer resolution (default ~15.6 ms) for the duration of the block."""
    winmm.timeBeginPeriod(ms)
    try:
        yield
    finally:
        winmm.timeEndPeriod(ms)


# ---------------------------------------------------------------- capture → PNG
def capture_rgb(rect: Rect, width: int, height: int) -> bytes:
    """Capture `rect` (virtual-screen pixels), scale to width x height, return top-down RGB bytes."""
    left, top, right, bottom = rect
    sw, sh = right - left, bottom - top
    hdc = user32.GetDC(None)
    memdc = gdi32.CreateCompatibleDC(hdc)
    bmp = gdi32.CreateCompatibleBitmap(hdc, width, height)
    gdi32.SelectObject(memdc, bmp)

    bmi = BITMAPINFO()
    bmi.bmiHeader.biSize = ctypes.sizeof(BITMAPINFOHEADER)
    bmi.bmiHeader.biWidth = width
    bmi.bmiHeader.biHeight = -height  # negative = top-down
    bmi.bmiHeader.biPlanes = 1
    bmi.bmiHeader.biBitCount = 32
    bmi.bmiHeader.biCompression = 0  # BI_RGB

    try:
        gdi32.SetStretchBltMode(memdc, 4)  # HALFTONE keeps downscaled images smooth
        gdi32.StretchBlt(memdc, 0, 0, width, height, hdc, left, top, sw, sh, SRCCOPY)
        buf = ctypes.create_string_buffer(width * height * 4)
        gdi32.GetDIBits(memdc, bmp, 0, height, buf, ctypes.byref(bmi), DIB_RGB_COLORS)
    finally:
        gdi32.DeleteObject(bmp)
        gdi32.DeleteDC(memdc)
        user32.ReleaseDC(None, hdc)

    raw = buf.raw
    rgb = bytearray(width * height * 3)
    rgb[0::3] = raw[2::4]
    rgb[1::3] = raw[1::4]
    rgb[2::3] = raw[0::4]
    return bytes(rgb)


def png_base64(width: int, height: int, rgb: bytes) -> str:
    """Wrap RGB bytes into a PNG (stdlib zlib) and base64 it."""
    raw = bytearray()
    stride = width * 3
    for y in range(height):
        raw.append(0)  # filter type 0
        raw += rgb[y * stride:(y + 1) * stride]

    def chunk(tag: bytes, data: bytes) -> bytes:
        return (struct.pack(">I", len(data)) + tag + data
                + struct.pack(">I", zlib.crc32(tag + data) & 0xFFFFFFFF))

    png = b"\x89PNG\r\n\x1a\n"
    png += chunk(b"IHDR", struct.pack(">IIBBBBB", width, height, 8, 2, 0, 0, 0))
    png += chunk(b"IDAT", zlib.compress(bytes(raw), 6))
    png += chunk(b"IEND", b"")
    return base64.b64encode(png).decode("ascii")


def capture_png_base64(rect: Rect, width: int = 640, height: int = 360) -> str:
    return png_base64(width, height, capture_rgb(rect, width, height))
