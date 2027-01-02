// Spectrum helpers and canvas renderer. Bin k maps to k * 46.875 Hz
// (48 kHz / 1024-point FFT), 512 bins -> 0..~24 kHz; magnitude 0..65535 is
// shown as dBFS from -100 dB to 0 dB. Colours are read from CSS tokens so a
// theme switch only changes variables.

import {
  SPECTRUM_BINS,
  SPECTRUM_DB_FLOOR,
  binFrequencyHz,
  clamp,
  magnitudeToDb,
} from "./format";

export interface SpectrumPeak {
  bin: number;
  frequencyHz: number;
  db: number;
}

export function findPeak(mags: number[]): SpectrumPeak | null {
  if (mags.length < 2) return null;
  let bestBin = 1;
  let bestMag = -1;
  const limit = Math.min(mags.length, SPECTRUM_BINS);
  for (let k = 1; k < limit; k++) {
    if (mags[k] > bestMag) {
      bestMag = mags[k];
      bestBin = k;
    }
  }
  if (bestMag < 0) return null;
  return { bin: bestBin, frequencyHz: binFrequencyHz(bestBin), db: magnitudeToDb(bestMag) };
}

function readToken(el: Element, name: string, fallback: string): string {
  const value = getComputedStyle(el).getPropertyValue(name).trim();
  return value || fallback;
}

export function drawSpectrum(canvas: HTMLCanvasElement, mags: number[] | null): void {
  const rect = canvas.getBoundingClientRect();
  const cssW = rect.width;
  const cssH = rect.height;
  if (cssW < 40 || cssH < 40) return;

  const dpr = window.devicePixelRatio || 1;
  const pixelW = Math.round(cssW * dpr);
  const pixelH = Math.round(cssH * dpr);
  if (canvas.width !== pixelW || canvas.height !== pixelH) {
    canvas.width = pixelW;
    canvas.height = pixelH;
  }
  const ctx = canvas.getContext("2d");
  if (!ctx) return;
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
  ctx.clearRect(0, 0, cssW, cssH);

  const ink = getComputedStyle(canvas).color || "black";
  const line = readToken(canvas, "--chart-line", ink);
  const fill = readToken(canvas, "--chart-fill", "transparent");
  const grid = readToken(canvas, "--chart-grid", "transparent");
  const axis = readToken(canvas, "--chart-axis", ink);
  const label = readToken(canvas, "--chart-label", ink);
  const font = readToken(canvas, "--font-mono", "monospace");
  const surface = readToken(canvas, "--surface-2", "transparent");

  const padL = 46;
  const padR = 16;
  const padT = 16;
  const padB = 28;
  const plotW = cssW - padL - padR;
  const plotH = cssH - padT - padB;
  if (plotW <= 0 || plotH <= 0) return;

  const xOfFreq = (hz: number) => padL + (hz / 24000) * plotW;
  const yOfDb = (db: number) =>
    padT + (1 - (clamp(db, SPECTRUM_DB_FLOOR, 0) - SPECTRUM_DB_FLOOR) / -SPECTRUM_DB_FLOOR) * plotH;

  // Plot ground (a hair off the card so the grid reads as a chart surface).
  ctx.fillStyle = surface;
  ctx.fillRect(padL, padT, plotW, plotH);

  // Grid + labels: dBFS on Y, linear frequency 0..24 kHz on X.
  ctx.font = `10px ${font}`;
  ctx.textBaseline = "middle";
  ctx.lineWidth = 1;

  const dbTicks = [0, -20, -40, -60, -80, -100];
  for (const db of dbTicks) {
    const y = Math.round(yOfDb(db)) + 0.5;
    ctx.strokeStyle = db === SPECTRUM_DB_FLOOR ? axis : grid;
    ctx.beginPath();
    ctx.moveTo(padL, y);
    ctx.lineTo(padL + plotW, y);
    ctx.stroke();
    ctx.fillStyle = label;
    ctx.textAlign = "right";
    ctx.fillText(db === 0 ? "0" : `−${Math.abs(db)}`, padL - 8, y);
  }
  ctx.fillStyle = label;
  ctx.textAlign = "left";
  ctx.fillText("dBFS", 6, padT - 1);

  const hzTicks = [0, 4000, 8000, 12000, 16000, 20000, 24000];
  ctx.textBaseline = "top";
  for (const hz of hzTicks) {
    const x = Math.round(xOfFreq(hz)) + 0.5;
    ctx.strokeStyle = hz === 0 || hz === 24000 ? axis : grid;
    ctx.beginPath();
    ctx.moveTo(x, padT);
    ctx.lineTo(x, padT + plotH);
    ctx.stroke();
    ctx.fillStyle = label;
    if (hz === 0) {
      ctx.textAlign = "left";
      ctx.fillText("0", x, padT + plotH + 7);
    } else if (hz === 24000) {
      ctx.textAlign = "right";
      ctx.fillText("24 kHz", x, padT + plotH + 7);
    } else {
      ctx.textAlign = "center";
      ctx.fillText(`${hz / 1000}k`, x, padT + plotH + 7);
    }
  }

  if (!mags || mags.length < 2 || mags.length !== SPECTRUM_BINS) return;

  const points: Array<[number, number]> = [];
  for (let k = 0; k < SPECTRUM_BINS; k++) {
    const x = padL + (k / (SPECTRUM_BINS - 1)) * plotW;
    const y = yOfDb(magnitudeToDb(mags[k]));
    points.push([x, y]);
  }

  // Filled area under the curve.
  ctx.beginPath();
  ctx.moveTo(points[0][0], padT + plotH);
  for (const [x, y] of points) ctx.lineTo(x, y);
  ctx.lineTo(points[points.length - 1][0], padT + plotH);
  ctx.closePath();
  ctx.fillStyle = fill;
  ctx.fill();

  // Spectrum line.
  ctx.beginPath();
  ctx.moveTo(points[0][0], points[0][1]);
  for (let i = 1; i < points.length; i++) ctx.lineTo(points[i][0], points[i][1]);
  ctx.strokeStyle = line;
  ctx.lineWidth = 1.5;
  ctx.lineJoin = "round";
  ctx.lineCap = "round";
  ctx.stroke();

  // Peak marker.
  const peak = findPeak(mags);
  if (peak) {
    const px = padL + (peak.bin / (SPECTRUM_BINS - 1)) * plotW;
    const py = yOfDb(peak.db);
    ctx.beginPath();
    ctx.arc(px, py, 3.2, 0, Math.PI * 2);
    ctx.fillStyle = surface;
    ctx.fill();
    ctx.beginPath();
    ctx.arc(px, py, 2.4, 0, Math.PI * 2);
    ctx.fillStyle = line;
    ctx.fill();
  }
}
