import { spawnSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import zlib from "node:zlib";

const root = process.cwd();
const appVersion = "1.1.1";
const setupFileName = `SnapTranslate-Setup-${appVersion}.exe`;
const appExe = path.join(root, "build", "windows-amd64", "SnapTranslate.exe");
const payloadGz = path.join(root, "cmd", "setup", "payload.exe.gz");
const rapidTarGz = path.join(root, "cmd", "setup", "rapidocr.tar.gz");
const uiIcon = path.join(root, "cmd", "setup", "ui", "icon.png");
const appIcon = path.join(root, "assets", "icon.png");
const setupStageOut = path.join(root, ".setup-build-out");
const tempMygoJson = path.join(root, "mygo.setup.json");
const vendorCache = path.join(root, "vendor-cache");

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

function findRapidExeDir(dir, depth = 0) {
  if (!fs.existsSync(dir) || depth > 3) return "";
  const direct = path.join(dir, "RapidOCR-json.exe");
  if (fs.existsSync(direct)) return dir;
  for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
    if (ent.isDirectory()) {
      const found = findRapidExeDir(path.join(dir, ent.name), depth + 1);
      if (found) return found;
    }
  }
  return "";
}

// 优先打包 vendor-cache/ppocrv6（纯 Go 直调 ONNX + PP-OCRv6），否则回退检查 RapidOCR-json
function prepareEmbeddedEngine() {
  const ppocrv6Dir = path.join(vendorCache, "ppocrv6");
  const hasPPv6 =
    fs.existsSync(path.join(ppocrv6Dir, "onnxruntime.dll")) &&
    fs.existsSync(path.join(ppocrv6Dir, "det.onnx")) &&
    fs.existsSync(path.join(ppocrv6Dir, "rec.onnx")) &&
    (fs.existsSync(path.join(ppocrv6Dir, "dict.txt")) ||
      fs.existsSync(path.join(ppocrv6Dir, "rec_inference.yml")));

  const stageEngines = path.join(vendorCache, "engines-stage");

  if (hasPPv6) {
    const stageV6 = path.join(stageEngines, "ppocrv6");
    fs.rmSync(stageEngines, { recursive: true, force: true });
    fs.mkdirSync(stageV6, { recursive: true });

    for (const f of ["onnxruntime.dll", "det.onnx", "rec.onnx", "dict.txt", "rec_inference.yml"]) {
      const src = path.join(ppocrv6Dir, f);
      if (fs.existsSync(src)) {
        fs.copyFileSync(src, path.join(stageV6, f));
      }
    }
    fs.rmSync(rapidTarGz, { force: true });
    run("tar.exe", ["-czf", rapidTarGz, "-C", stageEngines, "."]);

    const portableDir = path.join(root, "build", "windows-amd64", "engines", "ppocrv6");
    fs.rmSync(portableDir, { recursive: true, force: true });
    fs.cpSync(stageV6, portableDir, { recursive: true });

    const tarMB = (fs.statSync(rapidTarGz).size / 1024 / 1024).toFixed(2);
    console.log(`      Bundled Pure Go ONNX + PP-OCRv6: ${tarMB} MB (.tar.gz)`);
    return "PP-OCRv6";
  }

  const rawExtractDir = path.join(vendorCache, "rapidocr-raw");
  const slimDir = path.join(stageEngines, "RapidOCR-json");
  let srcExeDir = findRapidExeDir(vendorCache);

  if (!srcExeDir) {
    const archive = path.join(vendorCache, "RapidOCR-json_v0.2.0.7z");
    if (fs.existsSync(archive) && fs.statSync(archive).size > 10 * 1024 * 1024) {
      console.log("      Extracting vendor-cache/RapidOCR-json_v0.2.0.7z...");
      fs.rmSync(rawExtractDir, { recursive: true, force: true });
      fs.mkdirSync(rawExtractDir, { recursive: true });
      run("tar.exe", ["-xf", archive, "-C", rawExtractDir]);
      srcExeDir = findRapidExeDir(rawExtractDir);
    }
  }

  if (!srcExeDir) {
    console.log("      [Info] No local PP-OCRv6 or RapidOCR bundle in vendor-cache/; building slim installer.");
    fs.writeFileSync(rapidTarGz, Buffer.alloc(0));
    return "NONE";
  }

  fs.rmSync(stageEngines, { recursive: true, force: true });
  fs.mkdirSync(path.join(slimDir, "models"), { recursive: true });

  for (const ent of fs.readdirSync(srcExeDir, { withFileTypes: true })) {
    if (!ent.isFile()) continue;
    const lower = ent.name.toLowerCase();
    if (lower === "rapidocr-json.exe" || lower.endsWith(".dll")) {
      fs.copyFileSync(path.join(srcExeDir, ent.name), path.join(slimDir, ent.name));
    }
  }

  const srcModels = path.join(srcExeDir, "models");
  const keepModels = [
    "ch_PP-OCRv4_det_infer.onnx",
    "ch_PP-OCRv4_rec_infer.onnx",
    "ch_ppocr_mobile_v2.0_cls_infer.onnx",
    "ppocr_keys_v1.txt",
    "config_chinese.txt",
  ];
  for (const name of keepModels) {
    const src = path.join(srcModels, name);
    if (fs.existsSync(src)) {
      fs.copyFileSync(src, path.join(slimDir, "models", name));
    }
  }

  fs.rmSync(rapidTarGz, { force: true });
  run("tar.exe", ["-czf", rapidTarGz, "-C", stageEngines, "."]);

  const portableEngineDir = path.join(root, "build", "windows-amd64", "engines", "RapidOCR-json");
  fs.rmSync(portableEngineDir, { recursive: true, force: true });
  fs.cpSync(slimDir, portableEngineDir, { recursive: true });

  const tarMB = (fs.statSync(rapidTarGz).size / 1024 / 1024).toFixed(2);
  console.log(`      Bundled slim RapidOCR-json (PP-OCRv4): ${tarMB} MB (.tar.gz)`);
  return "RapidOCR-PP-OCRv4";
}

console.log("[1/4] Building main SnapTranslate.exe...");
run(process.execPath, ["scripts/mygo-run.mjs", "build", "-skip-installer"]);

if (!fs.existsSync(appExe)) {
  console.error("Missing built SnapTranslate.exe at:", appExe);
  process.exit(1);
}

console.log("[2/4] Compressing SnapTranslate.exe & preparing embedded offline OCR engine...");
const rawExe = fs.readFileSync(appExe);
const gzBuf = zlib.gzipSync(rawExe, { level: zlib.constants.Z_BEST_COMPRESSION });
fs.writeFileSync(payloadGz, gzBuf);
fs.copyFileSync(appIcon, uiIcon);
console.log(
  `      App payload compressed: ${(rawExe.length / 1024 / 1024).toFixed(2)} MB -> ${(gzBuf.length / 1024 / 1024).toFixed(2)} MB`
);
const embeddedKind = prepareEmbeddedEngine();

console.log(`[3/4] Compiling standalone ${setupFileName} with app icon...`);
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
fs.rmSync(rapidTarGz, { force: true });

fs.rmSync(path.join(root, "build", "windows-amd64", ".mygo-files"), { force: true });

const sizeMB = (fs.statSync(finalSetup).size / 1024 / 1024).toFixed(2);
console.log(
  `\n✓ Built single-file installer: build/${setupFileName} (${sizeMB} MB, embedded OCR: ${embeddedKind})`
);
