import { idOf, pinBody, recordsFor, targetOf } from "./convert.mjs";

export function exitCode(message) {
  if (/captcha|风控|验证码|安全验证|login wall|登录墙|\b(?:403|429)\b/i.test(message)) return 11;
  if (/not logged in|未登录|请先登录|登录失效|HTTP 401/i.test(message)) return 10;
  return 1;
}
function check(response) { if (!response.ok) throw new Error("HTTP " + response.status); }
function delay(min, max) { return new Promise(resolve => setTimeout(resolve, (min + Math.random() * (max - min)) * 1000)); }

export function writer({ server, token, dry }, request = fetch, wait = delay, download = fetch) {
  const saved = new Map();
  async function core(path, method, body, type) {
    const headers = {};
    if (token) headers.Authorization = "Bearer " + token;
    if (type) headers["Content-Type"] = type;
    const response = await request(server + path, { method, headers, body });
    if (method === "HEAD" && response.status === 404) return false;
    if (!response.ok) throw new Error("HTTP " + response.status + ": " + (await response.text()).slice(0, 2000)); return true;
  }
  async function archive(file) {
    if (saved.has(file.url)) return saved.get(file.url);
    await wait(2, 4);
    const response = await download(file.source, { redirect: "error", signal: AbortSignal.timeout(30000) });
    if (response.status === 404) return;
    check(response);
    const mime = response.headers.get("content-type")?.split(";")[0] || "";
    if (!mime.startsWith("image/")) {
      if (mime.startsWith("text/") && exitCode(await response.text()) === 11) throw new Error("Zhihu captcha");
      return;
    }
    const bytes = await response.arrayBuffer();
    if (bytes.byteLength > 100 * 1024 * 1024) return;
    const hash = await crypto.subtle.digest("SHA-256", bytes);
    const sha256 = Array.from(new Uint8Array(hash), byte => byte.toString(16).padStart(2, "0")).join("");
    const path = "/api/files/" + sha256;
    if (!dry && !await core(path, "HEAD")) await core(path, "PUT", bytes, mime);
    const blob = { kind: "image", sha256, original_url: file.url, name: null, still_sha256: null };
    saved.set(file.url, blob); return blob;
  }
  return async (...groups) => {
    const lines = [];
    for (const { records, media = [] } of groups) {
      for (const file of media) {
        const blob = await archive(file);
        if (blob) records.at(-1).files.push(blob);
      }
      lines.push(...records);
    }
    if (dry) lines.forEach(line => console.log(JSON.stringify(line)));
    else for (const record of lines) await core("/api/records", "POST", JSON.stringify(record), "application/json");
  };
}

