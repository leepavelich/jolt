import { defineConfig, type ProxyOptions } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";

const backend = process.env.JOLT_BACKEND ?? "http://127.0.0.1:8080";

const proxy: ProxyOptions = {
  target: backend,
  changeOrigin: false,
  configure(p) {
    p.on("proxyReq", (req, incoming) => {
      if (incoming.url?.startsWith("/api/events")) {
        req.setHeader("Accept-Encoding", "identity");
        req.setHeader("Cache-Control", "no-cache");
      }
    });
    p.on("proxyRes", (res, incoming) => {
      if (incoming.url?.startsWith("/api/events")) {
        res.headers["cache-control"] = "no-cache, no-transform";
        res.headers["x-accel-buffering"] = "no";
      }
    });
  },
};

export default defineConfig({
  plugins: [react(), tailwindcss()],
  server: {
    port: 5173,
    proxy: { "/api": proxy, "/auth": proxy },
  },
  build: {
    outDir: "dist",
    emptyOutDir: true,
    target: "es2022",
    cssCodeSplit: false,
    modulePreload: { polyfill: false },
    reportCompressedSize: true,
  },
});
