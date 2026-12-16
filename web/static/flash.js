// Retain a token across lost responses and rapid double clicks, but not edits.
const flashSubmissions = new WeakMap();
document.addEventListener('input', event => flashSubmissions.delete(event.target.form));
document.addEventListener('submit', ({target: form}) => {
  if (form.getAttribute('hx-post') !== '/jobs' || form.elements.engine?.value !== 'ace_music_v1_flash') return;
  if (!flashSubmissions.has(form)) {
    flashSubmissions.set(form, Array.from(crypto.getRandomValues(new Uint32Array(4))).join('-'));
  }
  const token = document.createElement('input');
  token.type = 'hidden'; token.name = 'submission'; token.value = flashSubmissions.get(form);
  form.append(token);
  setTimeout(() => token.remove(), 0);
}, true);
document.addEventListener('htmx:after:request', ({detail: {ctx}}) => {
  const form = ctx.sourceElement, token = flashSubmissions.get(form);
  if (token && ctx.response.ok) {
    setTimeout(() => { if (flashSubmissions.get(form) === token) flashSubmissions.delete(form); }, 800);
  }
});

// The editor never replaces a draft with a validation response without consent.
function flashEditor() {
  return {
    shift: '', tempo: '', busy: false, message: '', proposal: '', revision: 0,
    reset() { this.revision++; this.proposal = ''; this.message = ''; },
    async check(action, abc) {
      this.reset();
      const rev = this.revision;
      this.busy = true;
      this.message = action === 'edit' ? 'Adjusting…' : 'Checking with Flash…';
      try {
        const body = new URLSearchParams({action, abc, transpose: this.shift || '', tempo: this.tempo || ''});
        const response = await fetch('/flash/score', {method: 'POST', body});
        if (!response.ok) throw Error(await response.text());
        const data = await response.json();
        if (rev !== this.revision) return;
        if (data.abc !== abc) this.proposal = data.abc;
        this.message = data.trimmed ? 'Flash trimmed the score. Compare the complete bars before rendering.' :
          action === 'edit' ? 'Review the changes below.' : 'Valid score.';
      } catch (e) { if (rev === this.revision) this.message = e.message; }
      finally { this.busy = false; }
    }
  };
}

// The server holds a short rolling preview. Decode stereo float32 in absolute
// frame order; Web Audio handles resampling to the listener's output device.
//
// Chunks arrive in poll responses that may be faster or slower than real time,
// so keep decoded buffers in a queue and schedule them on the AudioContext
// timeline with a bounded lookahead. Never drop a received chunk: advancing
// the download cursor past dropped audio makes the preview jump and stutter.
function flashPlayer() {
  const LEAD = 0.2;      // lead when starting or recovering from a gap
  const HORIZON = 5;     // seconds of audio scheduled in Web Audio ahead
  let context, cursor = 0, take = '', pending = [], next = -1, pumpTimer = null;

  function clearPump() {
    if (pumpTimer) { clearTimeout(pumpTimer); pumpTimer = null; }
  }
  function pump() {
    clearPump();
    if (!context || !pending.length) return;
    const now = context.currentTime;
    if (next < now) next = now + LEAD;
    while (pending.length && next < now + HORIZON) {
      const buffer = pending.shift();
      const node = context.createBufferSource();
      node.buffer = buffer;
      node.connect(context.destination);
      node.start(next);
      next += buffer.duration;
    }
    if (pending.length) pumpTimer = setTimeout(pump, 120);
  }
  function stop() {
    clearPump();
    if (context) context.close().catch(() => {});
    context = null; cursor = 0; take = ''; pending = []; next = -1;
  }
  return {
    stop,
    async start() {
      stop();
      context = new AudioContext();
      await context.resume();
    },
    query() { return context ? `?listen=1&after=${cursor}&take=${encodeURIComponent(take)}` : ''; },
    play(id, chunks) {
      if (!context) return '';
      if (id !== take) {
        if (take) { stop(); return 'Next variation ready to preview.'; }
        take = id; cursor = 0;
      }
      let notice = '';
      for (const chunk of chunks || []) {
        const raw = atob(chunk.PCM);
        if (!raw.length || raw.length % 8) continue;
        const frames = raw.length / 8;
        const skip = Math.max(0, cursor - chunk.Start);
        if (skip >= frames) continue;
        if (chunk.Start > cursor) notice = 'Joined mid-take. The final recording will include the earlier audio.';
        cursor = chunk.Start + frames;
        const bytes = new DataView(Uint8Array.from(raw, c => c.charCodeAt(0)).buffer);
        const buffer = context.createBuffer(2, frames - skip, 48000);
        const left = buffer.getChannelData(0), right = buffer.getChannelData(1);
        for (let i = skip; i < frames; i++) {
          left[i - skip] = bytes.getFloat32(i * 8, true);
          right[i - skip] = bytes.getFloat32(i * 8 + 4, true);
        }
        pending.push(buffer);
      }
      pump();
      return notice;
    }
  };
}

