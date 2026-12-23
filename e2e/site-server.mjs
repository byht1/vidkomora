// Serves site/dist under /vidkomora/, as GitHub Pages does.
import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { createServer } from "node:http";
import { extname, join } from "node:path";

const site = join(import.meta.dirname, "../site");
execFileSync(process.execPath, [join(site, "build.mjs")]);
const types = { ".html": "text/html", ".css": "text/css", ".js": "text/javascript", ".svg": "image/svg+xml", ".png": "image/png", ".woff2": "font/woff2" };
createServer((q, r) => {
  let p = new URL(q.url, "http://x").pathname.replace(/^\/vidkomora\//, "/");
  if (p.endsWith("/")) p += "index.html";
  try {
    const b = readFileSync(join(site, "dist", p));
    r.writeHead(200, { "Content-Type": types[extname(p)] ?? "text/plain" }).end(b);
  } catch {
    r.writeHead(404).end();
  }
}).listen(18081, "127.0.0.1");
