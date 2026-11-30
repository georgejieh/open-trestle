import { defineConfig } from "vitest/config";
import react from "@vitejs/plugin-react";

// The trestle binary serves only /, /favicon.svg and
// /assets/index-<hash>.(js|css) under a CSP of script-src 'self' and
// style-src 'self', so the build writes one script and one stylesheet with
// those names and nothing inline.
export default defineConfig({
  base: "/",
  plugins: [react()],
  // The tests also load the desktop app's page.
  server: { fs: { allow: [".", "../desktop/ui"] } },
  build: {
    outDir: "../internal/webui/dist",
    emptyOutDir: true,
    sourcemap: false,
    assetsInlineLimit: 0,
    cssCodeSplit: false,
    modulePreload: false,
    rolldownOptions: {
      output: {
        entryFileNames: "assets/index-[hash].js",
        chunkFileNames: "assets/index-[hash].js",
        assetFileNames: "assets/index-[hash][extname]",
      },
    },
  },
  test: {
    environment: "jsdom",
    setupFiles: ["./src/test-setup.ts"],
    restoreMocks: true,
  },
});