export async function sync(page, options, put, wait = delay) {
  const origin = "https://www.zhihu.com";
  async function read(path) {
    const response = await page.fetch(path, { timeout: 30000 });
    check(response);
    if (new URL(response.url).origin !== origin) throw new Error("Zhihu login wall");
    try { return JSON.parse(response.body); }
    catch { throw new Error(exitCode(response.body) === 11 ? "Zhihu captcha" : "Zhihu login wall"); }
  }
  async function* pages(path, query = "limit=20&offset=0") {
    let next = new URL(query ? `${path}?${query}` : path, origin);
    const seen = new Set();
    while (true) {
      if (next.origin !== origin || next.pathname !== path || seen.has(next.href)) throw new Error("Invalid Zhihu pagination URL");
      seen.add(next.href);
      const body = await read(next.href);
      if (body.paging.need_force_login) throw new Error("Zhihu login wall");
      yield body.data;
      if (body.paging.is_end || (!options.full && seen.size >= 10)) return;
      next = new URL(body.paging.next, origin);
      await wait(options.full ? 20 : 2, options.full ? 40 : 4);
    }
  }
  async function bodies(items) {
    return page.evaluate(values => values.map(body => {
      const template = document.createElement("template"); template.innerHTML = body;
      const images = new Set();
      const blocks = new Set(["P", "DIV", "LI", "BLOCKQUOTE", "PRE", "H1", "H2", "H3", "H4", "H5", "H6", "FIGURE", "FIGCAPTION", "TR"]);
      function text(node) {
        if (node.nodeType === Node.TEXT_NODE) return node.nodeValue;
        const tag = node.tagName;
        if (["SCRIPT", "STYLE", "TEMPLATE", "NOSCRIPT"].includes(tag)) return "";
        if (tag === "BR") return "\n";
        if (tag === "IMG") {
          for (const value of [node.getAttribute("data-original"), node.getAttribute("src")]) {
            if (!value) continue;
            const url = new URL(value, location.origin);
            if (url.protocol === "https:" && url.hostname.endsWith(".zhimg.com")) { images.add(url.href); break; }
          }
          return "";
        }
        const inner = Array.from(node.childNodes, text).join("");
        return blocks.has(tag) ? "\n" + inner + "\n" : inner;
      }
      return { content: text(template.content).replace(/[ \t]+\n/g, "\n").replace(/\n{3,}/g, "\n\n").trim(), attachment: [...images] };
    }), items.map(item => item.content_html || (typeof item.content === "string" && item.content) || item.excerpt || ""));
  }
  await page.goto(origin + "/", { timeout: 60000 });
  const me = await read("/api/v4/me");
  if (!idOf(me.id) || !me.url_token) throw new Error("Zhihu not logged in");
  const records = recordsFor(options.source, me);
  await put(records.start);
  async function post(entry) {
    const body = entry.type === "pin" ? pinBody(entry) : (await bodies([entry]))[0];
    const group = records.post(entry, body);
    if (group) await put(group);
    return group && `${entry.type}:${idOf(entry.id)}`;
  }
  async function target(value) {
    const found = targetOf(value);
    if (!found) throw new Error("Expected a Zhihu answer, article or pin native ID");
    const entry = await read(`/api/v4/${found.type}s/${found.id}?include=content,excerpt,created_time,updated_time`);
    if (entry.type !== found.type || idOf(entry.id) !== found.id || !await post(entry)) throw new Error("Zhihu target unavailable");
  }
  if (options.targets.length) { for (const id of new Set(options.targets)) await target(id); return; }
  const state = options.state.uid === idOf(me.id) ? { ...options.state } : { uid: idOf(me.id) };
  async function list(key, path, query, process, identify) {
    let newest;
    outer: for await (const rows of pages(path, query)) {
      for (const row of rows) {
        const id = identify(row);
        if (!id) continue;
        if (!options.full && id === state[key]) break outer;
        newest ??= id;
        await process(row);
      }
    }
    if (newest) state[key] = newest;
  }
  const token = encodeURIComponent(me.url_token), favorites = new Set(), votes = new Map();
  for await (const folders of pages(`/api/v4/members/${token}/favlists`)) {
    for (const folder of folders) {
      const id = idOf(folder.id);
      await list("favorite:" + id, `/api/v4/collections/${id}/items`, undefined, async row => {
        const ref = await post(row.content);
        if (!ref) return;
        favorites.add(ref);
        await put(records.reaction("bookmark", ref, row.created));
        if (row.content.type === "answer" && row.content.relationship?.voting === 1) votes.set(ref, true);
      }, row => `${row.content?.type}:${idOf(row.content?.id)}`);
    }
  }
  for (const type of ["answer", "article", "pin"]) {
    const include = encodeURIComponent("data[*].content,excerpt,created_time,updated_time");
    await list(type, `/api/v4/members/${token}/${type}s`, `limit=20&offset=0${type === "pin" ? "" : `&sort_by=created&include=${include}`}`, post, row => idOf(row.id));
  }
  const seen = new Set();
  const verbs = { MEMBER_VOTEUP_ANSWER: "answer", MEMBER_VOTEUP_ARTICLE: "article", MEMBER_VOTE_PIN: "pin" };
  await list("likes", `/api/v3/moments/${token}/activities`, "", async row => {
    const ref = `${row.target.type}:${idOf(row.target.id)}`;
    if (seen.has(ref)) return;
    if (!favorites.has(ref) && !await post(row.target)) return;
    seen.add(ref); await put(records.reaction("like", ref, row.created_time));
  }, row => verbs[row.verb] === row.target?.type && idOf(row.actor?.id) === idOf(me.id) ? `${row.target.type}:${idOf(row.target.id)}` : "");
  for (const ref of votes.keys()) if (!seen.has(ref)) await put(records.reaction("like", ref));
  await list("highlights", `/api/v4/members/${encodeURIComponent(me.id)}/segments`, "content_type=all&offset=0&limit=20", async segment => {
    const highlight = records.highlight(segment);
    if (!highlight) return;
    const found = targetOf(highlight.ref);
    const entry = await read(`/api/v4/${found.type}s/${found.id}?include=content,created_time,updated_time`);
    if (!await post(entry)) return;
    await put(highlight.group, records.reaction("bookmark", highlight.native));
  }, segment => idOf(segment.id));
  return state;
}
