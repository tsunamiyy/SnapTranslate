import { defineConfig } from "mygo-cli";

export default defineConfig({
  name: "SnapTranslate",
  identifier: "com.learning.snaptranslate",
  version: "1.1.1",
  icon: "assets/icon.png",
  devUrl: "http://localhost:5174",
  devCommand: "pnpm run dev:web",
  buildCommand: "pnpm run build:web",
  frontendDist: "dist",
  bindings: "src/mygo.ts",
  out: "build",
});
