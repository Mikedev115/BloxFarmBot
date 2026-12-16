# สถาปัตยกรรม

```
┌──────────── Wails window (WebView2) ─────────────┐
│ frontend/dist: index.html · app.css · app.js     │  HTML/CSS/JS ธรรมดา ไม่มี build step
└───────────────┬───────────────▲──────────────────┘
   window.go.main.App.*         │ events: "log", "pick"
                ▼               │
┌──────────────────────── app.go (Wails bindings) ─┐
│ settings · hotkeys · icons · preview · dry-run   │  ไม่ส่งอินพุตเอง ไม่วาดอะไร
└───┬────────────────────┬─────────────────┬───────┘
    ▼                    ▼                 ▼
 engine.Scheduler     overlay.Overlay    config
 (thread เดียว)       (thread ของมันเอง)  (settings.json)
    │  OS interface        │
    ▼                      ▼
 internal/winapi  ←──────────  Win32: SendInput, EnumWindows, GDI, layered windows
```

กฎเดิม: **ชั้นล่างไม่รู้จักชั้นบน** — `engine` ไม่รู้จัก UI, UI ไม่ส่งอินพุต, `engine` คุยกับ Windows ผ่าน interface `OS` เท่านั้น (ทดสอบด้วย `SimOS` + `VirtualClock` ได้ทั้งระบบโดยไม่แตะเมาส์จริง)

## แพ็กเกจ

| แพ็กเกจ | หน้าที่ |
|---|---|
| `internal/model` | Step, Plan, Target, Job, Settings + validation (ข้อความไทย) + ตรวจกฎหลายงาน |
| `internal/winapi` | SendInput (พร้อม scan code), จอหลายจอ/พิกัดติดลบ, รายชื่อหน้าต่าง + ไอคอนโปรแกรม, Activate, จับภาพ GDI, timer 1 ms |
| `internal/human` | เส้นทาง Bezier + timing แบบคน (rand ฉีดเข้ามา → ทดสอบซ้ำได้), `Jump` สำหรับเมาส์ที่มาจากหน้าต่างอื่น |
| `internal/engine` | Scheduler (หลาย job, 1 thread), Pacer, Clock จริง/เสมือน, Hotkeys, SimOS, dry-run |
| `internal/overlay` | กรอบ + ป้ายสถานะ + ลูกศร/เคอร์เซอร์ของบอทรอบหน้าต่างเป้าหมายที่กำลังทำงาน — แสดงเฉพาะตอนหน้าต่างเป้าหมายเป็นหน้าต่างที่อยู่หน้าสุด (เช็ค 2 Hz; ไม่มี HUD/วงกระเพื่อม/อนิเมชัน) |
| `internal/tray` | ไอคอนถาดระบบ + ซ่อนหน้าต่างลงถาดเมื่อกดปิด (X) — เมนู เปิด BloxFarmBot / หยุดทั้งหมด / ปิดโปรแกรม |
| `internal/update` | ตรวจ GitHub Releases (repo public) + ดาวน์โหลด/ตรวจ sha256/MZ + ตัวช่วย `--apply-update` สลับไฟล์ exe ตัวเอง (ดูหัวข้อ “อัปเดตในตัว”) |
| `internal/config` | อ่าน/เขียน settings.json แบบ atomic + `.bak` |

## Scheduler (หัวใจของการรันหลายโปรแกรม)

ทุก job มี Pacer ของตัวเอง (เวลาถึงคิวถัดไป) scheduler เลือก job ที่ถึงคิวก่อน แล้ว

1. หาหน้าต่างเป้าหมาย: โปรแกรม (.exe) + คำในชื่อ + (จอ) — เลือกอันที่โฟกัสอยู่ก่อน, ไม่ซ้ำกับ job อื่น, ไม่ใช่หน้าต่างของเราเอง; หาใหม่ทุก 2 วิ
2. ถ้าหน้าต่างนั้นยังไม่อยู่หน้าสุด: **ยืมโฟกัสเฉพาะรอบนั้น** — เรียกหน้าต่างเป้าหมายขึ้นมาทำ 1 รอบ (settle 30 ms) แล้วคืนโฟกัสให้หน้าต่างที่อยู่หน้าสุดก่อนทันที; ถ้าเป้าหมายถูกย่อไว้ จะย่อกลับหลังรอบ; ถ้าระหว่างรอบผู้ใช้สลับไปหน้าต่างอื่น `runRound` หยุดรอบนั้นและ `returnFocus` ไม่แตะโฟกัสของผู้ใช้ (ทดสอบใน `internal/engine/engine_test.go`: TestBorrowsFocusFromUnrelatedAppAndHandsItBack, TestKeepsWorkingAfterUserSwitchesToAnotherApp, TestWorksAfterUserGoesBackToOurWindow, TestNoFocusSwitchWhenTargetIsAlreadyInFront, TestMinimizedTargetIsSummonedAndPutBack)
3. ตรวจ foreground ก่อน **ทุกขั้น** และก่อนกดเมาส์ลง (เมาส์เดินทางนานพอให้โฟกัสเปลี่ยนได้)
4. จุดคลิกต้องอยู่ในพื้นที่หน้าต่างเป้าหมายและอยู่บนจอที่ต่ออยู่ ไม่งั้นข้าม
5. ปล่อยปุ่มที่ค้างเสมอเมื่อหยุด/ผิดพลาด/โฟกัสหาย (ทดสอบหยุด 40 จังหวะต่างกัน)

