import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

export default defineConfig({
  base: "./", // the server adds <base href> for a base path
  plugins: [react()],
  build: { assetsInlineLimit: 0, emptyOutDir: true },
  server: { proxy: { "/api": "http://127.0.0.1:8080" } },
});
