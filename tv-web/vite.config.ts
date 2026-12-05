import { defineConfig } from "vite";

export default defineConfig({
  base: "./",
  build: {
    target: "es2018",
    outDir: "dist",
    assetsDir: "assets",
    cssCodeSplit: false,
    chunkSizeWarningLimit: 1600,
  },
});
