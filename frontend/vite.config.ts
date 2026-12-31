import { fileURLToPath } from "node:url";
import { defineConfig } from "vite";
import { svelte } from "@sveltejs/vite-plugin-svelte";
import wails from "@wailsio/runtime/plugins/vite";

// https://vite.dev/config/
export default defineConfig({
  resolve: {
    alias: { $lib: fileURLToPath(new URL("./src/lib", import.meta.url)) },
  },
  server: {
    host: "127.0.0.1",
    port: Number(process.env.WAILS_VITE_PORT) || 9245,
    strictPort: true,
  },
  build: {
    // The oldest webviews Swara meets: WKWebView on macOS 13, WebKitGTK 2.42, current WebView2.
    target: ["safari16.4", "chrome120"],
    // Images are requested from the backend at runtime; nothing here is worth inlining by size.
    assetsInlineLimit: 0,
    reportCompressedSize: true,
  },
  plugins: [svelte(), wails("./bindings")],
  test: {
    include: ["src/**/*.test.ts"],
    environment: "node",
    pool: "threads",
    maxWorkers: 2,
  },
});
