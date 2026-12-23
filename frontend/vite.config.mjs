import { defineConfig } from "vite";

export default defineConfig({
  build: { outDir: "dist-ui" },
  server: {
    host: "127.0.0.1",
    strictPort: true,
    proxy: {
      "^/v1/recommendations$": { target: "http://127.0.0.1:8080" },
    },
  },
  preview: { host: "127.0.0.1", strictPort: true },
});
