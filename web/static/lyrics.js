// Lookup is a draft operation, never a generation. The selected file and its
// results live only on this page; draft.js owns every persisted preference.
function mm3Cover() {
  return {
    lookupAvailable: !!window.MM3_LYRICS_ENABLED,
    sourceFile: null, lookingUp: false, lookupMessage: '',
    lyricCandidates: [], lyricChoice: '0', lookupAbort: null, lookupSerial: 0,
    referenceLyrics: '', referenceConfirmed: false, referenceLabel: '', manualReference: false,
    coverLyricsMode: 'write', fitPreview: null, fitting: false, fitMessage: '',

    findCoverReference() {
      this.findLyrics = true;
      this.lookupLyrics();
    },
    confirmManualReference() {
      if (!this.referenceLyrics.trim()) return;
      this.referenceConfirmed = true; this.referenceLabel = 'Pasted original lyrics';
      this.fitPreview = null; this.fitMessage = ''; this.error = '';
      if (this.$refs.referenceDetails) this.$refs.referenceDetails.open = false;
    },
    useOriginalLyrics() {
      if (!this.referenceConfirmed) return;
      this.lyrics = this.referenceLyrics;
      this.fitPreview = null; this.fitMessage = 'Original lyrics added.';
    },
    coverContext() {
      return { idea: this.coverLyricsMode === 'own' ? '' : this.idea,
        lyrics: this.coverLyricsMode === 'write' ? '' : this.lyrics,
        reference_lyrics: this.referenceLyrics, style: this.caption };
    },

    clearCoverReference() {
      this.referenceLyrics = ''; this.referenceConfirmed = false;
      this.referenceLabel = ''; this.manualReference = false;
      this.fitPreview = null; this.fitMessage = '';
    },
    lyricsMatchChanged() {
      this.clearCoverReference();
      this.describeLyricsMatch();
    },
    useAsReference() {
      const words = this.selectedLyrics();
      if (!words) return;
      this.clearCoverReference();
      this.referenceLyrics = words;
      const match = this.lyricCandidates[Number(this.lyricChoice)];
      this.referenceLabel = [match.artist, match.title].filter(Boolean).join(' — ');
      this.referenceConfirmed = true;
      this.error = '';
    },
    fitContextBytes() {
      return new TextEncoder().encode(Object.values(this.coverContext()).map(s => s.trim()).join('')).length;
    },
    coverFitKey() {
      return JSON.stringify([this.engine, this.mode, this.coverLyricsMode, this.lookupSerial, this.referenceLyrics,
        this.referenceConfirmed, this.lyrics, this.idea, this.caption]);
    },
    async fitLyrics() {
      if (this.thinking) return;
      if (!this.isCover || !this.referenceConfirmed || !this.referenceLyrics.trim()) {
        this.error = 'Review the reference lyrics and confirm they match your recording before fitting.';
        return;
      }
      const context = this.coverContext();
      if (this.coverLyricsMode === 'original' || (!context.idea.trim() && !context.lyrics.trim())) {
        this.error = this.coverLyricsMode === 'write' ? 'Enter a topic for the new lyrics.' : 'Paste your lyrics first.';
        return;
      }
      if (this.fitBytes > this.assistantLimit) {
        this.error = 'The combined idea, lyrics, reference and style exceed the input limit. Shorten them before fitting.';
        return;
      }
      const key = this.coverFitKey();
      this.thinking = true; this.fitting = true; this.error = '';
      this.fitPreview = null; this.fitMessage = '';
      try {
        const body = new URLSearchParams({ action: 'fit_cover', mode: 'cover', engine: this.engine || 'yue2',
          reference_confirmed: '1', ...context });
        const res = await fetch('/assistant', { method: 'POST', body });
        if (!res.ok) { this.error = await mm3AssistantError(res); return; }
        const d = await res.json().catch(() => null);
        if (!d || typeof d.input !== 'string' || !d.input.trim()) {
          this.error = await mm3AssistantError(res); return;
        }
        if (key !== this.coverFitKey()) {
          this.fitMessage = 'The recording or text changed while fitting. Your words are unchanged; request a new proposal.';
          return;
        }
        this.fitPreview = { lyrics: d.input, notes: Array.isArray(d.notes) ? d.notes : [], key };
      } catch { this.error = 'Network problem — retry fitting. Your words are unchanged.'; }
      finally { this.thinking = false; this.fitting = false; }
    },
    applyFittedLyrics() {
      if (!this.fitPreview) return;
      if (!this.isCover || this.fitPreview.key !== this.coverFitKey()) {
        this.fitMessage = 'The recording or text changed. Request a new proposal before applying.';
        return;
      }
      this.lyrics = this.fitPreview.lyrics;
      this.notes = this.fitPreview.notes;
      this.fitPreview = null;
      this.fitMessage = 'Draft added. You can edit the lyrics below.';
      this.openLyrics = true;
    },

    cancelLyricsLookup() {
      this.lookupSerial++;
      if (this.lookupAbort) this.lookupAbort.abort();
      this.lookupAbort = null;
      this.lookingUp = false;
      this.lookupMessage = 'Lookup cancelled. You can supply your own words.';
    },
    resetRecording() {
      this.cancelLyricsLookup();
      this.clearCoverReference();
      this.sourceFile = null;
      this.lyricCandidates = [];
      this.lookupMessage = '';
      if (this.$refs.sourceUpload) this.$refs.sourceUpload.value = '';
    },
    recordingChanged(file) {
      this.cancelLyricsLookup();
      this.clearCoverReference();
      this.lyricCandidates = [];
      this.lookupMessage = '';
      this.sourceFile = file || null;
      if (file && (file.size === 0 || file.size > 64 * 1024 * 1024)) {
        this.lookupMessage = 'Choose a nonempty recording under 64 MB.';
        this.sourceFile = null;
        this.$refs.sourceUpload.value = '';
        return;
      }
    },
    matchLabel(match) {
      return [match.artist, match.title, match.version, match.album].filter(Boolean).join(' — ');
    },
    selectedLyrics() {
      const match = this.lyricCandidates[Number(this.lyricChoice)];
      return match && !match.instrumental ? match.lyrics : '';
    },
    describeLyricsMatch() {
      const match = this.lyricCandidates[Number(this.lyricChoice)];
      if (!match) return;
      this.lookupMessage = match.instrumental ? 'This match is marked instrumental; no lyrics were found.'
        : match.lyrics ? 'Check the song and words below.'
        : 'No lyrics for this match. Try another or paste the original words.';
    },
    async lookupLyrics() {
      if (!this.isCover || !this.findLyrics || !this.sourceFile || !this.lookupAvailable) return;
      this.cancelLyricsLookup();
      const serial = this.lookupSerial;
      const abort = new AbortController();
      this.lookupAbort = abort;
      this.lookingUp = true;
      this.lyricCandidates = [];
      this.lookupMessage = 'Identifying the recording and looking for lyrics…';
      const body = new FormData();
      body.append('source_upload', this.sourceFile);
      body.append('find_lyrics', '1');
      try {
        const response = await fetch('/lyrics/lookup', { method: 'POST', body, signal: abort.signal });
        const data = await response.json();
        if (serial !== this.lookupSerial) return;
        if (!response.ok) {
          this.lookupMessage = data.error || 'Lyrics lookup failed. You can still generate without it.';
          return;
        }
        this.lyricCandidates = data.candidates || [];
        this.lyricChoice = String(data.autoSelect >= 0 ? data.autoSelect : 0);
        if (!this.lyricCandidates.length) {
          this.lookupMessage = this.isAce ? 'No match. Supply the words or choose Instrumental.' : 'No recording match found. Supply the words or leave them blank for transcription.';
        } else {
          this.describeLyricsMatch();
        }
        if (data.warnings && data.warnings.length) this.lookupMessage += ' ' + data.warnings.join(' ');
      } catch (error) {
        if (serial === this.lookupSerial && error.name !== 'AbortError') {
          this.lookupMessage = 'Lyrics lookup failed. Retry or supply your own words.';
        }
      } finally {
        if (serial === this.lookupSerial) {
          this.lookingUp = false;
          this.lookupAbort = null;
        }
      }
    }
  };
}
