import { idOf, images, recordsFor } from "./convert.mjs";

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
  if (/captcha|风控|验证码|访问频繁|安全验证|\b(?:403|429)\b/i.test(message)) return 11;
  if (/not logged in|未登录|请先登录|登录失效|HTTP 401/i.test(message)) return 10;
  return 1;
}

function check(response) {
  if (!response.ok) throw new Error("HTTP " + response.status);
}

// The core words every refusal so that what to fix is in the message.
async function refused(response) {
  throw new Error("HTTP " + response.status + ": " + (await response.text()).slice(0, 2000));
}

function delay(min, max) {
  return new Promise(resolve => setTimeout(resolve, (min + Math.random() * (max - min)) * 1000));
}

function requestMedia(url, init) {
  const host = new URL(url).hostname;
  if (!host.endsWith(".sinaimg.cn") && !host.endsWith(".weibocdn.com") && host !== "video.weibo.com") {
    throw new Error("Unexpected Weibo media host");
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
    if (!response.ok) await refused(response);
    return true;
  }

  async function archive(file) {
    if (downloaded.has(file.url)) return downloaded.get(file.url);
    await wait(2, 4);
    const response = await download(file.source, {
      headers: { Referer: "https://weibo.com/" },
      signal: AbortSignal.timeout(file.kind === "video" ? 120000 : 30000),
    });
    if (response.status === 404) return;
    check(response);
    let mime = response.headers.get("content-type")?.split(";")[0] || "";
    if (mime.startsWith("text/")) {
      if (exitCode(await response.text()) === 11) throw new Error("Weibo captcha");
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
        if (blob) {
          const still = file.still && downloaded.get(file.still);
          const files = records.at(-1).files;
          files.push({ ...blob, still_sha256: still && files.some(item => item.kind === "image" && item.sha256 === still.sha256) ? still.sha256 : null });
        }
      }
      for (const record of records) lines.push(record);
    }
    if (dry) lines.forEach(line => console.log(JSON.stringify(line)));
    else for (const record of lines) await core("/api/records", "POST", JSON.stringify(record), "application/json");
  };
}

