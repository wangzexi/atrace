const IMAGE_HOSTS = /(^|\.)(douyinpic\.com|byteimg\.com|douyinstatic\.com|bytecdn\.cn)$/;
export const idOf = video => String(video.aweme_id || "");

export function covers(video) {
  const candidates = [...(video.video?.cover?.url_list || []), ...(video.video?.origin_cover?.url_list || []), ...(video.images?.[0]?.url_list || [])];
  return candidates.flatMap(candidate => {
    let url;
    try { url = new URL(candidate.replace(/^http:/, "https:")); } catch { return []; }
    if (url.protocol !== "https:" || !IMAGE_HOSTS.test(url.hostname)) return [];
    const source = url.href;
    url.search = url.hash = "";
    url.hostname = url.hostname.replace(/^p\d+-/, "p3-");
    return [{ url: url.href, source, kind: "image" }];
  });
}

export function recordsFor(source, user) {
  const uid = String(user.uid);
  const accounts = new Set();
  function account(author) {
    const native_id = String(author?.uid || "");
    if (!native_id || accounts.has(native_id)) return [];
    accounts.add(native_id);
    return [{ type: "account", source, native_id, name: author.nickname || "", is_self: native_id === uid }];
  }
  function entry(kind, native_id, actor_native_id, ref_native_id, ts = 0) {
    return { type: "entry", source, native_id, container_native_id: "public", actor_native_id, kind, ref_native_id, ts, observed_at: Date.now(), state: "live" };
  }
  function post(video) {
    const id = idOf(video);
    if (!id) throw new Error("Missing Douyin ID");
    const media = covers(video);
    const attrs = { type: "Video", url: `https://www.douyin.com/video/${id}` };
    if (media.length) attrs.attachment = [media[0].url];
    return { records: [...account(video.author), { ...entry("post", id, String(video.author?.uid || "unknown"), undefined, Number(video.create_time || 0) * 1000), text: video.desc || "", attrs }], media: media.length ? [media[0]] : [] };
  }
  function reaction(video, kind, list) {
    const id = idOf(video);
    return [post(video), { records: [{ ...entry(kind, `${kind}:${uid}:${id}`, uid, id), ...(list === "recommends" ? { attrs: { list: "recommends" } } : {}) }] }];
  }
  return { start: { records: [...account(user), { type: "container", source, native_id: "public", kind: "feed" }] }, post, reaction };
}
