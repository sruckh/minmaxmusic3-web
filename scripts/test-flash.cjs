const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const root = path.join(__dirname, '..');

let reply, audioContext;
class FakeAudioContext {
  constructor() {
    this.currentTime = 0;
    this.nodes = [];
    this.closed = false;
    audioContext = this;
  }
  async resume() {}
  async close() { this.closed = true; }
  createBuffer(channels, frames, rate) {
    const data = Array.from({ length: channels }, () => new Float32Array(frames));
    return { duration: frames / rate, getChannelData: i => data[i] };
  }
  createBufferSource() {
    const node = {
      buffer: null,
      connect() {},
      start(at) { this.at = at; audioContext.nodes.push(this); },
    };
    return node;
  }
}
const context = vm.createContext({
  document: { addEventListener() {}, querySelectorAll: () => [] },
  fetch: (...args) => reply(...args),
  confirm: () => true,
  URLSearchParams,
  setTimeout,
  clearTimeout,
  atob,
  AudioContext: FakeAudioContext,
});
vm.runInContext(fs.readFileSync(path.join(root, 'web/static/flash.js'), 'utf8'), context);

function pcm(frames) {
  return Buffer.alloc(frames * 8).toString('base64');
}

async function run() {
  let removedRoot = false;
  let removedFired = false;
  const card = { remove() { removedRoot = true; } };
  const button = { remove() { removedFired = true; } };
  reply = async () => ({ ok: true, json: async () => ({ state: 'failed' }) });
  const job = vm.runInContext('flashJob()', context);
  // In Alpine a click handler's $el is the button that fired, not the card.
  job.$el = button;
  job.watchTake('demo', card);
  await new Promise(done => setTimeout(done, 0));
  assert.equal(job.job.state, 'failed');
  reply = async (url, options) => {
    assert.equal(url, '/flash/jobs/demo');
    assert.equal(options.body.get('action'), 'delete');
    return { ok: true };
  };
  await job.control('delete');
  assert.equal(removedRoot, true, 'delete must remove the whole card');
  assert.equal(removedFired, false, 'delete must not remove only the button');

  // Player: chunks are queued and scheduled on the AudioContext timeline with
  // bounded lookahead; a slow poll creates one lead-in gap, never dropped audio.
  const player = vm.runInContext('flashPlayer()', context);
  await player.start();
  assert.equal(player.play('take', [{ Start: 0, PCM: pcm(48000) }, { Start: 48000, PCM: pcm(48000) }]), '');
  assert.equal(audioContext.nodes.length, 2, 'two contiguous buffers scheduled');
  assert.ok(Math.abs(audioContext.nodes[0].at - 0.2) < 1e-6, 'first buffer gets a short lead');
  assert.ok(Math.abs(audioContext.nodes[1].at - 1.2) < 1e-6, 'second buffer follows without a gap');
  assert.match(player.query(), /after=96000/);

  // Poll arrives late: playback catches up, next chunk resumes with a lead.
  audioContext.currentTime = 4.2;
  player.play('take', [{ Start: 96000, PCM: pcm(48000) }]);
  assert.equal(audioContext.nodes.length, 3, 'late chunk is still played');
  assert.ok(Math.abs(audioContext.nodes[2].at - 4.4) < 1e-6, 'late chunk starts with LEAD after now');

  // Faster than real time: schedule only HORIZON seconds ahead and queue the
  // rest, without advancing the download cursor past unscheduled audio.
  player.stop();
  await player.start();
  audioContext.currentTime = 0;
  const burst = Array.from({ length: 10 }, (_, i) => ({ Start: i * 48000, PCM: pcm(48000) }));
  player.play('take', burst);
  assert.equal(audioContext.nodes.length, 5, 'only the lookahead horizon is scheduled now');
  audioContext.currentTime = 6;
  await new Promise(done => setTimeout(done, 200));
  assert.equal(audioContext.nodes.length, 10, 'queued buffers are scheduled as time advances');
  assert.equal(audioContext.nodes[9].at, 10.2, 'all bursts played contiguously');
  player.stop();
  assert.equal(audioContext.closed, true);

  console.log('Flash UI checks passed: delete removes the card; live preview queues and schedules audio without gaps or drops.');
}
run().catch(error => { console.error(error); process.exitCode = 1; });
