# Octo-Goggles 🐙

**A tiny focus room for curious minds.** Octo-Goggles is a Pomodoro timer with a soft underwater-inspired interface, a task list, shared study rooms, live room chat, and personal focus streaks.

The application is now a Go-native server with its UI embedded into the binary. It uses the Go standard library only: no Python runtime, frontend build step, or third-party Go modules are required.

## Run locally

Requirements: Go 1.22 or newer.

```bash
go run ./cmd/octo-goggles
```

Open <http://localhost:8080>.

To build and run a standalone binary:

```bash
go build -trimpath -o octo-goggles ./cmd/octo-goggles
./octo-goggles
```

Configuration is intentionally small:

| Variable | Default | Purpose |
| --- | --- | --- |
| `PORT` | `8080` | HTTP listen port |
| `DATA_DIR` | `./data` | Directory for persistent user focus history |

On Windows PowerShell:

```powershell
$env:PORT = "8080"
$env:DATA_DIR = ".\\data"
go run ./cmd/octo-goggles
```

## Download a ready-to-run build

Every successful CI run publishes standalone binaries for Linux, Windows, and macOS (amd64 and arm64). Open the repository's **Actions** tab, select the latest successful **Go CI** run, and download the artifact for your operating system and architecture. Each artifact includes a SHA-256 checksum file.

Extract the artifact, then run `octo-goggles` (or `octo-goggles.exe` on Windows). It serves the app at <http://localhost:8080> by default. Set `PORT` or `DATA_DIR` to customize the listen port or data directory.

## The Octo-Goggles feel

- A custom octopus-in-goggles mascot and matching app mark.
- Warm paper surfaces, deep ocean ink, sea-glass teal, soft coral, and a little sea-glass green.
- A clear, animated timer ring with a mascot at its centre.
- Responsive three-column workspace that becomes a stacked mobile layout.
- Small details that stay out of the way: quiet borders, soft surfaces, compact controls, and reduced-motion support.

No remote fonts, icon kits, CSS frameworks, analytics, or external image requests are used. The interface and SVG artwork are served from the Go binary. The light palette is intentional; there is no dark or automatic-dark theme. The original timer, task, room, stats, notification, sound, quote, and clock-face controls are available again in the redesigned interface.

## Features

- Focus, short-break, and long-break timer with configurable durations and automatic transitions.
- Personal task planner with project tags (`#project`), focus-round estimates (`x2`), active-task sharing, a separate completed-task list, and optional automatic completion when an estimate is reached.
- Eight timer faces: Dial, Flip clock, Minimal, Kitchen timer, Digital, Hourglass, Rings, and Nixie.
- Timer settings for focus, short and long breaks, long-break interval, and optional automatic focus/break starts.
- Ambient scenes, a strictly light-only palette, sound styles, optional desktop notifications, quotes, and break ideas.
- Create a six-digit room or join one with an invite code/link; the same browser profile reuses its room membership across reconnects.
- Shared timer controls for the room host, with host handoff when a member leaves or times out.
- Live room presence and chat, plus a five-second per-member chat cooldown.
- Personal focus streaks, longest streak, daily and weekly totals, and a 28-day activity calendar. A focus period is credited to the people present when it starts.
- Responsive desktop, tablet, and mobile layouts. On small screens, Focus, Tasks, and Room become dedicated tabs.
- Keyboard shortcuts: `Space` to start/pause, `R` to reset, `N` to skip, and `S` to open settings. Shortcuts are disabled while typing in a form.

## How room updates work

The Go server uses Server-Sent Events (SSE) for live room snapshots and ordinary JSON endpoints for actions. This keeps the server dependency-free and works with standard reverse proxies. Browsers send a lightweight membership heartbeat every 15 seconds; inactive members expire after 65 seconds. Rejoining with the same browser profile reuses its membership, and the Leave room action removes it immediately rather than leaving an extra guest behind.

The timer is authoritative on the server while a room is active. In solo mode, the timer runs in the browser.

## API overview

| Method | Endpoint | Purpose |
| --- | --- | --- |
| `GET` | `/api/healthz` | Health check |
| `POST` | `/api/rooms` | Create a room |
| `POST` | `/api/rooms/{pin}/join` | Join a room |
| `GET` | `/api/rooms/{pin}` | Read the current room state |
| `GET` | `/api/rooms/{pin}/events` | Subscribe to room updates (SSE) |
| `POST` | `/api/rooms/{pin}/timer` | Host timer actions |
| `POST` | `/api/rooms/{pin}/chat` | Send a room message |
| `POST` | `/api/rooms/{pin}/members/{memberID}/task` | Update a member's shared task |
| `POST` | `/api/rooms/{pin}/members/{memberID}/name` | Update a display name |
| `POST` | `/api/rooms/{pin}/members/{memberID}/heartbeat` | Keep room membership alive |
| `GET` | `/api/me/{uid}` | Read personal focus statistics |

## Docker

To run the published multi-architecture image after a version tag is pushed:

```bash
docker pull ghcr.io/2kfi/octo-goggles-pomodoro:latest
docker run --rm -p 8080:8080 -v octo-goggles-data:/data ghcr.io/2kfi/octo-goggles-pomodoro:latest
```

Or build it locally:

```bash
docker build -t octo-goggles .
docker run --rm -p 8080:8080 -v octo-goggles-data:/data octo-goggles
```

Persist `/data` between container recreations to keep focus history. Put the service behind an HTTPS reverse proxy for public use; browser invite-link clipboard access and other secure-context features require HTTPS on most browsers.

## Data and deployment notes

- `users.json` is written atomically under `DATA_DIR` and stores display names plus aggregate daily focus history.
- Tasks and the browser profile ID live in local storage. Clearing browser storage creates a new profile ID, so previous focus history will no longer be associated with that browser.
- Active rooms, presence, and chat are in memory. Restarting the server clears active rooms; this is a lightweight study-room service, not a durable meeting platform.
- The browser-generated profile ID is a convenience identifier, **not account authentication**. Anyone with a room code can join. Do not put sensitive information in room chat or tasks.
- For a larger public deployment, add authenticated accounts, durable room storage, per-IP request limits, and shared coordination before running multiple server replicas.

## Development

```bash
gofmt -w ./cmd ./internal
go test -race ./...
go vet ./...
go build ./cmd/octo-goggles
```

The tests cover the focus cycle, timer transitions, streak accounting, room creation/joining, and host authorization.
