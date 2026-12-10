import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
import { fileURLToPath, URL } from "node:url";

// `npm run dev` proxies the API to a Burrow started with -http :8080.
export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: { "@": fileURLToPath(new URL("./src", import.meta.url)) },
  },
  build: {
    outDir: "dist",
    emptyOutDir: false, // keep dist/.gitkeep so `go build` works without a UI build
    assetsDir: "assets",
  },
  server: {
    proxy: { "/api": "http://localhost:8080" },
  },
});
