const IMAGE_TYPES = { png: "image/png", jpg: "image/jpeg", jpeg: "image/jpeg", gif: "image/gif", webp: "image/webp", svg: "image/svg+xml" };

function encodePath(path) {
  return path.split("/").map(encodeURIComponent).join("/");
}

// The front matter is a few `key: "value"` lines between two `---` lines.
export function parseArticle(source) {
  const match = source.match(/^---\r?\n([\s\S]*?)\r?\n---\r?\n?([\s\S]*)$/);
  const meta = {};
  if (match) {
    for (const line of match[1].split(/\r?\n/)) {
      const pair = line.match(/^([A-Za-z_][\w-]*):\s*"?(.*?)"?\s*$/);
      if (pair) meta[pair[1]] = pair[2];
    }
  }
  return { meta, body: (match ? match[2] : source).trim() };
}

// "2026-06-17 01:54:00 +0800" → milliseconds.
export function timeOf(value) {
  const match = String(value || "").match(/^(\d{4}-\d{2}-\d{2}) (\d{2}:\d{2}:\d{2}) ([+-]\d{2})(\d{2})$/);
  const parsed = match ? Date.parse(`${match[1]}T${match[2]}${match[3]}:${match[4]}`) : Date.parse(value || "");
  return Number.isFinite(parsed) ? parsed : 0;
}

async function sha256Hex(bytes) {
  const digest = await crypto.subtle.digest("SHA-256", bytes);
  return Array.from(new Uint8Array(digest), byte => byte.toString(16).padStart(2, "0")).join("");
}

// The files of an uncompressed tar archive as a map of path → bytes, with the archive's top-level directory
// removed. Long names come from pax headers or the ustar prefix field.
export function parseTar(bytes) {
  const decoder = new TextDecoder();
  const field = (start, end) => decoder.decode(bytes.subarray(start, end)).replace(/\0.*$/s, "");
  const files = new Map();
  let offset = 0;
  let paxPath = "";
  while (offset + 512 <= bytes.length && bytes[offset] !== 0) {
    const size = parseInt(field(offset + 124, offset + 136).trim() || "0", 8);
    const type = String.fromCharCode(bytes[offset + 156]);
    const body = bytes.subarray(offset + 512, offset + 512 + size);
    if (type === "x") {
      const record = decoder.decode(body).match(/\d+ path=([^\n]*)\n/);
      paxPath = record ? record[1] : "";
    } else if (type === "0") {
      const prefix = field(offset + 345, offset + 500);
      const path = paxPath || (prefix ? `${prefix}/` : "") + field(offset, offset + 100);
      files.set(path.slice(path.indexOf("/") + 1), body);
      paxPath = "";
    }
    offset += 512 + Math.ceil(size / 512) * 512;
  }
  return files;
}

// The article directories: every top-level directory with a README.md.
export function readmePaths(files) {
  return [...files.keys()].filter(path => /^[^/.][^/]*\/README\.md$/.test(path));
}

// One article as V2 records, and the images it uses from its own assets/ directory (their address on GitHub,
// the type and the bytes in the archive). Formats outside IMAGE_TYPES keep no copy.
export async function articleRecords(source, options, directory, text, files) {
  const { meta, body } = parseArticle(text);
  const title = (body.match(/^#\s+(.+)$/m) || [])[1]?.trim() || directory;
  // The title is the entry's own field: the text does not open with it again.
  const heading = `# ${title}`;
  const content = body.trimStart().startsWith(heading) ? body.trimStart().slice(heading.length).trim() : body;
  const raw = `https://raw.githubusercontent.com/${options.repository}/${options.branch}`;
  const media = [];
  const seen = new Set();
  for (const link of body.matchAll(/!\[[^\]]*\]\((assets\/[^)\s]+)\)|<img[^>]+src="(assets\/[^"]+)"/g)) {
    const relative = decodeURIComponent(link[1] || link[2]);
    if (seen.has(relative)) continue;
    seen.add(relative);
    const mime = IMAGE_TYPES[relative.split(".").pop().toLowerCase()];
    const bytes = files.get(`${directory}/${relative}`);
    if (!mime || !bytes) continue;
    media.push({ url: `${raw}/${encodePath(`${directory}/${relative}`)}`, mime, bytes, kind: "image" });
  }
  const id = meta.id || (await sha256Hex(new TextEncoder().encode(directory))).slice(0, 12);
  const attrs = { type: "Article", name: title, url: `https://github.com/${options.repository}/tree/${options.branch}/${encodePath(directory)}` };
  if (media.length) attrs.attachment = media.map(file => file.url);
  const author = options.login;
  return {
    id,
    records: [{ type: "entry", source, native_id: id, container_native_id: "public", actor_native_id: author, kind: "post",
      ts: timeOf(meta.created_at), observed_at: Date.now(), state: "live", text: content, attrs }],
    media,
  };
}

export function startRecords(source, options) {
  return { records: [
    { type: "account", source, native_id: options.login, name: options.name, is_self: true },
    { type: "container", source, native_id: "public", kind: "feed" },
  ] };
}
