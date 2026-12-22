const id = value => String(value || "");
const time = value => Number(value || 0) * 1000;

function image(value) {
  if (!value) return null;
  const url = new URL(value.replace(/^http:/, "https:").replace(/^\/\//, "https://"));
  if (url.protocol !== "https:" || !/(^|\.)hdslb\.com$/.test(url.hostname)) return null;
  const source = url.href;
  url.search = "";
  url.hash = "";
  return { url: url.href, source, kind: "image" };
}
function text(item) {
  const d = item.modules?.module_dynamic;
  return (d?.desc?.text || d?.major?.opus?.summary?.text || d?.major?.archive?.title || "").trim();
}
function pictures(item) {
  const d = item.modules?.module_dynamic;
  return (d?.major?.opus?.pics || d?.major?.draw?.items || []).map(p => image(p.url || p.src)).filter(Boolean);
}
export function recordsFor(source, user) {
  const uid = id(user.mid), accounts = new Set();
  function account(author) {
    const mid = id(author?.mid);
    if (!mid || accounts.has(mid)) return [];
    accounts.add(mid);
    return [{ type: "account", source, id: mid, name: author.name || author.uname || mid, raw: null }];
  }
  const words = value => value || null;
  const moment = value => time(value) || null;
  function video(v) {
    const owner = v.owner || v.upper, summary = String(v.desc || v.intro || "").trim();
    const record = { type: "post", source, id: "video:" + v.bvid, author: id(owner?.mid) || "unknown", text: summary && summary !== "-" ? summary : null,
      title: v.title || null, url: "https://www.bilibili.com/video/" + v.bvid, files: [], ts: moment(v.pubdate || v.pubtime), raw: null };
    return { records: [...account(owner), record], media: [image(v.pic || v.cover)].filter(Boolean) };
  }
  // A dynamic that forwards another one is a repost, with the forwarder's own words when there are any.
  function note(item, ref) {
    const author = item.modules?.module_author, base = { source, id: "dynamic:" + item.id_str, author: id(author?.mid) || "unknown" };
    const rest = { text: words(text(item)), url: "https://www.bilibili.com/opus/" + item.id_str, files: [], ts: moment(author?.pub_ts), raw: null };
    const record = ref ? { type: "repost", ...base, ref, ...rest } : { type: "post", ...base, text: rest.text, title: null, url: rest.url, files: [], ts: rest.ts, raw: null };
    return { records: [...account(author), record], media: pictures(item) };
  }
  function dynamic(item) {
    if (id(item.modules?.module_author?.mid) !== uid) return [];
    if (item.type !== "DYNAMIC_TYPE_FORWARD" || !item.orig?.id_str) return [note(item)];
    const own = note(item, "dynamic:" + item.orig.id_str);
    if (/^\s*(转发动态)?\s*$/.test(text(item))) own.records.at(-1).text = null;
    return [note(item.orig), own];
  }
  // Only a favorite has a time.
  function reaction(v, type) {
    const target = "video:" + v.bvid;
    return [video(v), { records: [{ type, source, id: type + ":" + uid + ":" + target, author: uid, ref: target, ts: type === "bookmark" ? moment(v.fav_time || v.time) : null, raw: null }] }];
  }
  return { start: { records: account(user) }, video, dynamic, reaction };
}