export async function sync(page, options, put, wait = delay) {
  let uid;
  async function read(path) {
    const response = await page.fetch("/ajax/" + path, { timeout: 30000 });
    check(response);
    let body;
    try {
      body = JSON.parse(response.body);
    } catch {
      if (exitCode(response.body) === 11) throw new Error("Weibo captcha");
      throw new Error("Weibo not logged in");
    }
    const message = body.msg || body.message || "";
    if (exitCode(message) !== 1) throw new Error(message);
    const login = String(response.headers["x-log-uid"] || "");
    if (!uid) {
      if (!/^\d+$/.test(login) || login === "0") throw new Error("Weibo not logged in");
      uid = login;
    } else if (login && login !== uid) throw new Error("Original account not logged in");
    if (body.ok === false || body.ok === 0) throw new Error(message || "Weibo API error");
    return body;
  }

  await page.goto("https://weibo.com/", { timeout: 60000 });
  let profile = await read("profile/info?uid=" + options.uid);
  if (uid !== options.uid) profile = await read("profile/info?uid=" + uid);
  const records = recordsFor(options.source, { ...profile.data?.user, idstr: uid });
  await put(records.start);

  async function comments(id, level, cursor) {
    const query = new URLSearchParams({ is_reload: "1", id, is_show_bulletin: "2", is_mix: "0",
      count: "20", fetch_level: String(level), locale: "zh-CN", uid });
    if (cursor) query.set("max_id", cursor);
    return read("statuses/buildComments?" + query);
  }

  async function post(status) {
    let longtext;
    if (status.isLongText || status.is_long_text) {
      await wait(15, 20);
      longtext = (await read("statuses/longtext?id=" + idOf(status))).data;
    }
    await put(...records.post(status, longtext));
    if (!(status.comments_count > 0)) return;
    await wait(15, 20);
    const top = await comments(idOf(status), 0);
    for (const comment of (top.data || []).slice(0, 20)) {
      const root = idOf(comment);
      if (!root) continue;
      await put(records.comment(comment, status));
      const replies = new Map();
      function remember(items) {
        for (const reply of items || []) {
          const id = idOf(reply);
          const old = replies.get(id);
          if (id && (!old || images(reply).length >= images(old).length)) replies.set(id, reply);
        }
      }
      remember(comment.comments);
      if (comment.total_number > replies.size || Number(comment.max_id)) {
        const seen = new Set();
        let cursor = "";
        do {
          seen.add(cursor);
          await wait(8, 12);
          const result = await comments(root, 1, cursor);
          remember(result.data);
          cursor = String(result.max_id || "");
        } while (cursor && cursor !== "0" && !seen.has(cursor));
      }
      for (const reply of replies.values()) await put(records.comment(reply, status, root));
    }
  }

  if (options.targets.length) {
    for (const target of new Set(options.targets)) {
      const id = target;
      if (!/^\d{1,25}$/.test(id)) throw new Error("Expected a Weibo post native ID");
      const result = await read("statuses/show?id=" + id);
      const status = result.data?.mid || result.data?.idstr ? result.data : result;
      if (idOf(status) !== id) throw new Error("Unexpected Weibo post ID");
      await post(status);
    }
    return;
  }

  await page.goto("https://weibo.com/u/" + uid, { timeout: 60000 });
  const state = options.state.uid === uid ? { ...options.state } : { uid };
  const deadline = options.budget ? Date.now() + options.budget : Infinity;
  // The account's own posts, newest first, in passes. A pass ends at the newest post of the previous pass
  // (or at the last page with `full`). It is saved after every page and when the time budget runs out,
  // so the next run continues where this one stopped and a long backfill finishes over several runs.
  async function posts() {
    const pass = state.pass || { page: 1, full: Boolean(options.full) };
    let { page: n, cursor, newest } = pass;
    const seen = new Set();
    for (let first = true; ; first = false) {
      if (Date.now() >= deadline) return false;
      if (!first) await wait(30, 40);
      const query = new URLSearchParams({ uid, page: String(n), feature: "0" });
      if (cursor) query.set("since_id", cursor);
      const { data } = await read("statuses/mymblog?" + query);
      const statuses = Array.isArray(data) ? data : data?.list || [];
      const before = seen.size;
      let reached = false;
      for (const status of statuses) {
        const id = idOf(status);
        if (!id || seen.has(id)) continue;
        seen.add(id);
        if (idOf(status.user) && idOf(status.user) !== uid) continue;
        if (!Number(status.isTop)) {
          if (!pass.full && id === state.posts) { reached = true; break; }
          newest ??= id;
        }
        await post(status);
      }
      cursor = data?.since_id;
      if (reached || seen.size === before || !cursor || cursor === "0") break;
      n++;
      state.pass = { page: n, cursor, newest, full: pass.full };
      options.checkpoint?.(state);
    }
    if (newest) state.posts = newest;
    delete state.pass;
    options.checkpoint?.(state);
    return true;
  }
  // Likes and favorites: a few pages, newest first, up to the newest one already seen.
  async function reactions(key, path, kind) {
    const limit = options.full ? Infinity : 3;
    const seen = new Set();
    const pending = [];
    let newest;
    pages: for (let n = 1; n <= limit; n++) {
      await wait(30, 40);
      const { data } = await read(path + "?" + new URLSearchParams({ uid, page: String(n) }));
      const statuses = Array.isArray(data) ? data : data?.list || [];
      const before = seen.size;
      for (const status of statuses) {
        const id = idOf(status);
        if (!id || seen.has(id)) continue;
        seen.add(id);
        if (!options.full && id === state[key]) break pages;
        newest ??= id;
        pending.push(status);
      }
      if (seen.size === before) break;
    }
    // Reactions lack a timestamp. Observe older ones first.
    for (const status of pending.reverse()) await put(...records.reaction(status, kind));
    if (newest) state[key] = newest;
    options.checkpoint?.(state);
  }
  // Out of time: the posts pass is saved, and the reactions wait for the next run.
  if (await posts()) {
    await reactions("likes", "statuses/likelist", "like");
    await reactions("favorites", "favorites/all_fav", "bookmark");
  }
  return state;
}
