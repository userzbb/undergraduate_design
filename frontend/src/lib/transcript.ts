// Rolling-transcript helpers mirrored from internal/local/transcript.go.
// Overlapping ASR windows repeat most of the previous text; these functions
// merge the overlap (case/punctuation-insensitive at CJK-character / word
// level) and split complete sentences from the trailing live fragment so the
// preview subtitle behaves like the local engine.

export interface TranscriptUnit {
  key: string;
  start: number;
  end: number;
}

function isCJK(ch: string): boolean {
  const cp = ch.codePointAt(0) ?? 0;
  return (
    (cp >= 0x3040 && cp <= 0x30ff) ||
    (cp >= 0x3400 && cp <= 0x4dbf) ||
    (cp >= 0x4e00 && cp <= 0x9fff) ||
    (cp >= 0xf900 && cp <= 0xfaff) ||
    (cp >= 0xac00 && cp <= 0xd7af)
  );
}

const WORD_RUNE = /[\p{L}\p{N}\p{M}]/u;
const PUNCT_RUNE = /\p{P}/u;

function lastChar(s: string): string {
  let last = "";
  for (const ch of s) last = ch;
  return last;
}

function firstChar(s: string): string {
  for (const ch of s) return ch;
  return "";
}

export function tokenizeTranscript(s: string): TranscriptUnit[] {
  const units: TranscriptUnit[] = [];
  let word = "";
  let wordStart = -1;
  let wordEnd = -1;
  let offset = 0;
  const flush = () => {
    if (word.length > 0) {
      units.push({ key: word.toLowerCase(), start: wordStart, end: wordEnd });
      word = "";
      wordStart = -1;
      wordEnd = -1;
    }
  };
  for (const ch of s) {
    const end = offset + ch.length;
    if (isCJK(ch)) {
      flush();
      units.push({ key: ch, start: offset, end });
    } else if (WORD_RUNE.test(ch)) {
      if (wordStart < 0) wordStart = offset;
      wordEnd = end;
      word += ch.toLowerCase();
    } else {
      flush();
    }
    offset = end;
  }
  flush();
  return units;
}

function needsSpace(prev: string, next: string): boolean {
  const asciiWord = (ch: string) => /^[A-Za-z0-9]$/.test(ch);
  if (asciiWord(prev) && asciiWord(next)) return true;
  return ".!?,;:".includes(prev) && asciiWord(next);
}

function joinTranscript(prev: string, added: string): string {
  const left = prev.replace(/[ \t]+$/u, "");
  let right = added.trim();
  if (right === "") return left;
  if (left === "") return right;
  if (PUNCT_RUNE.test(lastChar(left))) {
    right = right.replace(/^\p{P}+/u, "");
    if (right === "") return left;
  }
  if (needsSpace(lastChar(left), firstChar(right))) return `${left} ${right}`;
  return left + right;
}

const FUZZY_MIN_OVERLAP = 4;
const FUZZY_MAX_INDEL = 2;
const FUZZY_MAX_EDITS = 4;
const FUZZY_MAX_OVERLAP = 128;
const MIN_REPEAT_UNIT = 4;
const MAX_REPEAT_UNIT = 64;
const MIN_NEAR_DUP_TOKENS = 4;
const MAX_NEAR_DUP_EDIT_RATIO = 5;
const MAX_NEAR_DUP_EDIT_CAP = 3;
const MAX_NEAR_DUP_CONTAIN_GAP = 2;

function overlapEditsAllowed(overlapLen: number): number {
  const allow = Math.floor(overlapLen / 4);
  if (allow < 1) return 1;
  if (allow > FUZZY_MAX_EDITS) return FUZZY_MAX_EDITS;
  return allow;
}

function tokenEditDistance(a: TranscriptUnit[], b: TranscriptUnit[], limit: number): number {
  if (Math.abs(a.length - b.length) > limit) return limit + 1;
  let prev = new Array<number>(b.length + 1);
  let cur = new Array<number>(b.length + 1);
  for (let j = 0; j <= b.length; j++) prev[j] = j;
  for (let i = 1; i <= a.length; i++) {
    cur[0] = i;
    for (let j = 1; j <= b.length; j++) {
      const cost = a[i - 1].key === b[j - 1].key ? 0 : 1;
      cur[j] = Math.min(prev[j] + 1, cur[j - 1] + 1, prev[j - 1] + cost);
    }
    const tmp = prev;
    prev = cur;
    cur = tmp;
  }
  return prev[b.length];
}

