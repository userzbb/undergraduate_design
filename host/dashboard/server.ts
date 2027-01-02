// Live web dashboard for the AX7Z020 zcap acquisition board.
// Run: bun run host/dashboard/server.ts [--udp-port 5000] [--http-port 8080] [--bind 0.0.0.0]
// Board: zcap run --mode ramp --samples 1048576 --dest <host-ip>:5000 --out /tmp/zcap

import { createSocket } from "node:dgram";
import { join } from "node:path";

const flag = (name: string, fallback: string): string => {
  const index = Bun.argv.indexOf(name);
  return index >= 0 && index + 1 < Bun.argv.length ? Bun.argv[index + 1] : fallback;
};

const UDP_PORT = Number(flag("--udp-port", "5000"));
const HTTP_PORT = Number(flag("--http-port", "8080"));
const BIND = flag("--bind", "0.0.0.0");
const TRIGGER_FLAG = 1;

const UDP_BYTES = 1072;
const SAMPLES = 256;
const RING = 65536; // power of two, holds 65.5 ms at 1 MS/s
const RING_MASK = RING - 1;
const MAX_BUCKETS = 1024;

const ringValues = new Int16Array(RING);
const ringFlags = new Uint16Array(RING);
let ringWrite = 0;
let ringCount = 0;

let session: bigint | null = null;
const seen = new Set<number>();
let highest = -1;
let repeated = 0;
let reordered = 0;
let invalid = 0;
let foreign = 0;
let rampErrors = 0;
let events = 0;
let bytes = 0;
let lastAt = 0;
const recentTimes: number[] = [];
let recentFrames: FrameInfo[] = [];

interface FrameInfo {
  seq: number;
  first: number;
  rampOk: boolean;
  events: number;
  min: number;
  max: number;
}

function rampValue(index: number): number {
  const value = index & 0xffff;
  return value >= 0x8000 ? value - 0x10000 : value;
}

function resetCapture(): void {
  seen.clear();
  highest = -1;
  repeated = 0;
  reordered = 0;
  invalid = 0;
  foreign = 0;
  rampErrors = 0;
  events = 0;
  bytes = 0;
  ringWrite = 0;
  ringCount = 0;
  recentTimes.length = 0;
  recentFrames = [];
}

const SESSION_IDLE_MS = 1500;

function ingest(packet: Buffer): void {
  if (packet.length !== UDP_BYTES) {
    invalid++;
    return;
  }
  if (
    packet.toString("latin1", 0, 4) !== "ZUDP" ||
    packet.readUInt16LE(4) !== 1 ||
    packet.readUInt16LE(6) !== 16
  ) {
    invalid++;
    return;
  }
  const packetSession = packet.readBigUInt64LE(8);
  const frame = 16;
  if (
    packet.toString("latin1", frame, frame + 4) !== "ZCAP" ||
    packet.readUInt16LE(frame + 4) !== 1 ||
    packet.readUInt16LE(frame + 6) !== 32 ||
    packet.readUInt16LE(frame + 24) !== SAMPLES ||
    packet.readUInt16LE(frame + 26) !== 4 ||
    packet.readUInt32LE(frame + 28) !== 0 ||
    packetSession === 0n
  ) {
    invalid++;
    return;
  }
  if (session === null) {
    session = packetSession;
  } else if (packetSession !== session) {
    const idle = lastAt === 0 || Date.now() - lastAt > SESSION_IDLE_MS;
    if (!idle) {
      foreign++;
      return;
    }
    resetCapture();
    session = packetSession;
  }
  const sequence = packet.readBigUInt64LE(frame + 8);
  const first = packet.readBigUInt64LE(frame + 16);
  if (first !== BigInt(SAMPLES) * sequence || sequence > BigInt(Number.MAX_SAFE_INTEGER)) {
    invalid++;
    return;
  }
  const seq = Number(sequence);
  const firstIndex = Number(first);
  if (seen.has(seq)) {
    repeated++;
    return;
  }
  const base = frame + 32;
  let min = 32767;
  let max = -32768;
  let frameEvents = 0;
  let rampErrorsInFrame = 0;
  for (let i = 0; i < SAMPLES; i++) {
    const offset = base + i * 4;
    const value = packet.readInt16LE(offset);
    const sampleFlags = packet.readUInt16LE(offset + 2);
    if (sampleFlags & ~TRIGGER_FLAG) {
      invalid++;
      return;
    }
  }
  for (let i = 0; i < SAMPLES; i++) {
    const offset = base + i * 4;
    const value = packet.readInt16LE(offset);
    const sampleFlags = packet.readUInt16LE(offset + 2);
    if (value < min) min = value;
    if (value > max) max = value;
    if (sampleFlags & TRIGGER_FLAG) frameEvents++;
    if (value !== rampValue(firstIndex + i)) rampErrorsInFrame++;
    ringValues[(ringWrite + i) & RING_MASK] = value;
    ringFlags[(ringWrite + i) & RING_MASK] = sampleFlags;
  }
  ringWrite = (ringWrite + SAMPLES) & RING_MASK;
  ringCount = Math.min(RING, ringCount + SAMPLES);
  seen.add(seq);
  reordered += seq < highest ? 1 : 0;
  if (seq > highest) highest = seq;
  rampErrors += rampErrorsInFrame;
  events += frameEvents;
  bytes += packet.length;
  const now = performance.now();
  lastAt = Date.now();
  recentTimes.push(now);
  recentFrames.push({ seq, first: firstIndex, rampOk: rampErrorsInFrame === 0, events: frameEvents, min, max });
  if (recentFrames.length > 12) recentFrames.shift();
}

