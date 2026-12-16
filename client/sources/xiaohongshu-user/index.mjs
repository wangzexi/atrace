// Run with bun index.mjs. Only Ego accesses the signed-in Xiaohongshu session.
import { spawn } from "node:child_process";
import { rename } from "node:fs/promises";
import { createInterface } from "node:readline";

const env = process.env;
const config = await Bun.file(import.meta.dir + "/config.json").json();
const statePath = import.meta.dir + "/state.json";
const state = Bun.file(statePath);
const options = {
  profileId: config.profileId,
  accountId: config.accountId,
  source: env.ATRACE_SOURCE || "xiaohongshu-user",
  server: env.ATRACE_SERVER?.replace(/\/$/, ""),
  token: env.ATRACE_TOKEN,
  targets: env.ATRACE_TARGET ? env.ATRACE_TARGET.split(",").map(id => id.trim()) : [],
  full: env.ATRACE_FULL === "1",
  dry: env.ATRACE_DRY_RUN === "1" || process.argv.includes("--dry-run"),
  state: await state.exists() ? await state.json() : {},
};
if (!/^[0-9a-f]{24}$/.test(options.accountId || "")) throw new Error("Set accountId in config.json to the Xiaohongshu account to read");
if (!options.dry && !options.server) throw new Error("Set ATRACE_SERVER");

// Ego evaluates a single script from stdin without a module directory.
const build = await Bun.build({ entrypoints: [import.meta.dir + "/ego.mjs"], target: "browser" });
if (!build.success) throw new AggregateError(build.logs);
const script = await build.outputs[0].text();
const child = spawn(env.ATRACE_EGO || "ego-browser", ["nodejs"], { detached: true, stdio: ["pipe", "pipe", "pipe"] });
const closed = new Promise((resolve, reject) => {
  child.on("error", reject);
  child.on("close", resolve);
});
function signalGroup(signal) {
  if (child.pid) {
    try { process.kill(-child.pid, signal); } catch (error) { if (error.code !== "ESRCH") throw error; }
  }
}
let escalation;
function stop() {
  if (escalation) return;
  signalGroup("SIGTERM");
  escalation = setTimeout(() => signalGroup("SIGKILL"), 1500);
}
process.on("SIGTERM", stop);
process.on("SIGINT", stop);
let result;
// Ego's Node runtime writes console output to either stream, so both are read the same way.
function handle(line) {
  if (line.startsWith("ATRACE_RESULT ")) result = JSON.parse(line.slice("ATRACE_RESULT ".length));
  else if (options.dry && line.startsWith("{")) console.log(line);
  else console.error(line);
}
createInterface({ input: child.stdout }).on("line", handle);
createInterface({ input: child.stderr }).on("line", handle);
child.stdin.on("error", error => { if (error.code !== "EPIPE") console.error(error.message); });
child.stdin.end("globalThis.options = " + JSON.stringify(options) + ";\n" + script);
const code = await closed;
clearTimeout(escalation);
process.exitCode = result ? result.code : code || 1;
if (!process.exitCode && result.state && !options.dry) {
  await Bun.write(statePath + ".tmp", JSON.stringify(result.state) + "\n");
  await rename(statePath + ".tmp", statePath);
}
