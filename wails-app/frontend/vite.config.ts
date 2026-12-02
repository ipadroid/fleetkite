import { readFileSync } from "node:fs";
import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

const baseVersion = readFileSync(new URL("../../VERSION", import.meta.url), "utf8").trim();

// https://vitejs.dev/config/
export default defineConfig({
  plugins: [react()],
  define: {
    __FLEETKITE_VERSION__: JSON.stringify(process.env.FLEETKITE_DISPLAY_VERSION ?? `${baseVersion}-dev`),
  },
  build: {
    rollupOptions: {
      input: { desktop: 'index.html', terminal: 'terminal.html' },
    },
  },
  server: {
    port: 3721,
  },
});
