import { test, expect, setSystemTime, spyOn } from "bun:test";
import { cardOf, recordsFor, repoOfHref, targetRepoOf } from "./convert.mjs";
import { exitCode, sync, writer } from "./sync.mjs";

const options = { source: "github", targets: [], state: {}, server: "https://example.com" };
const skip = async () => {};
const item = (owner, name, description = "") => ({ href: `/${owner}/${name}`, description });

test("synthetic stars produce the exact dry-run contract", async () => {
  setSystemTime(new Date("2026-12-01T00:00:00Z"));
  const lines = [];
  const log = spyOn(console, "log").mockImplementation(line => lines.push(line));
  try {
    const r = recordsFor("github", "alex");
    const put = writer({ dry: true });
    await put(r.start);
    await put(r.star(cardOf(item("example", "tool", "  A   tool\nfor   things "))));
    await put(r.star(cardOf(item("alex", "mine"))));
  } finally { log.mockRestore(); setSystemTime(); }
  const actual = lines.join("\n") + "\n";
  const path = import.meta.dir + "/testdata/golden.ndjson";
  if (process.env.UPDATE_GOLDEN === "1") await Bun.write(path, actual);
  expect(actual).toBe(await Bun.file(path).text());
});

test("only repository paths are cards, and a target is a native id", () => {
  expect(repoOfHref("/example/tool?tab=readme")).toEqual({ owner: "example", name: "tool", fullName: "example/tool" });
  for (const href of ["/topics/ai", "/example", "/example/tool/issues", "", undefined]) expect(repoOfHref(href)).toBeNull();
  expect(targetRepoOf("example/tool")).toBe("example/tool");
  expect(targetRepoOf("github:repo:example/tool")).toBe("");
});

function pageFor(stars, me = "alex") {
  const pages = [stars.slice(0, 2), stars.slice(2)];
  let at = 0;
  return {
    goto: async url => { at = Number(new URL(url).searchParams.get("p") || 1) - 1; return { status: () => 200 }; },
    evaluate: async fn => {
      const body = fn.toString();
      if (body.includes("user-login") && !body.includes("paginate")) return me;
      return { login: me, items: pages[at] || [], next: at === 0 ? "https://github.com/alex?tab=stars&p=2" : "" };
    },
  };
}

test("stars are read newest first until the saved one and stored oldest first", async () => {
  const stars = [item("example", "four"), item("example", "three"), item("example", "two"), item("example", "one")];
  const saved = [];
  const state = await sync(pageFor(stars), { ...options, state: { login: "alex", stars: "example/two" } }, (...groups) => saved.push(...groups.flatMap(g => g.records)), skip);
  expect(state).toEqual({ login: "alex", stars: "example/four" });
  expect(saved.filter(r => r.kind === "bookmark").map(r => r.ref_native_id)).toEqual(["example/three", "example/four"]);
  expect(saved.filter(r => r.kind === "bookmark").every(r => r.native_id === `bookmark:alex:${r.ref_native_id}`)).toBe(true);
});

test("a refresh reads one repository again and stores no star", async () => {
  const saved = [];
  const page = {
    goto: async () => ({ status: () => 200 }),
    evaluate: async fn => (fn.toString().includes("og:url") ? { path: "/example/tool", description: "A tool" } : "alex"),
  };
  expect(await sync(page, { ...options, targets: ["example/tool"] }, (...groups) => saved.push(...groups.flatMap(g => g.records)), skip)).toBeUndefined();
  expect(saved.some(r => r.kind === "bookmark")).toBe(false);
  expect(saved.find(r => r.kind === "post")).toMatchObject({ native_id: "example/tool", attrs: { summary: "A tool" } });
});

test("not logged in and platform blocks are told apart", async () => {
  const page = { goto: async () => ({ status: () => 200 }), evaluate: async () => "" };
  await expect(sync(page, options, () => {}, skip)).rejects.toThrow("not logged in");
  expect(exitCode("GitHub not logged in")).toBe(10);
  for (const text of ["captcha", "HTTP 429", "rate limit exceeded"]) expect(exitCode(text)).toBe(11);
});
