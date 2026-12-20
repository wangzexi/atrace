import { exitCode, sync, writer } from "./sync.mjs";

// Ego provides the task space functions. Bun supplies options over stdin.
async function run(options) {
  await new Promise(resolve => setTimeout(resolve, 0));
  const name = "atrace xiaohongshu";
  const existing = (await listTaskSpaces()).find(space => space.name === name);
  if (existing && existing.ownership !== "agent") throw new Error("User-owned task space");
  const task = existing ? await taskSpace(existing.id) : await taskSpace(name, { profileId: options.profileId });
  try {
    const checkpoint = state => console.log("ATRACE_STATE " + JSON.stringify(state));
    return await sync(task.page("p1"), { ...options, checkpoint }, writer(options));
  } finally {
    await task.finish({ keep: [] });
  }
}

try {
  const state = await run(globalThis.options);
  console.log("ATRACE_RESULT " + JSON.stringify({ code: 0, state }));
} catch (error) {
  console.error(error.message);
  console.log("ATRACE_RESULT " + JSON.stringify({ code: exitCode(error.message) }));
}
