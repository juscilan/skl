# send-click

A small macOS CLI that finds a button on screen by its **text label** and clicks it for you — over and over, until you stop it.

It never needs you to position the cursor. `send-click` locates the button in two ways:

1. **Accessibility (primary)** — walks the macOS Accessibility tree of every on-screen app, finds the element whose title/label matches, and presses it directly. This is precise and does not move your mouse.
2. **OCR (fallback)** — if Accessibility cannot find it, captures the screen and uses Apple's Vision framework to read the text, then clicks the matching spot with a synthetic mouse event.

Built for automating repetitive dialogs (e.g. the `Confirmar` and `Adicionar aos` buttons that keep showing up), but works with any visible, text-labelled button. Several target labels can be watched at once; each one is found and clicked with the same Accessibility-then-OCR scheme. When no target is visible it closes message boxes by clicking their X button, then slowly scrolls the page and keeps looking — forever, until you stop it.



## Buiding
go build -o sk .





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
# Click every "Confirmar" and "Adicionar aos" button that appears,
# every 500ms, forever (the two labels are the defaults)
./send-click

# Watch a different single label, click once, then exit
./send-click -title "Confirmar pedido" -count 1

# Watch several labels: repeat -title once per label
./send-click -title "Adicionar aos" -title "Confirmar"

# Use a different label for the message box X button
./send-click -close-title "×"

# Disable closing message boxes and only scroll/click targets
./send-click -close=false

# Wait 5s before starting, then click once per second
./send-click -title "OK" -delay 5 -interval 1s
```

Stop at any time with `Ctrl+C`.

When none of the target buttons is on screen, `send-click` first looks for a message box X button (`X`, `Fechar` or `Close`) inside the page/dialog and clicks it if present. Otherwise it scrolls the matching browser window down slowly, a little at a time, then checks again — the cycle repeats forever. It prints `scrolling slowly, looking for action buttons...` once, then clicks automatically as soon as a button shows up (and scrolls again afterwards).

### Flags

| Flag | Type | Default | Description |
| --- | --- | --- | --- |
| `-title` | string (repeatable) | `Confirmar`, `Adicionar aos` | Text/title of a button to click. Repeat the flag to watch several labels. Using it once replaces the defaults. Matched case-insensitively (exact match first, then substring); OCR also accepts a label elided with `...` by the page's CSS. |
| `-close` | bool | `true` | Close message boxes by clicking their X button when no target button is visible. |
| `-close-title` | string (repeatable) | `X`, `Fechar`, `Close` | Text of the close/X button. Accessibility tries every label; the OCR fallback uses the first one. Using the flag once replaces the defaults. |
| `-domain` | string | `facebook.com` | Only click inside browser windows whose active page matches this domain (empty `""` matches any window). |
| `-count` | int | `0` | Stop after N clicks (target buttons or message-box X buttons). `0` runs forever (scrolling between clicks). |
| `-delay` | int | `1` | Seconds to wait before starting. |
| `-interval` | duration | `500ms` | How often to check for the button (e.g. `250ms`, `500ms`, `1s`). |
| `-debug` | bool | `false` | Print Accessibility matches and every OCR string on screen (with coordinates), then exit **without clicking**. |

## Debugging

If the tool keeps scrolling without clicking, the label it sees on screen does not match any `-title`. Run debug mode with the button visible:

```sh
./send-click -debug
```

Debug mode reports Accessibility matches for every target label and then dumps all OCR text on screen.

The output shows:

- `AX ... title="..."` — matching Accessibility elements and whether they are pressable.
- `OCR (x,y) "..."` — every piece of text detected on the main display and its screen position.

Use whatever string the button actually renders and pass it to `-title`. Matching tries an exact (case-insensitive) match first, then a substring, so a distinctive fragment (e.g. `Confirm`) works too — but an exact label is safest.

## How it works

- Enumerates on-screen windows with `CGWindowListCopyWindowInfo` to get candidate app PIDs.
- For each app, builds its Accessibility tree (`AXUIElement`) and walks it (depth- and budget-limited) looking for an element whose `AXTitle`, `AXDescription`, `AXValue`, `AXHelp`, `AXIdentifier` or `AXLabel` matches the target text.
- To avoid pressing the wrong thing, only **button-like** controls are accepted (`AXButton`, `AXLink`, `AXMenuItem`, `AXPopUpButton`, `AXMenuButton`, `AXToggleButton`) — this prevents matching stray text (terminal output, logs) or browser tabs whose long titles merely contain the word. Exact matches are tried before substring matches. When the text lives inside a button, it walks up to the nearest pressable button-like ancestor and performs `AXPress`.
- If nothing is found, it captures the main display, runs `VNRecognizeTextRequest` (Vision), and clicks the center of the matching text box using `CGEvent` mouse events, restoring your original cursor position afterwards.
- Close/X buttons are searched only inside dialogs, sheets and pages on `-domain` (never in window chrome), with exact label matching; the OCR fallback uses the first `-close-title` and requires the whole recognized string to be that label.
- When idle, it posts several small, spaced scroll-wheel events at the center of the matching window (slow scroll down), then checks for buttons again; the cursor is restored afterwards.
- Chromium/Electron apps are nudged with `AXEnhancedUserInterface` and `AXManualAccessibility` so their accessibility tree is built.
- Acquires an IOKit `PreventUserIdleDisplaySleep` power assertion while running so the display does not sleep or enter the screensaver.

> Note: the OCR fallback captures the **main display only**. Accessibility covers all displays.

## Troubleshooting

- **"Accessibility permission missing"** — add your terminal in System Settings → Privacy & Security → Accessibility, then reopen the terminal.
- **"screen capture is unavailable"** — grant Screen Recording to your terminal, then reopen it.
- **It keeps scrolling but the button is visible** — run `-debug` and use the exact OCR/AX text (see [Debugging](#debugging)).
- **It clicks the wrong thing** — use a more specific `-title`; an exact label is preferred over substring matches.
- **It closes the wrong thing with the X** — use `-close-title` with the exact label shown by `-debug`, or disable it with `-close=false`.

## Credits

Made by [juscilan.com](https://juscilan.com).

## License

MIT
# sdk2
