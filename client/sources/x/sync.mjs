import { entriesOf, tweetsOfEntry, cursorOf, postPage, recordsFor } from "./convert.mjs";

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

function delay(min, max) {
  return new Promise(resolve => setTimeout(resolve, (min + Math.random() * (max - min)) * 1000));
}

function requestMedia(url, init) {
  const host = new URL(url).hostname;
  if (host !== "pbs.twimg.com" && host !== "video.twimg.com") {
    throw new Error("Unexpected X media host");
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
      headers: { Referer: "https://x.com/" },
      signal: AbortSignal.timeout(file.kind === "video" ? 120000 : 30000),
    });
    if (response.status === 404) return;
    check(response);
    let mime = response.headers.get("content-type")?.split(";")[0] || "";
    if (mime.startsWith("text/")) {
      if (exitCode(await response.text()) === 11) throw new Error("X captcha");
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


// The timeline request an event announces, or null. The browser also sends a CORS preflight for each page;
// it has no response body, so only the request that fetches the data counts.
export function timelineRequest(event, operations) {
  if (event.method !== "Network.requestWillBeSent" || event.params.request.method === "OPTIONS") return null;
  const url = new URL(event.params.request.url);
  if (!operations.includes(url.pathname.split("/").at(-1))) return null;
  const variables = JSON.parse(url.searchParams.get("variables") || "{}");
  return { cursor: variables.cursor || "", requestId: event.params.requestId, variables };
}

export async function sync(page, options, put, wait = delay) {
  const pause = ms => new Promise(resolve => setTimeout(resolve, ms));
  const randomDelay = (min, max) => min + Math.random() * (max - min);
  await page.cdp("Network.enable");
  await page.cdp("Page.addScriptToEvaluateOnNewDocument", { source: `
    if (location.origin === "https://x.com") Object.defineProperty(window, "$_TSR", {
      configurable: true, set(value) { window.__atraceXStream = window.$R?.tsr;
        Object.defineProperty(window, "$_TSR", { configurable: true, writable: true, value }); }
    });` });
async function streamedData(operation) {
  const packet = await page.evaluate(name => {
    const stream = window.__atraceXStream || [];
    const requestIds = new Set(stream.filter(event => event?.name === name).map(event => event.requestId));
    return stream.findLast(event => requestIds.has(event?.requestId) && typeof event.result?.value === "string")?.result.value;
  }, operation);
  return packet ? JSON.parse(packet) : null;
}

async function responseBody(requestId, operation) {
  for (let attempt = 0; attempt < 10; attempt++) {
    try {
      return JSON.parse((await page.cdp("Network.getResponseBody", { requestId })).body);
    } catch {
      await pause(1_000);
    }
  }
  throw new Error(`could not read the ${operation} response`);
}

async function openTimeline(path, operation, requestOperation) {
  const operations = [operation, requestOperation];
  const requests = new Map();
  async function captureRequests() {
    for (const event of await page.events()) {
      if (event.method === "Network.responseReceived" && [403, 429].includes(event.params.response.status)) throw new Error("HTTP " + event.params.response.status);
      const request = timelineRequest(event, operations);
      if (request && !requests.has(request.cursor)) requests.set(request.cursor, request);
    }
  }

  await page.events();
  await page.goto(`https://x.com${path}`, { timeout: 60_000 });
  async function readPage(cursor = "") {
    for (let attempt = 0; attempt < 30; attempt++) {
      await captureRequests();
      const request = requests.get(cursor);
      if (request) {
        return {
          body: await responseBody(request.requestId, operation),
          userId: request.variables.userId,
        };
      }
      if (!cursor) {
        const body = await streamedData(operation);
        if (body?.data) return { body };
      } else if (attempt % 4 === 0) {
        await page.evaluate(() => window.scrollTo(0, document.body.scrollHeight));
      }
      await pause(500);
    }
    throw new Error(`${path}: no ${cursor ? "next" : "initial"} ${operation} page`);
  }

  const { body: first, userId } = await readPage();
  const user = first.data?.user_result_by_rest_id?.result ?? first.data?.user?.result;
  return { first, readPage, userId: userId ?? user?.rest_id };
}

// Fetching one requested post still uses the TweetDetail request made by its page.
async function openPostDetail(path) {
  await page.events();
  await page.goto(`https://x.com${path}`, { timeout: 60_000 });
  for (let attempt = 0; attempt < 30; attempt++) {
    const sent = (await page.events()).find(event =>
      event.method === "Network.requestWillBeSent" && event.params.request.url.includes("/TweetDetail?")
    );
    if (sent) return responseBody(sent.params.requestId, "TweetDetail");
    await pause(1_000);
  }
  throw new Error(`${path}: the page never requested TweetDetail`);
}

// Read up to maxPages pages, newest first, and return the tweets in the order
// they were listed. stop(tweets) ends the walk after a page; it may answer later.
async function readTimeline(path, operation, maxPages, stop, requestOperation) {
  const { first, readPage, userId } = await openTimeline(path, operation, requestOperation);
  const tweets = [];
  let body = first;
  for (let pageNumber = 1; pageNumber <= maxPages; pageNumber += 1) {
    if (!body?.data) throw new Error(`${operation}: response has no timeline data`);
    const found = entriesOf(body).flatMap(entry => tweetsOfEntry(entry.content));
    if (!found.length) break;
    tweets.push(...found.map(tweet => ({ tweet, page: pageNumber })));
    console.log(`${operation} page ${pageNumber}: ${found.length} tweet(s).`);
    if (await stop(found, userId)) break;
    const cursor = cursorOf(body, "Bottom");
    if (!cursor || pageNumber === maxPages) break;
    await pause(randomDelay(6000, 10000));
    ({ body } = await readPage(cursor));
  }
  return { tweets };
}


  await page.goto("https://x.com/home", { timeout: 60000 });
  const identity = await page.evaluate(() => ({ cookie: decodeURIComponent((document.cookie.match(/(?:^|; )twid=([^;]+)/) || [])[1] || ""),
    profile: document.querySelector('[data-testid="AppTabBar_Profile_Link"]')?.getAttribute("href") || "",
    text: document.body?.innerText || "" }));
  if (/captcha|风控|429|403|verify you are human|log in to x/i.test(identity.text)) throw new Error("X captcha");
  const me = (identity.cookie.match(/u=(\d+)/) || [])[1];
  if (!me) throw new Error("X not logged in");
  let handle = /^\/([A-Za-z0-9_]{1,15})$/.exec(identity.profile)?.[1];
  for (let i = 0; !handle && i < 10; i++) {
    const viewer = (await streamedData("viewerQuery"))?.data?.viewer?.user_results?.result;
    if (viewer?.rest_id === me) handle = viewer.core?.screen_name;
    if (!handle) await pause(500);
  }
  const records = recordsFor(options.source, me, handle || "");
  await put(records.start);
  if (options.targets.length) {
    for (const target of new Set(options.targets)) {
      const id = /^(\d{1,25})$/.exec(target)?.[1];
      if (!id) throw new Error("Expected an X post native ID");
      const detail = await openPostDetail(`/i/status/${id}`);
      const { post, replies } = postPage(detail, id);
      if (!post) throw new Error("Post missing from detail");
      await put(...records.post(post));
      for (const reply of replies) await put(records.comment(reply));
    }
    return;
  }
  if (!handle) throw new Error("Could not identify X handle");
  const state = options.state.uid === me ? { ...options.state } : { uid: me };
  const lists = [
    ["bookmarks", "/i/history", "BookmarkTimeline", "Bookmarks", "bookmark"],
    ["likes", "/i/history/likes", "likesQuery", "Likes", "like"],
    ["posts", `/${handle}`, "UserOriginalsTimeline"],
    ["reposts", `/${handle}/reposts`, "UserRepostsTimeline"],
    ["replies", `/${handle}/with_replies`, "UserRepliesTimeline"],
  ];
  // Each list is saved as soon as it is read. A failing list does not stop the others, but the run still
  // fails so it is retried; a sign-in or block ends the run at once.
  const failures = [];
  for (const [key, path, operation, requestOperation, kind] of lists) {
    try {
      const pending = [], seen = new Set(); let newest;
      await readTimeline(path, operation, options.full ? 1000000 : kind ? 3 : 10, async (found, userId) => {
        if (userId && userId !== me) throw new Error("Original account not logged in");
        for (const tweet of found) {
          if (!tweet.rest_id || seen.has(tweet.rest_id)) continue;
          seen.add(tweet.rest_id);
          if (!options.full && tweet.rest_id === state[key]) return true;
          newest ||= tweet.rest_id;
          if (kind) pending.push(tweet); else await put(...records.post(tweet));
        }
        return false;
      }, requestOperation);
      for (const tweet of pending.reverse()) await put(...records.reaction(tweet, kind));
      if (newest) state[key] = newest;
      options.checkpoint?.(state);
    } catch (error) {
      if (exitCode(error.message) !== 1) throw error;
      console.warn(`${key}: ${error.message}`);
      failures.push(error);
    }
    await wait(6, 10);
  }
  if (failures.length) throw failures[0];
  return state;
}
