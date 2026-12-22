import { test, expect, setSystemTime, spyOn } from "bun:test";
import { recordsFor } from "./convert.mjs";
import { exitCode, sync, writer } from "./sync.mjs";
import data from "./testdata/responses.json";
const skip = async () => {};
const options = { source: "bilibili", targets: [], state: {}, server: "https://example.com" };
const image = async () => new Response(Bun.file(import.meta.dir + "/testdata/image.png"), { headers: { "content-type": "image/png" } });

test("synthetic responses produce the golden contract", async () => {
  const r = recordsFor("bilibili", data.user), lines = [];
  const log = spyOn(console, "log").mockImplementation(line => lines.push(line));
  setSystemTime(new Date("2026-12-01T00:00:00Z"));
  try {
    const put = writer({ dry: true }, () => { throw Error("unexpected request"); }, skip, image);
    await put(r.start);
    await put(...r.dynamic(data.dynamic));
    await put(...r.dynamic(data.forward));
    await put(...r.dynamic(data.quote));
    await put(...r.reaction(data.video, "like"));
    await put(...r.reaction(data.video, "bookmark"));
    await put(...r.reaction(data.video, "bookmark"));
  } finally { setSystemTime(); log.mockRestore(); }
  const actual = lines.join("\n") + "\n", path = import.meta.dir + "/testdata/golden.ndjson";
  if (process.env.UPDATE_GOLDEN === "1") await Bun.write(path, actual);
  expect(actual).toBe(await Bun.file(path).text());
  expect(actual).not.toContain("signature");
});

test("uploads only missing blobs and keeps credentials on core requests", async () => {
  for (const known of [true, false]) {
    const calls = [];
    const put = writer({ ...options, token: "example" }, async (url, init) => {
      calls.push(init.method); expect(init.headers.Authorization).toBe("Bearer example");
      return new Response(null, { status: init.method === "HEAD" && !known ? 404 : 200 });
    }, skip, image);
    await put(recordsFor("bilibili", data.user).video(data.video));
    expect(calls).toEqual(known ? ["HEAD", "POST", "POST"] : ["HEAD", "PUT", "POST", "POST"]);
  }
});

test("refresh reads only requested IDs", async () => {
  const paths = [], saved = [];
  const page = { goto: skip, evaluate: async (_, url) => {
    const p = new URL(url); paths.push(p.pathname);
    const result = p.pathname.endsWith("/nav") ? data.user : p.pathname.endsWith("/view") ? data.video : { item: data.dynamic };
    return { status: 200, body: JSON.stringify({ code: 0, data: result }) };
  }};
  await sync(page, { ...options, targets: ["video:BV1234567890", "dynamic:101"] }, (...groups) => saved.push(...groups.flatMap(g => g.records)), skip);
  expect(paths).toEqual(["/x/web-interface/nav", "/x/web-interface/view", "/x/polymer/web-dynamic/v1/detail"]);
  expect(saved.filter(x => x.type === "post")).toHaveLength(2);
});

test("login and blocks stop immediately", async () => {
  for (const [status, body, code] of [[403, "", 11], [429, "", 11], [200, "风控", 11], [200, '{"code":-412}', 11], [200, '{"code":-101}', 10]]) {
    let calls = 0;
    const page = { goto: skip, evaluate: async () => { calls++; return { status, body }; } };
    expect(await sync(page, options, skip, skip).catch(e => exitCode(e.message))).toBe(code);
    expect(calls).toBe(1);
  }
});

test("checkpoints stop each list and advance after writes", async () => {
  const paths = [], saved = [];
  const newer = { ...data.video, bvid: "BVabcdefghij" };
  const page = { goto: skip, evaluate: async (_, url) => {
    const p = new URL(url); paths.push(p.pathname);
    let result;
    if (p.pathname.endsWith("/nav")) result = data.user;
    else if (p.pathname.endsWith("/coin/video") || p.pathname.endsWith("/like/video")) result = [newer, data.video];
    else if (p.pathname.endsWith("/list-all")) result = { list: [{ id: 5 }] };
    else if (p.pathname.endsWith("/resource/list")) result = { medias: [{ ...newer, type: 2 }, { ...data.video, type: 2 }], has_more: true };
    else result = { items: [data.quote, data.dynamic], has_more: true, offset: "next" };
    return { status: 200, body: JSON.stringify({ code: 0, data: result }) };
  }};
  const state = { uid: "1", coins: data.video.bvid, likes: data.video.bvid, "folder:5": data.video.bvid, dynamics: "101" };
  const next = await sync(page, { ...options, state }, (...groups) => saved.push(...groups.flatMap(g => g.records)), skip);
  expect(next).toEqual({ uid: "1", coins: newer.bvid, likes: newer.bvid, "folder:5": newer.bvid, dynamics: "104" });
  expect(paths.filter(p => p.endsWith("/resource/list"))).toHaveLength(1);
  expect(saved.filter(r => r.type === "like")).toHaveLength(1);
});
