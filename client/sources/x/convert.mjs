// What X's answers hold, turned into records. A tweet keeps its words and time in details, its links in
// url_entities, its pictures and videos in media_entities2, and the tweets it is about in *_results.
function unwrap(result) {
  const tweet = result?.__typename === "TweetWithVisibilityResults" ? result.tweet : result;
  if (!tweet?.rest_id || tweet.__typename === "TweetTombstone" || tweet.__typename === "TweetUnavailable") return null;
  // X renames its fields from time to time. Without this a changed answer would be stored as empty posts.
  if (typeof tweet.details?.full_text !== "string" || !tweet.details.created_at_ms) throw new Error("X changed its response: tweet " + tweet.rest_id + " has no details");
  return tweet;
}

function userOf(tweet) {
  const user = tweet.core?.user_results?.result;
  return { id: String(user?.rest_id || ""), screenName: user?.core?.screen_name || "", name: user?.core?.name || "" };
}

const statusUrl = tweet => `https://x.com/${userOf(tweet).screenName || "i"}/status/${tweet.rest_id}`;

function decodeEntities(value) {
  return value.replace(/&lt;/g, "<").replace(/&gt;/g, ">").replace(/&quot;/g, '"').replace(/&#39;/g, "'").replace(/&amp;/g, "&");
}

// The text a reader sees: long posts in full, the leading @mentions of a reply
// and the trailing media link left out (display_text_range), t.co links replaced by their targets.
function textOf(tweet) {
  const long = tweet.note_tweet?.note_tweet_results?.result;
  const [start, end] = tweet.details.display_text_range || [];
  let text = long?.text || Array.from(tweet.details.full_text).slice(start, end).join("");
  for (const link of (long ? long.entity_set?.urls : tweet.url_entities) || []) text = text.split(link.url).join(link.expanded_url || link.url);
  return decodeEntities(text).trim();
}

// X may end a quote's text with the link of the quoted tweet, which is already its ref.
function withoutTrailingLink(text, id) {
  return text.replace(new RegExp(`\\s*https://(x|twitter)\\.com/\\S+/status/${id}\\S*$`), "");
}

// The file's address, without what is only for this download; source is the address to download.
function fileOf(kind, address) {
  const url = new URL(address);
  if (kind === "image" && url.hostname !== "pbs.twimg.com") throw new Error(`Unexpected X image host: ${url.hostname}`);
  const source = url.href;
  url.search = url.hash = "";
  return { kind, url: url.href, source };
}

function mediaOf(tweet) {
  const found = [];
  for (const item of tweet.media_entities2 || []) {
    if (item.type === "photo") {
      found.push(fileOf("image", `${item.media_url_https}?name=large`));
      continue;
    }
    const variants = (item.video_info?.variants || []).filter(v => v.content_type === "video/mp4").sort((a, b) => (b.bitrate || 0) - (a.bitrate || 0));
    if (variants[0]) found.push(fileOf("video", variants[0].url));
  }
  return found;
}

// An X Article is a tweet whose text is only the link to it; what X hands over of the article
// itself is its title, the opening of the text and the cover picture.
function articleOf(tweet) {
  const article = tweet.article?.article_results?.result;
  if (!article?.title) return null;
  const cover = article.cover_media_results?.result?.media_info?.original_img_url;
  return { title: article.title, text: article.preview_text || "", media: cover ? [fileOf("image", cover)] : [] };
}

// Tweets of one timeline entry, not descending into quoted tweets.
export function tweetsOfEntry(node, out = []) {
  if (Array.isArray(node)) {
    node.forEach(item => tweetsOfEntry(item, out));
  } else if (node && typeof node === "object") {
    if (node.tweet_results?.result) {
      const tweet = unwrap(node.tweet_results.result);
      if (tweet) out.push(tweet);
      return out;
    }
    Object.values(node).forEach(value => tweetsOfEntry(value, out));
  }
  return out;
}

export function entriesOf(body) {
  const entries = [];
  const walk = node => {
    if (Array.isArray(node)) node.forEach(walk);
    else if (node && typeof node === "object") {
      if (typeof (node.entryId ?? node.entry_id) === "string" && node.content) entries.push(node);
      Object.values(node).forEach(walk);
    }
  };
  walk(body);
  return entries;
}

export function cursorOf(body, type) {
  let found = "";
  const walk = node => {
    if (Array.isArray(node)) node.forEach(walk);
    else if (node && typeof node === "object") {
      if ((node.cursorType ?? node.cursor_type) === type && node.value) found = node.value;
      Object.values(node).forEach(walk);
    }
  };
  walk(body);
  return found;
}

const parentOf = tweet => tweet.reply_to_results?.rest_id || "";
const quoteOf = tweet => tweet.quoted_tweet_results?.rest_id || "";
const repostedOf = tweet => unwrap(tweet.legacy?.retweeted_status_results?.result);

// What the page of one post (the TweetDetail answer it gets itself) holds: the post, and the replies in its
// conversation. Every tweet there that answers another is a Note replying to it, as deep as the page shows, with its
// author; only the replies that lead back to the post count, not the tweets the post itself answers. At most limit
// replies, in the order the page lists them. post is null when the answer does not hold the post.
export function postPage(detail, postNumber, limit = 100) {
  const tweets = [];
  const seen = new Set();
  for (const entry of entriesOf(detail)) {
    for (const tweet of tweetsOfEntry(entry.content)) {
      if (!tweet.rest_id || seen.has(tweet.rest_id)) continue;
      seen.add(tweet.rest_id);
      tweets.push(tweet);
    }
  }
  const post = tweets.find(tweet => tweet.rest_id === postNumber) || null;
  const replies = tweets.filter(tweet => parentOf(tweet));
  const ids = new Set([postNumber]);
  const inThread = [];
  // A reply may be listed before the one it answers, so the thread is grown until nothing more joins it.
  for (let grown = true; grown;) {
    grown = false;
    for (const tweet of replies) {
      if (!ids.has(tweet.rest_id) && ids.has(parentOf(tweet))) {
        ids.add(tweet.rest_id);
        inThread.push(tweet);
        grown = true;
      }
    }
  }
  const order = new Map(tweets.map((tweet, index) => [tweet.rest_id, index]));
  inThread.sort((a, b) => order.get(a.rest_id) - order.get(b.rest_id));
  return { post, replies: inThread.slice(0, limit) };
}

export function recordsFor(source, me, name = "") {
  const accounts = new Set();
  function account(user) {
    if (!user.id || accounts.has(user.id)) return [];
    accounts.add(user.id);
    return [{ type: "account", source, id: user.id, name: user.name || user.id, raw: null }];
  }
  // X's page used to give whole seconds; a post keeps the same time however it is read.
  const moment = tweet => Math.floor(Number(tweet.details.created_at_ms) / 1000) * 1000;
  // A tweet that replies is a comment; the account's own quote of another is a repost with words; any other is a post.
  function note(tweet, quoted) {
    const user = userOf(tweet), article = articleOf(tweet), parent = parentOf(tweet);
    const text = article ? article.text : quoted ? withoutTrailingLink(textOf(tweet), quoted) : textOf(tweet);
    const base = { source, id: tweet.rest_id, author: user.id || "unknown" };
    const rest = { url: statusUrl(tweet), files: [], ts: moment(tweet), raw: null };
    const ref = parent || quoted;
    const record = ref ? { type: parent ? "comment" : "repost", ...base, ref, text: text || null, ...rest }
      : { type: "post", ...base, text: text || null, title: article?.title || null, ...rest };
    return { records: [...account(user), record], media: [...(article?.media || []), ...mediaOf(tweet)] };
  }
  function post(tweet) {
    const original = repostedOf(tweet);
    if (original && userOf(tweet).id === me) {
      return [note(original), { records: [{ type: "repost", source, id: tweet.rest_id, author: me, ref: original.rest_id, text: null, url: null, files: [], ts: moment(tweet), raw: null }] }];
    }
    // Someone else's tweet, shown around the account's replies, is the same post it is when liked.
    if (userOf(tweet).id !== me) return [note(tweet)];
    const quoted = tweet.quoted_tweet_results?.result;
    return [...(quoted?.details ? [note(unwrap(quoted))] : []), note(tweet, quoteOf(tweet))];
  }
  return { start: { records: account({ id: me, name }) }, post,
    // Reactions lack a timestamp.
    reaction: (tweet, type) => [note(tweet), { records: [{ type, source, id: `${type}:${me}:${tweet.rest_id}`, author: me, ref: tweet.rest_id, ts: null, raw: null }] }],
    comment: tweet => note(tweet) };
}