function fuzzySuffixPrefixOverlap(
  prev: TranscriptUnit[],
  next: TranscriptUnit[],
): { nextConsumed: number; prevUsed: number; edits: number } | null {
  const maxB = Math.min(prev.length, next.length, FUZZY_MAX_OVERLAP);
  if (maxB < FUZZY_MIN_OVERLAP) return null;
  let bestScore = 0;
  let bestB = 0;
  let bestA = 0;
  let bestEdits = 0;
  for (let b = maxB; b >= FUZZY_MIN_OVERLAP; b--) {
    const aMin = Math.max(1, b - FUZZY_MAX_INDEL);
    const aMax = Math.min(prev.length, b + FUZZY_MAX_INDEL);
    for (let a = aMin; a <= aMax; a++) {
      const allowed = overlapEditsAllowed(Math.max(a, b));
      const d = tokenEditDistance(prev.slice(prev.length - a), next.slice(0, b), allowed);
      if (d > allowed) continue;
      const score = b - 2 * d;
      if (
        score > bestScore ||
        (score === bestScore && (d < bestEdits || (d === bestEdits && b > bestB)))
      ) {
        bestScore = score;
        bestB = b;
        bestA = a;
        bestEdits = d;
      }
    }
  }
  if (bestA === 0) return null;
  return { nextConsumed: bestB, prevUsed: bestA, edits: bestEdits };
}

function unitsEqual(a: TranscriptUnit[], b: TranscriptUnit[]): boolean {
  if (a.length !== b.length) return false;
  for (let i = 0; i < a.length; i++) {
    if (a[i].key !== b[i].key) return false;
  }
  return true;
}

export function collapseRepeats(text: string): string {
  const units = tokenizeTranscript(text);
  if (units.length < 2 * MIN_REPEAT_UNIT) return text;
  let out = "";
  let cursor = 0;
  let i = 0;
  while (i < units.length) {
    let collapsed = false;
    const maxUnit = Math.min(MAX_REPEAT_UNIT, Math.floor((units.length - i) / 2));
    for (let unitLen = MIN_REPEAT_UNIT; unitLen <= maxUnit; unitLen++) {
      let copies = 1;
      while (
        i + (copies + 1) * unitLen <= units.length &&
        unitsEqual(
          units.slice(i, i + unitLen),
          units.slice(i + copies * unitLen, i + (copies + 1) * unitLen),
        )
      ) {
        copies++;
      }
      if (copies < 2) continue;
      out += text.slice(cursor, units[i + unitLen - 1].end);
      const end = i + copies * unitLen;
      cursor = units[end - 1].end;
      i = end;
      collapsed = true;
      break;
    }
    if (!collapsed) i++;
  }
  if (cursor === 0) return text;
  return out + text.slice(cursor);
}

export function mergeTranscript(prev: string, next: string): string {
  let incoming = next.trim();
  if (incoming === "") return prev;
  incoming = collapseRepeats(incoming);
  const base = prev.trim();
  if (base === "") return incoming;
  const prevU = tokenizeTranscript(base);
  const nextU = tokenizeTranscript(incoming);
  if (prevU.length === 0 || nextU.length === 0) return joinTranscript(base, incoming);
  const maxK = Math.min(prevU.length, nextU.length);
  let k = 0;
  for (let cand = maxK; cand >= 1; cand--) {
    let match = true;
    const offset = prevU.length - cand;
    for (let i = 0; i < cand; i++) {
      if (prevU[offset + i].key !== nextU[i].key) {
        match = false;
        break;
      }
    }
    if (match) {
      k = cand;
      break;
    }
  }
  let prevUsed = k;
  if (k < Math.min(prevU.length, nextU.length, FUZZY_MAX_OVERLAP)) {
    const fuzzy = fuzzySuffixPrefixOverlap(prevU, nextU);
    if (fuzzy && fuzzy.nextConsumed > k && fuzzy.nextConsumed - 2 * fuzzy.edits >= k) {
      k = fuzzy.nextConsumed;
      prevUsed = fuzzy.prevUsed;
    }
  }
  if (k === nextU.length) return base;
  if (prevUsed === prevU.length) return incoming;
  if (k === 0) return joinTranscript(base, incoming);
  return joinTranscript(base, incoming.slice(nextU[k - 1].end));
}

export function pendingTranscript(emitted: string, merged: string): string {
  if (emitted === "") return merged;
  if (merged.startsWith(emitted)) return merged.slice(emitted.length);
  const emittedU = tokenizeTranscript(emitted);
  const mergedU = tokenizeTranscript(merged);
  if (emittedU.length === 0) return merged;
  if (mergedU.length <= emittedU.length) {
    for (let i = 0; i < mergedU.length; i++) {
      if (mergedU[i].key !== emittedU[i].key) return merged;
    }
    return "";
  }
  for (let i = 0; i < emittedU.length; i++) {
    if (mergedU[i].key !== emittedU[i].key) return merged;
  }
  return merged.slice(mergedU[emittedU.length].start);
}

