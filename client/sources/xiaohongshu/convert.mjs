// The signed address is used only for downloading; attrs keep the stable address.
function imageOf(value) {
  if (!value) return;
  const source = new URL(value.replace(/^http:/, "https:"));
  if (source.protocol !== "https:" || !/(^|\.)xhscdn\.com$/.test(source.hostname)) return;
  const id = source.pathname.split("/").filter(Boolean).pop().split("!")[0];
  return { url: `https://sns-webpic-qc.xhscdn.com/${id}`, source: source.href, kind: "image" };
}

export function videoOf(note) {
  const source = Object.values(note.video?.media?.stream || {}).flatMap(v => Array.isArray(v) ? v : [])
    .filter(v => typeof v?.masterUrl === "string" && /^https?:/.test(v.masterUrl) && (!v.format || v.format === "mp4"))
    .sort((a, b) => (b.width || 0) * (b.height || 0) - (a.width || 0) * (a.height || 0) || Number(!!(b.audioCodec || b.audioChannels)) - Number(!!(a.audioCodec || a.audioChannels)))[0]?.masterUrl;
  return source ? source.replace(/^http:/, "https:") : "";
}

export function recordsFor(source, me) {
  const account = (id, name) => id ? [{ type: "account", source, native_id: id, name: name || "", is_self: id === me.id }] : [];
  const entry = (kind, id, actor, ref, ts, text, attrs) => ({ type: "entry", source, native_id: id, container_native_id: "public", actor_native_id: actor || "unknown", kind, ...(ref ? { ref_native_id: ref } : {}), ts: ts || 0, observed_at: Date.now(), state: "live", ...(text !== undefined ? { text, attrs } : {}) });
  const url = id => `https://www.xiaohongshu.com/explore/${id}`;
  function post(card, note) {
    const media = (note.images || []).map(imageOf).filter(Boolean);
    if (note.video) { const u = new URL(note.video); const source = u.href; u.search = u.hash = ""; media.push({ url: u.href, source, kind: "video" }); }
    const attrs = { type: "Note", ...(note.title || card.title ? { name: note.title || card.title } : {}), url: url(card.id) };
    if (media.length) attrs.attachment = media.map(x => x.url);
    return { records: [entry("post", card.id, me.id, null, note.time || card.time, String(note.desc || "").replace(/\[话题\]#?/g, ""), attrs)], media };
  }
  function comment(noteId, item) {
    if (!/^[0-9a-f]{24}$/.test(item.id || "")) return;
    const ref = item.reply ? (item.target || item.parent)?.id : noteId;
    if (!ref) return;
    const id = (item.profile.match(/\/user\/profile\/([0-9a-f]{24})/) || [])[1];
    const media = (item.pictures || []).map(imageOf).filter(Boolean);
    let text = item.rich || item.text || "";
    if (item.reply) text = text.replace(/^回复\s*\S+\s*[:：]\s*/, "");
    if (item.pictures?.length && !media.length) text = `${text} [图片]`.trim();
    const attrs = { type: "Note", url: url(noteId) };
    if (media.length) attrs.attachment = media.map(x => x.url);
    return { records: [...account(id, item.author), entry("comment", item.id, id, ref, Date.parse(item.published) || 0, text, attrs)], media };
  }
  function reaction(card, kind) {
    const groups = [];
    if (card.author.id !== me.id) {
      const image = imageOf(card.cover);
      const attrs = { type: "Note", ...(card.title ? { name: card.title } : {}), url: url(card.id), ...(image ? { attachment: [image.url] } : {}) };
      const seconds = /^[0-9a-f]{24}$/.test(card.id) ? parseInt(card.id.slice(0, 8), 16) : 0;
      groups.push({ records: [...account(card.author.id, card.author.name), entry("post", card.id, card.author.id, null, card.time || (seconds > 1e9 && seconds < 4e9 ? seconds * 1000 : 0), "", attrs)], media: image ? [image] : [] });
    }
    groups.push({ records: [entry(kind, `${kind}:${me.id}:${card.id}`, me.id, card.id)] });
    return groups;
  }
  return { start: { records: [...account(me.id, me.name), { type: "container", source, native_id: "public", kind: "feed" }] }, post, comment, reaction };
}
