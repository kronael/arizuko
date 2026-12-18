// The chat page: agents, conversations, one open conversation. Served for the
// signed-in person (data-mode="user") and for a route-token guest
// (data-mode="guest"); the two differ only in the endpoints in `api`.
(function () {
  'use strict';
  var app = document.getElementById('chat');
  var guest = app.dataset.mode === 'guest';
  var token = app.dataset.token || '';
  var $ = function (id) { return document.getElementById(id); };
  var thread = $('thread'), form = $('composer'), box = $('msg'), errEl = $('err');
  var stopBtn = $('stop'), olderBtn = $('older'), jumpBtn = $('jump'), sendBtn = $('send');
  var attachBtn = $('attach'), picker = $('picker'), filesEl = $('files');
  var titleEl = $('title'), subEl = $('subtitle'), agentsEl = $('agents'), convsEl = $('convs');
  var phone = matchMedia('(max-width: 900px)');
  var MAX_BG = 3;
  var GUEST_PAGE = 100;
  var GUEST_KEEP_MS = 30 * 864e5;
  var LEGACY_PROBES = 4;
  var RESYNC_MS = 5000;
  var me = app.dataset.me || '';

  var folders = [];
  var curFolder = '';
  var convs = [];
  var cur = null;
  var marks = {};
  var streams = {};
  var drafts = {};
  var attached = {};
  var mediaOn = false, mediaMax = 0;
  var MAX_FILES = 5;
  var done = {};
  var navSeq = 0;
  var navPending = false;
  var sending = false;
  var blocked = false;

  var key = function (f, t) { return f + '\n' + t; };
  var seg = function (f) { return f.split('/').map(encodeURIComponent).join('/'); };
  var newTopic = function () { return 't' + crypto.randomUUID(); };
  var pageURL = function (f, t) {
    if (guest) return '/chat/' + encodeURIComponent(token) + '/' + (t ? '?topic=' + encodeURIComponent(t) : '');
    return '/me/?folder=' + encodeURIComponent(f) + (t ? '&topic=' + encodeURIComponent(t) : '');
  };

  // Endpoints. Everything else in this file is the same for both modes.
  var api = {
    agents: function () {
      if (guest) return Promise.resolve([app.dataset.folder]);
      return getJSON('/api/groups').then(function (b) {
        mediaOn = !!b.media;
        mediaMax = b.media_max_bytes || 0;
        if (attachBtn) attachBtn.hidden = !mediaOn;
        return b.data.map(function (g) { return g.folder; }).sort();
      });
    },
    convs: function (f) {
      if (guest) return loadGuestConvs();
      return getJSON('/api/groups/' + seg(f) + '/topics').then(function (b) {
        return b.data.map(function (t) { return { id: t.id, title: t.preview, at: Date.parse(t.last_at) || 0 }; });
      });
    },
    history: function (f, t, before) {
      var cursor = before ? '&before=' + encodeURIComponent(before.at) + '&before_id=' + encodeURIComponent(before.id) : '';
      if (guest) {
        return getJSON(historyURL(t) + (cursor && '?' + cursor.slice(1)))
          .then(function (a) {
            return { frames: a, more: a.filter(function (fr) { return fr.kind !== 'status'; }).length >= GUEST_PAGE };
          });
      }
      return getJSON('/api/groups/' + seg(f) + '/messages?topic=' + encodeURIComponent(t) + cursor).then(function (b) {
        return { frames: b.data, more: !!b.has_more };
      });
    },
    send: function (f, t, text, files) {
      var url = guest ? '/chat/' + encodeURIComponent(token) : '/api/groups/' + seg(f) + '/messages';
      var init = { method: 'POST', headers: { Accept: 'application/json' } };
      if (files.length) {
        init.body = new FormData();
        init.body.append('content', text);
        init.body.append('topic', t);
        files.forEach(function (file) { init.body.append('file', file, file.name); });
      } else {
        init.headers['Content-Type'] = 'application/json';
        init.body = JSON.stringify({ content: text, topic: t });
      }
      return fetch(url, init).then(function (r) {
        if (!r.ok) {
          return r.json().catch(function () { return {}; }).then(function (b) {
            throw new SendError(b.message || sendFailure(r.status));
          });
        }
        return r.json().then(function (b) { return guest && b.user ? { id: b.user.id } : b; });
      }, function () { throw new SendError('Not sent. The server did not answer. Try again.'); });
    },
    stream: function (f, t) {
      return guest
        ? '/chat/stream?token=' + encodeURIComponent(token) + '&topic=' + encodeURIComponent(t)
        : '/me/chats/' + seg(f) + '/' + encodeURIComponent(t) + '/sse';
    }
  };

  function SendError(m) { this.message = m; }
  function sendFailure(status) {
    if (status === 429) return 'Not sent. Too many messages. Wait a moment and try again.';
    if (status === 401 || status === 403) return 'Not sent. You are signed out or have no access. Sign in again.';
    return 'Not sent. The router did not answer. Try again.';
  }
  function getJSON(url) {
    return fetch(url, { headers: { Accept: 'application/json' } }).then(function (r) {
      if (!r.ok) throw new Error('HTTP ' + r.status);
      return r.json();
    });
  }

  function storeKey() { return 'arizuko-chat-' + app.dataset.store; }
  function readList(k) {
    try { return JSON.parse(localStorage.getItem(k)); } catch (e) { return null; }
  }
  function writeList(list) {
    try { localStorage.setItem(storeKey(), JSON.stringify(list)); } catch (e) { /* storage full or blocked */ }
    return list;
  }
  function historyURL(t) { return '/chat/' + encodeURIComponent(token) + '/' + encodeURIComponent(t) + '/messages'; }

  function loadGuestConvs() {
    var list = readList(storeKey());
    if (list) return Promise.resolve(list);
    var now = Date.now();
    var old = (readList('arz_chat_threads') || [])
      .filter(function (t) { return t.topic && now - (t.updated || 0) < GUEST_KEEP_MS; })
      .sort(function (a, b) { return (b.updated || 0) - (a.updated || 0); })
      .slice(0, 20);
    return adoptLegacy(old, 0, []).then(writeList);
  }

  function adoptLegacy(old, i, out) {
    if (i === old.length) return Promise.resolve(out);
    var t = old[i];
    var entry = { id: t.topic, title: t.title === 'New chat' ? '' : t.title || '', at: t.updated || 0 };
    var next = function () { return adoptLegacy(old, i + 1, out); };
    if (i >= LEGACY_PROBES) { out.push(entry); return next(); }
    return getJSON(historyURL(t.topic)).then(
      function (a) { if (a.length) out.push(entry); },
      function () { out.push(entry); }
    ).then(next);
  }
  function saveGuestConvs() {
    if (!guest) return;
    writeList(convs.filter(function (c) { return !c.local; }));
  }

  function el(tag, cls, text) {
    var n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text != null) n.textContent = text;
    return n;
  }
  function clear(n) { while (n.firstChild) n.removeChild(n.firstChild); }
  function srOnly(text) { return el('span', 'sr-only', text); }

  // ---- lists -----------------------------------------------------------

  function folderMark(f) {
    var run = false, unread = false;
    Object.keys(marks).forEach(function (k) {
      if (k.split('\n')[0] !== f) return;
      run = run || marks[k].run;
      unread = unread || marks[k].unread;
    });
    return { run: run, unread: unread };
  }
  function markNode(m) {
    var s = el('span', 'mark');
    s.setAttribute('data-mark', m.run ? 'run' : m.unread ? 'new' : '');
    if (m.run) { s.textContent = '…'; s.appendChild(srOnly('replying')); }
    else if (m.unread) { s.textContent = '●'; s.appendChild(srOnly('new reply')); }
    return s;
  }

  function renderAgents() {
    clear(agentsEl);
    folders.forEach(function (f) {
      var depth = 0, label = f;
      folders.forEach(function (o) {
        if (o !== f && f.indexOf(o + '/') === 0) { depth++; if (label === f || o.length > f.length - label.length - 1) label = f.slice(o.length + 1); }
      });
      var li = el('li');
      var a = el('a', 'agent');
      a.href = pageURL(f);
      a.style.paddingLeft = (0.75 + depth * 1) + 'rem';
      a.appendChild(el('span', 't', label));
      a.appendChild(markNode(folderMark(f)));
      if (f === curFolder) a.setAttribute('aria-current', 'true');
      a.addEventListener('click', function (e) {
        if (e.metaKey || e.ctrlKey || e.shiftKey || e.button) return;
        e.preventDefault();
        go(f, '', true);
      });
      li.appendChild(a);
      agentsEl.appendChild(li);
    });
  }

  function renderConvs() {
    var folder = curFolder;
    clear(convsEl);
    convs.forEach(function (c) {
      var li = el('li');
      var a = el('a', 'conv');
      a.href = pageURL(folder, c.id);
      a.appendChild(el('span', 't', c.title || 'New conversation'));
      a.appendChild(markNode(marks[key(folder, c.id)] || {}));
      if (cur && cur.topic === c.id) a.setAttribute('aria-current', 'true');
      a.addEventListener('click', function (e) {
        if (e.metaKey || e.ctrlKey || e.shiftKey || e.button) return;
        e.preventDefault();
        go(folder, c.id, true);
      });
      li.appendChild(a);
      convsEl.appendChild(li);
    });
  }

  function renderLists() { renderAgents(); renderConvs(); }

  function mark(f, t) {
    var k = key(f, t);
    return marks[k] || (marks[k] = { run: false, unread: false });
  }

  // ---- navigation ------------------------------------------------------

  function go(f, t, push) {
    var url = pageURL(f, t);
    if (push) history.pushState(null, '', url);
    return show(f, t);
  }

  function show(f, t) {
    var nav = ++navSeq;
    if (cur) drafts[cur.key] = box.value;
    navPending = true;
    syncSend();
    app.dataset.pane = (t || guest) ? 'conv' : 'list';
    var folderChanged = f !== curFolder;
    curFolder = f;
    if (folderChanged) { convs = []; renderConvs(); }
    var ready = folderChanged || !convs.length ? loadConvs(f, nav) : Promise.resolve(true);
    return ready.then(function (ok) {
      if (nav !== navSeq) return;
      if (!ok) {
        leaveCurrent();
        box.disabled = true;
        titleEl.textContent = f;
        subEl.textContent = '';
        notice('The conversations could not be loaded. Choose the agent again to retry.');
        app.dataset.pane = 'conv';
        navPending = false;
        syncSend();
        return;
      }
      if (!t) {
        if (phone.matches && !guest) {
          dropEmpty();
          leaveCurrent();
          navPending = false;
          syncSend();
          renderLists();
          return;
        }
        t = convs.length ? convs[0].id : newTopic();
        history.replaceState(null, '', pageURL(f, t));
        app.dataset.pane = 'conv';
      }
      return openConv(f, t);
    });
  }

  function leaveCurrent() {
    if (cur && !holdsStream(cur)) closeStream(cur.key);
    cur = null;
  }

  function loadConvs(f, nav) {
    return api.convs(f).then(function (list) {
      if (nav !== navSeq) return false;
      var local = convs.filter(function (c) { return c.local && !list.some(function (s) { return s.id === c.id; }); });
      convs = local.concat(list);
      if (!guest) convs.sort(function (a, b) { return (b.at || 0) - (a.at || 0); });
      renderLists();
      return true;
    }, function () {
      if (nav !== navSeq) return false;
      convs = [];
      renderLists();
      return false;
    });
  }

  function dropEmpty() {
    if (!cur || !cur.empty) return;
    convs = convs.filter(function (c) { return !(c.local && c.id === cur.topic); });
  }

  // ---- the open conversation -------------------------------------------

  function isStop(fr) { return fr.role === 'user' && fr.content.trim() === '/stop'; }

  function oldestOf(frames) {
    var m = frames.filter(function (fr) { return fr.kind !== 'status'; })[0];
    return m ? { at: m.created_at, id: m.id } : null;
  }

  function firstDrawn(frames) {
    var m = frames.filter(function (fr) { return fr.kind !== 'status' && !isStop(fr); })[0];
    return m ? { at: m.created_at, id: m.id } : null;
  }

  function holdsStream(c) { return mark(c.folder, c.topic).run || c.pending; }

  function openConv(f, t) {
    if (cur && (cur.folder !== f || cur.topic !== t)) {
      dropEmpty();
      if (!holdsStream(cur)) closeStream(cur.key);
    }
    var k = key(f, t);
    cur = { folder: f, topic: t, key: k, rendered: {}, ready: false, buf: [], more: false, oldest: null, empty: false, replied: true, sent: '', pending: false, failed: false };
    if (!convs.some(function (c) { return c.id === t; })) {
      cur.empty = true;
      convs.unshift({ id: t, title: '', at: Date.now(), local: true });
    }
    mark(f, t).unread = false;
    clear(thread);
    thread.appendChild(olderBtn);
    hide(olderBtn); hide(jumpBtn); hide(errEl);
    titleEl.textContent = f;
    var c = convs.filter(function (x) { return x.id === t; })[0];
    subEl.textContent = c && c.title ? c.title : 'New conversation';
    box.value = drafts[k] || '';
    box.disabled = false;
    renderFiles();
    sizeBox();
    navPending = false;
    syncSend();
    renderLists();
    setRunning(k, mark(f, t).run);
    var mine = cur;
    if (guest && !streams[k]) openStream(f, t, false);
    return api.history(f, t, null).then(function (h) {
      if (cur !== mine) return;
      h.frames.forEach(function (fr) { addFrame(fr, true); });
      mine.more = h.more;
      mine.oldest = oldestOf(h.frames);
      if (h.more) show_(olderBtn);
      mine.empty = mine.empty && !h.frames.length;
      setRunning(k, isRunning(h.frames, f, t));
      flush(mine);
      thread.scrollTop = thread.scrollHeight;
      if (!phone.matches) box.focus();
      if (!guest && !streams[k]) openStream(f, t, true);
    }, function () {
      if (cur !== mine) return;
      mine.ready = true;
      mine.failed = true;
      box.disabled = true;
      syncSend();
      notice('The messages could not be loaded. Reload the page to try again.');
    });
  }

  function flush(c) {
    c.ready = true;
    var q = c.buf;
    c.buf = [];
    q.forEach(function (x) { dispatch(c.key, x[0], x[1]); });
  }

  function isRunning(frames, f, t) {
    if (frames.some(function (fr) { return fr.kind === 'status' && fr.phase !== 'final'; })) return true;
    if (!mark(f, t).run) return false;
    var ids = frames.map(function (fr) { return fr.id; });
    var from = cur.sent ? ids.lastIndexOf(cur.sent) : lastUser(frames);
    if (from < 0) return !!cur.sent;
    return !frames.slice(from + 1).some(function (fr) {
      return fr.kind === 'status' ? fr.phase === 'final' : fr.role === 'assistant';
    });
  }

  function lastUser(frames) {
    for (var i = frames.length - 1; i >= 0; i--) if (frames[i].role === 'user') return i;
    return -1;
  }

  function loadOlder() {
    var c = cur;
    if (!c || !c.more || !c.oldest) return;
    olderBtn.disabled = true;
    api.history(c.folder, c.topic, c.oldest).then(function (h) {
      olderBtn.disabled = false;
      if (cur !== c) return;
      var before = thread.scrollHeight, top = thread.scrollTop;
      var anchor = olderBtn.nextSibling;
      h.frames.forEach(function (fr) {
        if (c.rendered[fr.id] || fr.id === undefined) return;
        var n = buildFrame(fr);
        if (n) thread.insertBefore(n, anchor);
      });
      c.more = h.more;
      c.oldest = oldestOf(h.frames) || c.oldest;
      if (!h.more) hide(olderBtn);
      thread.scrollTop = top + (thread.scrollHeight - before);
    }, function () {
      olderBtn.disabled = false;
      showErr('Older messages could not be loaded. Try again.');
    });
  }

  // ---- frames ----------------------------------------------------------

  function atBottom() { return thread.scrollHeight - thread.scrollTop - thread.clientHeight < 48; }

  // The server words a retry time in UTC; the person reads it in their own.
  function localTimes(text, at) {
    var day = (at || new Date().toISOString()).slice(0, 10);
    return text.replace(/\b(\d{2}:\d{2}:\d{2}) UTC\b/g, function (m, hms) {
      var d = new Date(day + 'T' + hms + 'Z');
      return isNaN(d) ? m : d.toLocaleTimeString();
    });
  }

  function buildFrame(f) {
    if (f.role === 'user' && f.content.trim() === '/stop') return null;
    var n;
    if (f.kind === 'status') {
      if (f.phase === 'final') return buildNotice(f);
      n = el('div', 'msg progress', localTimes(f.content, f.created_at));
      n.dataset.status = '1';
      n.dataset.turn = f.turn_id || '';
    } else if (f.role === 'user') {
      n = el('div', 'msg user');
      if (me && f.by && f.by !== me) {
        n.classList.add('other');
        n.appendChild(el('span', 'from', f.sender));
      }
      n.appendChild(document.createTextNode(f.content));
      n.dataset.text = f.content;
    } else {
      n = el('div', 'msg assistant md');
      if (f.html) {
        n.innerHTML = f.html;
        n.querySelectorAll('a[href]').forEach(function (a) { a.target = '_blank'; a.rel = 'noopener noreferrer'; });
      } else n.textContent = f.content;
    }
    n.dataset.id = f.id;
    n.dataset.at = f.created_at || '';
    if (f.local) n.dataset.local = '1';
    if (f.created_at) n.title = new Date(f.created_at).toLocaleString();
    cur.rendered[f.id] = n;
    return n;
  }

  function buildNotice(f) {
    var n = el('div', 'notice');
    n.dataset.id = f.id;
    n.dataset.final = '1';
    n.setAttribute('role', 'status');
    var ico = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
    ico.setAttribute('viewBox', '0 0 24 24');
    ico.setAttribute('aria-hidden', 'true');
    ico.innerHTML = '<path d="M12 3l10 18H2z"/><path d="M12 10v5"/><path d="M12 18h.01"/>';
    n.appendChild(ico);
    n.appendChild(el('span', 'why', localTimes(f.content, f.created_at) || 'The agent could not finish this reply.'));
    var b = el('button', 'btn-secondary', 'Retry');
    b.type = 'button';
    b.addEventListener('click', function () {
      var asked = Array.prototype.filter.call(thread.querySelectorAll('.msg.user'), function (u) { return u.dataset.id === f.turn_id; })[0];
      if (!asked) {
        showErr('The message to retry is further up. Show older messages, then retry.');
        return;
      }
      b.hidden = true;
      send(asked.dataset.text, false, true).then(function (ok) { if (!ok) b.hidden = false; });
    });
    n.appendChild(b);
    if (cur) cur.rendered[f.id] = n;
    return n;
  }

  // addFrame renders one frame once. A known id is replaced in place.
  function addFrame(f, history) {
    if (!f || f.id === undefined) return;
    var old = cur.rendered[f.id];
    var n = buildFrame(f);
    if (!n) return;
    var stick = atBottom();
    if (old) {
      old.replaceWith(n);
    } else {
      removeWaiting();
      thread.appendChild(n);
      if (!history && !stick && f.kind !== 'status' && f.role === 'assistant') show_(jumpBtn);
    }
    if (stick || (f.role === 'user' && !history)) thread.scrollTop = thread.scrollHeight;
    if (f.role === 'assistant' && f.kind !== 'status') cur.replied = true;
    if (f.kind === 'status' && f.phase === 'final') {
      if (f.turn_id) done[cur.key + '\n' + f.turn_id] = true;
      if (!history && endsPending(f.turn_id)) endTurn(cur.key);
    } else if (f.kind === 'status' && !history) {
      setRunning(cur.key, true);
    }
  }

  function removeWaiting() { var w = $('waiting'); if (w) w.remove(); }
  function showWaiting() {
    if ($('waiting')) return;
    var w = el('div', 'msg progress', 'Waiting for the agent…');
    w.id = 'waiting';
    thread.appendChild(w);
    thread.scrollTop = thread.scrollHeight;
  }

  function reconcileProgress(all) {
    var frames = all.filter(function (f) { return f.phase !== 'final'; });
    dropStaleProgress(frames);
    frames.forEach(function (f) { addFrame(f, false); });
    if (frames.length) removeWaiting();
  }

  function dropStaleProgress(frames) {
    var ids = {};
    frames.forEach(function (f) { ids[f.id] = true; });
    thread.querySelectorAll('[data-status="1"]').forEach(function (n) {
      if (!ids[n.dataset.id]) { delete cur.rendered[n.dataset.id]; n.remove(); }
    });
  }

  // ---- turn state ------------------------------------------------------

  function setRunning(k, on) {
    var parts = k.split('\n');
    mark(parts[0], parts[1]).run = on;
    if (cur && cur.key === k) {
      stopBtn.hidden = !on;
      app.dataset.running = on ? '1' : '';
    }
    renderLists();
  }

  function endsPending(turn) { return !cur.sent || !turn || turn === cur.sent; }

  function endTurn(k) {
    var m = marks[k];
    var wasRunning = m && m.run;
    var parts = k.split('\n');
    mark(parts[0], parts[1]).run = false;
    if (cur && cur.key === k) {
      removeWaiting();
      cur.sent = '';
      stopBtn.hidden = true;
      app.dataset.running = '';
      if (wasRunning && !cur.replied && !thread.querySelector('.notice:last-child')) {
        var n = el('div', 'msg progress', 'The agent finished without a reply.');
        thread.appendChild(n);
        if (atBottom()) thread.scrollTop = thread.scrollHeight;
      }
      if (!guest) refreshConvs();
    } else {
      mark(parts[0], parts[1]).unread = true;
      if (streams[k]) closeStream(k);
    }
    renderLists();
  }

  function refreshConvs() {
    var f = curFolder;
    api.convs(f).then(function (list) {
      if (f !== curFolder) return;
      var local = convs.filter(function (c) { return c.local && !list.some(function (s) { return s.id === c.id; }); });
      convs = local.concat(list);
      convs.sort(function (a, b) { return (b.at || 0) - (a.at || 0); });
      renderConvs();
    }, function () { /* the list keeps what it had */ });
  }

  // ---- streams ---------------------------------------------------------

  function closeStream(k) {
    var s = streams[k];
    if (!s) return;
    clearTimeout(s.timer);
    s.es.close();
    delete streams[k];
  }
  function closeCurrentStream() { if (cur) closeStream(cur.key); }

  function openStream(f, t, drawn) {
    var k = key(f, t);
    closeStream(k);
    var s = { es: new EventSource(api.stream(f, t)), folder: f, topic: t, seen: drawn, at: Date.now() };
    streams[k] = s;
    ['message', 'progress', 'delete', 'round_done'].forEach(function (ev) {
      s.es.addEventListener(ev, function (e) { if (streams[k] === s) dispatch(k, ev, e.data); });
    });
    s.es.addEventListener('open', function () {
      if (streams[k] !== s) return;
      if (s.seen && cur && cur.key === k) resync();
      s.seen = true;
    });
    s.es.onerror = function () {
      if (streams[k] !== s || s.es.readyState !== 2) return;
      s.timer = setTimeout(function () {
        if (streams[k] === s && ((cur && cur.key === k) || mark(f, t).run)) openStream(f, t, true);
      }, 3000);
    };
    capStreams();
  }

  // capStreams keeps the stream of the open conversation and at most MAX_BG
  // others; the oldest background stream closes and its mark stays "replying".
  function capStreams() {
    var bg = Object.keys(streams).filter(function (k) { return !cur || k !== cur.key; });
    bg.sort(function (a, b) { return streams[a].at - streams[b].at; });
    while (bg.length > MAX_BG) closeStream(bg.shift());
  }

  function resync() {
    var c = cur;
    if (!c.ready) return;
    c.ready = false;
    var settled = false;
    var timer = setTimeout(function () {
      if (settled) return;
      settled = true;
      flush(c);
    }, RESYNC_MS);
    api.history(c.folder, c.topic, null).then(function (h) {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      if (cur !== c) return;
      var first = firstDrawn(h.frames);
      if (h.more && first && !c.rendered[first.id]) {
        c.rendered = {};
        clear(thread);
        thread.appendChild(olderBtn);
        c.more = true;
        c.oldest = oldestOf(h.frames);
        show_(olderBtn);
      } else dropDeleted(c, h, first);
      var progress = h.frames.filter(function (fr) { return fr.kind === 'status' && fr.phase !== 'final'; });
      dropStaleProgress(progress);
      h.frames.forEach(function (fr) {
        if (fr.kind === 'status' && fr.phase === 'final' && c.rendered[fr.id]) return;
        addFrame(fr, true);
      });
      var running = isRunning(h.frames, c.folder, c.topic);
      if (!running) c.sent = '';
      setRunning(c.key, running);
      if (!running) removeWaiting();
      flush(c);
    }, function () {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      flush(c);
    });
  }

  function dropDeleted(c, h, first) {
    var ids = {};
    h.frames.forEach(function (fr) { ids[fr.id] = true; });
    var from = h.more && first ? Date.parse(first.at) : 0;
    thread.querySelectorAll('.msg[data-id]:not([data-status]):not([data-local])').forEach(function (n) {
      if (!ids[n.dataset.id] && Date.parse(n.dataset.at) > from) { delete c.rendered[n.dataset.id]; n.remove(); }
    });
  }

  function dispatch(k, ev, data) {
    var p;
    try { p = JSON.parse(data); } catch (e) { return; }
    if (p.turn_id && (ev === 'round_done' || ev === 'delete' || (ev === 'message' && p.kind === 'status' && p.phase === 'final'))) done[k + '\n' + p.turn_id] = true;
    if (cur && cur.key === k) {
      if (!cur.ready) { cur.buf.push([ev, data]); return; }
      if (ev === 'message') addFrame(p, false);
      else if (ev === 'progress') reconcileProgress(p.frames || []);
      else if (ev === 'delete') {
        var n = cur.rendered[p.id];
        if (n) {
          var wasProgress = n.dataset.status === '1';
          n.remove();
          delete cur.rendered[p.id];
          if (wasProgress && mark(cur.folder, cur.topic).run && endsPending(p.turn_id)) endTurn(k);
        }
      } else if (ev === 'round_done') {
        if (endsPending(p.turn_id)) endTurn(k);
      }
      return;
    }
    var parts = k.split('\n');
    if (ev === 'message') {
      if (p.kind === 'status') {
        if (p.phase === 'final') endTurn(k); else mark(parts[0], parts[1]).run = true;
      } else if (p.role === 'assistant') mark(parts[0], parts[1]).unread = true;
    } else if (ev === 'progress') {
      if ((p.frames || []).length) mark(parts[0], parts[1]).run = true;
    } else if (ev === 'delete' || ev === 'round_done') endTurn(k);
    renderLists();
  }

  // ---- sending ---------------------------------------------------------

  function showErr(text) { errEl.textContent = text; errEl.hidden = false; }
  function hide(n) { n.hidden = true; }
  function show_(n) { n.hidden = false; }
  function notice(text) { clear(thread); thread.appendChild(el('p', 'empty', text)); }

  function syncSend() {
    sendBtn.disabled = blocked || navPending || sending || !cur || cur.failed;
    if (attachBtn) attachBtn.disabled = sendBtn.disabled;
  }

  function filesOf(c) { return c && attached[c.key] || []; }

  function renderFiles() {
    clear(filesEl);
    filesOf(cur).forEach(function (file, i) {
      var li = el('li', 'file');
      li.appendChild(el('span', 't', file.name));
      var rm = el('button', 'btn-secondary', '\u00d7');
      rm.type = 'button';
      rm.setAttribute('aria-label', 'Remove ' + file.name);
      rm.addEventListener('click', function () { attached[cur.key].splice(i, 1); renderFiles(); box.focus(); });
      li.appendChild(rm);
      filesEl.appendChild(li);
    });
    filesEl.hidden = !filesOf(cur).length;
  }

  function send(text, quiet, retry) {
    var c = cur;
    var files = quiet || retry ? [] : filesOf(c).slice();
    if (!c || c.failed || navPending || (sending && !quiet)) return Promise.resolve(false);
    hide(errEl);
    if (!quiet) { sending = true; c.pending = true; syncSend(); }
    if (!quiet && !streams[c.key]) openStream(c.folder, c.topic, false);
    return api.send(c.folder, c.topic, text, files).then(function (r) {
      if (quiet) return true;
      sending = false;
      c.pending = false;
      syncSend();
      var shown = files.map(function (file) { return '[Document: ' + file.name + ']'; }).concat(text ? [text] : []).join(' ');
      if (files.length) attached[c.key] = filesOf(c).filter(function (file) { return files.indexOf(file) < 0; });
      var ended = !!(r && r.id && done[c.key + '\n' + r.id]);
      if (cur === c) {
        c.sent = ended ? '' : r && r.id || '';
        if (box.value.trim() === text) { box.value = ''; sizeBox(); }
        c.empty = false;
        if (r && r.id && !c.rendered[r.id]) addFrame({ id: r.id, role: 'user', kind: 'message', content: shown, created_at: new Date().toISOString(), local: true }, false);
        if (!ended) { c.replied = false; showWaiting(); }
        renderFiles();
      } else if ((drafts[c.key] || '').trim() === text) drafts[c.key] = '';
      if (!ended) setRunning(c.key, true);
      var row = convs.filter(function (x) { return x.id === c.topic; })[0];
      if (row && !row.title) { row.title = (text || shown).slice(0, 60); row.at = Date.now(); if (cur === c) subEl.textContent = row.title; }
      if (guest) { if (row) row.local = false; saveGuestConvs(); }
      renderLists();
      return true;
    }, function (e) {
      if (!quiet) { sending = false; c.pending = false; syncSend(); }
      showErr(e instanceof SendError ? e.message : 'Not sent. Try again.');
      return false;
    });
  }

  form.addEventListener('submit', function (e) {
    e.preventDefault();
    var text = box.value.trim();
    if (!text && !filesOf(cur).length) return;
    send(text);
  });
  if (attachBtn) {
    attachBtn.addEventListener('click', function () { picker.click(); });
    picker.addEventListener('change', function () {
      if (!cur) return;
      var picked = Array.prototype.slice.call(picker.files);
      picker.value = '';
      var big = picked.filter(function (file) { return mediaMax && file.size > mediaMax; })[0];
      var list = filesOf(cur).concat(picked.filter(function (file) { return file !== big; }));
      if (big) showErr(big.name + ' is larger than ' + Math.max(Math.floor(mediaMax / 1048576), 1) + ' MB.');
      else if (list.length > MAX_FILES) showErr('Attach up to ' + MAX_FILES + ' files.');
      else hide(errEl);
      list = list.slice(0, MAX_FILES);
      attached[cur.key] = list;
      renderFiles();
    });
  }
  box.addEventListener('keydown', function (e) {
    if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) { e.preventDefault(); form.requestSubmit(); }
  });
  function sizeBox() { box.style.height = 'auto'; box.style.height = Math.min(box.scrollHeight, 180) + 'px'; }
  box.addEventListener('input', sizeBox);

  stopBtn.addEventListener('click', function () { send('/stop', true); });
  olderBtn.addEventListener('click', loadOlder);
  jumpBtn.addEventListener('click', function () { thread.scrollTop = thread.scrollHeight; hide(jumpBtn); });
  thread.addEventListener('scroll', function () { if (atBottom()) hide(jumpBtn); });
  $('new').addEventListener('click', function () {
    go(curFolder, newTopic(), true);
  });
  $('back').addEventListener('click', function () {
    if (guest || !curFolder) { app.dataset.pane = 'list'; return; }
    go(curFolder, '', true);
  });
  addEventListener('popstate', fromURL);

  // ---- start -----------------------------------------------------------

  function fromURL() {
    var q = new URLSearchParams(location.search);
    var f = q.get('folder') || curFolder || folders[0];
    if (guest) f = folders[0];
    if (!f) return;
    show(f, q.get('topic') || '');
  }

  box.disabled = true;
  syncSend();
  var refused = app.dataset.refused;
  if (refused) {
    api.agents().then(function (a) { folders = a; renderAgents(); }, function () { /* the message above stays */ });
    return;
  }
  api.agents().then(function (a) {
    folders = a;
    if (!folders.length) {
      renderLists();
      notice('No agents yet. Ask the person who runs this instance for access.');
      blocked = true; box.disabled = true; syncSend();
      return;
    }
    fromURL();
  }, function () {
    notice('The agents could not be loaded. Reload the page to try again.');
  });
})();