function flashJob() {
  const player = flashPlayer();
  let path, timer, disposed = false, generation = 0;
  return {
    job: {}, live: {}, notice: '', listening: false, sending: false, pending: '', root: null,
    watchTake(id, root) { this.root = root || null; path = '/flash/jobs/' + encodeURIComponent(id); this.poll(); },
    destroy() { disposed = true; clearTimeout(timer); player.stop(); },
    get actions() {
      switch (this.job.state) {
        case 'queued': return this.job.action ? [] : ['cancel'];
        case 'running': return this.live.Controllable ? (this.job.mode === 'score/transcribe' ? ['cancel'] : ['pause','stop','cancel']) : [];
        case 'paused': return ['resume','stop','cancel','delete'];
        case 'interrupted': return ['resume','delete'];
        case 'uncertain': return ['check','delete'];
        case 'partial': return ['continue','delete'];
        case 'failed': case 'cancelled': case 'stopped': case 'succeeded': return ['delete'];
        default: return [];
      }
    },
    async toggle() {
      if (this.listening) { player.stop(); this.listening = false; return; }
      document.querySelectorAll('audio').forEach(el => el.pause());
      try { await player.start(); this.listening = true; this.notice = 'Waiting for audio…'; clearTimeout(timer); this.poll(); }
      catch { player.stop(); this.notice = 'Live playback is unavailable. Listen to the finished recording instead.'; }
    },
    async control(action) {
      if (this.sending || this.pending) return;
      if (action === 'cancel' && !confirm('Cancel this take without saving its unfinished audio?')) return;
      if (action === 'delete' && !confirm('Delete this run and any songs it saved? This cannot be undone.')) return;
      this.sending = true;
      try {
        const body = new URLSearchParams({action, take: this.live.Take || ''});
        const res = await fetch(path, {method: 'POST', body});
        if (!res.ok) throw Error(await res.text());
        if (action === 'delete') {
          this.destroy();
          // $el inside a click handler is the button that fired, not the
          // component root; use the section captured when the monitor started.
          const card = this.root || (this.$el && this.$el.closest('.ace-controls'));
          if (card) card.remove();
          return;
        }
        this.pending = action; this.notice = 'Requested: ' + action;
        clearTimeout(timer); await this.poll();
      } catch (e) { this.notice = e.message; }
      finally { this.sending = false; }
    },
    async poll() {
      const seq = ++generation;
      try {
        const res = await fetch(path + player.query(), {cache: 'no-store'});
        if (res.status === 404 || res.redirected) { player.stop(); this.notice = 'Take unavailable. Refresh to check your session.'; return; }
        if (!res.ok) throw Error();
        const data = await res.json();
        if (disposed || seq !== generation) return;
        const {audio, live, ...job} = data;
        if (job.state !== this.job.state || live?.Take !== this.live.Take) { this.pending = ''; this.notice = ''; }
        this.job = job; this.live = live || {};
        if (!['running','queued'].includes(job.state)) { player.stop(); this.listening = false; return; }
        if (this.listening && audio?.length) {
          this.notice = player.play(live.Take, audio);
          if (!player.query()) this.listening = false;
        }
      } catch { this.notice = 'Reconnecting to this take…'; }
      if (!disposed && seq === generation) timer = setTimeout(() => this.poll(), this.listening ? 250 : 2000);
    }
  };
}
