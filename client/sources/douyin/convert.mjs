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
    const id = String(author?.uid || "");
    if (!id || accounts.has(id)) return [];
    accounts.add(id);
    return [{ type: "account", source, id, name: author.nickname || id, raw: null }];
  }
  function post(video) {
    const id = idOf(video);
    if (!id) throw new Error("Missing Douyin ID");
    const media = covers(video);
    const record = { type: "post", source, id, author: String(video.author?.uid || "unknown"), text: video.desc || null, title: null,
      url: `https://www.douyin.com/video/${id}`, files: [], ts: Number(video.create_time || 0) * 1000 || null, raw: null };
    return { records: [...account(video.author), record], media: media.length ? [media[0]] : [] };
  }
  // Reactions lack a timestamp.
  function reaction(video, type) {
    const id = idOf(video);
    return [post(video), { records: [{ type, source, id: `${type}:${uid}:${id}`, author: uid, ref: id, ts: null, raw: null }] }];
  }
  return { start: { records: account(user) }, post, reaction };
}
