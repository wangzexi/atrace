import { recordsFor, videoOf } from "./convert.mjs";

function motionMime(bytes) {
  const data = new Uint8Array(bytes);
  if (data.length < 12) return "";
  const word = offset => String.fromCharCode(...data.slice(offset, offset + 4));
  if (data.length >= 16 && word(4) === "wide" && word(12) === "mdat") return "video/quicktime";
  if (word(4) !== "ftyp") return "";
  return word(8) === "qt  " ? "video/quicktime" : "video/mp4";
}

const IMAGE_TYPES = { jpg: "image/jpeg", jpeg: "image/jpeg", png: "image/png", gif: "image/gif", webp: "image/webp" };
function imageTypeProblem(url, mime) {
  const extension = new URL(url).pathname.split(".").pop().toLowerCase();
  const expected = IMAGE_TYPES[extension];
  return expected && mime && mime !== expected ? `${mime} for a .${extension} address` : "";
}

export function exitCode(message) {
  if (/captcha|风控|risk control|安全限制|访问链接异常|验证码|访问频繁|安全验证|login wall|登录后查看|请登录|\b(?:403|429)\b/i.test(message)) return 11;
  if (/not logged in|未登录|请先登录|登录失效|HTTP 401/i.test(message)) return 10;
  return 1;
}

function check(response) {
  if (!response.ok) throw new Error("HTTP " + response.status);
}

function delay(min, max) {
  return new Promise(resolve => setTimeout(resolve, (min + Math.random() * (max - min)) * 1000));
}

function requestMedia(url, init) {
  const host = new URL(url).hostname;
  if (!host.endsWith(".xhscdn.com") && !host.endsWith(".xiaohongshu.com")) {
    throw new Error("Unexpected Xiaohongshu media host");
  }
  return fetch(url, init);
}

export function writer({ server, token, dry }, request = fetch, wait = delay, download = requestMedia) {
  const downloaded = new Map();
  async function core(path, method, body, type) {
    const headers = {};
    if (token) headers.Authorization = "Bearer " + token;
    if (type) headers["Content-Type"] = type;
    const response = await request(server + path, { method, headers, body });
    if (method === "HEAD" && response.status === 404) return false;
    if (!response.ok) throw new Error("HTTP " + response.status + ": " + (await response.text()).slice(0, 2000));
    return true;
  }

  async function archive(file) {
    if (downloaded.has(file.url)) return downloaded.get(file.url);
    await wait(2, 4);
    const response = await download(file.source, {
      headers: { Referer: "https://www.xiaohongshu.com/" },
      signal: AbortSignal.timeout(file.kind === "video" ? 120000 : 30000),
    });
    // One file that is gone or forbidden costs that file, not the run; a block on the pages themselves still stops it.
    if (response.status === 404 || response.status === 403) {
      if (response.status === 403) console.warn("Media is forbidden", file.url);
      return;
    }
    check(response);
    let mime = response.headers.get("content-type")?.split(";")[0] || "";
    if (mime.startsWith("text/")) {
      if (exitCode(await response.text()) === 11) throw new Error("Xiaohongshu captcha");
      return;
    }
    const bytes = await response.arrayBuffer();
    if (bytes.byteLength > 100 * 1024 * 1024) {
      console.warn("Media exceeds the core upload limit", file.url);
      return;
    }
    if (file.kind === "video" && (file.motion || !mime.startsWith("video/"))) mime = motionMime(bytes);
    if (!mime.startsWith(file.kind + "/") || (file.kind === "image" && imageTypeProblem(file.url, mime))) {
      console.warn("Skipping placeholder media", file.url);
      return;
    }
    const hash = await crypto.subtle.digest("SHA-256", bytes);
    const sha256 = Array.from(new Uint8Array(hash), byte => byte.toString(16).padStart(2, "0")).join("");
    const path = "/api/files/" + sha256;
    if (!dry && !await core(path, "HEAD")) await core(path, "PUT", bytes, mime);
    const blob = { kind: file.kind, sha256, original_url: file.url, name: null, still_sha256: null };
    downloaded.set(file.url, blob);
    return blob;
  }

  return async function put(...groups) {
    const lines = [];
    for (const { records, media = [] } of groups) {
      for (const file of media) {
        const blob = await archive(file);
        if (blob) records.at(-1).files.push(blob);
      }
      for (const record of records) lines.push(record);
    }
    if (dry) lines.forEach(line => console.log(JSON.stringify(line)));
    else for (const record of lines) await core("/api/records", "POST", JSON.stringify(record), "application/json");
  };
}

