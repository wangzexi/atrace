import { test, expect, setSystemTime, spyOn } from "bun:test";
import { recordsFor, tweetsOfEntry } from "./convert.mjs";
import { writer, exitCode, timelineRequest } from "./sync.mjs";
import data from "./testdata/responses.json";

test("synthetic responses produce the golden contract", async () => {
  setSystemTime(new Date("2026-12-01T00:00:00Z"));
  const lines = [];
  const log = spyOn(console, "log").mockImplementation(line => lines.push(line));
  try {
    const r = recordsFor("x", data.me, "alex");
    const put = writer({ dry: true }, () => { throw Error("unexpected request"); }, async () => {}, async () => new Response(new Uint8Array([1, 2, 3]), { headers: { "content-type": "image/png" } }));
    await put(r.start);
    await put(...r.post(data.post));
    await put(...r.post(data.reply));
    await put(...r.reaction(data.other, "like"));
    await put(...r.reaction(data.other, "bookmark"));
    await put(...r.post({ ...data.post, rest_id: "104", legacy: { retweeted_status_results: { result: data.other } } }));
    await put(...r.post(data.quote));
  } finally { log.mockRestore(); setSystemTime(); }
  const actual = lines.join("\n") + "\n";
  if (process.env.UPDATE_GOLDEN === "1") await Bun.write(import.meta.dir + "/testdata/golden.ndjson", actual);
  expect(actual).toBe(await Bun.file(import.meta.dir + "/testdata/golden.ndjson").text());
});
test("classifies platform failures", () => {
  expect(exitCode("HTTP 429")).toBe(11);
  expect(exitCode("not logged in")).toBe(10);
});
test("a timeline page is read from the request that fetches it, never from its CORS preflight", () => {
  const sent = (requestId, method) => ({ method: "Network.requestWillBeSent", params: { requestId, request: { method, url: "https://x.com/i/api/graphql/h/UserOriginalsTimeline?variables=" + encodeURIComponent(JSON.stringify({ userId: "1", cursor: "next" })) } } });
  expect(timelineRequest(sent("a", "OPTIONS"), ["UserOriginalsTimeline"])).toBeNull();
  expect(timelineRequest(sent("b", "GET"), ["UserOriginalsTimeline"])).toMatchObject({ cursor: "next", requestId: "b" });
  expect(timelineRequest(sent("c", "GET"), ["Bookmarks"])).toBeNull();
  expect(timelineRequest({ method: "Network.responseReceived", params: {} }, ["UserOriginalsTimeline"])).toBeNull();
});
test("a tweet without its words stops the run instead of being stored empty", () => {
  expect(() => tweetsOfEntry({ tweet_results: { result: { ...data.post, details: undefined } } })).toThrow("X changed its response");
  expect(tweetsOfEntry({ tweet_results: { result: { __typename: "TweetTombstone", rest_id: "1" } } })).toEqual([]);
});
test("another account's quote is a post whichever list shows it", () => {
  const theirs = { ...data.quote, core: data.other.core }, r = recordsFor("x", data.me, "alex");
  const kinds = groups => groups.map(g => g.records.at(-1).type);
  expect(kinds(r.post(theirs))).toEqual(["post"]);
  expect(kinds(r.reaction(theirs, "like"))).toEqual(["post", "like"]);
  expect(kinds(r.post(data.quote))).toEqual(["post", "repost"]);
});