เวลาใช้ deadline (ไม่ใช่ sleep สะสม) จึงไม่เพี้ยน; ถ้าตามไม่ทัน (อุปกรณ์อินพุตใช้ร่วมกัน) จะ resync ไม่กดรัวชดเชย และนับเป็น "รอบช้า"

## กติกาพิกัด

พิกเซลจริงของ virtual screen (ต้นทาง = มุมซ้ายบนจอหลัก, ติดลบได้) โปรเซสเป็น per-monitor DPI aware จุดคลิกมี 2 ระบบ: `window` (อิง client area ของหน้าต่าง — ย้ายหน้าต่างแล้วยังตรง) และ `screen`

## บทเรียนที่วัดมาจริง (อย่าถอยกลับ)

| เรื่อง | พบอะไร | ทำอย่างไร |
|---|---|---|
| **Deadlock** | `GetWindowText` ข้าม thread ไปหน้าต่างของ UI thread ที่รอเราอยู่ → ทุกอย่างค้าง (เจอจาก goroutine dump) | ใช้ `InternalGetWindowText` (ไม่ส่งข้อความข้าม thread), แยก mutex ของ Monitors ออกจาก Windows, emit log ไป UI ผ่าน worker ไม่บล็อก scheduler |
| **WebView2 CPU** | อนิเมชัน CSS ที่ยังเล่นอยู่ (แม้เป็น steps) ทำให้ compositor ขอเฟรมทุก vsync → ~57% CPU | ไม่มี heartbeat/อนิเมชัน/transition วนต่อเนื่อง; ฉากใบเฟิร์น raster ครั้งเดียว; `backdrop-filter` เฉพาะแผงใหญ่ |
| **Overlay CPU** | สร้าง region + ย้ายหน้าต่างทุกเฟรมของวงกระเพื่อม ≈ 11% | หน้าต่างขนาดคงที่ color-key วาดวงแหวนด้วย GDI 6 ขั้น/วง, งานหนักอัปเดต 5 Hz |
| **Sleep spin** | spin 2 ms ท้ายทุก sleep = ~7% CPU | spin 0.5 ms (deadline ไม่สะสม) |
| **เมาส์ข้ามจอ** | ลากแบบคนข้ามจอ ~0.6 วิ/ครั้ง ทำให้สลับโปรแกรมช้า | `Jump` เมื่อเมาส์มาจากนอกหน้าต่างเป้าหมาย |

ผลล่าสุด (2 โปรแกรมบน 2 จอ, ทดสอบด้วยหน้าต่างทดสอบ): ~2.3 คลิก/วิต่องาน (แบ่งเท่ากัน), CPU รวมแอป+WebView2 ≈ 10% ของ 1 คอร์, เปิดโปรแกรม ≈ 2 วิ, หยุดใน <10 ms, F9 ปิดแอปได้

## อัปเดตในตัว

- ปุ่มในหน้าตั้งค่า → `App.CheckUpdate()` → `update.Client.Check`: `GET https://api.github.com/repos/Mikedev115/BloxFarmBot/releases/latest`, เทียบเลขรุ่นกับ `appVersion` (`const` ใน `app.go` ต้องตรงกับ `productVersion` ใน `wails.json`)
- `App.InstallUpdate()` → `update.Client.Prepare`: ดาวน์โหลด `BloxFarmBot.exe` + `BloxFarmBot.exe.sha256` เข้า `%APPDATA%\BloxFarmBot\update`, ตรวจขนาด + sha256 + หัวไฟล์ `MZ` (ล้มเหลว = ลบไฟล์ทิ้ง ไม่แตะ exe เดิม) → `update.LaunchHelper` เปิด `BloxFarmBot.exe --apply-update <new> <pid>` (ไม่ผ่าน mutex/Wails) → App ปิดตัว → helper `Apply` รอ PID จบ, เปลี่ยน exe เดิมเป็น `.old`, ย้ายไฟล์ใหม่เข้าที่ (ข้ามไดรฟ์ได้ด้วย copy+remove), เปิด exe ใหม่; ล้มเหลว = rollback + เปิดรุ่นเดิม + MessageBox/log `logs\update-error.txt`; `.old` ถูกล้างด้วย `CleanOld` ตอนเริ่มโปรแกรมถัดไป
- เทสต์: `internal/update/update_test.go` (เทียบรุ่น, Check, Prepare ดาวน์โหลด/ตรวจ sha256/MZ, Apply swap/rollback) + `apply_windows_test.go`

