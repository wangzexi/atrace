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
    const native_id = id(author?.mid);
    if (!native_id || accounts.has(native_id)) return [];
    accounts.add(native_id);
    return [{ type: "account", source, native_id, name: author.name || author.uname || "", is_self: native_id === uid }];
  }
  function entry(kind, native_id, actor_native_id, ref_native_id, ts = 0) {
    return { type: "entry", source, native_id, container_native_id: "public", actor_native_id: actor_native_id || "unknown", kind, ref_native_id, ts, observed_at: Date.now(), state: "live" };
  }
  function video(v) {
    const native = "video:" + v.bvid, owner = v.owner || v.upper, media = [image(v.pic || v.cover)].filter(Boolean);
    const attrs = { type: "Video", name: v.title || "", url: "https://www.bilibili.com/video/" + v.bvid };
    const summary = String(v.desc || v.intro || "").trim();
    if (summary && summary !== "-") attrs.summary = summary;
    if (media.length) attrs.attachment = media.map(x => x.url);
    return { records: [...account(owner), { ...entry("post", native, id(owner?.mid), undefined, time(v.pubdate || v.pubtime)), text: "", attrs }], media };
  }
  function note(item, ref) {
    const author = item.modules?.module_author, native = "dynamic:" + item.id_str, media = pictures(item);
    const attrs = { type: "Note", url: "https://www.bilibili.com/opus/" + item.id_str };
    if (media.length) attrs.attachment = media.map(x => x.url);
    return { records: [...account(author), { ...entry("post", native, id(author?.mid), ref, time(author?.pub_ts)), text: text(item), attrs }], media };
  }
  function dynamic(item) {
    if (id(item.modules?.module_author?.mid) !== uid) return [];
    if (item.type !== "DYNAMIC_TYPE_FORWARD" || !item.orig?.id_str) return [note(item)];
    const ref = "dynamic:" + item.orig.id_str;
    const original = note(item.orig);
    if (!/^\s*(转发动态)?\s*$/.test(text(item))) return [original, note(item, ref)];
    return [original, { records: [entry("repost", "announce/bilibili:dynamic:" + item.id_str, uid, ref, time(item.modules?.module_author?.pub_ts))] }];
  }
  function reaction(v, kind, folder) {
    const target = "video:" + v.bvid;
    const native = kind + ":" + uid + ":" + target;
    return [video(v), { records: [{ ...entry(kind, native, uid, target, time(kind === "bookmark" ? v.fav_time || v.time : 0)), ...(folder ? { attrs: { folder } } : {}) }] }];
  }
  return { start: { records: [...account(user), { type: "container", source, native_id: "public", kind: "feed" }] }, video, dynamic, reaction };
}
