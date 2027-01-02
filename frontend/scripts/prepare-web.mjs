// Clears the embedded assets directory before a build, keeping the tracked
// .gitkeep so `go embed all:web` still resolves in a clean checkout.
import { readdirSync, rmSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const outDir = resolve(here, "../../cmd/audio-link/web");

for (const entry of readdirSync(outDir)) {
  if (entry === ".gitkeep") continue;
  rmSync(join(outDir, entry), { recursive: true, force: true });
}
