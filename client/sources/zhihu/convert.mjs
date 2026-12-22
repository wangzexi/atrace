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
  const moment = value => time(value) || null;
  function post(entry, body) {
    const id = idOf(entry?.id);
    if (!id || entry.is_deleted || !["answer", "article", "pin"].includes(entry.type)) return;
    const author = idOf(entry.author?.id);
    const records = [];
    if (author && !accounts.has(author)) {
      accounts.add(author);
      records.push({ type: "account", source, id: author, name: entry.author.name || author, raw: null });
    }
    const media = [...new Map(body.attachment.map(image).filter(Boolean).map(file => [file.url, file])).values()];
    const question = idOf(entry.question?.id);
    const url = entry.type === "article" ? `https://zhuanlan.zhihu.com/p/${id}` : entry.type === "pin" ? `https://www.zhihu.com/pin/${id}` : question ? `https://www.zhihu.com/question/${question}/answer/${id}` : `https://www.zhihu.com/answer/${id}`;
    records.push({ type: "post", source, id: entry.type + ":" + id, author: author || "unknown", text: body.content || null, title: entry.question?.title || entry.title || null,
      url, files: [], ts: moment(entry.created_time ?? entry.created), raw: null });
    return { records, media: media.slice(0, 9) };
  }
  function reaction(type, ref, timestamp) {
    return { records: [{ type, source, id: `${type}:${uid}:${ref}`, author: uid, ref, ts: moment(timestamp), raw: null }] };
  }
  // A highlight is the owner's selection from an answer or article: a comment on it.
  function highlight(segment) {
    const id = idOf(segment.id), src = segment.source_content, sid = idOf(src?.token ?? src?.id);
    if (!id || !sid || !segment.content?.trim() || !["answer", "article"].includes(src.type)) return;
    const ref = `${src.type}:${sid}`, native = `highlight:${id}`;
    return { ref, native, group: { records: [{ type: "comment", source, id: native, author: uid, ref, text: segment.content.trim(), url: src.url || null, files: [], ts: null, raw: null }] } };
  }
  return { start: { records: [{ type: "account", source, id: uid, name: me.name || uid, raw: null }] }, post, reaction, highlight };
}
