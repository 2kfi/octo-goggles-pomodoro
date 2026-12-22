(() => {
  'use strict';

  const $ = (selector) => document.querySelector(selector);
  const $$ = (selector) => Array.from(document.querySelectorAll(selector));
  const KEYS = {
    profile: 'octo.profile.v2',
    room: 'octo.last-room.v2',
    tasks: 'octo.tasks.v2',
    activeTask: 'octo.active-task.v2',
    settings: 'octo.settings.v2',
    localStats: 'octo.local-stats.v2'
  };
  const DEFAULTS = {
    pomodoro: 25, short: 5, long: 15, every: 4,
    auto_break: true, auto_focus: true,
    face: 'dial', scene: 'sea', sound: true, notifications: false,
    sound_style: 'soft', auto_complete_estimates: false
  };
  const QUOTES = [
    'You do not have to do it all. Just the next small thing.',
    'A little progress is still progress. Keep swimming.',
    'Give one thing your attention. That is enough for now.',
    'Rest is part of the work, not a reward for finishing it.',
    'You are allowed to go slowly and still get somewhere.',
    'Small steps, steady tide. Keep going.',
    'You can make room for focus without rushing yourself.'
  ];
  const BREAKS = [
    'Stand up, stretch your shoulders, and look into the distance.',
    'Get a glass of water and take a few slow breaths.',
    'Walk around for a minute. Let your eyes rest from the screen.',
    'Loosen your hands and wrists, then relax your jaw.',
    'Open a window or step outside for a little fresh air.',
    'Look away from the screen and notice five things around you.',
    'Give your eyes a quiet minute. No scrolling.'
  ];
  const COLORS = ['#66ad9f', '#e49a81', '#84a8bb', '#c7a65f', '#88a58b', '#a58db5'];

  function read(key, fallback) {
    try {
      const raw = localStorage.getItem(key);
      return raw ? JSON.parse(raw) : fallback;
    } catch (_) { return fallback; }
  }
  function write(key, value) {
    try { localStorage.setItem(key, JSON.stringify(value)); } catch (_) {}
  }
  function makeId() {
    return globalThis.crypto && crypto.randomUUID
      ? crypto.randomUUID()
      : 'octo-' + Date.now().toString(36) + '-' + Math.random().toString(36).slice(2, 11);
  }
  const legacyProfile = read('octo.profile.v1', null);
  const profile = read(KEYS.profile, legacyProfile || { uid: makeId(), name: 'Guest' });
  if (!profile.uid) profile.uid = makeId();
  if (!profile.name) profile.name = 'Guest';
  write(KEYS.profile, profile);

  const savedSettings = read(KEYS.settings, read('octo.settings.v1', {}));
  const settings = Object.assign({}, DEFAULTS, savedSettings);
  const state = {
    config: {
      pomodoro: Number(settings.pomodoro) || 25,
      short: Number(settings.short) || 5,
      long: Number(settings.long) || 15,
      every: Number(settings.every) || 4,
      auto_break: Boolean(settings.auto_break),
      auto_focus: Boolean(settings.auto_focus)
    },
    localIndex: 0,
    localRunning: false,
    localEnd: 0,
    localRemaining: (Number(settings.pomodoro) || 25) * 60000,
    roomPin: '',
    memberId: '',
    room: null,
    eventSource: null,
    heartbeat: null,
    serverOffset: 0,
    tasks: read(KEYS.tasks, read('octo.tasks.v1', [])),
    activeTask: read(KEYS.activeTask, read('octo.active-task.v1', '')),
    stats: null,
    localStats: read(KEYS.localStats, read('octo.local-stats.v1', { day: localDay(), minutes: 0, sessions: 0, week: {} })),
    timerInterval: null,
    toastTimer: null,
    lastMode: 'pomodoro'
  };

  if (!state.localStats || typeof state.localStats !== 'object') {
    state.localStats = { day: localDay(), minutes: 0, sessions: 0, week: {} };
  }
  if (!state.localStats.week || typeof state.localStats.week !== 'object') state.localStats.week = {};

  function localDay(date) {
    const value = date || new Date();
    const parts = new Intl.DateTimeFormat('en-CA', {
      timeZone: 'Asia/Amman', year: 'numeric', month: '2-digit', day: '2-digit'
    }).formatToParts(value);
    const values = {};
    parts.forEach((part) => { values[part.type] = part.value; });
    return values.year + '-' + values.month + '-' + values.day;
  }
  function timerCycle(config) {
    const cfg = config || state.config;
    const result = [];
    for (let i = 0; i < cfg.every - 1; i += 1) result.push('pomodoro', 'short');
    result.push('pomodoro', 'long');
    return result;
  }
  function duration(mode, config) {
    const cfg = config || state.config;
    return (Number(cfg[mode]) || Number(cfg.pomodoro) || 25) * 60000;
  }
  function localMode() {
    const cycle = timerCycle();
    return cycle[state.localIndex % cycle.length];
  }
  function currentMode() {
    return state.room ? state.room.mode : localMode();
  }
  function currentConfig() {
    return state.room ? state.room.cfg : state.config;
  }
  async function request(url, options) {
    const opts = options || {};
    const response = await fetch(url, Object.assign({}, opts, {
      headers: Object.assign({ 'Content-Type': 'application/json' }, opts.headers || {})
    }));
    let payload = {};
    try { payload = await response.json(); } catch (_) {}
    if (!response.ok) {
      const error = new Error(payload.error || ('Request failed (' + response.status + ')'));
      error.status = response.status;
      throw error;
    }
    return payload;
  }
  function toast(message) {
    const element = $('#toast');
    element.textContent = message;
    element.classList.add('show');
    clearTimeout(state.toastTimer);
    state.toastTimer = setTimeout(() => element.classList.remove('show'), 2600);
  }
  function setConnection(connected) {
    $('#connection-pill').classList.toggle('is-connected', connected);
    $('#connection-label').textContent = connected ? 'Room ' + state.roomPin : 'Solo focus';
    $('#room-status').textContent = connected ? 'LIVE' : 'OPEN';
  }
  function renderProfile() {
    const name = (profile.name || 'Guest').trim() || 'Guest';
    $('#profile-initial').textContent = Array.from(name)[0].toUpperCase();
    $('#profile-name').textContent = name;
    $('#display-name').value = name;
    $('#profile-button').title = 'Edit profile: ' + name;
  }
  function updateSnapshot(snapshot, options) {
    if (!snapshot || snapshot.pin !== state.roomPin) return;
    const previous = state.room;
    const completedFocusRound = previous && previous.running && previous.mode === 'pomodoro' &&
      Number(snapshot.idx) !== Number(previous.idx) &&
      Number(snapshot.now || 0) >= Number(previous.end || Number.MAX_SAFE_INTEGER) &&
      !(options && options.manual);
    state.room = snapshot;
    state.serverOffset = Number(snapshot.now || Date.now()) - Date.now();
    if (snapshot.cfg) state.config = Object.assign({}, snapshot.cfg);
    if (completedFocusRound) creditActiveTaskRound();
    renderTimer();
    renderRoom();
  }
  function remainingTime() {
    if (state.room) {
      return state.room.running
        ? Math.max(0, Number(state.room.end || 0) - (Date.now() + state.serverOffset))
        : Math.max(0, Number(state.room.left || 0));
    }
    return state.localRunning ? Math.max(0, state.localEnd - Date.now()) : Math.max(0, state.localRemaining);
  }
  function renderTimer() {
    const room = Boolean(state.room);
    const mode = currentMode();
    const cfg = currentConfig();
    const running = room ? state.room.running : state.localRunning;
    const remaining = remainingTime();
    const total = room ? Number(state.room.total || duration(mode, cfg)) : duration(mode, cfg);
    const minutes = Math.floor(remaining / 60000);
    const seconds = Math.floor((remaining % 60000) / 1000);
    $('#timer-time').textContent = String(minutes).padStart(2, '0') + ':' + String(seconds).padStart(2, '0');
    $('#timer-stage').dataset.face = settings.face || 'dial';
    $('#timer-stage').dataset.mode = mode;
    $('#face-label').textContent = (settings.face || 'dial').replace('-', ' ').toUpperCase();
    $('#timer-ring').classList.toggle('hidden', ['minimal', 'digital', 'nixie'].includes(settings.face));
    const progress = total > 0 ? Math.max(0, Math.min(1, remaining / total)) : 1;
    $('#ring-progress').style.strokeDashoffset = String(904.78 * (1 - progress));
    $$('.mode-button').forEach((button) => button.classList.toggle('active', button.dataset.mode === mode));
    $('#start-label').textContent = running ? 'Pause session' : (mode === 'pomodoro' ? 'Start focus' : 'Start break');
    $('#start-symbol').textContent = running ? 'Ⅱ' : '▶';
    $('#timer-context').textContent = running ? (mode === 'pomodoro' ? 'FOCUS IN PROGRESS' : 'TAKE A BREATHER') : 'READY WHEN YOU ARE';
    $('#timer-title').textContent = running
      ? (mode === 'pomodoro' ? 'You are in the zone.' : 'Take your time.')
      : (mode === 'pomodoro' ? 'Ready when you are.' : 'A moment to reset.');
    $('#timer-subtitle').textContent = running
      ? (mode === 'pomodoro' ? 'Keep your attention on the one thing in front of you.' : 'You have earned a little breathing room.')
      : (mode === 'pomodoro' ? 'One calm, focused session. No rush.' : 'Rest is part of the rhythm.');
    const cycle = timerCycle(cfg);
    const index = room ? Number(state.room.idx || 0) : state.localIndex;
    const next = cycle[(index + 1) % cycle.length];
    $('#timer-next').textContent = 'Next: ' + (next === 'pomodoro' ? 'focus' : next === 'long' ? 'long break' : 'short break');
    $('#timer-round').textContent = 'ROUND ' + (Math.floor(index / 2) + 1);
    renderActiveTask();
  }

  function applyScene() {
    document.body.dataset.scene = settings.scene || 'none';
  }
  function renderActiveTask() {
    const task = state.tasks.find((item) => item.id === state.activeTask && !item.done);
    $('#active-task-name').textContent = task ? task.text : 'Choose a task from your list';
  }
  function parseProject(text) {
    const match = text.match(/#([\w-]+)/u);
    return match ? '#' + match[1] : '';
  }
  function parseEstimate(text) {
    const match = text.match(/(?:^|\s)x([2-8])\b/iu);
    return match ? Number(match[1]) : 1;
  }
  function renderTasks() {
    const pending = $('#task-list');
    const completed = $('#completed-list');
    pending.replaceChildren();
    completed.replaceChildren();
    const active = state.tasks.filter((task) => !task.done);
    const done = state.tasks.filter((task) => task.done);
    $('#task-count').textContent = done.length + '/' + state.tasks.length;
    $('#task-remaining').textContent = active.length + ' left';
    $('#completed-count').textContent = String(done.length);
    if (!active.length) {
      const empty = document.createElement('li');
      empty.className = 'task-empty';
      empty.textContent = state.tasks.length ? 'All caught up. Nicely done.' : 'Your list is a blank page. Add one small thing.';
      pending.append(empty);
    }
    state.tasks.forEach((task) => {
      const item = document.createElement('li');
      item.className = 'task-item' + (task.done ? ' is-done' : '') + (task.id === state.activeTask ? ' is-active' : '');
      const check = document.createElement('button');
      check.type = 'button';
      check.className = 'task-check';
      check.setAttribute('aria-label', task.done ? 'Restore task' : 'Complete task');
      check.textContent = task.done ? '↶' : '✓';
      check.addEventListener('click', () => {
        task.done = !task.done;
        if (task.done && state.activeTask === task.id) setActiveTask('');
        saveTasks();
        renderTasks();
      });
      const name = document.createElement('button');
      name.type = 'button';
      name.className = 'task-name';
      name.textContent = task.text;
      name.addEventListener('click', () => setActiveTask(task.id === state.activeTask ? '' : task.id));
      item.append(check, name);
      const project = parseProject(task.text);
      const estimate = parseEstimate(task.text);
      if (project) {
        const tag = document.createElement('span');
        tag.className = 'task-tag';
        tag.textContent = project;
        item.append(tag);
      }
      if (estimate > 1) {
        const badge = document.createElement('span');
        badge.className = 'task-tag estimate-tag';
        const completedRounds = Math.min(estimate, Number(task.completedRounds || 0));
        badge.textContent = completedRounds ? completedRounds + '/' + estimate + ' rounds' : estimate + ' rounds';
        item.append(badge);
      }
      const remove = document.createElement('button');
      remove.type = 'button';
      remove.className = 'task-remove';
      remove.setAttribute('aria-label', 'Delete task');
      remove.textContent = '×';
      remove.addEventListener('click', () => {
        state.tasks = state.tasks.filter((other) => other.id !== task.id);
        if (state.activeTask === task.id) setActiveTask('');
        saveTasks();
        renderTasks();
      });
      item.append(remove);
      (task.done ? completed : pending).append(item);
    });
    $('#task-footer-copy').textContent = active.length ? 'Tap a task to share what you are working on.' : 'Look at you. All wrapped up.';
    renderActiveTask();
  }
  function saveTasks() {
    write(KEYS.tasks, state.tasks);
    write(KEYS.activeTask, state.activeTask);
  }
  function creditActiveTaskRound() {
    if (!settings.auto_complete_estimates || !state.activeTask) return;
    const task = state.tasks.find((item) => item.id === state.activeTask && !item.done);
    if (!task) return;
    task.completedRounds = Number(task.completedRounds || 0) + 1;
    if (task.completedRounds >= parseEstimate(task.text)) {
      task.done = true;
      state.activeTask = '';
      toast('Task completed. Nice work!');
    }
    saveTasks();
    renderTasks();
    if (state.room && state.memberId) {
      const next = state.tasks.find((item) => item.id === state.activeTask && !item.done);
      sendMemberUpdate('task', { text: next ? next.text : '' }).catch(showRoomError);
    }
  }

  function setActiveTask(id) {
    state.activeTask = id || '';
    saveTasks();
    renderTasks();
    if (state.room && state.memberId) {
      const task = state.tasks.find((item) => item.id === state.activeTask && !item.done);
      sendMemberUpdate('task', { text: task ? task.text : '' }).catch(showRoomError);
    }
  }

  function renderRoom() {
    const connected = Boolean(state.roomPin && state.memberId && state.room);
    $('#room-entry').classList.toggle('hidden', connected);
    $('#room-live').classList.toggle('hidden', !connected);
    setConnection(connected);
    if (!connected) return;
    $('#room-code-display').textContent = state.roomPin;
    const members = state.room.members || [];
    $('#member-count').textContent = members.length + (members.length === 1 ? ' person' : ' people');
    const list = $('#member-list');
    list.replaceChildren();
    members.forEach((member) => {
      const item = document.createElement('li');
      item.className = 'member-row' + (member.id === state.memberId ? ' is-you' : '');
      const avatar = document.createElement('span');
      avatar.className = 'member-avatar';
      const seed = parseInt((member.avatar || '12').slice(0, 2), 16) || 0;
      avatar.style.setProperty('--member-color', COLORS[seed % COLORS.length]);
      avatar.textContent = Array.from(member.name || '?')[0].toUpperCase();
      const details = document.createElement('span');
      details.className = 'member-details';
      const name = document.createElement('strong');
      name.textContent = (member.id === state.memberId ? (member.name + ' · you') : member.name);
      const task = document.createElement('small');
      task.textContent = member.task || (member.id === state.memberId ? 'Ready to focus' : 'Taking a breath');
      details.append(name, task);
      item.append(avatar, details);
      if (member.id === state.room.host) {
        const host = document.createElement('span');
        host.className = 'host-badge';
        host.textContent = 'HOST';
        item.append(host);
      }
      list.append(item);
    });
    renderChat();
  }
  function renderChat() {
    const container = $('#chat-messages');
    container.replaceChildren();
    const messages = state.room && state.room.chat ? state.room.chat : [];
    if (!messages.length) {
      const empty = document.createElement('p');
      empty.className = 'chat-empty';
      empty.textContent = 'Say hello to your study crew.';
      container.append(empty);
      return;
    }
    messages.slice(-50).forEach((message) => {
      const item = document.createElement('div');
      item.className = 'chat-message' + (message.id === state.memberId ? ' mine' : '');
      const author = document.createElement('strong');
      author.textContent = message.id === state.memberId ? 'You' : message.name;
      const body = document.createElement('span');
      body.textContent = message.text;
      item.append(author, body);
      container.append(item);
    });
    container.scrollTop = container.scrollHeight;
  }

  function showRoomError(error) {
    if (error && error.status === 401) {
      const pin = state.roomPin;
      if (pin) joinRoom(pin, true).then(() => toast('Room connection restored.')).catch((next) => toast(next.message));
    } else {
      toast(error && error.message ? error.message : 'Room update failed.');
    }
  }
  function disconnectRoom() {
    if (state.eventSource) state.eventSource.close();
    state.eventSource = null;
    clearInterval(state.heartbeat);
    state.heartbeat = null;
    state.roomPin = '';
    state.memberId = '';
    state.room = null;
    state.serverOffset = 0;
    setConnection(false);
    renderRoom();
    renderTimer();
  }
  async function joinRoom(pin, force) {
    const code = String(pin || '').replace(/\D/g, '').slice(0, 6);
    if (!/^\d{6}$/.test(code)) throw new Error('Enter the six-digit room code.');
    if (!force && state.roomPin === code && state.memberId && state.room) {
      toast('You are already in this room.');
      return;
    }
    const oldRoom = state.roomPin;
    const oldMember = state.memberId;
    const joined = await request('/api/rooms/' + code + '/join', {
      method: 'POST',
      body: JSON.stringify({ uid: profile.uid, name: profile.name })
    });
    if (state.eventSource) state.eventSource.close();
    clearInterval(state.heartbeat);
    if (oldRoom && oldMember && oldRoom !== code) {
      request('/api/rooms/' + oldRoom + '/members/' + oldMember + '/leave', { method: 'POST', keepalive: true }).catch(() => {});
    }
    state.roomPin = code;
    state.memberId = joined.member_id;
    write(KEYS.room, code);
    updateSnapshot(joined.state);
    state.eventSource = new EventSource('/api/rooms/' + code + '/events');
    state.eventSource.addEventListener('state', (event) => {
      try { updateSnapshot(JSON.parse(event.data)); } catch (_) {}
    });
    state.eventSource.onerror = () => {
      $('#connection-label').textContent = 'Reconnecting…';
    };
    const selected = state.tasks.find((task) => task.id === state.activeTask && !task.done);
    if (selected) sendMemberUpdate('task', { text: selected.text }).catch(() => {});
    state.heartbeat = setInterval(() => {
      sendMemberUpdate('heartbeat', {}).catch(showRoomError);
    }, 15000);
    renderRoom();
    if (oldRoom !== code) toast('You are in room ' + code + '. Welcome aboard!');
  }
  async function leaveRoom() {
    const pin = state.roomPin;
    const id = state.memberId;
    if (pin && id) {
      try { await request('/api/rooms/' + pin + '/members/' + id + '/leave', { method: 'POST' }); }
      catch (_) {}
    }
    disconnectRoom();
    write(KEYS.room, '');
    const url = new URL(window.location.href);
    url.searchParams.delete('room');
    history.replaceState({}, '', url);
    toast('You left the room.');
  }
  async function sendMemberUpdate(kind, payload) {
    if (!state.roomPin || !state.memberId) throw new Error('You are not connected to a room.');
    const value = await request('/api/rooms/' + state.roomPin + '/members/' + state.memberId + '/' + kind, {
      method: 'POST', body: JSON.stringify(payload || {})
    });
    if (value && value.pin) updateSnapshot(value);
    return value;
  }
  async function createRoom() {
    const created = await request('/api/rooms', { method: 'POST', body: '{}' });
    await joinRoom(created.pin);
    const url = new URL(window.location.href);
    url.searchParams.set('room', created.pin);
    history.replaceState({}, '', url);
  }
  async function copyInvite() {
    const url = new URL(window.location.href);
    url.searchParams.set('room', state.roomPin);
    try {
      await navigator.clipboard.writeText(url.toString());
      toast('Invite link copied.');
    } catch (_) {
      toast('Room code: ' + state.roomPin);
    }
  }

  function timerAction(action, extra) {
    const extras = extra || {};
    if (state.room) {
      return request('/api/rooms/' + state.roomPin + '/timer', {
        method: 'POST',
        body: JSON.stringify(Object.assign({ member_id: state.memberId, action: action }, extras))
      }).then((snapshot) => updateSnapshot(snapshot, {
        manual: ['skip', 'mode', 'reset', 'config'].includes(action)
      }));
    }
    const now = Date.now();
    if (action === 'start' && !state.localRunning) {
      state.localRunning = true;
      state.localEnd = now + state.localRemaining;
    } else if (action === 'pause' && state.localRunning) {
      state.localRemaining = Math.max(0, state.localEnd - now);
      state.localRunning = false;
      state.localEnd = 0;
    } else if (action === 'reset') {
      state.localRunning = false;
      state.localEnd = 0;
      state.localRemaining = duration(localMode());
    } else if (action === 'skip') {
      advanceLocal();
    } else if (action === 'mode') {
      const cycle = timerCycle();
      state.localIndex = extras.mode === 'pomodoro' ? 0 : extras.mode === 'short' ? 1 : cycle.length - 1;
      state.localRemaining = duration(localMode());
      state.localRunning = false;
      state.localEnd = 0;
    }
    renderTimer();
    return Promise.resolve();
  }
  function advanceLocal() {
    const cycle = timerCycle();
    state.localIndex = (state.localIndex + 1) % cycle.length;
    state.localRemaining = duration(localMode());
    state.localEnd = state.localRunning ? Date.now() + state.localRemaining : 0;
  }
  function finishLocalSession() {
    const mode = localMode();
    const cfg = Object.assign({}, state.config);
    if (mode === 'pomodoro') {
      const today = localDay();
      if (state.localStats.day !== today) {
        state.localStats = Object.assign({}, state.localStats, { day: today, minutes: 0, sessions: 0, week: state.localStats.week || {} });
      }
      state.localStats.minutes = Number(state.localStats.minutes || 0) + cfg.pomodoro;
      state.localStats.sessions = Number(state.localStats.sessions || 0) + 1;
      state.localStats.week[today] = Number(state.localStats.week[today] || 0) + cfg.pomodoro;
      write(KEYS.localStats, state.localStats);
      creditActiveTaskRound();
      toast('Focus complete. Well done!');
    } else {
      toast('Break complete. Ready for another round?');
    }
    playChime();
    showNotification(mode === 'pomodoro' ? 'Focus session complete' : 'Break complete',
      mode === 'pomodoro' ? 'Nice work. Take a short break.' : 'Ready when you are.');
    const cycle = timerCycle(cfg);
    const nextIndex = (state.localIndex + 1) % cycle.length;
    const nextMode = cycle[nextIndex];
    const auto = nextMode === 'pomodoro' ? cfg.auto_focus : cfg.auto_break;
    state.localIndex = nextIndex;
    state.localRemaining = duration(nextMode, cfg);
    state.localRunning = Boolean(auto);
    state.localEnd = state.localRunning ? Date.now() + state.localRemaining : 0;
    renderStats();
    renderTimer();
  }

  function playChime() {
    if (!settings.sound) return;
    try {
      const AudioCtx = window.AudioContext || window.webkitAudioContext;
      if (!AudioCtx) return;
      const context = new AudioCtx();
      const notes = settings.sound_style === 'double' ? [660, 880] : settings.sound_style === 'bell' ? [523, 659, 784] : [587, 740];
      notes.forEach((frequency, index) => {
        const oscillator = context.createOscillator();
        const gain = context.createGain();
        oscillator.type = settings.sound_style === 'bell' ? 'sine' : 'triangle';
        oscillator.frequency.value = frequency;
        gain.gain.setValueAtTime(0.0001, context.currentTime + index * 0.16);
        gain.gain.exponentialRampToValueAtTime(0.12, context.currentTime + index * 0.16 + 0.025);
        gain.gain.exponentialRampToValueAtTime(0.0001, context.currentTime + index * 0.16 + 0.42);
        oscillator.connect(gain);
        gain.connect(context.destination);
        oscillator.start(context.currentTime + index * 0.16);
        oscillator.stop(context.currentTime + index * 0.16 + 0.45);
      });
      setTimeout(() => context.close().catch(() => {}), 1200);
    } catch (_) {}
  }
  function showNotification(title, body) {
    if (!settings.notifications || !('Notification' in window) || Notification.permission !== 'granted') return;
    try { new Notification(title, { body, icon: '/assets/favicon.svg' }); } catch (_) {}
  }

  function renderStats() {
    const serverDays = state.stats && state.stats.days ? state.stats.days : {};
    const today = localDay();
    const localToday = state.localStats.day === today ? Number(state.localStats.minutes || 0) : 0;
    const localCount = state.localStats.day === today ? Number(state.localStats.sessions || 0) : 0;
    const todayMinutes = Number(serverDays[today] || 0) + localToday;
    const todayCount = Number((state.stats && state.stats.cnt ? state.stats.cnt[today] : 0) || 0) + localCount;
    $('#today-minutes').textContent = todayMinutes + 'm';
    $('#today-sessions').textContent = String(todayCount);
    $('#streak-number').textContent = String(state.stats && state.stats.streak || 0);
    $('#streak-best').textContent = String(state.stats && state.stats.longest || 0);
    let week = 0;
    const date = new Date();
    for (let i = 0; i < 7; i += 1) {
      const day = new Date(date);
      day.setDate(date.getDate() - i);
      const key = localDay(day);
      week += Number(serverDays[key] || 0) + Number(state.localStats.week && state.localStats.week[key] || 0);
    }
    $('#week-minutes').textContent = week + 'm';
    const grid = $('#calendar-grid');
    grid.replaceChildren();
    const monthDate = new Date();
    $('#calendar-month').textContent = monthDate.toLocaleDateString(undefined, { month: 'long', year: 'numeric' }).toUpperCase();
    const start = new Date(monthDate);
    start.setDate(start.getDate() - 27);
    for (let i = 0; i < 28; i += 1) {
      const day = new Date(start);
      day.setDate(start.getDate() + i);
      const key = localDay(day);
      const minutes = Number(serverDays[key] || 0) + Number(state.localStats.week && state.localStats.week[key] || 0);
      const cell = document.createElement('span');
      cell.className = 'calendar-day level-' + (minutes <= 0 ? 0 : minutes < 25 ? 1 : minutes < 50 ? 2 : minutes < 100 ? 3 : 4);
      cell.title = key + ': ' + minutes + ' focus minutes';
      cell.setAttribute('aria-label', cell.title);
      grid.append(cell);
    }
  }
  async function updateStats() {
    try {
      state.stats = await request('/api/me/' + encodeURIComponent(profile.uid));
      renderStats();
    } catch (_) { renderStats(); }
  }

  function openSettings() {
    const form = $('#settings-form');
    const config = currentConfig();
    const canControlTimer = !state.room || state.room.host === state.memberId;
    ['pomodoro', 'short', 'long', 'every'].forEach((key) => {
      form.elements[key].value = config[key];
      form.elements[key].disabled = !canControlTimer;
    });
    form.elements.auto_break.checked = Boolean(config.auto_break);
    form.elements.auto_focus.checked = Boolean(config.auto_focus);
    form.elements.auto_break.disabled = !canControlTimer;
    form.elements.auto_focus.disabled = !canControlTimer;
    form.elements.face.value = settings.face || 'dial';
    form.elements.scene.value = settings.scene || 'none';
    form.elements.sound.checked = Boolean(settings.sound);
    form.elements.notifications.checked = Boolean(settings.notifications);
    form.elements.auto_complete_estimates.checked = Boolean(settings.auto_complete_estimates);
    form.elements.sound_style.value = settings.sound_style || 'soft';
    $('#settings-note').textContent = state.room && state.room.host !== state.memberId
      ? 'Only the room host can change shared timer settings. Appearance and audio preferences are personal.'
      : 'Timer preferences and display choices are saved on this device.';
    $('#settings-dialog').showModal();
  }
  async function saveSettings(event) {
    event.preventDefault();
    const form = event.currentTarget;
    const config = {
      pomodoro: Number(form.elements.pomodoro.value),
      short: Number(form.elements.short.value),
      long: Number(form.elements.long.value),
      every: Number(form.elements.every.value),
      auto_break: form.elements.auto_break.checked,
      auto_focus: form.elements.auto_focus.checked
    };
    if ([config.pomodoro, config.short, config.long].some((value) => !Number.isInteger(value) || value < 1 || value > 180) ||
        !Number.isInteger(config.every) || config.every < 2 || config.every > 8) {
      toast('Check your timer values and try again.');
      return;
    }
    if (state.room && state.room.host !== state.memberId &&
        (config.pomodoro !== state.room.cfg.pomodoro || config.short !== state.room.cfg.short ||
         config.long !== state.room.cfg.long || config.every !== state.room.cfg.every ||
         config.auto_break !== state.room.cfg.auto_break || config.auto_focus !== state.room.cfg.auto_focus)) {
      toast('Only the room host can change the shared timer.');
      return;
    }
    const nextSettings = {
      pomodoro: config.pomodoro, short: config.short, long: config.long, every: config.every,
      auto_break: config.auto_break, auto_focus: config.auto_focus,
      face: form.elements.face.value, scene: form.elements.scene.value,
      sound: form.elements.sound.checked, notifications: form.elements.notifications.checked,
      auto_complete_estimates: form.elements.auto_complete_estimates.checked,
      sound_style: form.elements.sound_style.value
    };
    if (nextSettings.notifications && 'Notification' in window && Notification.permission === 'default') {
      try { await Notification.requestPermission(); } catch (_) {}
    }
    try {
      if (state.room && state.room.host === state.memberId) {
        const snapshot = await request('/api/rooms/' + state.roomPin + '/timer', {
          method: 'POST',
          body: JSON.stringify({ member_id: state.memberId, action: 'config', config: config })
        });
        updateSnapshot(snapshot);
      } else if (!state.room) {
        state.config = config;
        state.localRunning = false;
        state.localEnd = 0;
        state.localRemaining = duration(localMode(), config);
      }
      Object.assign(settings, nextSettings);
      write(KEYS.settings, settings);
      applyScene();
      $('#settings-dialog').close();
      renderTimer();
      renderToggles();
      toast('Settings saved.');
    } catch (error) { toast(error.message); }
  }
  function renderToggles() {
    $('#sound-enabled').checked = Boolean(settings.sound);
    $('#notifications-enabled').checked = Boolean(settings.notifications);
  }
  function toggleSound(input) {
    settings.sound = input.checked;
    write(KEYS.settings, settings);
  }
  function toggleNotifications(input) {
    if (input.checked && 'Notification' in window && Notification.permission === 'default') {
      Notification.requestPermission().then((permission) => {
        settings.notifications = permission === 'granted';
        input.checked = settings.notifications;
        write(KEYS.settings, settings);
      }).catch(() => { input.checked = false; });
      return;
    }
    settings.notifications = input.checked && 'Notification' in window && Notification.permission === 'granted';
    input.checked = settings.notifications;
    write(KEYS.settings, settings);
    if (!('Notification' in window)) toast('This browser does not support desktop notifications.');
  }
  function resetSettings() {
    Object.assign(settings, DEFAULTS);
    const form = $('#settings-form');
    const canControlTimer = !state.room || state.room.host === state.memberId;
    const config = state.room && !canControlTimer ? currentConfig() : {
      pomodoro: DEFAULTS.pomodoro, short: DEFAULTS.short, long: DEFAULTS.long,
      every: DEFAULTS.every, auto_break: DEFAULTS.auto_break, auto_focus: DEFAULTS.auto_focus
    };
    ['pomodoro', 'short', 'long', 'every'].forEach((key) => { form.elements[key].value = config[key]; });
    form.elements.auto_break.checked = Boolean(config.auto_break);
    form.elements.auto_focus.checked = Boolean(config.auto_focus);
    form.elements.face.value = DEFAULTS.face;
    form.elements.scene.value = DEFAULTS.scene;
    form.elements.sound.checked = DEFAULTS.sound;
    form.elements.notifications.checked = DEFAULTS.notifications;
    form.elements.auto_complete_estimates.checked = DEFAULTS.auto_complete_estimates;
    form.elements.sound_style.value = DEFAULTS.sound_style;
    toast('Defaults restored in this form. Save to apply.');
  }
  function setName(name) {
    const value = String(name || '').trim().slice(0, 20);
    if (!value) { toast('Please enter a name.'); return; }
    profile.name = value;
    write(KEYS.profile, profile);
    renderProfile();
    if (state.room) sendMemberUpdate('name', { name: value }).catch(showRoomError);
    $('#profile-dialog').close();
    toast('Profile updated.');
  }

  function renderInspiration() {
    $('#kindness-message').textContent = QUOTES[Math.floor(Math.random() * QUOTES.length)];
    $('#break-idea-text').textContent = BREAKS[Math.floor(Math.random() * BREAKS.length)];
  }
  function selectTab(tab) {
    document.body.dataset.activeTab = tab;
    $$('[data-tab]').forEach((button) => {
      const selected = button.dataset.tab === tab;
      button.classList.toggle('active', selected);
      if (selected) button.setAttribute('aria-current', 'page'); else button.removeAttribute('aria-current');
    });
  }
  function bindEvents() {
    $('#task-form').addEventListener('submit', (event) => {
      event.preventDefault();
      const input = $('#task-input');
      const text = input.value.trim().slice(0, 100);
      if (!text) return;
      const task = { id: makeId(), text: text, done: false };
      state.tasks.push(task);
      if (!state.activeTask) state.activeTask = task.id;
      saveTasks();
      renderTasks();
      if (state.room && state.activeTask === task.id) sendMemberUpdate('task', { text: text }).catch(showRoomError);
      input.value = '';
      input.focus();
    });
    $('#create-room-button').addEventListener('click', () => createRoom().catch((error) => $('#room-error').textContent = error.message));
    $('#join-form').addEventListener('submit', (event) => {
      event.preventDefault();
      $('#room-error').textContent = '';
      joinRoom($('#room-code').value).catch((error) => { $('#room-error').textContent = error.message; });
    });
    $('#room-code').addEventListener('input', (event) => { event.currentTarget.value = event.currentTarget.value.replace(/\D/g, '').slice(0, 6); });
    $('#copy-room-button').addEventListener('click', copyInvite);
    $('#leave-room-button').addEventListener('click', () => leaveRoom().catch(showRoomError));
    $('#chat-form').addEventListener('submit', async (event) => {
      event.preventDefault();
      const input = $('#chat-input');
      const text = input.value.trim().slice(0, 200);
      if (!text || !state.room) return;
      try {
        const snapshot = await request('/api/rooms/' + state.roomPin + '/chat', {
          method: 'POST', body: JSON.stringify({ member_id: state.memberId, text: text })
        });
        updateSnapshot(snapshot);
        input.value = '';
        $('#chat-cooldown').textContent = 'Message sent.';
        setTimeout(() => { if ($('#chat-cooldown').textContent === 'Message sent.') $('#chat-cooldown').textContent = ''; }, 1800);
      } catch (error) {
        $('#chat-cooldown').textContent = error.status === 429 ? 'Give it a moment before your next message.' : error.message;
        if (error.status === 401) showRoomError(error);
      }
    });
    $('#settings-button').addEventListener('click', openSettings);
    $('#settings-button-mobile').addEventListener('click', openSettings);
    $('#settings-form').addEventListener('submit', saveSettings);
    $('#reset-settings').addEventListener('click', resetSettings);
    $('#profile-button').addEventListener('click', () => { $('#display-name').value = profile.name; $('#profile-dialog').showModal(); });
    $('#profile-form').addEventListener('submit', (event) => { event.preventDefault(); setName($('#display-name').value); });
    $('#start-button').addEventListener('click', () => timerAction(state.room && state.room.running || !state.room && state.localRunning ? 'pause' : 'start').catch(showRoomError));
    $('#reset-button').addEventListener('click', () => timerAction('reset').catch(showRoomError));
    $('#skip-button').addEventListener('click', () => timerAction('skip').catch(showRoomError));
    $$('.mode-button').forEach((button) => button.addEventListener('click', () => timerAction('mode', { mode: button.dataset.mode }).catch(showRoomError)));
    $('#new-quote-button').addEventListener('click', () => { $('#kindness-message').textContent = QUOTES[Math.floor(Math.random() * QUOTES.length)]; });
    $('#new-break-button').addEventListener('click', () => { $('#break-idea-text').textContent = BREAKS[Math.floor(Math.random() * BREAKS.length)]; });
    $('#sound-enabled').addEventListener('change', (event) => toggleSound(event.currentTarget));
    $('#notifications-enabled').addEventListener('change', (event) => toggleNotifications(event.currentTarget));
    $$('[data-tab]').forEach((button) => button.addEventListener('click', () => selectTab(button.dataset.tab)));
    ['settings-dialog', 'profile-dialog'].forEach((id) => {
      $('#' + id).addEventListener('click', (event) => {
        if (event.target === $('#' + id)) $('#' + id).close();
      });
    });
    document.addEventListener('keydown', (event) => {
      if (event.altKey || event.ctrlKey || event.metaKey) return;
      const tag = event.target && event.target.tagName ? event.target.tagName.toLowerCase() : '';
      if (['input', 'textarea', 'select', 'button'].includes(tag) || $('#settings-dialog').open || $('#profile-dialog').open) return;
      const key = event.key.toLowerCase();
      if (event.code === 'Space') {
        event.preventDefault();
        timerAction(state.room && state.room.running || !state.room && state.localRunning ? 'pause' : 'start').catch(showRoomError);
      } else if (key === 'r') timerAction('reset').catch(showRoomError);
      else if (key === 'n') timerAction('skip').catch(showRoomError);
      else if (key === 's') openSettings();
    });
  }

  async function boot() {
    renderProfile();
    if (!Array.isArray(state.tasks)) state.tasks = [];
    state.tasks = state.tasks.filter((task) => task && typeof task.text === 'string').map((task) => ({
      id: String(task.id || makeId()), text: task.text.slice(0, 100),
      done: Boolean(task.done || task.completed), completedRounds: Number(task.completedRounds || 0)
    }));
    if (!state.activeTask || !state.tasks.some((task) => task.id === state.activeTask && !task.done)) {
      state.activeTask = (state.tasks.find((task) => !task.done) || {}).id || '';
    }
    saveTasks();
    renderTasks();
    renderToggles();
    applyScene();
    renderInspiration();
    bindEvents();
    renderTimer();
    updateStats();
    state.timerInterval = setInterval(() => {
      if (!state.room && state.localRunning && Date.now() >= state.localEnd) finishLocalSession();
      renderTimer();
    }, 250);
    const params = new URLSearchParams(window.location.search);
    const requestedRoom = params.get('room') || read(KEYS.room, '');
    if (requestedRoom) {
      joinRoom(requestedRoom).catch((error) => {
        write(KEYS.room, '');
        $('#room-error').textContent = 'That room is unavailable. Create a new one or enter another code.';
        toast(error.message);
      });
    }
    selectTab('focus');
  }
  boot();
})();