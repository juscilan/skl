# send-click

A small macOS CLI that finds a button on screen by its **text label** and clicks it for you — over and over, until you stop it.

It never needs you to position the cursor. `send-click` locates the button in two ways:

1. **Accessibility (primary)** — walks the macOS Accessibility tree of every on-screen app, finds the element whose title/label matches, and presses it directly. This is precise and does not move your mouse.
2. **OCR (fallback)** — if Accessibility cannot find it, captures the screen and uses Apple's Vision framework to read the text, then clicks the matching spot with a synthetic mouse event.

Built for automating repetitive dialogs (e.g. a `Confirmar` button that keeps showing up), but works with any visible, text-labelled button.

## Requirements

- macOS (uses AppKit, Vision, CoreGraphics and ApplicationServices).
- Xcode Command Line Tools (for the C/Objective-C toolchain used by cgo): `xcode-select --install`.
- Go 1.24+.
- Two macOS permissions (see [Permissions](#permissions)).

## Install

### Prebuilt binaries

Prebuilt binaries are included in the repository:

| File | Architecture | For |
| --- | --- | --- |
| `send-click` | `arm64` | Apple Silicon (M1/M2/M3/M4) |
| `send-click-intel` | `x86_64` | Intel Macs |

Pick the one that matches your Mac (`uname -m` prints `arm64` or `x86_64`).

### Build from source

```sh
git clone <this-repo-url> send-click
cd send-click

# Apple Silicon (native)
go build -o send-click .

# Intel (cross-compile with cgo)
GOOS=darwin GOARCH=amd64 CGO_ENABLED=1 CC="clang -arch x86_64" \
  go build -o send-click-intel .
```

Each command produces a native Mach-O binary in the current directory. Verify with:

```sh
file send-click send-click-intel
```

To install it on your `PATH`:

```sh
sudo mv send-click /usr/local/bin/          # Apple Silicon
sudo mv send-click-intel /usr/local/bin/send-click   # Intel
```

## Permissions

`send-click` needs two permissions, granted to the **terminal app** you run it from (Terminal, iTerm, VS Code, etc.):

| Permission | Why | Where |
| --- | --- | --- |
| **Accessibility** | Read the UI tree and press buttons | System Settings → Privacy & Security → Accessibility |
| **Screen Recording** | Capture the screen for the OCR fallback | System Settings → Privacy & Security → Screen Recording |

After enabling them the first time, **quit and reopen the terminal** so the permission takes effect. On first launch, `send-click` will warn if either is missing and can trigger the Screen Recording prompt for you.

## Usage

```sh
# Click every "Confirmar" button that appears, every 2 seconds, forever
./send-click

# Match a different label, click once, then exit
./send-click -title "Confirmar pedido" -count 1

# Wait 5s before starting, then click once per second
./send-click -title "OK" -delay 5 -interval 1s
```

Stop at any time with `Ctrl+C`.

### Flags

| Flag | Type | Default | Description |
| --- | --- | --- | --- |
| `-title` | string | `Confirmar` | Text/title of the button to click. Matched case-insensitively as a substring. |
| `-count` | int | `0` | Stop after N clicks. `0` runs forever. |
| `-delay` | int | `2` | Seconds to wait before starting. |
| `-interval` | duration | `2s` | Delay between clicks (e.g. `500ms`, `1s`, `2s`). |
| `-debug` | bool | `false` | Print Accessibility matches and every OCR string on screen (with coordinates), then exit **without clicking**. |

## Debugging

If the tool prints `target button not found on screen yet, retrying...`, the label it sees on screen does not match `-title`. Run debug mode with the button visible:

```sh
./send-click -debug -title Confirmar
```

The output shows:

- `AX ... title="..."` — matching Accessibility elements and whether they are pressable.
- `OCR (x,y) "..."` — every piece of text detected on the main display and its screen position.

Use whatever string the button actually renders and pass it to `-title`. Because matching is a case-insensitive substring, a shorter, distinctive fragment (e.g. `Confirm`) usually works best.

## How it works

- Enumerates on-screen windows with `CGWindowListCopyWindowInfo` to get candidate app PIDs.
- For each app, builds its Accessibility tree (`AXUIElement`) and walks it (depth- and budget-limited) looking for an element whose `AXTitle`, `AXDescription`, `AXValue`, `AXHelp`, `AXIdentifier` or `AXLabel` contains the target text. If the match is a child of a button, it walks up to the nearest pressable ancestor and performs `AXPress`.
- If nothing is found, it captures the main display, runs `VNRecognizeTextRequest` (Vision), and clicks the center of the matching text box using `CGEvent` mouse events, restoring your original cursor position afterwards.
- Chromium/Electron apps are nudged with `AXEnhancedUserInterface` and `AXManualAccessibility` so their accessibility tree is built.

> Note: the OCR fallback captures the **main display only**. Accessibility covers all displays.

## Troubleshooting

- **"Accessibility permission missing"** — add your terminal in System Settings → Privacy & Security → Accessibility, then reopen the terminal.
- **"screen capture is unavailable"** — grant Screen Recording to your terminal, then reopen it.
- **It says "not found" but the button is visible** — run `-debug` and use the exact OCR/AX text (see [Debugging](#debugging)).
- **It clicks the wrong thing** — use a more specific `-title` and prefer Accessibility matches (they target the pressable button, not raw text).

## Credits

Made by [juscilan.com](https://juscilan.com).

## License

MIT
