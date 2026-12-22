# Pomodoro Focus

A shared Pomodoro study room with a personal task list, room chat, live “working now” tasks, focus streaks, stats, and eight timer faces. The interface now uses a warmer, more restrained visual system informed by the supplied public-site design audit.

## Run locally

Python 3.10+ is recommended.

```bash
python -m venv .venv
source .venv/bin/activate       # Windows: .venv\Scripts\activate
pip install -r requirements.txt
uvicorn main:app --host 0.0.0.0 --port 8000
```

Open <http://127.0.0.1:8000>. Use the **Copy invite link** action in the Room panel to invite other people to the same room. For a public deployment, put the app behind HTTPS; browser notifications and clipboard access require a secure context in most browsers.

## Included

- Shared Pomodoro, short-break, and long-break timer, controlled by the room host.
- Room membership, chat, member avatars, active streak indicators, and the current task each person has shared.
- Local task planning (`#project` and `x2` estimates) with only the top “Up now” task shared; optional estimate-based completion and a completed-task area.
- Profile display-name editing.
- Personal focus history, daily/weekly totals, longest streak, and monthly streak calendar.
- Eight clock styles: Dial, Flip clock, Minimal, Kitchen timer, Digital, Hourglass, Rings, and Nixie.
- Ambient scenes, dark/light/automatic themes, monochrome inline SVG controls, sound options, optional desktop notifications, keyboard shortcuts, quotes, and break ideas.

## Visual design refresh

The latest refresh applies the design audit's broad design language to this app without copying or embedding the reference site's source CSS or JavaScript:

- Warm ivory/brown neutral surfaces in light mode, with a matching deep-brown dark palette.
- Restrained tomato-red focus accent, green short-break accent, and blue long-break accent.
- A clearer timer hierarchy, a softer circular dial, compact mode tabs, and consistent glass/surface treatments.
- Display and UI font stacks based on the audit's Bricolage Grotesque and Geist families, with local system fallbacks.
- No remote font stylesheet dependency; the app remains usable without contacting a third-party font service. The audit contained font references, not font binaries, so those font files are not bundled in this build.

The existing timer state, room synchronization, tasks, stats, clock faces, and settings behavior are preserved.

## How streaks work

A streak day is earned by completing one full focus period. The server uses the **Asia/Amman** calendar day. For a shared Pomodoro, only users who were connected when that focus period started are credited; a person joining halfway through will not receive completion credit for that period.

## Data and deployment notes

- `users.json` is created at runtime and stores display names and aggregate daily focus history. It is excluded from version control.
- Task lists, personal settings, clock selection, and the browser-generated profile ID are stored in that browser’s local storage. Clearing browser storage creates a new profile ID, so the old server-side stats will no longer be associated with that browser.
- Rooms and their live timer/chat state are in memory. Restarting the server resets active rooms, so this is a lightweight study-room app rather than a durable meeting service.
- The browser-generated profile ID is a convenience identifier, **not account authentication**. A hashed avatar seed is broadcast instead of the raw ID. Anyone with a room link can join. Do not treat room contents as private or use this prototype to store sensitive information.
- For deployment beyond a private test, use HTTPS, a persistent database, authenticated accounts, rate limits, and a process/room coordination layer suitable for multiple workers.

## Project layout

```text
main.py             FastAPI + WebSocket server
requirements.txt    Python dependencies
static/index.html   App interface
static/style.css    Responsive visual styling
static/app.js       Timer, panels, tasks, stats, audio, and scenes
static/favicon.svg  Custom app icon
```
