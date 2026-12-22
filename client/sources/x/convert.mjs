const BOOKMARKS = "x:collection:bookmarks";
function unwrap(result) {
  const tweet = result?.__typename === "TweetWithVisibilityResults" ? result.tweet : result;
  return tweet?.legacy ? tweet : null;
}

function userOf(tweet) {
  const user = tweet.core?.user_results?.result;
  const id = String(user?.rest_id || tweet.legacy.user_id_str || "");
  const screenName = user?.core?.screen_name || user?.legacy?.screen_name || "";
  const name = user?.core?.name || user?.legacy?.name || "";
  return { id, screenName, name };
}

function publishedOf(tweet) {
  const timestamp = Date.parse(tweet.legacy.created_at || "");
  return Number.isFinite(timestamp) ? new Date(timestamp).toISOString() : undefined;
}

function decodeEntities(value) {
  return value.replace(/&lt;/g, "<").replace(/&gt;/g, ">").replace(/&quot;/g, '"').replace(/&#39;/g, "'").replace(/&amp;/g, "&");
}

// The text a reader sees: long posts in full, the leading @mentions of a reply
// and the trailing media link dropped, t.co links replaced by their targets.
function textOf(tweet) {
  const long = tweet.note_tweet?.note_tweet_results?.result;
  let text = long?.text || tweet.legacy.full_text || "";
  let urls = long?.entity_set?.urls || tweet.legacy.entities?.urls || [];
  const media = tweet.legacy.entities?.media || [];
  if (!long) {
    const range = tweet.legacy.display_text_range;
    if (Array.isArray(range)) text = Array.from(text).slice(range[0], range[1]).join("");
  }
  for (const link of urls) text = text.split(link.url).join(link.expanded_url || link.url);
  for (const item of media) text = text.split(item.url).join("");
  return decodeEntities(text).trim();
}

function statusUrl(tweet) {
  const { screenName } = userOf(tweet);
  return `https://x.com/${screenName || "i"}/status/${tweet.rest_id}`;
}

function mediaOf(tweet) {
  const found = [];
  for (const item of tweet.legacy.extended_entities?.media || tweet.legacy.entities?.media || []) {
    if (item.type === "photo") {
      const url = `${item.media_url_https}?name=large`;
      found.push({ type: "Image", url, host: new URL(url).hostname, width: item.original_info?.width, height: item.original_info?.height });
    } else {
      const variants = (item.video_info?.variants || []).filter(v => v.content_type === "video/mp4");
      variants.sort((a, b) => (b.bitrate || 0) - (a.bitrate || 0));
      if (variants[0]) found.push({ type: "Video", url: variants[0].url, host: new URL(variants[0].url).hostname });
    }
  }
  return found;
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

function attachmentsOf(tweet) {
  const attachments = [];
  for (const item of mediaOf(tweet)) {
    if (item.type === "Image" && item.host !== "pbs.twimg.com") throw new Error(`Unexpected X image host: ${item.host}`);
    attachments.push({
      type: item.type, url: item.url,
      ...(item.width ? { width: item.width } : {}), ...(item.height ? { height: item.height } : {}),
    });
  }
  return attachments;
}

// An X Article is a tweet whose text is only the link to it; what X hands over of the article
// itself is its title, the opening of the text and the cover picture.
function articleOf(tweet) {
  const article = tweet.article?.article_results?.result;
  if (!article?.title) return null;
  const cover = article.cover_media?.media_info;
  return {
    title: article.title,
    preview: article.preview_text || "",
    ...(cover?.original_img_url ? { cover: { type: "Image", url: cover.original_img_url, width: cover.original_img_width, height: cover.original_img_height } } : {}),
  };
}

function withoutTrailingLink(text, link) {
  const trimmed = text.trimEnd();
  return trimmed.endsWith(link) ? trimmed.slice(0, -link.length).trimEnd() : text;
}

function noteDocument(tweet, attachments, inReplyTo, quote) {
  const user = userOf(tweet);
  const article = articleOf(tweet);
  const pictures = article?.cover ? [article.cover, ...attachments] : attachments;
  return {
    type: "Note",
    id: `x:post:${tweet.rest_id}`,
    ...(user.id ? { attributedTo: `x:user:${user.id}` } : {}),
    ...(inReplyTo ? { inReplyTo } : {}),
    ...(quote ? { quote } : {}),
    ...(article ? { name: article.title } : {}),
    content: article ? article.preview : textOf(tweet),
    url: statusUrl(tweet),
    ...(publishedOf(tweet) ? { published: publishedOf(tweet) } : {}),
    ...(pictures.length ? { attachment: pictures } : {}),
  };
}

// The author of a tweet, or null when the response names no author.
function personDocument(tweet) {
  const user = userOf(tweet);
  if (!user.id) return null;
  return {
    type: "Person",
    id: `x:user:${user.id}`,
    url: `https://x.com/${user.screenName}`,
    ...(user.name ? { name: user.name } : {}),
  };
}

// What one tweet from the user's timelines stores, in storage order; role says
// which raw response each entry is stored with. kind is what the tweet was:
// context (someone else's tweet shown with a reply), retweet, quote, reply or post. For a retweet or quote, cited is the
// original tweet.
function tweetDocuments(tweet, { me }) {
  const meRef = `x:user:${me}`;
  const published = publishedOf(tweet);
  const entries = [{ role: "author", document: personDocument(tweet) }];
  const done = (kind, cited) => ({ kind, entries: entries.filter(entry => entry.document), ...(cited ? { cited } : {}) });

  if (userOf(tweet).id !== me) {
    entries.push({ role: "post", document: noteDocument(tweet, attachmentsOf(tweet)) });
    return done("context");
  }

  const retweeted = unwrap(tweet.legacy.retweeted_status_result?.result);
  if (retweeted) {
    // A pure retweet: an Announce of the original, which is kept as a Note of its own author.
    entries.push(
      { role: "cited-author", document: personDocument(retweeted) },
      { role: "cited", document: noteDocument(retweeted, attachmentsOf(retweeted)) },
      {
        role: "post",
        document: {
          type: "Announce",
          id: `x:post:${tweet.rest_id}`,
          actor: meRef,
          object: `x:post:${retweeted.rest_id}`,
          url: statusUrl(tweet),
          ...(published ? { published } : {}),
        },
      },
    );
    return done("retweet", retweeted);
  }
  const quoted = tweet.legacy.is_quote_status ? unwrap(tweet.quoted_status_result?.result) : null;
  const attachments = attachmentsOf(tweet);
  const parent = tweet.legacy.in_reply_to_status_id_str;
  // A quote is the user's own post that carries the quoted post along (quote), and may also answer
  // another one (inReplyTo).
  if (quoted) {
    entries.push(
      { role: "cited-author", document: personDocument(quoted) },
      { role: "cited", document: noteDocument(quoted, attachmentsOf(quoted)) },
    );
  }
  const replyToSelf = parent && tweet.legacy.in_reply_to_user_id_str === me;
  const post = noteDocument(tweet, attachments, parent ? `x:post:${parent}` : undefined, quoted ? `x:post:${quoted.rest_id}` : undefined);
  // X ends a quote's text with the link of the quoted tweet; the quote is a field of its own.
  if (quoted) post.content = withoutTrailingLink(post.content, statusUrl(quoted));
  entries.push({ role: "post", document: post });
  // A follow-up under the user's own post continues that post, so it is not a
  // separate entry of its own.
  if (!replyToSelf) {
    entries.push({ role: "create", document: { type: "Create", actor: meRef, object: `x:post:${tweet.rest_id}`, ...(published ? { published } : {}) } });
  }
  return quoted ? done("quote", quoted) : done(parent ? "reply" : "post");
}

// An item from the likes or bookmarks list: its author, the post as a Note and
// the activity on it.
function reactionDocuments(tweet, activityOf) {
  return [
    { role: "author", document: personDocument(tweet) },
    { role: "post", document: noteDocument(tweet, attachmentsOf(tweet)) },
    { role: "activity", document: activityOf(`x:post:${tweet.rest_id}`) },
  ].filter(entry => entry.document);
}

function likeDocument(me, object) {
  return { type: "Like", actor: `x:user:${me}`, object };
}

function addDocument(me, object) {
  return { type: "Add", actor: `x:user:${me}`, object, target: BOOKMARKS };
}



function postNumberOf(target) {
  return (/^x:post:(\d{1,25})$/.exec(target) || [])[1] || "";
}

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
  const replies = tweets.filter(tweet => tweet.legacy.in_reply_to_status_id_str);
  const ids = new Set([postNumber]);
  const inThread = [];
  // A reply may be listed before the one it answers, so the thread is grown until nothing more joins it.
  for (let grown = true; grown;) {
    grown = false;
    for (const tweet of replies) {
      if (!ids.has(tweet.rest_id) && ids.has(tweet.legacy.in_reply_to_status_id_str)) {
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

// A reply of the post's conversation as what is stored: its author and the Note, under the tweet it answers.
function replyDocuments(tweet) {
  return [
    { role: "author", document: personDocument(tweet) },
    { role: "reply", document: noteDocument(tweet, attachmentsOf(tweet), `x:post:${tweet.legacy.in_reply_to_status_id_str}`) },
  ].filter(entry => entry.document);
}


export function recordsFor(source, me, name = "") {
  const accounts = new Set();
  function account(user) {
    if (!user.id || accounts.has(user.id)) return [];
    accounts.add(user.id);
    return [{ type: "account", source, id: user.id, name: user.name || user.id, raw: null }];
  }
  const moment = tweet => Date.parse(tweet?.legacy?.created_at) || null;
  // A tweet that replies is a comment, one that quotes another is a repost with its own words, any other a post.
  function note(tweet, ref) {
    const user = userOf(tweet);
    const doc = noteDocument(tweet, attachmentsOf(tweet));
    const media = (doc.attachment || []).map(item => {
      const address = new URL(item.url);
      const source = address.href;
      address.search = ""; address.hash = "";
      return { kind: item.type.toLowerCase(), url: address.href, source };
    });
    let text = doc.content;
    const quoted = tweet.legacy.is_quote_status && unwrap(tweet.quoted_status_result?.result);
    if (quoted) text = withoutTrailingLink(text, statusUrl(quoted));
    const parent = tweet.legacy.in_reply_to_status_id_str;
    const base = { source, id: tweet.rest_id, author: user.id || "unknown" };
    const rest = { text: text || null, url: doc.url, files: [], ts: moment(tweet), raw: null };
    const reference = parent || ref;
    const record = reference ? { type: parent ? "comment" : "repost", ...base, ref: reference, ...rest }
      : { type: "post", ...base, text: rest.text, title: doc.name || null, url: rest.url, files: [], ts: rest.ts, raw: null };
    return { records: [...account(user), record], media };
  }
  function post(tweet) {
    const retweet = unwrap(tweet.legacy.retweeted_status_result?.result);
    if (retweet && userOf(tweet).id === me) {
      return [note(retweet), { records: [{ type: "repost", source, id: tweet.rest_id, author: me, ref: retweet.rest_id, text: null, url: null, files: [], ts: moment(tweet), raw: null }] }];
    }
    const quoted = tweet.legacy.is_quote_status && unwrap(tweet.quoted_status_result?.result);
    return [...(quoted ? [note(quoted)] : []), note(tweet, quoted?.rest_id)];
  }
  return { start: { records: account({ id: me, name }) }, post,
    // Reactions lack a timestamp.
    reaction: (tweet, type) => [note(tweet), { records: [{ type, source, id: `${type}:${me}:${tweet.rest_id}`, author: me, ref: tweet.rest_id, ts: null, raw: null }] }],
    comment: tweet => note(tweet) };
}
