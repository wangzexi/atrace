import { test, expect, setSystemTime, spyOn } from "bun:test";
import { recordsFor } from "./convert.mjs";
import { exitCode, sync, writer } from "./sync.mjs";
import data from "./testdata/responses.json";

const { post, comment, quote, plain, long, longtext } = data;
const uid = post.user.idstr;
const options = { uid, source: "weibo-user", targets: [], state: {}, server: "https://example.com" };
const skip = async () => {};
const image = async url => {
  expect(url).toBe("https://example.com/image.png?signature=temporary");
  return new Response(Bun.file(import.meta.dir + "/testdata/image.png"), { headers: { "content-type": "image/png" } });
};

test("synthetic responses produce the exact dry-run contract", async () => {
  const r = recordsFor("weibo-user", post.user, options.server, false);
  const put = writer({ dry: true }, () => { throw Error("Unexpected core request"); }, skip, image);
  const lines = [];
  const log = spyOn(console, "log").mockImplementation(line => lines.push(line));
  setSystemTime(new Date("2026-12-01T00:00:00Z"));
  try {
    await put(r.start);
    await put(...r.post(post));
    await put(r.comment(comment, post));
    for (const reply of comment.comments) await put(r.comment(reply, post, comment.idstr));
    await put(...r.post(long, longtext.data));
    await put(...r.post(quote));
    await put(...r.post(plain));
  } finally {
    setSystemTime();
    log.mockRestore();
  }
  const actual = lines.join("\n") + "\n";
  const path = import.meta.dir + "/testdata/golden.ndjson";
  if (process.env.UPDATE_GOLDEN === "1") await Bun.write(path, actual);
  expect(actual).toBe(await Bun.file(path).text());
  expect(actual).not.toContain("signature");
});

test("only missing blobs are uploaded before put, with credentials confined to the core", async () => {
  for (const known of [true, false]) {
    const calls = [];
    const put = writer({ ...options, token: "example" }, async (url, init) => {
      calls.push(init.method);
      expect(init.headers.Authorization).toBe("Bearer example");
      if (init.method === "POST") {
        expect(url).toBe(options.server + "/v1/put");
        expect(JSON.parse(init.body).blobs[0].kind).toBe("image");
      } else expect(url).toMatch(/\/v1\/blobs\/[a-f0-9]{64}$/);
      return new Response(null, { status: init.method === "HEAD" && !known ? 404 : 200 });
    }, skip, async (url, init) => {
      expect(init.headers.Authorization).toBeUndefined();
      return image(url);
    });
    await put(...recordsFor("weibo-user", post.user, undefined, false).post(post));
    expect(calls).toEqual(known ? ["HEAD", "POST"] : ["HEAD", "PUT", "POST"]);
  }
});

function pageFor(answer) {
  return { goto: skip, fetch: async path => {
    const url = new URL(path, options.server);
    const body = url.pathname.endsWith("/info") ? { data: { user: post.user } } : answer(url);
    return { ok: true, headers: { "x-log-uid": "999" }, body: JSON.stringify(body) };
  }};
}

test("refresh reads only requested posts, long text and comments including paged replies", async () => {
  const ids = [], saved = [];
  const page = pageFor(({ pathname, searchParams }) => {
    const id = searchParams.get("id");
    if (pathname.endsWith("/show")) {
      ids.push(id);
      return id === long.idstr ? long : post;
    }
    if (pathname.endsWith("/longtext")) return longtext;
    expect(pathname).toEndWith("/buildComments");
    if (id === post.idstr) return { data: [{ ...comment, total_number: 3 }] };
    return { data: [...comment.comments, { idstr: "42", text: "回复@alex: [微笑]" }] };
  });
  const targets = [long.idstr, post.idstr];
  expect(await sync(page, { ...options, targets }, (...groups) => saved.push(...groups.flatMap(g => g.records)), skip)).toBeUndefined();
  expect(ids).toEqual(targets);
  expect(saved.find(r => r.native_id === long.idstr).text).toBe(longtext.data.longTextContent);
  expect(saved.filter(r => r.kind === "comment")).toHaveLength(4);
  expect(saved.at(-1)).toMatchObject({ text: "[微笑]", ref_native_id: comment.idstr });
});

test("the posts list stops at its saved ID and reads no likes or favorites", async () => {
  const state = { uid, posts: post.idstr };
  const paths = [];
  const page = pageFor(({ pathname, searchParams }) => {
    paths.push(pathname);
    expect(searchParams.get("page")).toBe("1");
    return { data: { list: [quote, post, plain], since_id: "3" } };
  });
  const saved = [];
  const next = await sync(page, { ...options, state }, (...groups) => saved.push(...groups.flatMap(g => g.records)), skip);
  expect(next).toEqual({ uid, posts: quote.idstr });
  expect(paths.every(path => path.endsWith("/mymblog") || path.endsWith("/info") || path.endsWith("/buildComments"))).toBe(true);
  expect(saved.some(r => r.kind === "like" || r.kind === "bookmark")).toBe(false);
  expect(saved.some(r => r.native_id === post.idstr)).toBe(false);
});