## จุดพังที่รู้

- เกมเดสก์ท็อป: ถึงคิวแล้วบอทจะยืมโฟกัส (เรียกหน้าต่างเป้าหมายขึ้นมาทำรอบแล้วคืนโฟกัสให้หน้าต่างเดิม) หน้าต่างเกมจึงเด้งขึ้นมาชั่วครู่ทุกรอบ และคีย์บอร์ดจะไปที่เป้าหมายช่วงสั้น ๆ — ถ้าต้องการทำงานโดยไม่แตะโฟกัส/เมาส์เลย ใช้โปรแกรมจำลอง Android + ADB (งานรันได้แม้หน้าต่างจำลองถูกบังหรือย่อ)
- Roblox ทดสอบจริงแล้ว (โหมดเคอร์เซอร์ปกติ): 38 คลิก/8 วิ ลงตรงจุด 100%, ตัวละครตีได้ ไม้ไม่หลุด — เกมดึงเคอร์เซอร์ระหว่างคลิกจริง จึงมีการตรวจตำแหน่งก่อนกดทุกครั้ง (คลาด >8 px = เล็งใหม่ 1 ครั้ง, ยังคลาด = ข้ามคลิก + วงแดงบนจอ)
- Roblox ในโหมด shift-lock / first-person ยังไม่ได้ทดสอบ → absolute move อาจใช้ไม่ได้ในโหมดนั้น
- โปรแกรมที่รันเป็น Administrator: อินพุตจาก process ธรรมดาถูกบล็อก (UIPI) → ต้องเปิดบอทเป็น Administrator ด้วย
- พรีวิวเป็นสตรีม MJPEG สดของหน้าต่างเป้าหมาย (`stream.go`: เซิร์ฟเวอร์ localhost พอร์ตสุ่ม + token, `PrintWindow` เลยเห็นถูกต้องแม้มีหน้าต่างอื่นบัง, 5 เฟรม/วิ, ไม่ส่งเฟรมซ้ำ, ปิดเองเมื่อออกจากแท็บ/ย่อแอป) วัดได้ ≈ 8% ของ 1 คอร์ตอนดูอยู่ และ 0% ตอนไม่ได้ดู
- **เมาส์ตัวที่สองไม่มีจริงบน Windows** (วัดกับ Roblox): `PostMessage` คลิกไม่เข้า, touch injection เข้าแต่ Windows แปลงเป็นคลิกเมาส์แล้ว "ดึง cursor จริง" ไปที่จุดแตะ, `ClipCursor` กันไม่ได้ → ตั้งแต่ 2026-12-16 งานที่คุมหน้าต่าง (ทั้ง `touch` และ `mouse`) ใช้วิธี **ยืมโฟกัส**: เมื่อถึงคิวจะเรียกหน้าต่างเป้าหมายขึ้นมาหน้าสุด (settle 30 ms) ทำรอบ แล้วคืนโฟกัสให้หน้าต่างที่ผู้ใช้อยู่ก่อนทันที; ถ้าเป้าหมายถูกย่อไว้ จะย่อกลับหลังรอบ; ถ้าผู้ใช้สลับหน้าต่างระหว่างรอบ รอบนั้นหยุดและไม่ดึงกลับ; งานจะ `waiting_window` (มี `WaitReason`) เฉพาะตอนหาหน้าต่างเป้าหมายไม่เจอ/ดึงขึ้นมาไม่ได้/มีหน้าต่าง always-on-top บังจุด — โหมด `touch` (ค่าเริ่มต้น) ไม่ลากเส้นทางเมาส์จริงและ **คืน cursor** หลังแตะเสมอ, ไม่แตะเมื่อผู้ใช้กดเมาส์ค้างอยู่; โหมด `mouse` (`pointer:"mouse"`) เคลื่อน cursor จริง; ต้องการให้เมาส์/โฟกัสไม่ขยับเลยต้องใช้โปรแกรมจำลอง Android + ADB
- ไอคอนของแอปแบบ UWP/packaged บางตัวดึงไม่ได้ → แสดงตัวอักษรแทน
- WebView2 ใช้หน่วยความจำรวม ~700 MB (ส่วนใหญ่แชร์กับระบบ) ไม่ใช่ <80 MB ตามเป้า SPEC รุ่นแรก
