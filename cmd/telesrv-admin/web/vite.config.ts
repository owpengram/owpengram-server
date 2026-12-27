import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import type { Plugin } from "vite";

// 73 Gravity UI icons clip their paths with <clipPath id="a"> covering the
// whole 16x16 box. Every instance on a page repeats id="a", and url(#a)
// resolves to the first one in the document -- when that first copy sits in a
// hidden subtree (the collapsed sidebar on a phone) every later copy of any
// such icon clips to nothing and renders blank. The clip is a no-op (it is
// the full viewBox), so it is dropped at build time.
function gravityIconClipFix(): Plugin {
  return {
    name: "gravity-icon-clip-fix",
    enforce: "pre",
    transform(code, id) {
      if (!/[\\/]@gravity-ui[\\/]icons[\\/]/.test(id) || !code.includes("url(#a)")) return null;
      return { code: code.replace(/\{ clipPath: "url\(#a\)" \}/g, "null"), map: null };
    }
  };
}

export default defineConfig({
  // Relative asset URLs: one dist works at the root and under a path prefix
  // (TELESRV_ADMIN_UI_BASE_PATH); the served <base href> anchors them.
  base: "./",
  plugins: [gravityIconClipFix(), react()],
  optimizeDeps: {
    // Pre-bundling would skip the clip fix above in the dev server.
    exclude: ["@gravity-ui/icons"]
  },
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