function feed(pages, fail, tick) {
  return pageFor(({ pathname, searchParams }) => {
    if (!pathname.endsWith("/mymblog")) return { data: [] };
    const n = Number(searchParams.get("page"));
    tick?.(n);
    if (n === fail) return { ok: 0, msg: "风控" };
    return { data: { list: [pages[n - 1]], since_id: n < pages.length ? String(n + 1) : "0" } };
  });
}
const stored = saved => (...groups) => saved.push(...groups.flatMap(g => g.records));
const hour = () => setSystemTime(new Date(Date.now() + 3600_000));

test("a run that runs out of time keeps its place and the next run finishes the pass", async () => {
  const page = feed([quote, post, plain], undefined, hour);
  const first = [], second = [];
  try {
    const paused = await sync(page, { ...options, budget: 1000 }, stored(first), skip);
    expect(paused).toEqual({ uid, pass: { page: 2, cursor: "2", newest: quote.idstr, full: false } });
    expect(first.some(r => r.native_id === quote.idstr)).toBe(true);
    expect(first.some(r => r.native_id === post.idstr)).toBe(false);
    const asked = [];
    const done = await sync(feed([quote, post, plain], undefined, n => asked.push(n)), { ...options, state: paused }, stored(second), skip);
    expect(asked).toEqual([2, 3]);
    expect(done).toEqual({ uid, posts: quote.idstr });
    expect(second.some(r => r.native_id === quote.idstr)).toBe(false);
    expect(second.some(r => r.native_id === post.idstr)).toBe(true);
  } finally {
    setSystemTime();
  }
});

test("progress is reported after every page, so a failed run can be resumed", async () => {
  const reported = [];
  const outcome = await sync(feed([quote, post, plain], 3), { ...options, checkpoint: state => reported.push(structuredClone(state)) }, stored([]), skip).catch(e => exitCode(e.message));
  expect(outcome).toBe(11);
  expect(reported.map(state => state.pass.page)).toEqual([2, 3]);
  expect(reported.at(-1)).toEqual({ uid, pass: { page: 3, cursor: "3", newest: quote.idstr, full: false } });
});

test("login and block failures stop after one request", async () => {
  for (const [status, body, code] of [[403, "", 11], [429, "", 11], [200, "captcha", 11], [200, '{"ok":0,"msg":"风控"}', 11], [200, "{}", 10]]) {
    let calls = 0;
    const page = { goto: skip, fetch: async () => {
      calls++;
      return { status, ok: status === 200, body, headers: {} };
    }};
    const result = await sync(page, options, skip, skip).catch(e => exitCode(e.message));
    expect(result).toBe(code);
    expect(calls).toBe(1);
  }
});

test("remove duplicate page metadata and keep literal emoji and unrelated links", () => {
  const item = { ...long, page_info: { page_title: "A", page_url: "https://example.com/page" },
    text_raw: "A\nA\n#B[超话]# [微笑] https://example.com/a https://example.com/b",
    url_struct: [{ short_url: "https://example.com/b", long_url: "https://example.com/page" }] };
  expect(recordsFor("weibo", post.user).post(item)[0].records.at(-1).text).toBe("A\n#B# [微笑] https://example.com/a");
});

test("a media block aborts the batch before any core write", async () => {
  let calls = 0;
  const put = writer(options, () => { throw Error("Unexpected core write"); }, skip, async () => {
    calls++;
    return new Response("风控", { headers: { "content-type": "text/html" } });
  });
  const result = await put(...recordsFor("weibo-user", post.user, undefined, false).post(post)).catch(e => exitCode(e.message));
  expect(result).toBe(11);
  expect(calls).toBe(1);
});

test("the account read is the configured one, not the signed-in one, and its own posts are not marked as the owner's", async () => {
  const saved = [];
  const page = pageFor(({ pathname }) => (pathname.endsWith("/show") ? { ...post, user: { ...post.user, idstr: "555" } } : { data: [] }));
  await expect(sync(page, { ...options, targets: [post.idstr] }, () => {}, skip)).rejects.toThrow("not by the configured author");
  const wrong = { goto: skip, fetch: async () => ({ ok: true, headers: { "x-log-uid": "999" }, body: JSON.stringify({ data: { user: { idstr: "555" } } }) }) };
  await expect(sync(wrong, options, () => {}, skip)).rejects.toThrow("does not match the configured author");
  const r = recordsFor("weibo-user", post.user, options.server, false);
  expect([...r.start.records, ...r.post(post)[0].records].filter(x => x.type === "account").every(x => x.is_self === false)).toBe(true);
  expect(saved).toEqual([]);
});

test("the notice left by a deleted post is not written as that post", () => {
  const records = recordsFor("weibo", { idstr: "1", screen_name: "alex" });
  const notice = { idstr: "3", text_raw: "deleted", user: null };
  const groups = records.post({ idstr: "2", user: { idstr: "1" }, text_raw: "see this", retweeted_status: notice });
  const written = groups.flatMap(group => group.records).filter(record => record.type === "entry");
  expect(written.map(record => record.native_id)).toEqual(["2"]);
});