function userIdOf(profile) {
  return (String(profile || "").match(/\/user\/profile\/([0-9a-f]{24})/) || [])[1] || "";
}

function commentTimes(bodies) {
  const found = [];
  const add = comment => {
    const id = String(comment?.user_info?.user_id || "");
    const content = String(comment?.content || "").trim();
    const millis = Number(comment?.create_time);
    if (id && content && millis > 0) found.push({ id, content, time: new Date(millis).toISOString() });
  };
  for (const body of bodies) {
    for (const comment of body?.data?.comments || []) {
      add(comment);
      for (const reply of comment.sub_comments || []) add(reply);
    }
  }
  return found;
}

// The rendered page leaves its emoji out of a comment's text, where the request has them as [name].
function withoutEmoji(text) {
  return String(text || "").replace(/\[[^\[\]]{1,12}\]/g, "").trim();
}

// What the page prints under a comment ("4小时前澳大利亚", "昨天 21:08广东", "11-17 北京") as a time, when it
// is all there is: the hour or the day is as exact as the page is. Asia/Shanghai, as the page shows it.
function timeOfDateText(text, now = new Date()) {
  const label = String(text || "").trim();
  const shanghai = new Date(now.getTime() + 8 * 3_600_000);
  const day = (year, month, date, hour = 0, minute = 0) => new Date(Date.UTC(year, month, date, hour, minute) - 8 * 3_600_000).toISOString();
  let match;
  if (/^刚刚/.test(label)) return now.toISOString();
  if ((match = /^(\d+)分钟前/.exec(label))) return new Date(now.getTime() - Number(match[1]) * 60_000).toISOString();
  if ((match = /^(\d+)小时前/.exec(label))) return new Date(now.getTime() - Number(match[1]) * 3_600_000).toISOString();
  if ((match = /^(\d+)天前/.exec(label))) return new Date(now.getTime() - Number(match[1]) * 86_400_000).toISOString();
  if ((match = /^(昨天|前天) (\d{1,2}):(\d{2})/.exec(label))) {
    return day(shanghai.getUTCFullYear(), shanghai.getUTCMonth(), shanghai.getUTCDate() - (match[1] === "昨天" ? 1 : 2), Number(match[2]), Number(match[3]));
  }
  if ((match = /^(\d{4})-(\d{2})-(\d{2})/.exec(label))) return day(Number(match[1]), Number(match[2]) - 1, Number(match[3]));
  if ((match = /^(\d{2})-(\d{2})/.exec(label))) {
    const year = shanghai.getUTCFullYear();
    const thisYear = day(year, Number(match[1]) - 1, Number(match[2]));
    return Date.parse(thisYear) > now.getTime() ? day(year - 1, Number(match[1]) - 1, Number(match[2])) : thisYear;
  }
  return undefined;
}

// The time of a rendered comment. A comment's own ID is made like a note's, so it holds the time it was
// written; failing that, the one the page's request gave for the same commenter and text (a reply's
// rendered text starts with who it answers), else what the page prints under the comment.
function timeOfComment(found, comment, now = new Date()) {
  const own = noteIdTime(String(comment.id || ""));
  if (own) return own;
  const id = userIdOf(comment.profile);
  const text = withoutEmoji(comment.text);
  const exact = found.find(item => item.id === id && text.includes(withoutEmoji(item.content)));
  return exact ? exact.time : timeOfDateText(comment.date, now);
}

// Xiaohongshu shows a thread as the comment and, flat under it, every reply to it; a reply to another reply
// begins with "回复 name :". The reply that is answered is the latest one by that name before it in the thread
// (or the comment itself), which is where the reply goes. Each reply that names someone gets `target`.
function threadTargets(comments) {
  const threads = new Map(); // the comment that opened a thread -> the comments of it so far
  for (const comment of comments) {
    if (!comment.reply) {
      threads.set(comment.id, [comment]);
      continue;
    }
    const thread = threads.get(comment.parent?.id) || [];
    const name = /^回复\s*(\S+)\s*[:：]/.exec(comment.text || "")?.[1];
    const target = name ? [...thread].reverse().find(earlier => earlier.author === name) : undefined;
    if (target && target !== thread[0]) comment.target = target;
    thread.push(comment);
  }
  return comments;
}