function rate(): number {
  const cutoff = performance.now() - 1000;
  let drop = 0;
  while (drop < recentTimes.length && recentTimes[drop] < cutoff) drop++;
  if (drop > 0) recentTimes.splice(0, drop);
  return recentTimes.length;
}

function stats(live: boolean): Record<string, unknown> {
  return {
    session: session === null ? null : `0x${session.toString(16)}`,
    live,
    frames: seen.size,
    expected: highest + 1,
    missing: Math.max(0, highest + 1 - seen.size),
    repeated,
    reordered,
    invalid,
    foreign,
    rampErrors,
    events,
    bytes,
    framesPerSecond: rate(),
    samplesPerSecond: ringCount > 0 ? rate() * SAMPLES : 0,
    lastSequence: highest >= 0 ? highest : null,
    lastAt: lastAt || null,
    recentFrames: recentFrames.slice(-8).reverse(),
  };
}

interface Wave {
  mode: "raw" | "envelope";
  count: number;
  values?: number[];
  events?: number[];
  buckets?: number[];
}

function waveform(windowSize: number): Wave {
  const take = Math.min(Math.max(256, windowSize), RING, ringCount);
  if (take === 0) return { mode: "raw", count: 0, values: [] };
  const start = (ringWrite - take + RING) & RING_MASK;
  if (take <= 2048) {
    const values: number[] = [];
    const eventPositions: number[] = [];
    for (let i = 0; i < take; i++) {
      const index = (start + i) & RING_MASK;
      values.push(ringValues[index]);
      if (ringFlags[index] & TRIGGER_FLAG) eventPositions.push(i);
    }
    return { mode: "raw", count: take, values, events: eventPositions };
  }
  const bucketCount = Math.min(MAX_BUCKETS, take);
  const buckets: number[] = [];
  for (let b = 0; b < bucketCount; b++) {
    const from = Math.floor((b * take) / bucketCount);
    const to = Math.floor(((b + 1) * take) / bucketCount);
    let lo = 32767;
    let hi = -32768;
    for (let i = from; i < to; i++) {
      const value = ringValues[(start + i) & RING_MASK];
      if (value < lo) lo = value;
      if (value > hi) hi = value;
    }
    buckets.push(lo, hi);
  }
  return { mode: "envelope", count: take, buckets };
}

function message(windowSize: number): string {
  const live = lastAt > 0 && Date.now() - lastAt < 1000;
  return JSON.stringify({ type: "tick", stats: stats(live), wave: waveform(windowSize) });
}

interface Client {
  window: number;
  send: (data: string) => void;
}

const clients = new Set<Client>();
const wsClients = new WeakMap<object, Client>();

setInterval(() => {
  if (clients.size === 0) return;
  for (const client of clients) {
    client.send(message(client.window));
  }
}, 50);

const udp = createSocket("udp4");
udp.on("message", (packet) => {
  try {
    ingest(packet);
  } catch {
    invalid++;
  }
});
udp.on("error", (error) => {
  console.error(`udp error: ${error.message}`);
});
udp.bind(UDP_PORT, BIND, () => {
  console.log(`udp listening on ${BIND}:${UDP_PORT}`);
});

const page = Bun.file(join(import.meta.dir, "index.html"));

const server = Bun.serve({
  port: HTTP_PORT,
  hostname: BIND === "0.0.0.0" ? "0.0.0.0" : BIND,
  fetch(request, self) {
    const url = new URL(request.url);
    if (url.pathname === "/ws") {
      if (self.upgrade(request)) return;
      return new Response("websocket upgrade failed", { status: 400 });
    }
    if (url.pathname === "/api/stats") {
      const live = lastAt > 0 && Date.now() - lastAt < 1000;
      return Response.json(stats(live));
    }
    if (url.pathname === "/" || url.pathname === "/index.html") {
      return new Response(page, { headers: { "content-type": "text/html; charset=utf-8" } });
    }
    return new Response("not found", { status: 404 });
  },
  websocket: {
    open(ws) {
      const client: Client = { window: 4096, send: (data: string) => ws.send(data) };
      wsClients.set(ws, client);
      clients.add(client);
      ws.send(message(client.window));
    },
    message(ws, raw) {
      const client = wsClients.get(ws);
      if (!client) return;
      try {
        const data: unknown = JSON.parse(String(raw));
        if (data && typeof data === "object" && "window" in data) {
          const requested = data.window;
          if (typeof requested === "number" && Number.isFinite(requested)) {
            client.window = Math.max(256, Math.min(RING, Math.floor(requested)));
          }
        }
      } catch {
        // ignore malformed control messages
      }
    },
    close(ws) {
      const client = wsClients.get(ws);
      if (client) {
        clients.delete(client);
        wsClients.delete(ws);
      }
    },
  },
});

console.log(`dashboard on http://localhost:${HTTP_PORT}  (board: zcap run ... --dest <host-ip>:${UDP_PORT})`);
