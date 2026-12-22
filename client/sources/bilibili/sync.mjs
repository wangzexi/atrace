import { recordsFor } from "./convert.mjs";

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
  if (/captcha|风控|验证码|访问频繁|安全验证|登录墙|login wall|rate limit|(?:-412|-799)|\b(?:403|429)\b/i.test(message)) return 11;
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
  if (!host.endsWith(".hdslb.com")) {
    throw new Error("Unexpected Bilibili media host");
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
      headers: { Referer: "https://www.bilibili.com/" },
      signal: AbortSignal.timeout(file.kind === "video" ? 120000 : 30000),
    });
    if (response.status === 404) return;
    check(response);
    let mime = response.headers.get("content-type")?.split(";")[0] || "";
    if (mime.startsWith("text/")) {
      if (exitCode(await response.text()) === 11) throw new Error("Bilibili captcha");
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

export async function sync(page, options, put, wait = delay) {
  await page.goto("https://www.bilibili.com/", { timeout: 60000 });
  async function api(path) {
    await wait(options.full ? 10 : 3, options.full ? 20 : 6);
    const response = await page.evaluate(async address => {
      const result = await fetch(address, { credentials: "include" });
      return { status: result.status, body: await result.text() };
    }, "https://api.bilibili.com" + path);
    if (response.status !== 200) throw new Error("HTTP " + response.status);
    let payload;
    try { payload = JSON.parse(response.body); } catch {
      if (exitCode(response.body) === 11) throw new Error("Bilibili captcha");
      throw new Error("Bilibili login wall");
    }
    if (payload.code === -101) throw new Error("not logged in");
    if (payload.code === -412 || payload.code === -799 || exitCode(payload.message || "") === 11) throw new Error("Bilibili rate limit " + payload.code);
    if (payload.code !== 0) throw new Error("Bilibili API " + payload.code + " " + payload.message);
    return payload.data;
  }
  const nav = await api("/x/web-interface/nav");
  if (!nav.isLogin || !nav.mid) throw new Error("not logged in");
  const uid = String(nav.mid), records = recordsFor(options.source, nav);
  await put(records.start);
  if (options.targets.length) {
    for (const target of new Set(options.targets)) {
      const video = /^video:(BV[0-9A-Za-z]{10})$/.exec(target);
      const dynamic = /^dynamic:(\d{1,25})$/.exec(target);
      if (video) {
        const item = await api("/x/web-interface/view?bvid=" + video[1]);
        if (item.bvid !== video[1]) throw new Error("Unexpected video ID");
        await put(records.video(item));
      } else if (dynamic) {
        const data = await api("/x/polymer/web-dynamic/v1/detail?id=" + dynamic[1]);
        if (data.item?.id_str !== dynamic[1]) throw new Error("Unexpected dynamic ID");
        const groups = records.dynamic(data.item);
        if (groups.length) await put(...groups);
      } else throw new Error("Expected a Bilibili video or dynamic native ID");
    }
    return;
  }
  const state = options.state.uid === uid ? { ...options.state } : { uid };
  async function reactions(key, path, kind) {
    const data = await api(path);
    const list = Array.isArray(data) ? data : data.list || [];
    const fresh = [];
    for (const item of list) {
      if (!item.bvid) continue;
      if (!options.full && item.bvid === state[key]) break;
      fresh.push(item);
    }
    for (const item of fresh.reverse()) await put(...records.reaction(item, kind));
    if (fresh.length) state[key] = fresh.at(-1).bvid;
  }
  await reactions("coins", "/x/space/coin/video?vmid=" + uid, "bookmark");
  await reactions("likes", "/x/space/like/video?vmid=" + uid, "like");
  const folders = (await api("/x/v3/fav/folder/created/list-all?up_mid=" + uid)).list || [];
  for (const folder of folders) {
    const key = "folder:" + folder.id;
    let newest, stopped = false;
    for (let pn = 1; pn <= (options.full ? Infinity : 10); pn++) {
      const data = await api(`/x/v3/fav/resource/list?media_id=${folder.id}&pn=${pn}&ps=20&platform=web`);
      const fresh = [];
      for (const item of data.medias || []) {
        if (item.type !== 2 || !item.bvid) continue;
        if (!options.full && item.bvid === state[key]) { stopped = true; break; }
        newest ??= item.bvid;
        fresh.push(item);
      }
      for (const item of fresh.reverse()) await put(...records.reaction(item, "bookmark"));
      if (stopped || !data.has_more || !data.medias?.length) break;
    }
    if (newest) state[key] = newest;
  }
  let offset = "", newest, stopped = false;
  for (let pn = 1; pn <= (options.full ? Infinity : 10); pn++) {
    const data = await api(`/x/polymer/web-dynamic/v1/feed/space?host_mid=${uid}${offset ? `&offset=${encodeURIComponent(offset)}` : ""}`);
    const fresh = [];
    for (const item of data.items || []) {
      if (String(item.modules?.module_author?.mid) !== uid) continue;
      if (!options.full && item.id_str === state.dynamics) { stopped = true; break; }
      newest ??= item.id_str;
      fresh.push(item);
    }
    for (const item of fresh.reverse()) await put(...records.dynamic(item));
    offset = String(data.offset || "");
    if (stopped || !data.has_more || !offset || !data.items?.length) break;
  }
  if (newest) state.dynamics = newest;
  return state;
}
