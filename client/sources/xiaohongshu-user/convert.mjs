// The signed address is used only for downloading; files keep the stable address.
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
  const account = (id, name) => id ? [{ type: "account", source, id, name: name || id, raw: null }] : [];
  const url = id => `https://www.xiaohongshu.com/explore/${id}`;
  function post(card, note) {
    const media = (note.images || []).map(imageOf).filter(Boolean);
    if (note.video) { const u = new URL(note.video); const source = u.href; u.search = u.hash = ""; media.push({ url: u.href, source, kind: "video" }); }
    const record = { type: "post", source, id: card.id, author: me.id, text: String(note.desc || "").replace(/\[话题\]#?/g, "") || null,
      title: note.title || card.title || null, url: url(card.id), files: [], ts: note.time || card.time || null, raw: null };
    return { records: [record], media };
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
    const record = { type: "comment", source, id: item.id, author: id || "unknown", ref, text: text || null, url: url(noteId), files: [], ts: Date.parse(item.published) || null, raw: null };
    return { records: [...account(id, item.author), record], media };
  }
  return { start: { records: account(me.id, me.name) }, post, comment };
}