// A source ID identifies the comment even if its text changes. Historical objects
// keep their Atrace ID when a stored observation identifies the same source comment.
function noteIdTime(noteId) {
  if (!/^[0-9a-f]{24}$/.test(noteId)) return undefined;
  const seconds = parseInt(noteId.slice(0, 8), 16);
  return seconds > 1_000_000_000 && seconds < 4_000_000_000 ? new Date(seconds * 1000).toISOString() : undefined;
}

export async function sync(page, options, put, wait = delay) {
const FULL = options.full;
const MAX_SCROLLS = 5, PAGE_WAIT_MS = 7000, DETAIL_DELAY_MIN_MS = 10000, DETAIL_DELAY_MAX_MS = 20000;
// Opening a note is what the platform watches most, so notes are opened slowly.
const NOTE_DELAY_MIN_MS = 30000, NOTE_DELAY_MAX_MS = 60000;
const deadline = options.budget ? Date.now() + options.budget : Infinity;
const pause = ms => wait(ms / 1000, ms / 1000);
const randomDelay = (min, max) => min + Math.random() * (max - min);
const prelude = `
  const unwrap = v => (v && typeof v === "object" && "_value" in v ? v._value : v);
  const body = document.body?.innerText || "";
  const blocked = /安全限制|访问链接异常|访问频繁|验证码/.test(body) || /website-login\\/error|error_code=300017|error_code=300031/.test(location.href);
  const loginWall = /登录后查看|请登录/.test(body) || location.pathname.startsWith("/login");
`;

// `single`: the page of one note someone else wrote. One that says it cannot be viewed is not a block.
async function read(url, expression, single) {
  await page.goto(url, { timeout: 60_000 });
  await pause(PAGE_WAIT_MS);
  if (single && await page.evaluate(`/暂时无法浏览|笔记不存在/.test(document.body?.innerText || "")`)) return {};
  const result = JSON.parse(await page.evaluate(`(() => { ${prelude} ${expression} })()`));
  if (result.blocked) throw new Error(`Xiaohongshu risk control on ${url}; stopping so it can be handled by hand.`);
  if (result.loginWall) throw new Error("Xiaohongshu login wall");
  return result;
}

const me = await read("https://www.xiaohongshu.com/explore", `
 const user = unwrap(window.__INITIAL_STATE__?.user?.userInfo) || {};
 return JSON.stringify({ blocked, loginWall, id: user.userId || "", name: user.nickname || user.nickName || "" });
`);
if (!me.id) throw new Error("Xiaohongshu not logged in");
const profileUrl = `https://www.xiaohongshu.com/user/profile/${me.id}`;
const records = recordsFor(options.source, me);
await put(records.start);
async function readCards(tab, group, checkpoint) {
  const url = tab ? `${profileUrl}?tab=${tab}&subTab=note` : profileUrl;
  const expression = `
    const groups = unwrap(window.__INITIAL_STATE__?.user?.notes) || [];
    const cards = (unwrap(groups[${group}]) || []).map(unwrap).map(card => {
      const note = unwrap(card?.noteCard) || {};
      const user = unwrap(note.user) || {};
      const cover = unwrap(note.cover) || {};
      return {
        id: String(card?.id || note.noteId || ""),
        token: card?.xsecToken || note.xsecToken || "",
        title: note.displayTitle || "",
        type: note.type || "",
        time: Number(note.time || 0),
        author: { id: String(user.userId || ""), name: user.nickname || user.nickName || "" },
        cover: cover.urlDefault || cover.urlPre || (cover.infoList || [])[0]?.url || "",
      };
    }).filter(card => card.id);
    return JSON.stringify({ blocked, loginWall, cards });
  `;
  let result = await read(url, expression);
  // An ordinary run goes on only while the cards so far run into nothing that is stored.
  const reached = async () => !FULL && result.cards.filter(card => (checkpoint || []).includes(card.id)).length >= 5;
  if (!FULL && (await reached())) return result.cards;
  // The page loads more cards as it is scrolled; go on until two scrolls in a row bring none.
  for (let idle = 0, scrolls = 0; idle < 2 && (FULL || scrolls < MAX_SCROLLS); scrolls += 1) {
    await page.evaluate("window.scrollTo(0, document.body.scrollHeight)");
    await pause(randomDelay(DETAIL_DELAY_MIN_MS, DETAIL_DELAY_MAX_MS));
    const next = JSON.parse(await page.evaluate(`(() => { ${prelude} ${expression} })()`));
    if (next.loginWall) throw new Error("login wall");
    if (next.blocked) throw new Error(`Xiaohongshu risk control on ${url}; stopping so it can be handled by hand.`);
    idle = next.cards.length > result.cards.length ? 0 : idle + 1;
    if (next.cards.length >= result.cards.length) result = next;
    console.log(`${tab || "own notes"}: ${result.cards.length} card(s) so far.`);
    if (await reached()) break;
  }
  return result.cards;
}

const detailExpression = id => `
  const map = unwrap(window.__INITIAL_STATE__?.note?.noteDetailMap) || {};
  const note = unwrap(unwrap(map[${JSON.stringify(id)}])?.note) || {};
  const clean = el => (el?.textContent || "").replace(/\\s+/g, " ").trim();
  ${videoOf.toString()}
  const video = videoOf(note);
  // The emoji in a comment are pictures; their names are in the page's state, so a picture reads as its [name].
  const emojiNames = new Map();
  for (const [name, url] of Object.entries(unwrap(unwrap(window.__INITIAL_STATE__?.emojiData)?.emojiParseMap) || {})) {
    if (!emojiNames.has(url)) emojiNames.set(url, name);
  }
  const richText = el => {
    let out = "";
    const walk = node => {
      if (node.nodeType === 3) out += node.nodeValue;
      else if (node.nodeType === 1) {
        if (node.tagName === "IMG") out += emojiNames.get(node.src) || "";
        else node.childNodes.forEach(walk);
      }
    };
    if (el) walk(el);
    return out.replace(/\\s+/g, " ").trim();
  };
  const comments = [];
  // Read the comments currently rendered on the detail page.
  for (const parent of document.querySelectorAll(".parent-comment")) {
    const item = parent.querySelector(":scope > .comment-item, .comment-item");
    if (!item) continue;
    const read = el => ({
      profile: el.querySelector('a[href*="/user/profile/"]')?.getAttribute("href") || "",
      author: clean(el.querySelector(".author-wrapper .name, .user-name, .name")),
      text: clean(el.querySelector(".content, .note-text")),
      rich: richText(el.querySelector(".content, .note-text")),
      date: clean(el.querySelector(".date")),
      id: (el.id || "").replace(/^comment-/, ""),
      pictures: [...el.querySelectorAll("img.inner")].map(image => image.src).filter(Boolean),
    });
    const top = read(item);
    if (top.text || top.pictures.length) comments.push({ ...top, reply: false });
    for (const sub of parent.querySelectorAll(".reply-container .comment-item-sub, .sub-comment-list .comment-item")) {
      const reply = read(sub);
      if (reply.text || reply.pictures.length) comments.push({ ...reply, reply: true, parent: top });
    }
  }
  return JSON.stringify({
    blocked, loginWall,
    found: Boolean(note.noteId || note.title || note.desc),
    note: {
      title: note.title || "",
      desc: note.desc || "",
      type: note.type || "",
      time: Number(note.time || 0),
      updated: Number(note.lastUpdateTime || 0),
      ipLocation: note.ipLocation || "",
      tags: (note.tagList || []).map(tag => tag?.name || "").filter(Boolean),
      images: (note.imageList || []).map(image => image?.urlDefault || image?.urlPre || (image?.infoList || [])[0]?.url || "").filter(Boolean),
      video,
      interact: note.interactInfo || {},
    },
    comments,
  });
`;

// The times of the comments the page just asked for (see commentTimes in index.mjs); the page's own
// request is read, not repeated.
// Loads the later pages of comments: the page asks for the next one when the comments are scrolled to
// the end. A few times at most, slowly, until a scroll brings no more.
async function scrollComments(maxScrolls) {
  let last = -1;
  for (let scrolls = 0; scrolls < maxScrolls; scrolls += 1) {
    const count = await page.evaluate(`(() => {
      const scroller = document.querySelector(".note-scroller") || document.scrollingElement;
      scroller.scrollTo(0, scroller.scrollHeight);
      window.scrollTo(0, document.body.scrollHeight);
      return document.querySelectorAll(".comment-item").length;
    })()`);
    if (count === last) return;
    last = count;
    await pause(randomDelay(2_000, 3_500));
  }
}

// Opens the folded replies under the comments ("展开 3 条回复", "展开更多回复"), one at a time and slowly, up to
// maxClicks; what the page then shows is read again. The page's own requests answer them.
async function expandReplies(maxClicks = 25) {
  for (let clicks = 0; clicks < maxClicks; clicks += 1) {
    const clicked = await page.evaluate(`(() => {
      const button = [...document.querySelectorAll(".show-more")].find(el => /^展开/.test((el.textContent || "").trim()));
      if (!button) return false;
      button.scrollIntoView({ block: "center" });
      button.click();
      return true;
    })()`);
    if (!clicked) return;
    await pause(randomDelay(1_500, 3_000));
  }
}

async function commentTimesOf() {
  const bodies = [];
  for (const event of (await page.events()).filter(e => e.method === "Network.responseReceived" && /\/api\/sns\/web\/v2\/comment\/(sub\/)?page/.test(e.params.response.url))) {
    try {
      bodies.push(JSON.parse((await page.cdp("Network.getResponseBody", { requestId: event.params.requestId })).body));
    } catch {
      // a response whose body is no longer available
    }
  }
  return commentTimes(bodies);
}


async function importOwnNote(card) {
  const url = `https://www.xiaohongshu.com/user/profile/${me.id}/${card.id}?xsec_token=${encodeURIComponent(card.token)}&xsec_source=pc_user`;
  await page.events();
  const detail = await read(url, detailExpression(card.id));
  if (!detail.found) throw new Error("note page has no data");
  await scrollComments(6);
  await expandReplies();
  const result = JSON.parse(await page.evaluate(`(() => { ${prelude} ${detailExpression(card.id)} })()`));
  if (result.blocked || result.loginWall) throw new Error("login wall");
  const comments = threadTargets(result.comments);
  const times = await commentTimesOf();
  await put(records.post(card, detail.note));
  for (const comment of comments) {
    comment.published = timeOfComment(times, comment);
    const group = records.comment(card.id, comment);
    if (group) await put(group);
  }
}
// The note someone else wrote, from its own page; nothing when it can no longer be opened.
async function otherNote(card, kind) {
  const from = kind === "like" ? "pc_like" : "pc_collect";
  const url = `https://www.xiaohongshu.com/explore/${card.id}?xsec_token=${encodeURIComponent(card.token)}&xsec_source=${from}`;
  const detail = await read(url, detailExpression(card.id), true);
  return detail.found ? detail.note : undefined;
}
const state = options.state.uid === me.id ? { ...options.state } : { uid: me.id };
const own = await readCards("", 0, options.targets.length ? "" : state.posts);
if (options.targets.length) {
  for (const target of new Set(options.targets)) {
    const id = target.replace(/^xiaohongshu:note:/, "");
    const card = own.find(card => card.id === id);
    if (!card) throw new Error(`Note ${id} is not in the profile`);
    await pause(randomDelay(NOTE_DELAY_MIN_MS, NOTE_DELAY_MAX_MS));
    await importOwnNote(card);
  }
  return;
}
async function list(cards, key, kind) {
  const fresh = [];
  const known = new Set(state[key] || []);
  let consecutive = 0;
  for (const card of cards) {
    if (!FULL && known.has(card.id)) {
      if (++consecutive >= 5) break;
      continue;
    }
    consecutive = 0;
    fresh.push(card);
  }
  const selected = kind ? fresh : fresh.slice(0, FULL ? undefined : 10);
  // Oldest first, and saved note by note: what a stopped run has not reached is still above what it has.
  for (const card of selected.reverse()) {
    if (Date.now() >= deadline) return;
    await pause(randomDelay(NOTE_DELAY_MIN_MS, NOTE_DELAY_MAX_MS));
    if (kind) await put(...records.reaction(card, kind, card.author.id === me.id ? undefined : await otherNote(card, kind)));
    else await importOwnNote(card);
    state[key] = [...new Set([...(state[key] || []), card.id])];
    options.checkpoint?.(state);
  }
}
await list(own, "posts");
if (Date.now() < deadline) await list(await readCards("liked", 2, state.likes), "likes", "like");
if (Date.now() < deadline) await list(await readCards("fav", 1, state.bookmarks), "bookmarks", "bookmark");
return state;
}
