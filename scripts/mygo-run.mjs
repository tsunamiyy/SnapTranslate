import { spawn } from "node:child_process";
import path from "node:path";

const args = process.argv.slice(2);
const env = { ...process.env };
if (!env.GOFLAGS || !env.GOFLAGS.includes("-buildvcs=false")) {
  env.GOFLAGS = [env.GOFLAGS, "-buildvcs=false"].filter(Boolean).join(" ");
}

const isWin = process.platform === "win32";
const cmd = isWin
  ? process.env.ComSpec || "cmd.exe"
  : path.join("node_modules", ".bin", "mygo");
const spawnArgs = isWin
  ? ["/d", "/s", "/c", path.join("node_modules", ".bin", "mygo.cmd"), ...args]
  : args;

const child = spawn(cmd, spawnArgs, {
  stdio: "inherit",
  env,
});

child.on("exit", (code) => {
  process.exit(code ?? 0);
});
