import { cardOf, recordsFor, targetRepoOf } from "./convert.mjs";

export function exitCode(message) {
  if (/captcha|rate limit|too many requests|\b(?:403|429)\b|unusual traffic/i.test(message)) return 11;
  if (/not logged in|sign in|login/i.test(message)) return 10;
  return 1;
}

function delay(min, max) {
  return new Promise(resolve => setTimeout(resolve, (min + Math.random() * (max - min)) * 1000));
}

export function writer({ server, token, dry }, request = fetch) {
  return async function put(...groups) {
    const records = groups.flatMap(({ records }) => records);
    if (dry) return records.forEach(record => console.log(JSON.stringify(record)));
    const headers = { "Content-Type": "application/json" };
    if (token) headers.Authorization = "Bearer " + token;
    for (const record of records) {
      const response = await request(server + "/api/records", { method: "POST", headers, body: JSON.stringify(record) });
      if (!response.ok) throw new Error("HTTP " + response.status + ": " + (await response.text()).slice(0, 2000));
    }
  };
}

// The stars a page shows, in the order GitHub lists them (the one starred last first), and the link to the next
// page, which GitHub marks with a cursor. Runs in the page.
export function readStars() {
  const items = [...document.querySelectorAll("div.col-12.d-block.width-full")].filter(card => card.querySelector("h3 a[href]")).map(card => ({
    href: card.querySelector("h3 a[href]").getAttribute("href"),
    description: card.querySelector('p[itemprop="description"]')?.textContent.replace(/\s+/g, " ").trim() || "",
  }));
  const next = [...document.querySelectorAll(".paginate-container a")].find(link => /^next$/i.test(link.textContent.trim()))?.href || "";
  return { login: document.querySelector('meta[name="user-login"]')?.content || "", items, next };
}

export async function sync(page, options, put, wait = delay) {
  const login = () => page.evaluate(() => document.querySelector('meta[name="user-login"]')?.content || "");
  async function open(url) {
    await wait(3, 6);
    const response = await page.goto(url, { timeout: 60000 });
    if (response && [403, 429].includes(response.status?.())) throw new Error("HTTP " + response.status());
    await wait(2, 3);
  }
  await open("https://github.com/");
  const me = await login();
  if (!me) throw new Error("GitHub not logged in");
  const records = recordsFor(options.source, me);
  await put(records.start);

  if (options.targets.length) {
    // A refresh reads each repository again: what its page shows now, stored as the stars store it, without the star.
    for (const target of new Set(options.targets)) {
      const fullName = targetRepoOf(target);
      if (!fullName) throw new Error("Expected a GitHub repository native ID");
      await open("https://github.com/" + fullName);
      const found = await page.evaluate(() => ({
        path: new URL(document.querySelector('meta[property="og:url"]')?.content || location.href).pathname,
        // The description sits under the "About" heading of the page's side column.
        description: (document.querySelector("p.f4.my-3") || document.querySelector('[itemprop="about"]') ||
          [...document.querySelectorAll("h2")].find(h => /^About$/i.test(h.textContent.trim()))?.parentElement?.querySelector("p"))?.textContent || "",
      }));
      const card = cardOf({ href: found.path, description: found.description });
      if (!card || card.fullName.toLowerCase() !== fullName.toLowerCase()) throw new Error(target + " is not a repository page");
      await put(records.repo(card));
    }
    return;
  }

  // The stars are read newest first until the one stored last time, then stored oldest first so the order of
  // observation matches the order the stars were given in.
  const state = options.state.login === me ? { ...options.state } : { login: me };
  const pages = options.full ? Infinity : 10;
  const waiting = [];
  let newest, url = `https://github.com/${me}?tab=stars`;
  for (let n = 1; url && n <= pages; n++) {
    await open(url);
    const read = await page.evaluate(readStars);
    if (read.login !== me) throw new Error("GitHub not logged in");
    let reached = false;
    for (const card of read.items.map(cardOf).filter(Boolean)) {
      if (!options.full && card.fullName === state.stars) { reached = true; break; }
      newest ??= card.fullName;
      waiting.push(card);
    }
    if (reached) break;
    url = read.next;
  }
  for (const card of waiting.reverse()) await put(records.star(card));
  if (newest) state.stars = newest;
  return state;
}
