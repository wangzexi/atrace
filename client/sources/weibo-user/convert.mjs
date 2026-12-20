export function idOf(status) {
  return String(status?.idstr || status?.id || "");
}

function stripHtml(value = "") {
  return String(value)
    .replace(/<img\b[^>]*\balt="(\[[^"]+\])"[^>]*>/gi, "$1")
    .replace(/<br\s*\/?\s*>/gi, "\n")
    .replace(/<\/p\s*>/gi, "\n\n")
    .replace(/<[^>]*>/g, "")
    .replace(/&nbsp;/g, " ")
    .replace(/&amp;/g, "&")
    .replace(/&lt;/g, "<")
    .replace(/&gt;/g, ">")
    .replace(/&quot;/g, '"')
    .replace(/&#39;/g, "'")
    .trim();
}

function attachedVideoLink(link) {
  if (!link?.short_url || !link.long_url) return false;
  try {
    const url = new URL(link.long_url);
    return (url.protocol === "https:" || url.protocol === "http:") &&
      ((url.hostname === "video.weibo.com" && url.pathname.startsWith("/show")) ||
       ((url.hostname === "weibo.com" || url.hostname === "www.weibo.com") && url.pathname.startsWith("/tv/show/")));
  } catch {
    return false;
  }
}

function videoOf(status) {
  const media = status?.page_info?.media_info;
  if (!media) return null;
  const playback = (media.playback_list || [])
    .map(item => item.play_info)
    .filter(item => item?.mime === "video/mp4" && item.url && (!item.video_codecs || item.video_codecs.startsWith("avc1")))
    .sort((a, b) => (b.height || 0) - (a.height || 0));
  const source = playback[0]?.url || media.mp4_720p_mp4 || media.mp4_hd_url || media.stream_url_hd || media.stream_url || media.mp4_sd_url;
  if (!source) return null;
  let url;
  try { url = new URL(source); } catch { return null; }
  if (!["http:", "https:"].includes(url.protocol) || (!url.hostname.endsWith(".weibocdn.com") && url.hostname !== "f.us.sinaimg.cn") || !url.pathname.endsWith(".mp4")) return null;
  url.protocol = "https:";
  const download = url.href;
  url.search = "";
  url.hash = "";
  return { url: url.href, source: download };
}

// Live Photos carry their own signed motion URL alongside the still image.
// The decoded MOV URL identifies the copy; only the signed wrapper can download it.
function livePhotosOf(status, images) {
  const photos = [];
  const stills = new Map(images.map(photo => [photo.id, photo.url]));
  for (const [id, picture] of Object.entries(status?.pic_infos || {})) {
    if (picture?.type !== "livephoto" || !picture.video) continue;
    let source, url;
    try {
      source = new URL(picture.video);
      url = new URL(source.searchParams.get("livephoto"));
    } catch { continue; }
    if (source.protocol !== "https:" || source.hostname !== "video.weibo.com" ||
        url.protocol !== "https:" || !url.hostname.endsWith(".sinaimg.cn") || !/\.(mov|mp4)$/i.test(url.pathname)) continue;
    url.search = "";
    url.hash = "";
    photos.push({ url: url.href, source: source.href, still: stills.get(id) });
  }
  return photos;
}

function isCommentImageLink(link) {
  return link?.url_title === "查看图片" || link?.url_title === "查看动图";
}

function commentText(comment, words, imageCount) {
  let text = words;
  let marked = false;
  const expected = Number(comment.pic_num) || 0;
  const hasMissingImages = expected ? imageCount < expected : imageCount === 0;
  for (const link of comment.url_struct || []) {
    if (!isCommentImageLink(link) || !link.short_url || !text.includes(link.short_url)) continue;
    text = text.split(link.short_url).join(hasMissingImages ? "[图片]" : "");
    marked = true;
  }
  if (!marked && expected > imageCount) text = `${text} [图片]`;
  return text.trim();
}

