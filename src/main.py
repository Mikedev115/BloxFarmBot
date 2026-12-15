"""Entry point. Order matters: DPI awareness must be set before tkinter creates any window."""

import ctypes
import multiprocessing
import sys


def main() -> int:
    from bloxfarmbot import config, winapi

    winapi.set_dpi_aware()

    # single instance: a second copy would fight over the mouse
    kernel32 = ctypes.WinDLL("kernel32", use_last_error=True)
    kernel32.CreateMutexW.restype = ctypes.c_void_p
    mutex = kernel32.CreateMutexW(None, False, "Local\\BloxFarmBot.SingleInstance")
    if ctypes.get_last_error() == 183:  # ERROR_ALREADY_EXISTS
        import tkinter
        from tkinter import messagebox
        root = tkinter.Tk()
        root.withdraw()
        messagebox.showwarning("BloxFarmBot", "โปรแกรมเปิดอยู่แล้ว — ปิดตัวเก่าก่อนเปิดใหม่")
        return 1

    log = config.setup_logging()
    settings, notes = config.load()
    try:
        from bloxfarmbot.controller import Controller
        from bloxfarmbot.gui import App
        app = App(Controller(settings), notes)
        log.info("started")
        app.run()
    except Exception:  # noqa: BLE001
        log.exception("fatal")
        import tkinter
        from tkinter import messagebox
        root = tkinter.Tk()
        root.withdraw()
        messagebox.showerror("BloxFarmBot", "โปรแกรมพังระหว่างเริ่มต้น — ดู log ที่ %APPDATA%\\BloxFarmBot\\logs")
        return 2
    finally:
        del mutex
    return 0


if __name__ == "__main__":
    multiprocessing.freeze_support()   # harmless now; required if a child process is ever added to the exe
    sys.exit(main())
