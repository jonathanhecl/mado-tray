<p align="center">
  <img src="build/appicon.png" width="128" alt="Mado-Tray logo">
</p>

# Mado-Tray

Mado-Tray is a startup process manager for macOS. It lives in the menu bar, lets you enable or disable scripts from a compact panel, and opens each process in a visible Terminal.app window so you can inspect it, stop it with `Ctrl+C`, or interact with it manually.

The name comes from **mado** (窓, “window” in Japanese). The app icon and menu bar symbol use a **shoji**-style window.

Built with Go, Wails, and a lightweight TypeScript frontend.

## Features

- Reads configuration from `~/Library/Application Support/mado-tray/config.json`.
- Automatically runs all scripts with `is_active: true` when the app starts.
- Opens processes in Terminal.app using AppleScript instead of hiding them in the background.
- Stops previous instances of a process before re-running or hot-reloading it.
- Detects live running status via open Terminal.app tabs, with process-detection fallback if tab queries fail.
- Supports **per-script hot reload** (watches modified scripts/binaries every 10s, handles macOS signing/permissions, auto-recovers failed restarts, and notifies the UI).
- Lets you create, edit, delete, enable, or disable processes from the UI.
- Separate **Path** and **Arguments** fields, plus a native file picker to choose scripts or executables.
- Includes a **Run now** button to launch any process manually.
- Displays stamped build metadata (`version`, `commit`, `build_date`) in the footer and **Options** modal.
- Dark, minimalist UI with a fixed title bar (`MadoTray`, reload, options, close).
- Supports English and Spanish; language lives in the **Options** modal (⚙).
- Includes an **Open at macOS startup** switch inside Options to register or remove `Mado-Tray.app` from login items.
- Uses a frameless floating panel controlled from the menu bar.
- Keeps a persistent menu bar icon (shoji window) with **Show** and **Exit Mado-Tray** actions.
- Closing the panel with `×` hides the app; use **Exit Mado-Tray** to quit completely.
- Uses a single-instance lock: opening Mado-Tray again shows the existing window without running startup scripts again.
- Includes `LSUIElement` in `build/darwin/Info.plist` so the packaged app does not appear in the Dock.

## Requirements

- macOS.
- Go 1.23 or newer.
- Node.js 20 or newer recommended.
- Wails CLI v2.

Install Wails if you do not have it:

```sh
go install github.com/wailsapp/wails/v2/cmd/wails@latest
```

Check your environment:

```sh
wails doctor
```

## Development

Install dependencies:

```sh
npm install
go mod tidy
```

Run the app in development mode:

```sh
wails dev
```

In development mode, the **Open at macOS startup** option may show a message indicating that there is no final `.app` bundle yet. That control is intended to work from the packaged app.

Test the packaged `.app` locally with visible logs (including hot-reload output):

```sh
./run.sh           # Stops any previous instance and runs in the foreground
./run.sh --build   # Rebuilds with build.sh (stamping version info), then runs
./run.sh --open    # Launches detached via `open` (no terminal logs)
```

Run Go unit tests:

```sh
go test ./...
```

## Process Configuration

You can manage processes from the UI:

1. Press **Add process**.
2. Fill in **Name**, **Path**, and optionally **Arguments**.
3. Use **Browse** to pick a script or executable from the system file dialog.
4. Enable **Active on startup** if you want it to run when Mado-Tray opens.
5. Enable **Hot reload** if you want Mado-Tray to restart the process when its file changes (also toggleable directly on each process card).
6. Save the process.
7. Use **Edit** or **Delete** on each process whenever you need to change it.

