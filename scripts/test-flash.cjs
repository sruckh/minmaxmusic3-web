const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const root = path.join(__dirname, '..');

let reply;
const context = vm.createContext({
  document: { addEventListener() {}, querySelectorAll: () => [] },
  fetch: (...args) => reply(...args),
  confirm: () => true,
  URLSearchParams,
  setTimeout,
  clearTimeout,
});
vm.runInContext(fs.readFileSync(path.join(root, 'web/static/flash.js'), 'utf8'), context);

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
  console.log('Flash UI checks passed: deleting a finished run removes the card, not just the button.');
}
run().catch(error => { console.error(error); process.exitCode = 1; });
