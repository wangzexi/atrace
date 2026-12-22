import { idOf, recordsFor } from "./convert.mjs";

export function exitCode(message) {
  if (/captcha|风控|验证码|安全验证|登录墙|login wall|\b(?:403|429)\b/i.test(message)) return 11;
  if (/not logged in|未登录|请先登录|登录失效|\b401\b/i.test(message)) return 10;
  return 1;
}
const delay = ms => new Promise(resolve => setTimeout(resolve, ms));
function check(response) { if (!response.ok) throw new Error("HTTP " + response.status); }
export function writer({ server, token, dry }, request = fetch, wait = delay, download = fetch) {
  const downloaded = new Map();
  async function core(path, method, body, type) {
    const headers = {};
    if (token) headers.Authorization = "Bearer " + token;
    if (type) headers["Content-Type"] = type;
    const response = await request(server + path, { method, headers, body });
    if (method === "HEAD" && response.status === 404) return false;
    if (!response.ok) throw new Error("HTTP " + response.status + ": " + (await response.text()).slice(0, 2000)); return true;
  }
  return async (...groups) => {
    const lines = [];
    for (const { records, media = [] } of groups) {
      for (const file of media) {
        let blob = downloaded.get(file.url);
        if (!blob) {
          await wait(1000);
          const response = await download(file.source, { headers: { Referer: "https://www.douyin.com/" }, signal: AbortSignal.timeout(30000) });
          // A cover that is gone or is not an image costs the cover, not the run; a block still stops it.
          if (response.status === 404) { console.warn("Cover is gone", file.url); continue; }
          check(response);
          const mime = response.headers.get("content-type")?.split(";")[0] || "";
          if (mime.startsWith("text/")) {
            if (exitCode(await response.text()) === 11) throw new Error("Douyin captcha");
            console.warn("Skipping a cover that is not an image", file.url);
            continue;
          }
          if (!mime.startsWith("image/")) { console.warn("Skipping a cover that is not an image", file.url); continue; }
          const bytes = await response.arrayBuffer();
          const hash = await crypto.subtle.digest("SHA-256", bytes);
          const sha256 = Array.from(new Uint8Array(hash), byte => byte.toString(16).padStart(2, "0")).join("");
          if (!dry && !await core("/api/files/" + sha256, "HEAD")) await core("/api/files/" + sha256, "PUT", bytes, mime);
          blob = { kind: "image", sha256, original_url: file.url, name: null, still_sha256: null };
          downloaded.set(file.url, blob);
        }
        records.at(-1).files.push(blob);
      }
      lines.push(...records);
    }
    if (dry) lines.forEach(line => console.log(JSON.stringify(line)));
    else for (const record of lines) await core("/api/records", "POST", JSON.stringify(record), "application/json");
  };
}

const PARAMS = { device_platform: "webapp", aid: "6383", channel: "channel_pc_web", pc_client_type: "1", version_code: "170400", version_name: "17.4.0", cookie_enabled: "true", browser_language: "zh-CN", browser_platform: "MacIntel", browser_name: "Chrome" };
const lists = {
  works: sec => ({ path: "/aweme/v1/web/aweme/post/", params: cursor => ({ sec_user_id: sec, max_cursor: cursor, count: "18", from_user_page: "0" }), next: "max_cursor" }),
  likes: sec => ({ path: "/aweme/v1/web/aweme/favorite/", params: cursor => ({ sec_user_id: sec, max_cursor: cursor, min_cursor: "0", count: "18" }), next: "max_cursor" }),
  favorites: () => ({ path: "/aweme/v1/web/aweme/listcollection/", method: "POST", params: () => ({}), next: "cursor" }),
  recommends: sec => ({ path: "/aweme/v1/web/familiar/recommend/feed/", params: cursor => ({ sec_user_id: sec, max_cursor: cursor, min_cursor: "0", whale_cut_token: "", count: "18", from: "1" }), next: "max_cursor" }),
};
export async function sync(page, options, put, wait = delay) {
  await page.cdp("Network.enable");
  await page.events();
  await page.goto("https://www.douyin.com/user/self", { timeout: 60000 });
  await wait(9000);
  if (/login|passport/.test(await page.url())) throw new Error("Douyin not logged in");
  const events = await page.events();
  let profile;
  for (const event of events) {
    if (event.method !== "Network.responseReceived" || !new URL(event.params.response.url).pathname.endsWith("/aweme/v1/web/user/profile/self/")) continue;
    profile = JSON.parse((await page.cdp("Network.getResponseBody", { requestId: event.params.requestId })).body).user;
    if (profile?.uid) break;
  }
  if (!profile?.uid) throw new Error("Could not identify Douyin account");
  const records = recordsFor(options.source, profile);
  await put(records.start);
  async function read(path, params, method = "GET", form = "") {
    const query = new URLSearchParams({ ...PARAMS, ...params });
    const response = await page.evaluate(async ({ url, method, form }) => {
      const answer = await fetch(url, { method, credentials: "include", ...(form ? { headers: { "Content-Type": "application/x-www-form-urlencoded" }, body: form } : {}) });
      return { status: answer.status, text: await answer.text() };
    }, { url: path + "?" + query, method, form });
    if (response.status !== 200) throw new Error("HTTP " + response.status);
    let body;
    try { body = JSON.parse(response.text); } catch { throw new Error("Douyin login wall"); }
    if (body.status_code !== 0) throw new Error(body.status_msg || `Douyin status ${body.status_code}`);
    return body;
  }
  if (options.targets.length) {
    for (const target of new Set(options.targets)) {
      const id = target.replace(/^douyin:video:/, "");
      if (!/^\d{1,25}$/.test(id)) throw new Error("Expected a Douyin video ID");
      const body = await read("/aweme/v1/web/aweme/detail/", { aweme_id: id });
      if (idOf(body.aweme_detail) !== id) throw new Error("Unexpected Douyin video ID");
      await put(records.post(body.aweme_detail));
    }
    return;
  }
  const state = options.state.uid === String(profile.uid) ? { ...options.state } : { uid: String(profile.uid) };
  for (const name of Object.keys(lists)) {
    const spec = lists[name](profile.sec_uid), found = [], seen = new Set();
    let cursor = 0, newest;
    for (let n = 0; n < (options.full ? Infinity : 10); n++) {
      const body = await read(spec.path, spec.params(String(cursor)), spec.method, spec.method ? `count=18&cursor=${cursor}` : "");
      if (!Array.isArray(body.aweme_list)) throw new Error("Missing Douyin list");
      let done = false;
      for (const video of body.aweme_list) {
        const id = idOf(video);
        if (!id || seen.has(id)) continue;
        seen.add(id);
        if (name === "works" && String(video.author?.uid) !== String(profile.uid)) continue;
        if (!options.full && id === state[name]) { done = true; break; }
        newest ??= id; found.push(video);
      }
      const next = Number(body[spec.next] || 0);
      if (done || !body.has_more || !body.aweme_list.length || next === cursor) break;
      cursor = next; await wait(8000);
    }
    for (const video of found.reverse()) await put(...(name === "works" ? [records.post(video)] : records.reaction(video, name === "likes" ? "like" : "bookmark")));
    if (newest) state[name] = newest;
    options.checkpoint?.(state);
  }
  return state;
}
