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

export function mergeTranscript(prev: string, next: string): string {
  const incoming = next.trim();
  if (incoming === "") return prev;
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
  if (k === nextU.length) return base;
  if (k === prevU.length) return incoming;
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
