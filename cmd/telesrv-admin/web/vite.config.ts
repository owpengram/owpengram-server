import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

export default defineConfig({
  // Relative asset URLs: one dist works at the root and under a path prefix
  // (TELESRV_ADMIN_UI_BASE_PATH); the served <base href> anchors them.
  base: "./",
  plugins: [react()],
  build: {
    outDir: "dist",
    emptyOutDir: true
  },
  server: {
    port: 2410,
    proxy: {
      // changeOrigin stays off: the panel's CSRF check compares Origin with
      // Host, and the string shorthand would rewrite Host to the target,
      // so every login through the dev server failed "origin is not allowed".
      // TELESRV_ADMIN_DEV_API points it at a panel on another port.
      "/api": { target: process.env.TELESRV_ADMIN_DEV_API ?? "http://127.0.0.1:2600", changeOrigin: false }
    }
  }
});
