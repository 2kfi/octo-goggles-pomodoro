"""Pomodoro Focus — small FastAPI/WebSocket study-room app."""
from __future__ import annotations

import asyncio
import hashlib
import json
import random
import time
from contextlib import asynccontextmanager
from pathlib import Path
from typing import Any
from zoneinfo import ZoneInfo

from fastapi import FastAPI, WebSocket, WebSocketDisconnect
from fastapi.responses import FileResponse, RedirectResponse
from fastapi.staticfiles import StaticFiles

BASE = Path(__file__).resolve().parent
STATIC = BASE / "static"
APP_NAME = "pomodoro-focus"
DB = BASE / "users.json"
LOCAL_TZ = ZoneInfo("Asia/Amman")
CHAT_COOLDOWN = 5


def now_ms() -> int:
    return int(time.time() * 1000)


def _today(back: int = 0) -> str:
    from datetime import datetime, timedelta
    return (datetime.now(LOCAL_TZ).date() - timedelta(days=back)).isoformat()


def _load_users() -> dict[str, dict[str, Any]]:
    if not DB.exists():
        return {}
    try:
        value = json.loads(DB.read_text(encoding="utf-8"))
        return value if isinstance(value, dict) else {}
    except (OSError, json.JSONDecodeError):
        return {}


users: dict[str, dict[str, Any]] = _load_users()


def save_users() -> None:
    """Write atomically so an interrupted process does not truncate the stats file."""
    tmp = DB.with_suffix(".json.tmp")
    tmp.write_text(json.dumps(users, ensure_ascii=False, separators=(",", ":")), encoding="utf-8")
    tmp.replace(DB)


def user(uid: str) -> dict[str, Any]:
    entry = users.setdefault(uid, {})
    entry.setdefault("name", "Guest")
    entry.setdefault("streak", 0)
    entry.setdefault("longest", 0)
    entry.setdefault("last", "")
    entry.setdefault("days", {})
    entry.setdefault("cnt", {})
    return entry


def active_streak(uid: str) -> int:
    entry = user(uid)
    return int(entry["streak"]) if entry["last"] in (_today(), _today(1)) else 0


def credit(uid: str, minutes: int) -> None:
    """Credit one completed focus period to a participant's personal streak."""
    entry = user(uid)
    today = _today()
    if entry["last"] != today:
        entry["streak"] = int(entry["streak"]) + 1 if entry["last"] == _today(1) else 1
        entry["last"] = today
    entry["days"][today] = int(entry["days"].get(today, 0)) + minutes
    entry["cnt"][today] = int(entry["cnt"].get(today, 0)) + 1
    entry["longest"] = max(int(entry.get("longest", 0)), int(entry["streak"]))
    save_users()


def focus_cycle(every: int) -> list[str]:
    return ["pomodoro", "short"] * (every - 1) + ["pomodoro", "long"]


class Room:
    def __init__(self, pin: str):
        self.pin = pin
        self.idx = 0
        self.running = False
        self.end = 0
        self.cfg: dict[str, Any] = {
            "pomodoro": 25,
            "short": 5,
            "long": 15,
            "every": 4,
            "autoB": True,
            "autoF": True,
        }
        self.left = self.duration(0)
        self.members: dict[WebSocket, dict[str, Any]] = {}
        self.host: str | None = None
        self.chat: list[dict[str, str]] = []
        # Only users present when a focus block starts can earn its completion credit.
        self.focus_participants: set[str] = set()
        self.empty_since = time.time()

    def cycle(self) -> list[str]:
        return focus_cycle(self.cfg["every"])

    def duration(self, index: int) -> int:
        mode = self.cycle()[index % len(self.cycle())]
        return int(self.cfg[mode]) * 60_000


rooms: dict[str, Room] = {}


def snapshot(room: Room) -> dict[str, Any]:
    return {
        "t": "state",
        "now": now_ms(),
        "pin": room.pin,
        "idx": room.idx,
        "mode": room.cycle()[room.idx],
        "running": room.running,
        "end": room.end,
        "left": room.left,
        "total": room.duration(room.idx),
        "cfg": room.cfg,
        "host": room.host,
        "members": [
            {
                "id": member["id"],
                # Stable avatar seed without exposing the browser's profile identifier.
                "avatar": hashlib.sha256(member["uid"].encode("utf-8")).hexdigest()[:16],
                "name": member["name"],
                "task": member["task"],
                "streak": active_streak(member["uid"]),
            }
            for member in room.members.values()
        ],
    }


async def broadcast(room: Room, message: dict[str, Any]) -> None:
    payload = json.dumps(message, ensure_ascii=False)
    for ws in list(room.members):
        try:
            await ws.send_text(payload)
        except Exception:
            # The disconnect handler will remove dead sockets.
            continue


def go(room: Room, index: int) -> None:
    room.idx = index % len(room.cycle())
    room.focus_participants.clear()
    room.left = room.duration(room.idx)
    room.end = now_ms() + room.left if room.running else 0
    if room.running and room.cycle()[room.idx] == "pomodoro":
        room.focus_participants = {member["uid"] for member in room.members.values()}


