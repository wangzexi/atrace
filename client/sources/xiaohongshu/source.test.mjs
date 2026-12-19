import { test, expect, setSystemTime, spyOn } from "bun:test";
import { recordsFor } from "./convert.mjs";
import { exitCode, writer } from "./sync.mjs";

const me = { id: "000000000000000000000001", name: "alex" };
const card = { id: "000000000000000000000002", title: "example", time: 1700000000000, author: { id: "000000000000000000000003", name: "alex" }, cover: "" };
const note = { title: "example", desc: "text [话题]#topic [微笑]", time: card.time, images: [], video: "" };

test("synthetic responses produce the golden records", async () => {
  setSystemTime(new Date("2026-12-01T00:00:00Z"));
  const lines = [];
  const log = spyOn(console, "log").mockImplementation(line => lines.push(line));
  try {
    const r = recordsFor("xiaohongshu", me);
    const put = writer({ dry: true });
    await put(r.start, r.post(card, note));
    await put(r.comment(card.id, { id: "000000000000000000000004", profile: "/user/profile/000000000000000000000003", author: "alex", text: "hello [微笑]", pictures: [] }));
    const other = { ...card, id: "000000000000000000000005" };
    await put(...r.reaction(other, "like"), ...r.reaction(other, "bookmark"));
  } finally { log.mockRestore(); setSystemTime(); }
  const actual = lines.join("\n") + "\n";
  const path = import.meta.dir + "/testdata/golden.ndjson";
  if (process.env.UPDATE_GOLDEN === "1") await Bun.write(path, actual);
  expect(actual).toBe(await Bun.file(path).text());
});

test("classifies login and platform blocks", () => {
  expect(exitCode("not logged in")).toBe(10);
  for (const text of ["captcha", "403", "429", "风控", "login wall"]) expect(exitCode(text)).toBe(11);
});

test("a media file the CDN refuses costs that file, not the run", async () => {
  const lines = [];
  const log = spyOn(console, "log").mockImplementation(line => lines.push(line));
  const warn = spyOn(console, "warn").mockImplementation(() => {});
  try {
    const put = writer({ dry: true }, undefined, async () => {}, async () => new Response("", { status: 403 }));
    const file = { url: "https://sns-img.xhscdn.com/a", source: "https://sns-img.xhscdn.com/a", kind: "image" };
    await put({ records: [{ type: "entry", native_id: "1" }], media: [file] });
  } finally { log.mockRestore(); warn.mockRestore(); }
  expect(lines).toHaveLength(1);
  expect(JSON.parse(lines[0]).blobs).toBeUndefined();
});
