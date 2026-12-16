import { expect, test } from "bun:test";
import { sync } from "./sync.mjs";

const author = "000000000000000000000001";
const other = "000000000000000000000003";
const id = "000000000000000000000002";

function pageFor(detailAuthor) {
  const urls = [];
  let url = "";
  const card = (who, noteId) => ({ id: noteId, noteCard: { user: { userId: who, nickname: "alex" } } });
  return {
    urls,
    async goto(next) { url = next; urls.push(next); },
    async evaluate(expression) {
      if (expression.includes("window.scrollTo(0, document.body.scrollHeight)") && !expression.includes("const unwrap")) return 0;
      if (expression.includes("const button =")) return false;
      globalThis.location = new URL(url);
      globalThis.document = { body: { innerText: "" }, querySelectorAll: () => [] };
      globalThis.window = { __INITIAL_STATE__: {
        user: { userInfo: { userId: other }, notes: [[card(author, id), card(other, "000000000000000000000005")]] },
        note: { noteDetailMap: { [id]: { note: { noteId: id, user: { userId: detailAuthor }, desc: "example" } } } },
      } };
      return eval(expression);
    },
    async events() { return []; },
  };
}
const options = { accountId: author, source: "xiaohongshu-user", state: {}, targets: [id], full: false };

test("refresh reads only the configured author's note without reactions", async () => {
  const page = pageFor(author), written = [];
  await sync(page, options, async (...groups) => written.push(...groups.flatMap(g => g.records)), async () => {});
  expect(written.find(r => r.type === "account")).toMatchObject({ native_id: author, is_self: false });
  expect(written.filter(r => r.type === "entry").map(r => r.kind)).toEqual(["post"]);
  expect(page.urls).toHaveLength(3);
  expect(page.urls[2]).toContain(`/${author}/${id}`);
});

test("refuses a detail by another author", async () => {
  const written = [];
  await expect(sync(pageFor(other), options, async (...groups) => written.push(...groups.flatMap(g => g.records)), async () => {})).rejects.toThrow("Xiaohongshu note is not by the configured author");
  expect(written.filter(r => r.type === "entry")).toEqual([]);
});

test("filters another author's card", async () => {
  const written = [];
  await expect(sync(pageFor(author), { ...options, targets: ["000000000000000000000005"] }, async (...groups) => written.push(...groups.flatMap(g => g.records)), async () => {})).rejects.toThrow("not in the profile");
  expect(written.filter(r => r.type === "entry")).toEqual([]);
});
