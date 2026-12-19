import { test, expect, setSystemTime, spyOn } from "bun:test";
import { recordsFor } from "./convert.mjs";
import { exitCode, sync, writer } from "./sync.mjs";
import data from "./testdata/responses.json";
const skip = async () => {};
const image = async () => new Response(Bun.file(import.meta.dir + "/testdata/image.png"), { headers: { "content-type": "image/png" } });
test("synthetic conversion matches golden", async () => {
  const r = recordsFor("douyin", data.user), lines = [];
  const log = spyOn(console, "log").mockImplementation(line => lines.push(line));
  setSystemTime(new Date("2026-12-01T00:00:00Z"));
  try {
    const put = writer({ dry: true }, () => { throw Error("unexpected request"); }, skip, image);
    await put(r.start); await put(r.post(data.work));
    await put(...r.reaction(data.other, "like"));
    await put(...r.reaction(data.other, "bookmark"));
    await put(...r.reaction(data.other, "bookmark"));
  } finally { setSystemTime(); log.mockRestore(); }
  const actual = lines.join("\n") + "\n", path = import.meta.dir + "/testdata/golden.ndjson";
  if (process.env.UPDATE_GOLDEN === "1") await Bun.write(path, actual);
  expect(actual).toBe(await Bun.file(path).text());
  expect(actual).not.toContain("signature");
});
test("uploads missing blobs before put", async () => {
  const calls = [];
  const put = writer({ server: "https://example.com", token: "example" }, async (url, init) => { calls.push(init.method); return new Response(null, { status: init.method === "HEAD" ? 404 : 200 }); }, skip, image);
  await put(recordsFor("douyin", data.user).post(data.work));
  expect(calls).toEqual(["HEAD", "PUT", "POST"]);
});
test("target reads only requested video", async () => {
  const paths = [], saved = [];
  const page = { cdp: async method => method === "Network.getResponseBody" ? { body: JSON.stringify({ user: data.user }) } : {}, events: async () => [{ method: "Network.responseReceived", params: { response: { url: "https://example.com/aweme/v1/web/user/profile/self/" }, requestId: "1" } }], goto: skip, url: async () => "https://www.douyin.com/user/self", evaluate: async (_, arg) => { paths.push(arg.url); return { status: 200, text: JSON.stringify({ status_code: 0, aweme_detail: data.work }) }; } };
  await sync(page, { source: "douyin", targets: ["101"], state: {} }, (...groups) => saved.push(...groups), skip);
  expect(paths).toHaveLength(1); expect(paths[0]).toContain("aweme_id=101"); expect(saved.at(-1).records.at(-1).native_id).toBe("101");
});
test("the content of a response is never mistaken for a block", async () => {
  const work = { ...data.work, desc: "验证码 风控 captcha", statistics: { ...data.work.statistics, digg_count: 403, comment_count: 429 } };
  const page = { cdp: async method => method === "Network.getResponseBody" ? { body: JSON.stringify({ user: data.user }) } : {}, events: async () => [{ method: "Network.responseReceived", params: { response: { url: "https://example.com/aweme/v1/web/user/profile/self/" }, requestId: "1" } }], goto: skip, url: async () => "https://www.douyin.com/user/self", evaluate: async () => ({ status: 200, text: JSON.stringify({ status_code: 0, aweme_detail: work }) }) };
  const saved = [];
  await sync(page, { source: "douyin", targets: ["101"], state: {} }, (...groups) => saved.push(...groups), skip);
  expect(saved.at(-1).records.at(-1).native_id).toBe("101");
});
test("a refusal from the platform is still a block", async () => {
  const page = { cdp: async method => method === "Network.getResponseBody" ? { body: JSON.stringify({ user: data.user }) } : {}, events: async () => [{ method: "Network.responseReceived", params: { response: { url: "https://example.com/aweme/v1/web/user/profile/self/" }, requestId: "1" } }], goto: skip, url: async () => "https://www.douyin.com/user/self", evaluate: async () => ({ status: 200, text: JSON.stringify({ status_code: 2154, status_msg: "访问频繁，请完成验证码" }) }) };
  const error = await sync(page, { source: "douyin", targets: ["101"], state: {} }, () => {}, skip).catch(e => e);
  expect(exitCode(error.message)).toBe(11);
});
test("block classification", () => { expect(exitCode("HTTP 403")).toBe(11); expect(exitCode("风控")).toBe(11); expect(exitCode("not logged in")).toBe(10); });

test("a cover that is gone or not an image costs the cover, not the run; a captcha still stops it", async () => {
  const group = { records: [{ type: "entry", native_id: "1" }], media: [{ url: "https://example.com/c.jpg", source: "https://example.com/c.jpg?sig=1" }] };
  const answers = [
    () => new Response("", { status: 404 }),
    () => new Response("<html>nothing</html>", { headers: { "content-type": "text/html" } }),
    () => new Response("x", { headers: { "content-type": "application/octet-stream" } }),
  ];
  for (const answer of answers) {
    const lines = [];
    const log = spyOn(console, "log").mockImplementation(line => lines.push(line));
    const warn = spyOn(console, "warn").mockImplementation(() => {});
    try {
      await writer({ dry: true }, () => { throw Error("Unexpected core request"); }, async () => {}, async () => answer())(group);
    } finally { log.mockRestore(); warn.mockRestore(); }
    expect(lines).toHaveLength(1);
    expect(JSON.parse(lines[0]).blobs).toBeUndefined();
  }
  await expect(writer({ dry: true }, () => { throw Error("x"); }, async () => {}, async () => new Response("captcha required", { headers: { "content-type": "text/html" } }))(group)).rejects.toThrow("captcha");
});