const SENTENCE_TERMINATORS = "。！？!?;；…\n.";
const CLOSING_PUNCT = "”’\"')）]］】》」』〕";

export interface SentenceSplit {
  sentences: string[];
  tail: string;
  tailStart: number;
}

export function splitSentences(text: string): SentenceSplit {
  const chars = Array.from(text);
  const offsets: number[] = [];
  let off = 0;
  for (const ch of chars) {
    offsets.push(off);
    off += ch.length;
  }
  offsets.push(off);
  const sentences: string[] = [];
  let start = 0;
  let i = 0;
  while (i < chars.length) {
    if (SENTENCE_TERMINATORS.includes(chars[i])) {
      let end = i + 1;
      while (end < chars.length && CLOSING_PUNCT.includes(chars[end])) end++;
      const nextChar = end < chars.length ? chars[end] : "";
      if (chars[i] === "." && nextChar !== "" && /[\p{L}\p{N}]/u.test(nextChar)) {
        i++;
        continue;
      }
      const seg = chars.slice(start, end).join("").trim();
      if (seg !== "") sentences.push(seg);
      start = end;
      i = end;
      continue;
    }
    i++;
  }
  let ts = start;
  while (ts < chars.length && /\s/u.test(chars[ts])) ts++;
  return { sentences, tail: chars.slice(ts).join("").trim(), tailStart: offsets[ts] };
}

export function capLiveTail(tail: string, maxRunes: number): { head: string; rest: string } {
  const chars = Array.from(tail);
  if (maxRunes <= 0 || chars.length <= maxRunes) return { head: "", rest: tail };
  let cut = -1;
  for (let i = maxRunes - 1; i > 0; i--) {
    if ("，,；;、 \t".includes(chars[i])) {
      cut = i + 1;
      break;
    }
  }
  if (cut <= 0) cut = maxRunes;
  return {
    head: chars.slice(0, cut).join("").trim(),
    rest: chars.slice(cut).join("").trim(),
  };
}

export function captionKey(text: string): string {
  return tokenizeTranscript(text)
    .map((u) => u.key)
    .join("\u0000");
}

function splitCaptionKey(key: string): string[] {
  if (key === "") return [];
  const parts = key.split("\u0000");
  if (parts.length > 0 && parts[parts.length - 1] === "") parts.pop();
  return parts;
}

function containsTokenRun(long: string[], short: string[]): boolean {
  if (short.length === 0 || short.length > long.length) return false;
  for (let start = 0; start + short.length <= long.length; start++) {
    let match = true;
    for (let i = 0; i < short.length; i++) {
      if (long[start + i] !== short[i]) {
        match = false;
        break;
      }
    }
    if (match) return true;
  }
  return false;
}

function keyEditDistance(a: string[], b: string[], limit: number): number {
  if (Math.abs(a.length - b.length) > limit) return limit + 1;
  let prev = new Array<number>(b.length + 1);
  let cur = new Array<number>(b.length + 1);
  for (let j = 0; j <= b.length; j++) prev[j] = j;
  for (let i = 1; i <= a.length; i++) {
    cur[0] = i;
    for (let j = 1; j <= b.length; j++) {
      const cost = a[i - 1] === b[j - 1] ? 0 : 1;
      cur[j] = Math.min(prev[j] + 1, cur[j - 1] + 1, prev[j - 1] + cost);
    }
    const tmp = prev;
    prev = cur;
    cur = tmp;
  }
  return prev[b.length];
}

export function captionsNearDuplicate(a: string, b: string): boolean {
  if (a === b) return true;
  let ta = splitCaptionKey(a);
  let tb = splitCaptionKey(b);
  if (ta.length > tb.length) {
    const tmp = ta;
    ta = tb;
    tb = tmp;
  }
  const short = ta.length;
  const long = tb.length;
  if (short < MIN_NEAR_DUP_TOKENS || long === 0) return false;
  if (long - short <= MAX_NEAR_DUP_CONTAIN_GAP && containsTokenRun(tb, ta)) return true;
  let allowed = Math.floor(short / MAX_NEAR_DUP_EDIT_RATIO);
  if (allowed < 1) allowed = 1;
  if (allowed > MAX_NEAR_DUP_EDIT_CAP) allowed = MAX_NEAR_DUP_EDIT_CAP;
  if (long - short > allowed) return false;
  return keyEditDistance(ta, tb, allowed) <= allowed;
}
