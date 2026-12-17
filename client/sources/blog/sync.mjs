import { articleRecords, parseTar, readmePaths, startRecords } from "./convert.mjs";

export function exitCode(message) {
  if (/\b(?:403|429)\b|rate limit/i.test(message)) return 11;
  return 1;
}

export function writer({ server, token, dry }, request = fetch) {
  async function core(path, method, body, type) {
    const headers = {};
    if (token) headers.Authorization = "Bearer " + token;
    if (type) headers["Content-Type"] = type;
    const response = await request(server + path, { method, headers, body });
    if (method === "HEAD" && response.status === 404) return false;
    if (!response.ok) throw new Error("HTTP " + response.status);
    return true;
  }
  return async function put({ records, media = [] }) {
    for (const [idx, file] of media.entries()) {
      const hash = await crypto.subtle.digest("SHA-256", file.bytes);
      const sha256 = Array.from(new Uint8Array(hash), byte => byte.toString(16).padStart(2, "0")).join("");
      if (!dry && !await core("/v1/blobs/" + sha256, "HEAD")) await core("/v1/blobs/" + sha256, "PUT", file.bytes, file.mime);
      (records.at(-1).blobs ??= []).push({ idx, kind: file.kind, sha256, name: "sha256:" + sha256, mime: file.mime, original_url: file.url });
    }
    const lines = records.map(record => JSON.stringify(record));
    if (dry) lines.forEach(line => console.log(line));
    else await core("/v1/put", "POST", lines.join("\n") + "\n", "application/x-ndjson");
  };
}

// The files of a gzip-compressed tar archive, by path. No login is needed.
export async function readArchive(url, request = fetch) {
  const response = await request(url, { signal: AbortSignal.timeout(60000) });
  if (!response.ok) throw new Error(`GET ${url}: HTTP ${response.status}`);
  return parseTar(new Uint8Array(await new Response(response.body.pipeThrough(new DecompressionStream("gzip"))).arrayBuffer()));
}

export async function sync(options, put, archive) {
  const files = archive ?? await readArchive(`https://codeload.github.com/${options.repository}/tar.gz/refs/heads/${options.branch}`);
  await put(startRecords(options.source, options));
  let found = 0;
  for (const readme of readmePaths(files)) {
    const directory = readme.slice(0, readme.indexOf("/"));
    const article = await articleRecords(options.source, options, directory, new TextDecoder().decode(files.get(readme)), files);
    if (options.targets.length && !options.targets.includes(article.id)) continue;
    await put(article);
    found += 1;
  }
  if (options.targets.length && !found) throw new Error(`${options.targets.join(",")} is not an article of ${options.repository}`);
}
