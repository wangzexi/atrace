import { expect, test } from "bun:test";
import { chmod, cp, mkdtemp, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";

// Ego's Node runtime may write console output to either stream; a stand-in program checks that the
// runner reads both, and that the exit code is the one the script reports.
async function run(report, stream) {
  const dir = await mkdtemp(join(tmpdir(), "xiaohongshu-user-source-"));
  for (const name of ["index.mjs", "ego.mjs", "sync.mjs", "convert.mjs"]) await cp(join(import.meta.dir, name), join(dir, name));
  await writeFile(join(dir, "config.json"), JSON.stringify({ profileId: "Default", accountId: "000000000000000000000001" }));
  const ego = join(dir, "ego");
  await writeFile(ego, `#!/bin/sh\ncat >/dev/null\necho '{"type":"account"}' >&${stream}\necho 'ATRACE_RESULT ${report}' >&${stream}\nexit 1\n`);
  await chmod(ego, 0o755);
  const child = Bun.spawn(["bun", "index.mjs", "--dry-run"], { cwd: dir, env: { ...process.env, ATRACE_EGO: ego }, stdout: "pipe", stderr: "pipe" });
  const [out, code] = await Promise.all([new Response(child.stdout).text(), child.exited]);
  return { out, code };
}

for (const [stream, name] of [[1, "standard output"], [2, "standard error"]]) {
  test(`reads the result from ${name}`, async () => {
    const ok = await run('{"code":0}', stream);
    expect(ok.code).toBe(0);
    expect(ok.out).toContain('{"type":"account"}');
  });
  test(`reports not logged in (10) and blocked (11) from ${name}`, async () => {
    expect((await run('{"code":10}', stream)).code).toBe(10);
    expect((await run('{"code":11}', stream)).code).toBe(11);
  });
}
