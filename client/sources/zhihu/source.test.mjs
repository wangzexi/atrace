import { expect, test } from "bun:test";
import { pinBody, recordsFor, targetOf } from "./convert.mjs";

const fixture = await Bun.file(import.meta.dir + "/testdata/fixture.json").json();
test("converts posts, reactions and highlights into the migration shape", async () => {
  const original = Date.now;
  Date.now = () => 1700000000000;
  try {
    const source = recordsFor("zhihu", fixture.me);
    const post = source.post(fixture.answer, fixture.body);
    expect(post.records.at(-1).native_id).toBe("answer:123");
    expect(post.records.at(-1).attrs.attachment).toEqual(["https://pic1.zhimg.com/example.png"]);
    expect(post.media[0].source).toContain("signature=synthetic");
    expect(targetOf("zhihu:answer:123")).toEqual({ type: "answer", id: "123" });
    const highlight = source.highlight({ id: "12", content: "Example", source_content: { type: "answer", id: "123", url: "https://example.com/" } });
    const groups = [source.start, post, source.post(fixture.pin, pinBody(fixture.pin)), source.reaction("like", "answer:123", 1700000000), source.reaction("bookmark", "answer:123", 1700000000, "5"), highlight.group, source.reaction("bookmark", highlight.native, undefined, "highlights")];
    const golden = groups.flatMap(group => group.records).map(record => JSON.stringify(record)).join("\n") + "\n";
    if (process.env.UPDATE_GOLDEN) await Bun.write(import.meta.dir + "/testdata/golden.ndjson", golden);
    expect(golden).toBe(await Bun.file(import.meta.dir + "/testdata/golden.ndjson").text());
  } finally { Date.now = original; }
});