def host_action(room: Room, action: str, message: dict[str, Any]) -> None:
    current = now_ms()
    if action == "start" and not room.running:
        if room.cycle()[room.idx] == "pomodoro" and not room.focus_participants:
            room.focus_participants = {member["uid"] for member in room.members.values()}
        room.running = True
        room.end = current + room.left
    elif action == "pause" and room.running:
        room.left = max(0, room.end - current)
        room.running = False
        room.end = 0
    elif action == "reset":
        room.running = False
        room.end = 0
        room.focus_participants.clear()
        room.left = room.duration(room.idx)
    elif action == "skip":
        room.focus_participants.clear()
        go(room, room.idx + 1)
    elif action == "mode":
        wanted = message.get("mode")
        index = {"pomodoro": 0, "short": 1, "long": len(room.cycle()) - 1}.get(wanted, room.idx)
        room.focus_participants.clear()
        go(room, index)
    elif action == "cfg":
        try:
            config = {
                key: max(1, min(180, int(message[key])))
                for key in ("pomodoro", "short", "long")
            }
            config["every"] = max(2, min(8, int(message["every"])))
        except (KeyError, TypeError, ValueError):
            return
        config["autoB"] = bool(message.get("autoB", room.cfg["autoB"]))
        config["autoF"] = bool(message.get("autoF", room.cfg["autoF"]))
        duration_changed = any(room.cfg[key] != config[key] for key in ("pomodoro", "short", "long", "every"))
        room.cfg = config
        if duration_changed:
            room.focus_participants.clear()
            room.idx %= len(room.cycle())
            room.running = False
            room.end = 0
            room.left = room.duration(room.idx)


async def ticker() -> None:
    ticks = 0
    while True:
        await asyncio.sleep(1)
        ticks += 1
        for pin, room in list(rooms.items()):
            if room.running and now_ms() >= room.end:
                if room.cycle()[room.idx] == "pomodoro":
                    # Credit only the cohort present when this focus period started.
                    for uid in room.focus_participants:
                        credit(uid, int(room.cfg["pomodoro"]))
                next_mode = room.cycle()[(room.idx + 1) % len(room.cycle())]
                should_auto = room.cfg["autoF"] if next_mode == "pomodoro" else room.cfg["autoB"]
                if not should_auto:
                    room.running = False
                    room.end = 0
                go(room, room.idx + 1)
                room.focus_participants = (
                    {member["uid"] for member in room.members.values()}
                    if should_auto and next_mode == "pomodoro" else set()
                )
                await broadcast(room, snapshot(room))
            elif ticks % 10 == 0:
                await broadcast(room, snapshot(room))
            if not room.members and time.time() - room.empty_since > 600:
                rooms.pop(pin, None)


@asynccontextmanager
async def lifespan(_app: FastAPI):
    task = asyncio.create_task(ticker())
    try:
        yield
    finally:
        task.cancel()
        try:
            await task
        except asyncio.CancelledError:
            pass


app = FastAPI(title="Pomodoro Focus", lifespan=lifespan)


@app.get("/")
def home():
    return RedirectResponse(f"/{APP_NAME}")


@app.get(f"/{APP_NAME}")
def page():
    return FileResponse(STATIC / "index.html")


@app.post("/api/room")
def create_room():
    while True:
        pin = str(random.randint(100_000, 999_999))
        if pin not in rooms:
            rooms[pin] = Room(pin)
            return {"pin": pin}


@app.get("/api/me/{uid}")
def my_stats(uid: str):
    uid = uid[:40]
    entry = user(uid)
    return {
        "today": _today(),
        "streak": active_streak(uid),
        "longest": int(entry.get("longest", entry["streak"])),
        "days": entry["days"],
        "cnt": entry["cnt"],
    }


@app.websocket("/ws/{pin}")
async def ws_room(ws: WebSocket, pin: str, name: str = "Guest", uid: str = "anon"):
    await ws.accept()
    room = rooms.get(pin)
    if room is None:
        await ws.close(code=4404)
        return

    uid = uid[:40] or "anon"
    profile = user(uid)
    display_name = str(name).strip()[:20] or str(profile.get("name", "Guest"))[:20] or "Guest"
    member = {
        "id": str(id(ws)),
        "uid": uid,
        "name": display_name,
        "last": 0.0,
        "task": "",
    }
    profile["name"] = display_name
    save_users()
    room.members[ws] = member
    if room.host is None:
        room.host = member["id"]

    await ws.send_text(json.dumps({"t": "hello", "you": member["id"], "chat": room.chat}, ensure_ascii=False))
    await broadcast(room, snapshot(room))
    try:
        while True:
            try:
                message = json.loads(await ws.receive_text())
            except (json.JSONDecodeError, TypeError):
                continue
            if not isinstance(message, dict):
                continue
            action = message.get("a")

            if action == "chat":
                text = str(message.get("text", "")).strip()[:200]
                remaining = CHAT_COOLDOWN - (time.time() - member["last"])
                if not text:
                    continue
                if remaining > 0:
                    await ws.send_text(json.dumps({"t": "cd", "wait": round(remaining, 1)}))
                    continue
                member["last"] = time.time()
                chat_message = {
                    "t": "chat",
                    "id": member["id"],
                    "name": member["name"],
                    "text": text,
                }
                room.chat = (room.chat + [chat_message])[-50:]
                await broadcast(room, chat_message)
            elif action == "task":
                member["task"] = str(message.get("text", "")).strip()[:80]
                await broadcast(room, snapshot(room))
            elif action == "name":
                changed_name = str(message.get("name", "")).strip()[:20]
                if changed_name:
                    member["name"] = changed_name
                    profile["name"] = changed_name
                    save_users()
                    await broadcast(room, snapshot(room))
            elif member["id"] == room.host:
                host_action(room, str(action), message)
                await broadcast(room, snapshot(room))
    except WebSocketDisconnect:
        pass
    finally:
        room.members.pop(ws, None)
        if room.host == member["id"]:
            room.host = next((entry["id"] for entry in room.members.values()), None)
        if not room.members:
            room.empty_since = time.time()
        await broadcast(room, snapshot(room))


app.mount("/static", StaticFiles(directory=STATIC), name="static")
