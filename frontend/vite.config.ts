import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// The Wails host embeds cmd/audio-link/web (//go:embed all:web), so the Vite
// build writes straight into that directory. prepare-web.mjs clears it first
// while keeping the tracked .gitkeep placeholder.
export default defineConfig({
  base: "./",
  plugins: [react()],
  build: {
    outDir: "../cmd/audio-link/web",
    emptyOutDir: false,
    target: "es2022",
    sourcemap: false,
  },
  server: {
    port: 5173,
    strictPort: false,
  },
});