export function images(item) {
  const found = new Map();
  const links = (item.url_struct || []).filter(isCommentImageLink);
  for (const group of [item.pic_infos, ...links.map(link => link.pic_infos)]) {
    for (const [id, pic] of Object.entries(group || {})) {
      const src = pic.largest?.url || pic.large?.url || pic.woriginal?.url || pic.mw2000?.url || pic.bmiddle?.url;
      if (!src || found.has(id)) continue;
      const url = new URL(src);
      if (!["http:", "https:"].includes(url.protocol)) continue;
      url.protocol = "https:";
      const source = url.href;
      url.search = url.hash = "";
      found.set(id, { id, url: url.href, source, kind: "image" });
    }
  }
  return [...found.values()];
}

function postText(item, longtext, video) {
  let text = longtext?.longTextContent ? stripHtml(longtext.longTextContent) : item.text_raw || stripHtml(item.text);
  const title = item.page_info?.page_title;
  if (title && text.startsWith(title + "\n" + title)) text = text.slice(title.length + 1);
  for (const link of [...(item.url_struct || []), ...(longtext?.url_struct || [])]) {
    if (video && attachedVideoLink(link)) text = text.replaceAll(link.short_url, "");
    if (link.short_url && link.long_url && link.long_url === item.page_info?.page_url && text.trimEnd().endsWith(link.short_url)) {
      text = text.trimEnd().slice(0, -link.short_url.length);
    }
  }
  return text.replace(/\[超话\]#/g, "#").replace(/\u200b/g, "").trim();
}

// Only stable URLs enter attrs. Signed addresses live just long enough to download.
export function recordsFor(source, user, origin = "https://weibo.com", self = true) {
  const uid = idOf(user);
  const accounts = new Set();
  function account(author) {
    const native_id = idOf(author);
    if (!native_id || accounts.has(native_id)) return [];
    accounts.add(native_id);
    return [{ type: "account", source, native_id, name: author.screen_name || author.name || "", is_self: self && native_id === uid }];
  }

  function entry(kind, native_id, actor_native_id, ref_native_id, item) {
    if (!native_id) throw new Error("Missing Weibo ID");
    return { type: "entry", source, native_id, container_native_id: "public", actor_native_id,
      kind, ref_native_id, ts: Date.parse(item?.created_at) || 0, observed_at: Date.now(), state: "live" };
  }

  function note(item, status, ref, longtext) {
    const comment = item !== status;
    // A deleted or hidden post comes back as a notice without an author; it is not the post's content.
    if (!comment && !idOf(item.user)) return { records: [], media: [] };
    const media = images(item);
    const video = !comment && videoOf(item);
    let text;
    if (comment) {
      text = commentText(item, item.text_raw || stripHtml(item.text), media.length);
      if (ref !== idOf(status)) text = text.replace(/^回复@\S+?[:：]\s*/, "");
    } else {
      text = postText(item, longtext, video);
      for (const clip of livePhotosOf(item, media)) media.push({ ...clip, kind: "video", motion: true });
      if (video) media.push({ ...video, kind: "video" });
    }
    const url = origin + "/" + (idOf(status.user) || uid) + "/" + (status.mblogid || idOf(status));
    const attrs = { url };
    const record = entry(comment ? "comment" : "post", idOf(item), idOf(item.user) || "unknown", ref, item);
    return { records: [...account(item.user), { ...record, text, attrs }], media };
  }

  function post(status, longtext) {
    const original = status.retweeted_status;
    if (!idOf(original)) return [note(status, status, undefined, longtext)];
    const cited = note(original, original);
    const own = note(status, status, idOf(original), longtext);
    if (/^(转发微博|轉發微博|repost)?$/i.test(own.records.at(-1).text)) {
      const id = "announce/weibo:post:" + idOf(status);
      return [cited, { records: [entry("repost", id, uid, idOf(original), status)] }];
    }
    return [cited, own];
  }

  function reaction(status, kind) {
    const target = idOf(status);
    return [note(status, status), { records: [entry(kind, kind + ":" + uid + ":" + target, uid, target)] }];
  }

  return {
    start: { records: [...account(user), { type: "container", source, native_id: "public", kind: "feed" }] },
    post, reaction,
    comment: (item, status, root) => note(item, status, root ? item.reply_comment?.idstr || item.rootidstr || root : idOf(status)),
  };
}
