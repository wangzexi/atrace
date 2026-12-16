import { test, expect, setSystemTime, spyOn } from "bun:test";
import { parseArticle, timeOf } from "./convert.mjs";
import { exitCode, sync, writer } from "./sync.mjs";
import { parseTar } from "./convert.mjs";

// A tiny tar archive of synthetic files, with the archive's own top-level directory as GitHub makes it.
function tar(files) {
  const encode = text => new TextEncoder().encode(text);
  const parts = [];
  for (const [path, content] of Object.entries(files)) {
    const body = typeof content === "string" ? encode(content) : content;
    const header = new Uint8Array(512);
    header.set(encode("example-main/" + path));
    header.set(encode(body.length.toString(8).padStart(11, "0")), 124);
    header[156] = "0".charCodeAt(0);
    parts.push(header, body, new Uint8Array((512 - (body.length % 512)) % 512));
  }
  parts.push(new Uint8Array(1024));
  const bytes = new Uint8Array(parts.reduce((n, p) => n + p.length, 0));
  let offset = 0;
  for (const part of parts) { bytes.set(part, offset); offset += part.length; }
  return bytes;
}

const image = new Uint8Array([137, 80, 78, 71]);
const archive = () => parseTar(tar({
  "first-post/README.md": '---\nid: "abc123"\ncreated_at: "2026-06-17 01:54:00 +0800"\n---\n# First post\n\nHello ![pic](assets/a.png) and ![again](assets/a.png) and ![odd](assets/b.bmp).\n',
  "first-post/assets/a.png": image,
  "second-post/README.md": "# Second post\n\nPlain.\n",
  "notes/draft.md": "not an article",
  ".hidden/README.md": "# hidden",
}));
const options = { source: "blog", repository: "example/blog", branch: "main", login: "alex", name: "Alex", targets: [], server: "https://example.com" };

test("front matter and times are read", () => {
  expect(parseArticle('---\nid: "x"\ntitle: Hi\n---\nBody\n')).toEqual({ meta: { id: "x", title: "Hi" }, body: "Body" });
  expect(parseArticle("No front matter")).toEqual({ meta: {}, body: "No front matter" });
  expect(timeOf("2026-06-17 01:54:00 +0800")).toBe(Date.UTC(2026, 5, 16, 17, 54));
  expect(timeOf("")).toBe(0);
});

test("synthetic articles produce the exact dry-run contract", async () => {
  setSystemTime(new Date("2026-12-01T00:00:00Z"));
  const lines = [];
  const log = spyOn(console, "log").mockImplementation(line => lines.push(line));
  try {
    await sync(options, writer({ dry: true }), archive());
  } finally { log.mockRestore(); setSystemTime(); }
  const actual = lines.join("\n") + "\n";
  const path = import.meta.dir + "/testdata/golden.ndjson";
  if (process.env.UPDATE_GOLDEN === "1") await Bun.write(path, actual);
  expect(actual).toBe(await Bun.file(path).text());
  const entries = lines.map(line => JSON.parse(line)).filter(record => record.type === "entry");
  expect(entries.map(entry => entry.native_id)).toEqual(["abc123", expect.stringMatching(/^[0-9a-f]{12}$/)]);
  expect(entries[0].text).toBe("Hello ![pic](assets/a.png) and ![again](assets/a.png) and ![odd](assets/b.bmp).");
  expect(entries[0].blobs).toHaveLength(1);
  expect(entries[0].attrs.attachment).toEqual(["https://raw.githubusercontent.com/example/blog/main/first-post/assets/a.png"]);
});

test("a target reads one article, and an unknown one is an error", async () => {
  const lines = [];
  const log = spyOn(console, "log").mockImplementation(line => lines.push(line));
  try {
    await sync({ ...options, targets: ["abc123"] }, writer({ dry: true }), archive());
    expect(lines.map(line => JSON.parse(line)).filter(r => r.type === "entry")).toHaveLength(1);
    await expect(sync({ ...options, targets: ["nope"] }, writer({ dry: true }), archive())).rejects.toThrow("is not an article");
  } finally { log.mockRestore(); }
});

test("only missing blobs are uploaded before put", async () => {
  for (const known of [true, false]) {
    const calls = [];
    const put = writer({ ...options, token: "example" }, async (url, init) => {
      calls.push(init.method);
      expect(init.headers.Authorization).toBe("Bearer example");
      return new Response(null, { status: init.method === "HEAD" && !known ? 404 : 200 });
    });
    await sync({ ...options, targets: ["abc123"] }, put, archive());
    expect(calls).toEqual(known ? ["POST", "HEAD", "POST"] : ["POST", "HEAD", "PUT", "POST"]);
  }
});

test("a rate limit is told from other failures", () => {
  expect(exitCode("GET x: HTTP 429")).toBe(11);
  expect(exitCode("GET x: HTTP 404")).toBe(1);
});
