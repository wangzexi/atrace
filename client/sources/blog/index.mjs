// Run with bun index.mjs. Reads a public GitHub repository's archive: no login and no browser.
import { exitCode, sync, writer } from "./sync.mjs";

const env = process.env;
const config = await Bun.file(import.meta.dir + "/config.json").json();
const options = {
  repository: config.repository,
  branch: config.branch || "main",
  login: config.login,
  name: config.name || config.login,
  source: env.ATRACE_SOURCE || "blog",
  server: env.ATRACE_SERVER?.replace(/\/$/, ""),
  token: env.ATRACE_TOKEN,
  targets: env.ATRACE_TARGET ? env.ATRACE_TARGET.split(",").map(id => id.trim()) : [],
  dry: env.ATRACE_DRY_RUN === "1" || process.argv.includes("--dry-run"),
};
if (!/^[\w.-]+\/[\w.-]+$/.test(options.repository) || options.repository === "OWNER/REPO" || !options.login || options.login === "YOUR_LOGIN")
  throw new Error('Set "repository", "login" and "name" in config.json to your own');
if (!options.dry && !options.server) throw new Error("Set ATRACE_SERVER");
try {
  await sync(options, writer(options));
} catch (error) {
  console.error(error.message);
  process.exitCode = exitCode(error.message);
}