The configuration also lives as an editable JSON file at (resolved via Go's `os.UserConfigDir()`):

```text
~/Library/Application Support/mado-tray/config.json
```

If the file does not exist, Mado-Tray creates it with an initial example:

```json
{
  "scripts": [
    {
      "id": "example",
      "name": "Example script",
      "path": "/path/to/your/script.sh",
      "is_active": false
    }
  ]
}
```

Fields:

| Field | Description |
|-------|-------------|
| `id` | Unique process identifier. |
| `name` | Display name in the UI. |
| `path` | Absolute path to the script or executable. |
| `args` | Optional arguments passed to the command (for example `--port 3000`). |
| `is_active` | When `true`, Mado-Tray opens it automatically on startup. |
| `hot_reload` | When `true`, restarts the process automatically when its file changes on disk. |

Real example:

```json
{
  "scripts": [
    {
      "id": "api-local",
      "name": "API local",
      "path": "/Users/your_user/Projects/api/start.sh",
      "args": "--port 3000",
      "is_active": true,
      "hot_reload": true
    },
    {
      "id": "worker",
      "name": "Worker",
      "path": "/Users/your_user/Projects/worker/run.sh",
      "args": "",
      "is_active": false,
      "hot_reload": false
    }
  ]
}
```

Backward compatibility on load:

- Legacy top-level JSON arrays (`[ ... ]`) are supported automatically.
- Legacy global `"hot_reload": true` configs are migrated to each script entry.
- Older configs that stored arguments inside `path` are split into `path` and `args` automatically.

The script must have executable permissions:

```sh
chmod +x /Users/your_user/Projects/api/start.sh
```

## Language

The interface starts in English by default. If the system reports Spanish, Mado-Tray uses Spanish automatically.

Open **Options** (⚙ in the title bar) and choose **ES** or **EN**. The preference is stored locally in Wails' embedded browser and persists across sessions.

## macOS Startup

From the UI, open **Options** (⚙) and use the **Open at macOS startup** switch.

When enabled, Mado-Tray registers the current `.app` as a macOS login item using `System Events`. When disabled, it removes that login item.

When macOS starts and launches Mado-Tray as a login item, the app starts hidden and still runs every active process.

The menu bar icon stays visible while Mado-Tray is running. Use **Show** to restore the panel and **Exit Mado-Tray** to close the app.

If Mado-Tray is already running and you open it again, the existing instance becomes visible and startup scripts are not launched a second time.

For this to work correctly:

1. Build the app.
2. Move `Mado-Tray.app` to `/Applications` or another stable folder.
3. Open that packaged app.
4. Open **Options** and enable **Open at macOS startup**.

If you move the `.app` after registering it, disable and enable the switch again.

## Hot Reload

Hot reload is configured **per process** using the **Hot reload** toggle on each process card or inside the **Add / Edit process** form.

When enabled for a process:

- Mado-Tray polls the target script or binary every **10 seconds**.
- When a file change is detected, it waits for writes to stabilize on disk before restarting.
- Before launching updated executables on macOS, it strips extended attributes (`xattr -cr`), ad-hoc signs Mach-O binaries (`codesign`, leaving scripts untouched), ensures `+x` permissions, and refreshes the watcher baseline to avoid spurious reload loops.
- It stops previous instances of the process, closes its active Terminal.app console, and restarts it with the configured arguments.
- If a restart fails, an automatic recovery loop retries every 10 seconds.
- If Terminal.app tab queries fail, status checks fall back to process detection and log watcher errors.
- The UI displays a notification when hot reload restarts a process.

## Build

Recommended local build script (stamps `Version`, `Commit`, and `BuildDate` via `-ldflags`, updates the `.app` timestamp for Finder, copies `scripts/fix-permissions.sh` alongside the bundle, and offers to launch the app):

```sh
./build.sh
```

The output is:

```text
build/bin/Mado-Tray.app
```

Alternative build commands:

```sh
npm run build:app   # Runs scripts/build-app.sh (npm install, go mod tidy, frontend build, wails build)
wails build         # Packaging step only (without stamped version ldflags)
```

### Installing on a Test Mac

`build.sh` copies `scripts/fix-permissions.sh` next to `Mado-Tray.app` inside `build/bin/`. On a test Mac, keep the script in the same folder as `Mado-Tray.app` and run or double-click it to:

1. Remove the Gatekeeper quarantine attribute.
2. Ensure execute permission on `Contents/MacOS/Mado-Tray`.
3. Copy `Mado-Tray.app` to `/Applications` (prompts for password).
4. Launch the installed app.

The app icon is generated from `build/appicon.png`. macOS may cache icons; if the bundle icon does not update immediately after a rebuild, move the `.app` or restart Finder.

The `build/darwin/Info.plist` template already includes:

```xml
<key>LSUIElement</key>
<true/>
```

This keeps Mado-Tray out of the Dock and makes it live primarily in the menu bar.

## Publishing on GitHub

Publish a release with:

```sh
./release.sh              # Interactive: suggests the next patch version as default
./release.sh v1.0.6       # Specify an explicit version (leading 'v' is optional)
./release.sh v1.0.6 -f    # Force/override an existing tag and GitHub release (--force)
```

Before running the pipeline, the script verifies the Git repository, clean working tree, current branch, GitHub `origin` remote, suggests the next patch tag (e.g. `v1.0.5` → `v1.0.6`), checks for existing local/remote tags, asks for `GITHUB_TOKEN` upfront (if not already set), and requests confirmation.

Then it runs 5 steps:

1. `[1/5]` Runs `go vet ./...` and `go test -count=1 ./...`.
2. `[2/5]` Installs frontend deps, builds frontend + `Mado-Tray.app` via Wails with stamped `-ldflags`, updates the bundle timestamp, and packages `releases/Mado-Tray-<version>.zip` with `ditto`.
3. `[3/5]` Creates an annotated git tag and pushes both the branch and tag to `origin` (rolling back the local tag if the push fails in non-force mode).
4. `[4/5]` Creates (or replaces with `--force`) the GitHub Release with `generate_release_notes: true`, automatically appending release notes and the **`Full Changelog:`** compare link between versions.
5. `[5/5]` Uploads the `.zip` asset and prints the release and download URLs.

## Structure

```text
.
├── app.go                 # Methods exposed to Wails
├── config.go              # config.json read/write logic & migrations
├── config_test.go         # Unit tests for config loading & persistence
├── hotreload.go           # Per-script hot reload watcher, signing & recovery
├── hotreload_test.go      # Unit tests for hot reload behavior
├── runner.go              # Visible execution in Terminal.app & process cleanup
├── runner_test.go         # Unit tests for runner & executable preparation
├── startup.go             # macOS login item support
├── version.go             # Build-time metadata (Version, Commit, BuildDate)
├── tray_darwin.m          # Menu bar icon and native menu
├── main.go                # Wails, window, and menu bar setup
├── build.sh               # Local build script (stamps version & copies helper)
├── run.sh                 # Local test runner with visible foreground logs
├── release.sh             # 5-step GitHub release automation script
├── scripts/
│   ├── build-app.sh       # Alternative build script (npm run build:app)
│   └── fix-permissions.sh # Helper to clear quarantine & install on test Macs
├── build/
│   ├── appicon.png        # App icon source (shoji window)
│   └── darwin/Info.plist
├── frontend/
│   ├── index.html
│   └── src/
│       ├── main.ts
│       └── style.css
└── wails.json
```

## Security Notes

Mado-Tray executes the paths defined in your JSON file. Use absolute paths, review scripts before enabling them, and avoid pointing to files downloaded from untrusted sources.
