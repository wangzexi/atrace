export function idOf(value) {
  return typeof value === "string" && /^[a-z0-9_-]+$/i.test(value) ? value : Number.isSafeInteger(value) && value > 0 ? String(value) : "";
}

export function targetOf(value) {
  const match = /^(?:zhihu:)?(answer|article|pin):([a-z0-9_-]{1,40})$/i.exec(value);
  return match && { type: match[1], id: match[2] };
}

function time(value) {
  const ms = typeof value === "number" ? value * 1000 : Date.parse(value);
  return Number.isFinite(ms) ? ms : 0;
}

function image(source) {
  const url = new URL(source);
  if (url.protocol !== "https:" || !url.hostname.endsWith(".zhimg.com")) return;
  const download = url.href;
  url.hostname = url.hostname.replace(/^pic[0-9a-z]*\.zhimg\.com$/, "pic1.zhimg.com");
  url.search = url.hash = "";
  return { url: url.href, source: download, kind: "image" };
}

export function pinBody(entry) {
  const content = [], attachment = [];
  for (const block of entry.content || []) {
    if (block.type === "text") content.push(block.own_text ?? block.content ?? "");
    if (block.type === "image") attachment.push(block.original_url || block.url);
  }
  return { content: content.join("\n\n").trim(), attachment };
}

export function recordsFor(source, me) {
  const uid = idOf(me.id), accounts = new Set([uid]);
  const base = (kind, native_id, actor_native_id, ref_native_id, ts) => ({ type: "entry", source, native_id, container_native_id: "public", actor_native_id, kind, ref_native_id, ts: time(ts), observed_at: Date.now(), state: "live" });
  function post(entry, body) {
    const id = idOf(entry?.id);
    if (!id || entry.is_deleted || !["answer", "article", "pin"].includes(entry.type)) return;
    const native_id = entry.type + ":" + id;
    const author = idOf(entry.author?.id);
    const records = [];
    if (author && !accounts.has(author)) {
      accounts.add(author);
      records.push({ type: "account", source, native_id: author, name: entry.author.name || "" });
    }
    const media = [...new Map(body.attachment.map(image).filter(Boolean).map(file => [file.url, file])).values()];
    const question = idOf(entry.question?.id);
    const url = entry.type === "article" ? `https://zhuanlan.zhihu.com/p/${id}` : entry.type === "pin" ? `https://www.zhihu.com/pin/${id}` : question ? `https://www.zhihu.com/question/${question}/answer/${id}` : `https://www.zhihu.com/answer/${id}`;
    const attrs = { type: entry.type === "article" ? "Article" : "Note" };
    const title = entry.question?.title || entry.title;
    if (title) attrs.name = title;
    attrs.url = url;
    if (media.length) attrs.attachment = media.map(file => file.url);
    records.push({ ...base("post", native_id, author || "unknown", undefined, entry.created_time ?? entry.created), text: body.content, attrs });
    return { records, media: media.slice(0, 9) };
  }
  function reaction(kind, ref, timestamp, folder = "") {
    return { records: [{ ...base(kind, `${kind}:${uid}:${ref}`, uid, ref, timestamp), ...(folder ? { attrs: { folder } } : {}) }] };
  }
  function highlight(segment) {
    const id = idOf(segment.id), src = segment.source_content, sid = idOf(src?.token ?? src?.id);
    if (!id || !sid || !segment.content?.trim() || !["answer", "article"].includes(src.type)) return;
    const ref = `${src.type}:${sid}`, native = `highlight:${id}`;
    const attrs = { type: "Note" };
    if (src.url) attrs.url = src.url;
    return { ref, native, group: { records: [{ ...base("post", native, uid, ref), text: segment.content.trim(), attrs }] } };
  }
  return { start: { records: [{ type: "account", source, native_id: uid, name: me.name || "", is_self: true }, { type: "container", source, native_id: "public", kind: "feed" }] }, post, reaction, highlight };
}
