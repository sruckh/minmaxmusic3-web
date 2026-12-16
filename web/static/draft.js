// The generate form is a scratchpad a song is written in, not a fill-and-submit
// form. Two pages read and write the same draft: the form itself, which restores
// what was typed after a trip to History, and a song's detail page, which drops
// a finished song back into the form to be reworked. So the key, the field list
// and the defaults live here rather than in whichever template needed them first.
//
// The draft is scoped per user and dropped on logout (see layout.html), so a
// shared browser never hands one account's lyrics to the next.

const MM3_DRAFT_FIELDS = ['idea', 'title', 'lyrics', 'caption', 'dur', 'seed', 'bpm', 'key',
  'vocals', 'engine', 'cot', 'instrumental', 'mode', 'styleStrength', 'findLyrics', 'ace'];

function mm3Defaults() {
  // engine: which model runs this song. Keys match the store's engine
  //   constants; 'minimax' is the original and the fallback everywhere.
  // cot: YuE2's symbolic-planning depth. '' means "engine default" — the value
  //   is omitted from the request rather than guessed, so MiniMax (which has no
  //   such parameter) and YuE2 (whose default is 'full') both get what they
  //   expect from the same empty string.
  // instrumental: YuE2 only, and a real request parameter — it asks the worker
  //   for a wordless song. Kept in the draft because it is a choice the user
  //   made, unlike the assistant's notes which describe one draft.
  return { idea: '', title: '', lyrics: '', caption: '', dur: 30, seed: null, bpm: 96,
           key: 'C Major', vocals: true, engine: 'minimax', cot: '', instrumental: false,
           mode: 'create', styleStrength: 'balanced', findLyrics: false,
           ace: {mode: 'generate', instrumental: false, abc: '', source: '', sourceTitle: '',
                 streaming: true, count: 2, preserve: 'melody_and_chords', sampler: '', redo: '', score_batch: '',
                 duration: '', max_duration: '', bpm: '', keyscale: '', timesignature: ''} };
}

// window.MM3_USER is set by the head template; the empty name is the signed-out
// case, which never reaches a page that stores a draft.
function mm3DraftKey() {
  return 'mm3-draft:' + (window.MM3_USER || '');
}

// Every storage call is wrapped: private mode and a full quota both throw, and
// neither is a reason for the form to stop working.
function mm3ReadDraft() {
  try {
    const saved = JSON.parse(localStorage.getItem(mm3DraftKey()));
    return saved && typeof saved === 'object' ? saved : null;
  } catch { return null; }
}

function mm3WriteDraft(draft) {
  try { localStorage.setItem(mm3DraftKey(), JSON.stringify(draft)); } catch { /* the form still works */ }
}

function mm3ClearDraft() {
  try { localStorage.removeItem(mm3DraftKey()); } catch { /* nothing to drop */ }
}

// Dirty means "differs from a fresh page" — the test for whether there is
// anything worth saving, and whether overwriting it needs a warning first.
function mm3DraftIsDirty(draft) {
  if (!draft) return false;
  const d = mm3Defaults();
  return MM3_DRAFT_FIELDS.some(f => draft[f] !== undefined && JSON.stringify(draft[f]) !== JSON.stringify(d[f]));
}

// The slider and the stepper both read dur, so it has to land in range.
function mm3ClampDur(sec) {
  return Math.min(300, Math.max(15, parseInt(sec, 10) || 30));
}
