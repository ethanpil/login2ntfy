# login2ntfy — Development Plan

A Windows tray application, written in Go, that sends a push notification to a configurable [ntfy](https://ntfy.sh) server whenever the current user logs in, unlocks the screen, or starts/ends an RDP session. Portable, no installer, settings stored in the registry.

---

## Decisions captured from clarification

- **GUI toolkit:** Walk (`github.com/lxn/walk`) — native Win32 controls.
- **Session events monitored:** Logon, Unlock, RDP connect, RDP disconnect. Lock events are *not* notified.
- **ntfy authentication modes:** Basic auth (username + password) and bearer token. Anonymous works implicitly when no credentials are entered.
- **Notification payload:** event type, Windows username, machine hostname, timestamp (ISO 8601), and source IP for RDP events.
- **Network failure behavior:** send once, drop silently on failure. No retries, no fallback queue.
- **Cooldown:** a single global minimum interval, default 5 minutes. After a successful send, no notification of any kind is sent until the cooldown expires. `0` disables the cooldown.
- **Logging:** none. The "Send test notification" button is the only diagnostic tool.
- **Settings storage:** `HKCU\Software\login2ntfy`. Passwords and tokens encrypted with DPAPI before being written.
- **Autostart:** toggleable from settings, writes to `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`.
- **First-run experience:** settings dialog opens automatically when no server is configured.
- **Tray icon:** single icon with right-click menu. No status variants, no balloons.
- **Packaging:** single `login2ntfy.exe` with embedded icon. No installer. No code signing.

---

## Architecture at a glance

A single process with three concurrent concerns running on top of Walk's Win32 message loop:

1. **Main thread (locked to OS thread):** runs Walk's message loop, owns the tray icon, owns the settings window when open.
2. **Session-watcher goroutine (locked to OS thread):** owns a hidden message-only window that receives `WM_WTSSESSION_CHANGE`. Pushes events onto a Go channel.
3. **Notifier goroutine:** consumes events from the channel, applies the global cooldown, formats messages, calls the ntfy HTTP client. Failures are dropped on the floor.

Communication is exclusively via channels. The only shared mutable state is a settings struct behind a `sync.RWMutex`. The tray menu's "Send test" item posts a synthetic event onto the same channel the session watcher uses, so manual tests follow the same code path as real events.

Suggested package layout:

```
login2ntfy/
├── cmd/login2ntfy/
│   └── main.go
├── internal/
│   ├── config/         # Settings struct, registry I/O, DPAPI
│   ├── session/        # Hidden window + WTSRegisterSessionNotification
│   ├── ntfyclient/     # HTTP POST + auth
│   ├── notifier/       # Channel consumer, cooldown, message composition
│   ├── autostart/      # Run-key management
│   ├── tray/           # Walk NotifyIcon + menu
│   ├── ui/             # Settings dialog (Walk declarative)
│   └── instance/       # Single-instance mutex
├── resources/
│   ├── icon.ico
│   ├── login2ntfy.manifest
│   └── versioninfo.json
├── go.mod
└── README.md
```

---

## Phase 1 — Project setup

**Objective:** A buildable `login2ntfy.exe` that opens, shows nothing, and exits cleanly.

1. `go mod init github.com/<you>/login2ntfy`. Target Go 1.22 or later.
2. Add dependencies:
   - `github.com/lxn/walk`
   - `github.com/lxn/win` (transitive; pin it explicitly so Walk's tag doesn't drift on you)
   - `golang.org/x/sys/windows` and `golang.org/x/sys/windows/registry`
3. Walk requires a Common Controls v6 manifest, otherwise the UI looks like Windows 95. Create `resources/login2ntfy.manifest` with the standard `Microsoft.Windows.Common-Controls 6.0.0.0` dependency and a `dpiAware`/`dpiAwareness` block (`PerMonitorV2`).
4. Install `github.com/tc-hib/go-winres` and add a `winres/winres.json` that points to the manifest and an `icon.ico`. Run `go-winres make` to generate `rsrc_windows_amd64.syso` (and `rsrc_windows_arm64.syso` if you care about that arch). Commit the `.syso` files — they're picked up by `go build` automatically.
5. Build with `go build -ldflags "-H windowsgui -s -w" ./cmd/login2ntfy`. The `-H windowsgui` flag is critical — without it, every launch opens a console window.
6. Verify the build runs and exits cleanly with no leaked window.

**Deliverable:** an empty `login2ntfy.exe` that builds reproducibly.

---

## Phase 2 — Configuration storage

**Objective:** Round-trip a `Settings` struct through `HKCU\Software\login2ntfy` with credentials encrypted at rest.

1. Define `Settings` in `internal/config`:
   ```go
   type Settings struct {
       Server          string  // e.g. "https://ntfy.sh"
       Topic           string  // e.g. "my-secret-topic"
       AuthMode        string  // "none" | "basic" | "token"
       Username        string
       Password        string  // plaintext in struct, encrypted on disk
       Token           string  // plaintext in struct, encrypted on disk
       NotifyLogon     bool
       NotifyUnlock    bool
       NotifyRDP       bool
       Autostart       bool
       Priority        int     // ntfy priority 1-5
       CooldownMinutes int     // global cooldown; 0 disables
   }
   ```
2. Use `golang.org/x/sys/windows/registry` to open `registry.CURRENT_USER` at `Software\login2ntfy`, creating it on first run. Strings → `SetStringValue`, bools → `SetDWordValue` (0/1), ints → `SetDWordValue`.
3. DPAPI helper in `internal/config/dpapi_windows.go`. Call `CryptProtectData` and `CryptUnprotectData` from `crypt32.dll` via `syscall.NewLazyDLL`. Wrap with two functions: `protect([]byte) []byte` and `unprotect([]byte) []byte`. Store the encrypted blob as a `REG_BINARY` value (e.g. `PasswordEnc`, `TokenEnc`). Never store plaintext credentials in the registry.
4. Default values when the key doesn't exist: empty server/topic, `AuthMode = "none"`, all three `Notify*` flags true, `Autostart = false`, `Priority = 3`, `CooldownMinutes = 5`.
5. `Load()` returns `(Settings, error)`. `Save(s Settings)` writes everything and returns an error. Both idempotent.

**Gotchas:**
- DPAPI ciphertext is tied to the Windows user account — exactly what you want for portability across folders but per-user secrecy.
- `registry.GetStringValue` returns `ERROR_FILE_NOT_FOUND` for missing values — treat that as "use default", not as a real error.

**Deliverable:** unit tests that write a `Settings`, read it back, and verify equality. Run them on Windows; they won't work on Linux because of DPAPI.

---

## Phase 3 — ntfy client

**Objective:** A `Client` that posts a notification to ntfy with auth. Single attempt, no retries.

1. `internal/ntfyclient/client.go`:
   ```go
   type Client struct {
       http   *http.Client
       server string
       topic  string
       auth   func(*http.Request)  // closure based on AuthMode
   }

   type Message struct {
       Title    string
       Body     string
       Priority int
       Tags     []string
   }
   ```
2. POST to `{server}/{url-encoded topic}` with `Body` as the request body (`text/plain; charset=utf-8`). Set headers per ntfy's HTTP API: `Title`, `Priority` (string `"1"`–`"5"`), `Tags` (comma-separated).
3. Auth closures:
   - `none`: no-op.
   - `basic`: `req.SetBasicAuth(user, pass)`.
   - `token`: `req.Header.Set("Authorization", "Bearer " + token)`.
4. `http.Client` with `Timeout: 10 * time.Second` and a `User-Agent` of `login2ntfy/<version>`.
5. **No retries.** A single attempt. Any failure (network error, timeout, non-2xx HTTP status) is returned to the caller as an error. The notifier drops it.
6. Respect `context.Context` cancellation so shutdown isn't blocked on a hanging request.

**Gotchas:**
- URL-encode the topic; ntfy treats some characters specially in the path.
- Self-hosted ntfy instances sometimes use self-signed certificates. Default to validating certs; only consider an `InsecureSkipVerify` toggle if you actually need it, and don't expose it in the UI by default.
- The test button shows the error string in a `MsgBox`. Make sure those strings never include the password or token.

**Deliverable:** unit tests using `httptest.NewServer` for success (200), 401, 500, and timeout. Each non-success case returns an error; verify there is no retry behavior.

---

## Phase 4 — Session event detection

**Objective:** A goroutine that owns a hidden window, receives `WM_WTSSESSION_CHANGE`, and emits events on a Go channel.

This is the trickiest phase. Read it carefully.

1. `internal/session/session_windows.go`:
   ```go
   type Event struct {
       Kind      string    // "logon" | "unlock" | "rdp_connect" | "rdp_disconnect"
       SessionID uint32
       When      time.Time
   }
   ```
2. Constants you'll need (from `wtsapi32.h` and `winuser.h`):
   - `WM_WTSSESSION_CHANGE = 0x02B1`
   - `WTS_CONSOLE_CONNECT = 0x1`
   - `WTS_CONSOLE_DISCONNECT = 0x2`
   - `WTS_REMOTE_CONNECT = 0x3`
   - `WTS_REMOTE_DISCONNECT = 0x4`
   - `WTS_SESSION_LOGON = 0x5`
   - `WTS_SESSION_LOGOFF = 0x6`
   - `WTS_SESSION_LOCK = 0x7`
   - `WTS_SESSION_UNLOCK = 0x8`
   - `NOTIFY_FOR_THIS_SESSION = 0`
   - `HWND_MESSAGE = ^uintptr(2)` (i.e. `-3` cast to `uintptr`)
3. In the goroutine:
   a. Call `runtime.LockOSThread()` immediately and don't unlock until the goroutine exits.
   b. `RegisterClassExW` with a class name like `"login2ntfy_session_wnd"` and a `WndProc` callback built via `syscall.NewCallback`.
   c. `CreateWindowExW(0, classAtom, "login2ntfy", 0, 0, 0, 0, 0, HWND_MESSAGE, 0, hInstance, 0)`.
   d. Call `WTSRegisterSessionNotification(hwnd, NOTIFY_FOR_THIS_SESSION)` from `wtsapi32.dll`.
   e. Run the message loop: `GetMessageW` → `TranslateMessage` → `DispatchMessageW`.
4. `WndProc` signature: `func(hwnd uintptr, msg uint32, wparam, lparam uintptr) uintptr`. On `WM_WTSSESSION_CHANGE`, the event code is in `wparam` and the session ID is in `lparam`. Map the code to an `Event.Kind`; ignore codes you don't care about (logoff, console connect/disconnect, lock). Push to the channel. Return `DefWindowProcW(...)` for everything else.
5. Channel must be buffered (capacity 16). If it's full, drop. The WndProc must never block the UI thread of the watcher.
6. Clean shutdown: a separate "stop" mechanism (e.g. `PostMessageW(hwnd, WM_CLOSE, 0, 0)` from another goroutine). On `WM_CLOSE`, call `WTSUnregisterSessionNotification`, `DestroyWindow`, then `PostQuitMessage(0)`.

**The "first login after boot" problem.** The app is launched by the Run key *after* the user has already logged in, so it never sees `WTS_SESSION_LOGON` for that login. Solution:

- On startup, call `WTSQuerySessionInformation(WTS_CURRENT_SERVER_HANDLE, WTS_CURRENT_SESSION, WTSSessionInfo, ...)` to get a `WTSINFOW`. The `CurrentTime - LogonTime` delta tells you how long the user has been logged in.
- If the delta is under 60 seconds, treat startup as a logon and inject a synthetic logon event onto the channel.
- This correctly handles "user just rebooted" without false-positiving when the user simply restarts the app from the tray five minutes later.

**Cooldown enforcement** lives in the notifier (Phase 5), not the watcher. The watcher emits every event; the notifier decides whether to suppress.

**Deliverable:** a runnable harness that prints events to stdout when you lock/unlock or RDP in.

---

## Phase 5 — Notification orchestration

**Objective:** Glue session events to ntfy messages, applying a global cooldown.

1. `internal/notifier/notifier.go` exposes `Run(ctx, eventCh, settingsAccessor, client)`.
2. State held by the notifier:
   - `lastSent time.Time` — the time of the last *successful* notification send. Zero value means "no notification has ever been sent."
3. For each event from the channel:
   - Read the current settings via the RWMutex-protected accessor.
   - Check the relevant `Notify*` flag; skip if disabled.
   - **Cooldown check:** if `CooldownMinutes > 0` and `time.Since(lastSent) < time.Duration(CooldownMinutes) * time.Minute`, skip silently. `CooldownMinutes == 0` disables the cooldown.
   - Compose a `Message` (rules below).
   - Call `client.Send(ctx, msg)`.
   - **Update `lastSent = time.Now()` only when the send succeeds.** A failed send does not start the cooldown — the next event still gets a fresh attempt, matching the tooltip wording ("After a notification, another one will not be sent…").
   - On failure, drop. No log, no retry, no UI feedback.
4. Message composition rules:
   - **Title:** `"login2ntfy: <Event>"`, e.g. `"login2ntfy: Logon"`.
   - **Body** is plain text, one field per line:
     ```
     Event: Logon
     User:  DOMAIN\username
     Host:  MACHINE-NAME
     Time:  2026-05-25T14:32:11-07:00
     ```
   - For RDP events, append `Remote: <IP>` when available. Get the client address via `WTSQuerySessionInformation(..., WTSClientAddress, ...)`.
   - For the user, use `GetUserNameExW` (NameSamCompatible) for the domain-qualified form.
   - For the hostname, use `os.Hostname()` and refresh it each notification (someone may rename the machine).
   - For the timestamp, use `time.Now().Format(time.RFC3339)`.
5. Optional ntfy header fields:
   - **Priority:** from settings.
   - **Tags:** map event kinds to emoji tags (e.g. `key` for logon, `unlock` for unlock, `desktop_computer` for RDP). ntfy renders these as icons.

**Settings reload.** The settings dialog mutates the shared `*Settings` under its mutex. The notifier reads on every event via the accessor — no explicit "reload" event needed because reads are cheap and per-event.

**Deliverable:** notifier can be driven from a fake event channel in tests, sending to an `httptest` ntfy stand-in.

---

## Phase 6 — Tray icon

**Objective:** Persistent tray icon with a right-click menu.

Walk has its own `NotifyIcon` — no separate systray library needed.

1. Create a hidden `walk.MainWindow` to act as the parent for the `NotifyIcon`. Set `Visible = false`.
2. Load the icon from the embedded resource: `walk.Resources.Icon(2)` (or whatever ID `go-winres` assigned), or `walk.NewIconFromFile` as a fallback for development.
3. Menu items, in order:
   - `Send test notification` — pushes a synthetic event onto the dispatch channel.
   - `Settings…` — opens the settings dialog. Disabled while one is already open.
   - Separator.
   - `Exit` — sends a stop signal, then `walk.App().Exit(0)`.
4. Tooltip: `"login2ntfy"`.
5. Double-click on the icon should open settings (same as the menu item).

**Note:** the "Send test" path **bypasses the cooldown** (it should always send when the user explicitly asks). The cleanest way is to use a separate code path in the notifier — e.g. an internal `SendTest(msg)` method that calls the client directly without consulting or updating `lastSent`.

**Deliverable:** the app shows a tray icon with a working menu; "Send test notification" lands at your ntfy server.

---

## Phase 7 — Settings window

**Objective:** A Walk dialog that edits and persists `Settings`, with live validation and a working test button.

1. Use Walk's declarative API (`walk/declarative`, conventionally imported as `.` for terseness).
2. Layout (a `Dialog` with a `VBox`):
   - **Server URL** — `LineEdit`, validator requires `http://` or `https://`.
   - **Topic** — `LineEdit`, required, no spaces.
   - **Authentication** — `ComboBox` with `None`, `Basic`, `Token`.
   - **Username** / **Password** — `LineEdit`s, password masked. Enabled only when Auth = Basic.
   - **Token** — `LineEdit`, masked. Enabled only when Auth = Token.
   - **GroupBox "Notify on":** checkboxes for Logon, Unlock, RDP.
   - **Priority** — `NumberEdit` (1–5).
   - **Cooldown (minutes)** — `NumberEdit`, range 0–60, default 5. ToolTip: `"After a notification, another one will not be sent, even for new events, until the cooldown period has passed."` Set this via the `ToolTipText` property on the `NumberEdit` declarative.
   - **Start with Windows** — `CheckBox`.
   - **Button row:** `Send test`, spacer, `OK`, `Cancel`.
3. Hook the ComboBox `CurrentIndexChanged` to toggle the auth-field group enabled/disabled.
4. The `Send test` button:
   - Snapshots the current form into a temporary `Settings`.
   - Builds an `ntfyclient.Client` from that snapshot.
   - Calls `Send(ctx, testMsg)` on a background goroutine — do NOT block the UI thread.
   - Reports the outcome via `walk.MsgBox`: success or the error string.
   - Like the tray-menu test, this bypasses the cooldown.
5. `OK`:
   - Validate (server URL parses, topic non-empty, credentials present for chosen auth mode, cooldown in range).
   - Save to registry via `config.Save`.
   - Apply autostart change (Phase 8).
   - Mutate the shared `*Settings` under the RWMutex so the notifier sees the new values on the next event.
6. `Cancel`: discard and close.
7. **First-run behavior:** if `Settings.Server` is empty at app startup, open the settings dialog automatically. If the user cancels, the tray icon still works but no notifications fire (server unset → notifier skips sends in any case — guard for this).

**Gotchas:**
- HiDPI needs `PerMonitorV2` DPI awareness in the manifest (Phase 1).
- Don't reuse a closed `Dialog`; create a new one each time settings are opened.
- Password field uses `LineEdit{ PasswordMode: true, ... }`.

**Deliverable:** opening Settings, editing, saving, reopening shows what you saved. Test button works in both success and failure modes.

---

## Phase 8 — Autostart toggle

**Objective:** Honor the `Autostart` setting by writing to `HKCU\…\Run`.

1. `internal/autostart/autostart_windows.go`:
   ```go
   func Enable() error
   func Disable() error
   func IsEnabled() (bool, error)
   ```
2. Key: `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`, value name: `login2ntfy`, data: the full path to the current executable, **quoted**.
3. Get the current path with `os.Executable()` then `filepath.EvalSymlinks` to canonicalize.
4. On enable, always overwrite — this self-heals when the user moves the executable to a new folder and then re-opens settings.
5. On disable, `DeleteValue`; ignore `ERROR_FILE_NOT_FOUND`.
6. On every startup, if `Settings.Autostart` is true but the Run-key value points to a different path, silently update it. This is the "portable app got moved" case.

**Deliverable:** toggling the checkbox in Settings is reflected in `regedit` and survives reboot.

---

## Phase 9 — Main lifecycle, threading, single instance

**Objective:** Tie everything together with predictable startup and shutdown.

1. `cmd/login2ntfy/main.go` flow:
   ```
   - runtime.LockOSThread()             // main thread = UI thread
   - parse minimal flags (--settings to force opening settings; --test to send one and exit)
   - acquire single-instance mutex; if already held, exit silently
   - load settings; if Server empty, queue "open settings on UI start"
   - create ctx, cancel := context.WithCancel(context.Background())
   - launch session goroutine → returns eventCh
   - launch notifier goroutine consuming eventCh
   - check WTSSessionInfo for recent-logon detection; inject a synthetic logon event if applicable
   - build tray icon (Walk MainWindow + NotifyIcon)
   - run Walk message loop (blocks)
   - on exit: cancel ctx, send stop to session goroutine, wait briefly, release mutex, return
   ```
2. **Single-instance** via `CreateMutexW` with name `Local\login2ntfy.singleinstance`. Use the `Local\` prefix (per-session). If `GetLastError() == ERROR_ALREADY_EXISTS`, exit. Don't release the handle — let process exit do it.
3. **Panic safety:** wrap each goroutine's body in a deferred `recover()`. Recovery is silent — the affected subsystem stops, the app keeps running. With no logging, the user notices via missing notifications; the test button is the on-demand health check.
4. **Settings sharing:** keep a `*config.Settings` behind a `sync.RWMutex` shared by the settings dialog (writer) and the notifier (reader on every event). No need for a reload channel — reads are cheap.

**Deliverable:** the app starts, idles, sends notifications, and exits cleanly via the tray menu or Task Manager.

---

## Phase 10 — Build and packaging

**Objective:** Produce a single, portable `login2ntfy.exe` with the icon embedded.

1. Generate `.syso` resource files via `go-winres make` from `winres/winres.json` (icon, manifest, version info, file description).
2. Build:
   ```
   set CGO_ENABLED=0
   go build -trimpath -ldflags "-H windowsgui -s -w -X main.version=<tag>" -o login2ntfy.exe ./cmd/login2ntfy
   ```
   - `-trimpath` strips local paths from the binary.
   - `-s -w` strips debug info to reduce binary size.
   - `-H windowsgui` is mandatory — without it, a console window appears at launch.
3. Verify on a clean Windows VM with no Go toolchain: copy the `.exe` to `C:\Tools\login2ntfy\`, run it, configure it, reboot, confirm notification on next login.
4. Distribute as the bare `.exe`. The user drops it into any folder and runs it.

5. Write a Github Action (manually triggered) to build `login2ntfy.exe` and save as a downloadable artifact.

Note: an unsigned binary will trigger a SmartScreen "Windows protected your PC" warning on first launch on a fresh machine. That's expected and consistent with the no-signing decision; the user has to click "More info" → "Run anyway" once per machine.

**Deliverables:** 

1. one `.exe` you can drop into any folder and run.
2. A Github Action to build the `.exe`
---

## Phase 11 — Testing

**Objective:** Enough automated coverage to trust refactors, plus a manual checklist for the parts that can't be automated.

**Unit tests (Windows-only because of DPAPI and registry):**

- `config`: write → read → assert equality. DPAPI round-trip for password and token. "Missing key returns defaults" path. Verify `CooldownMinutes` default of 5.
- `ntfyclient`: spin up `httptest.NewServer`. Test 200, 401, 500, and timeout. Verify errors propagate and **no retry occurs**. Verify each auth mode sets `Authorization` correctly.
- `notifier`:
  - Disabled event types are skipped.
  - First event after startup always sends.
  - Two events within the cooldown window: first sends, second is suppressed — **regardless of event kind** (logon followed by unlock within cooldown ⇒ only the logon fires).
  - Event after the cooldown window: sends again.
  - `CooldownMinutes = 0`: every event sends, no suppression.
  - A failed send does **not** start the cooldown (the next event still gets a fresh attempt).
  - `SendTest` ignores the cooldown and does not update `lastSent`.
- `autostart`: enable → assert registry value → disable → assert removed. "Self-heal stale path" path.

**Manual test checklist:**

1. Fresh first run (no registry key): settings dialog opens automatically.
2. Save valid settings → tray icon appears → test notification works.
3. Lock screen, unlock → notification fires.
4. Lock + unlock again within cooldown window → no second notification.
5. Lock + unlock after cooldown window → notification fires.
6. Unlock, then RDP-in within cooldown window → only the unlock notification fires (cooldown is global).
7. Log off, log back on → notification fires (via Run key + recent-logon detection).
8. Reboot → notification fires when you log in.
9. RDP from another machine → connect and disconnect notifications fire with the remote IP (subject to the cooldown for the second one).
10. Disable Unlock notifications → lock/unlock no longer notifies.
11. Set `CooldownMinutes = 0` → every event notifies.
12. Disable autostart → reboot → app does not start.
13. Move the `.exe` to a different folder, run it, enable autostart → reboot → still works from the new path.
14. Disconnect the network, lock/unlock → nothing sent, app stays responsive, no crash, no popup. Cooldown timer not started.
15. Bad credentials → test button shows the 401 message; real notifications silently fail to arrive.
16. Run two copies → second exits silently.
17. Right-click → Exit → process actually exits (Task Manager check).
18. Run under a standard (non-admin) Windows account → everything still works (the design depends on no admin rights).

---

## Phase 12 — Hardening checklist

Things to verify once it works end-to-end:

- No goroutine leaks on settings save/reload (run `go test -race` and check pprof over a long manual session).
- No window-class registration leak on settings reopen.
- The hidden message-only window survives a Walk dialog being opened and closed.
- The mutex is released on crash (Windows kernel mutex behavior, but verify).
- Settings dialog clears plaintext credentials from `LineEdit` text on close.
- Timestamps in the notification body use RFC3339 with timezone offset, never ambiguous local-format strings.
- The recent-logon-on-startup check correctly suppresses notifications when the user just restarts the app (kill and relaunch five minutes after logon — no notification should fire).
- Cooldown state survives settings dialog open/close (opening settings must not reset `lastSent`).
- A failed send does not start the cooldown.
- Test button and tray-menu test do not affect the cooldown timer.

---

## Phase 13 — Optional polish

Not required, but worth considering once v1 is stable:

- A "test connection" path that does a `GET {server}/v1/health` instead of POSTing an actual notification (less noisy on the phone).
- Custom Go-template message body in settings (`text/template`), defaulting to the canonical layout.
- Honor `HTTPS_PROXY` / `HTTP_PROXY` env vars (Go's default transport already does — verify, don't override).
- A "Send test" item in the tray menu in addition to the settings dialog, for spot checks without opening Settings.
- Localization / `winres` translations of the UI labels.

---

## Cross-cutting principles for the developer

A few things that, if missed early, become expensive later:

- **Lock the OS thread anywhere you talk to Win32.** Walk's main loop, the session-watcher goroutine, and any `CoInitialize`-touching code must all be on a locked OS thread. Goroutine migration silently breaks Win32 APIs.
- **`syscall.NewCallback` retains the callback for the process lifetime.** Don't create one per dialog open — create it once and reuse.
- **Never block the UI thread on a network call.** All ntfy sends happen on the notifier goroutine; the test button dispatches on a fresh goroutine.
- **Don't surface a feature in Settings until the underlying code handles it correctly.** It's easier to delete a code path than to explain a half-working checkbox.
- **Defaults should make the app safe on first run.** Empty server = no sends, no errors, idle tray icon. The user has to opt in by configuring it.
- **No logging means the test button matters.** It's the only diagnostic the user has. Make sure its error messages are accurate and don't include secrets.
