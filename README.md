# login2ntfy

A Windows tray application that sends a push notification to a configurable
[ntfy](https://ntfy.sh) server whenever the current user logs in, unlocks the
screen, or starts/ends an RDP session.

- Portable, single `login2ntfy.exe`. No installer.
- Settings stored under `HKCU\Software\login2ntfy`. Passwords and tokens are
  DPAPI-encrypted.
- Per-user autostart via `HKCU\…\Run`.
- Single instance: launching a second copy exits silently.
- Configurable global cooldown (default 5 minutes) suppresses follow-up
  notifications of any kind until it expires.

## Quick start

1. Download `login2ntfy.exe` (or build from source — see below).
2. Drop it into any folder, e.g. `C:\Tools\login2ntfy\`.
3. Run it. On first launch the settings dialog opens automatically.
4. Fill in the server URL, topic, auth, and click **Send test** to verify the
   round trip. Click **OK** to save.

## Build from source

Requirements: Go 1.22+, Windows.

```pwsh
go install github.com/tc-hib/go-winres@latest
go run ./winres/genicon
go-winres make --in winres/winres.json --out cmd/login2ntfy/rsrc
go build -trimpath -ldflags "-H windowsgui -s -w" -o login2ntfy.exe ./cmd/login2ntfy
```

`-H windowsgui` suppresses the console window. Omitting it gives a console
window which can be handy for ad-hoc debugging.

## Tests

```pwsh
go test ./...
```

DPAPI- and registry-touching tests require Windows; they will not run on
Linux.

## Flags

- `--test`: send one test notification and exit (uses the configured server).
  Exits 0 on success, 1 on send failure, 2 if not configured.
- `--settings`: open the settings dialog on launch even when a server is
  already configured.
