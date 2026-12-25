import { spawnSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import zlib from "node:zlib";

const root = process.cwd();
const appVersion = "1.1.1";
const setupFileName = `SnapTranslate-Setup-${appVersion}.exe`;
const appExe = path.join(root, "build", "windows-amd64", "SnapTranslate.exe");
const payloadGz = path.join(root, "cmd", "setup", "payload.exe.gz");
const uiIcon = path.join(root, "cmd", "setup", "ui", "icon.png");
const appIcon = path.join(root, "assets", "icon.png");
const setupStageOut = path.join(root, ".setup-build-out");
const tempMygoJson = path.join(root, "mygo.setup.json");

function run(cmd, args, extraEnv = {}) {
  const env = { ...process.env, ...extraEnv };
  if (!env.GOFLAGS || !env.GOFLAGS.includes("-buildvcs=false")) {
    env.GOFLAGS = [env.GOFLAGS, "-buildvcs=false"].filter(Boolean).join(" ");
  }
  const r = spawnSync(cmd, args, { stdio: "inherit", env });
  if (r.status !== 0) {
    process.exit(r.status ?? 1);
  }
}

console.log("[1/4] Building main SnapTranslate.exe...");
run(process.execPath, ["scripts/mygo-run.mjs", "build", "-skip-installer"]);

if (!fs.existsSync(appExe)) {
  console.error("Missing built SnapTranslate.exe at:", appExe);
  process.exit(1);
}

console.log("[2/4] Compressing SnapTranslate.exe into embedded gzip payload...");
const rawExe = fs.readFileSync(appExe);
const gzBuf = zlib.gzipSync(rawExe, { level: zlib.constants.Z_BEST_COMPRESSION });
fs.writeFileSync(payloadGz, gzBuf);
fs.copyFileSync(appIcon, uiIcon);
console.log(
  `      Payload compressed: ${(rawExe.length / 1024 / 1024).toFixed(2)} MB -> ${(gzBuf.length / 1024 / 1024).toFixed(2)} MB`
);

console.log(`[3/4] Compiling standalone ${setupFileName} with app icon...`);
// Temporarily build cmd/setup via mygo build so it automatically compiles and embeds the Windows .ico resource!
const origConfig = path.join(root, "mygo.config.ts");
const backupConfig = path.join(root, ".mygo.config.ts.bak");
fs.renameSync(origConfig, backupConfig);
fs.rmSync(setupStageOut, { recursive: true, force: true });

try {
  const setupCfg = {
    name: "SnapTranslate-Setup",
    identifier: "com.learning.snaptranslate.setup",
    version: appVersion,
    icon: "assets/icon.png",
    main: "./cmd/setup",
    frontendDist: "cmd/setup/ui",
    bindings: ".setup-build-out/setup-mygo.ts",
    out: ".setup-build-out",
  };
  fs.writeFileSync(path.join(root, "mygo.json"), JSON.stringify(setupCfg, null, 2));
  run(process.execPath, [
    "scripts/mygo-run.mjs",
    "build",
    "-skip-installer",
    "-skip-build-command",
  ]);
} finally {
  fs.rmSync(path.join(root, "mygo.json"), { force: true });
  fs.rmSync(tempMygoJson, { force: true });
  fs.renameSync(backupConfig, origConfig);
}

const builtSetup = path.join(setupStageOut, "windows-amd64", "SnapTranslate-Setup.exe");
const finalSetup = path.join(root, "build", setupFileName);
if (!fs.existsSync(builtSetup)) {
  console.error("Failed to find built setup executable at:", builtSetup);
  process.exit(1);
}

console.log(`[4/4] Finalizing build/${setupFileName}...`);
fs.copyFileSync(builtSetup, finalSetup);
fs.rmSync(setupStageOut, { recursive: true, force: true });
fs.rmSync(payloadGz, { force: true });

// Keep a clean portable directory without leftover manifest noise
fs.rmSync(path.join(root, "build", "windows-amd64", ".mygo-files"), { force: true });

const sizeMB = (fs.statSync(finalSetup).size / 1024 / 1024).toFixed(2);
console.log(`\n✓ Built single-file installer: build/${setupFileName} (${sizeMB} MB)`);
