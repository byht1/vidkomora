// Checks a real image with real yt-dlp, ffmpeg and Deno. No internet is used:
// this script serves generated videos. Usage: node docker/smoke.mjs <image>
import assert from "node:assert/strict";
import { execFileSync, spawnSync } from "node:child_process";
import { createReadStream, existsSync, mkdirSync, mkdtempSync, rmSync, statSync, writeFileSync } from "node:fs";
import { createServer } from "node:http";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { setTimeout as sleep } from "node:timers/promises";

const image = process.argv[2] ?? "vidkomora:local";
const name = "vidkomora-smoke";
const docker = (...a) => execFileSync("docker", a, { encoding: "utf8", stdio: ["ignore", "pipe", "pipe"] }).trim();
const say = (s) => console.log(`${((performance.now()) / 1000).toFixed(0).padStart(4)} s  ${s}`);

// --- a small video site ---
const site = mkdtempSync(join(tmpdir(), "vidkomora-site-"));
for (const [dir, size, enc] of [["2160", "3840x2160", "libx265"], ["1080", "1920x1080", "libx264"]]) {
  mkdirSync(join(site, dir));
  docker("run", "--rm", "-v", `${site}:/site`, "-w", "/site", "--entrypoint", "ffmpeg", image, "-v", "error", "-f", "lavfi", "-i", `testsrc2=s=${size}:r=30:d=4`,
    "-f", "lavfi", "-i", "sine=d=4", "-c:v", enc, "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-c:a", "aac", "-f", "hls", "-hls_segment_type", "fmp4",
    "-hls_playlist_type", "vod", "-hls_time", "1", `${dir}/v.m3u8`);
}
writeFileSync(join(site, "master.m3u8"), `#EXTM3U
#EXT-X-STREAM-INF:BANDWIDTH=9000000,RESOLUTION=3840x2160,FRAME-RATE=30,CODECS="hvc1.1.6.L153.B0,mp4a.40.2"
2160/v.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=3000000,RESOLUTION=1920x1080,FRAME-RATE=30,CODECS="avc1.640028,mp4a.40.2"
1080/v.m3u8
`);
let delay = 0;
const seen = [];
const server = createServer(async (q, r) => {
  const f = join(site, new URL(q.url, "http://x").pathname);
  if (!existsSync(f) || !statSync(f).isFile()) return r.writeHead(404).end();
  if (/\.(m4s|mp4)$/.test(f)) { seen.push(q.url); if (delay) await sleep(delay); }
  r.writeHead(200, { "Content-Type": f.endsWith("m3u8") ? "application/vnd.apple.mpegurl" : "video/mp4", "Content-Length": statSync(f).size });
  q.method === "HEAD" ? r.end() : createReadStream(f).pipe(r);
});
await new Promise((ok) => server.listen(0, "0.0.0.0", ok));
const link = `http://host.docker.internal:${server.address().port}/master.m3u8`;

// --- the container, on a small machine and with a read-only root ---
const clean = () => { spawnSync("docker", ["rm", "-f", name]); for (const v of ["config", "downloads"]) spawnSync("docker", ["volume", "rm", "-f", `${name}-${v}`]); };
clean();
let base = "";
const start = async () => {
  docker("start", name);
  base = `http://127.0.0.1:${docker("port", name, "8080").split("\n")[0].split(":").pop()}/api/v1`;
  for (let i = 0; ; i++) {
    try { if ((await fetch(`${base}/setup`)).ok) return; } catch { /* not ready */ }
    if (i > 150) throw new Error(`no answer\n${docker("logs", name)}`);
    await sleep(200);
  }
};
docker("create", "--name", name, "--memory", "1g", "--memory-swap", "1g", "--cpus", "2", "--read-only", "--cap-drop", "ALL",
  "--cap-add", "CHOWN", "--cap-add", "SETUID", "--cap-add", "SETGID", "--cap-add", "DAC_OVERRIDE", "--security-opt", "no-new-privileges",
  // Docker Desktop knows this name already, and its own address is the right one.
  ...(process.platform === "linux" ? ["--add-host", "host.docker.internal:host-gateway"] : []), "-e", "PUID=1234", "-e", "PGID=1235", "-e", "VIDKOMORA_ALLOWED_PRIVATE_HOSTS=host.docker.internal",
  "-e", "VIDKOMORA_MIN_FREE_SPACE_MB=50", "-p", "127.0.0.1::8080", "-v", `${name}-config:/config`, "-v", `${name}-downloads:/downloads`,
  "--tmpfs", "/tmp-downloads:exec,mode=1777,size=600m", image);

let cookie = "", csrf = "";
const api = async (method, path, body) => {
  const r = await fetch(base + path, { method, headers: { cookie, "X-CSRF-Token": csrf }, ...(body && { body: JSON.stringify(body) }) });
  const set = r.headers.get("set-cookie");
  if (set) cookie = set.split(";")[0];
  const t = await r.text();
  if (!r.ok) throw new Error(`${method} ${path}: ${r.status} ${t}`);
  return t && r.headers.get("content-type")?.includes("json") ? JSON.parse(t) : t;
};
const until = async (what, f, seconds = 90) => {
  for (const end = Date.now() + seconds * 1000; Date.now() < end; await sleep(150)) { const v = await f(); if (v) return v; }
  throw new Error(`timeout: ${what}\n${JSON.stringify(await api("GET", "/jobs"))}\n${docker("logs", name)}`);
};
const inside = (cmd) => docker("exec", name, "sh", "-c", cmd);

try {
  await start();
  const code = /setup_code=(\S+)/.exec(spawnSync("docker", ["logs", name], { encoding: "utf8" }).stderr)[1];
  csrf = (await api("POST", "/setup/complete", { code, username: "admin", password: "correct horse", locale: "en" })).csrf_token;
  say("first start and setup");
  const status = inside("cat /proc/$(pidof vidkomora | tr ' ' '\\n' | tail -1)/status");
  assert.match(status, /Uid:\s+1234\s+1234\s+1234/);
  assert.match(status, /CapEff:\s+0+\n/);
  say("runs as PUID without capabilities");
  docker("exec", name, "vidkomora", "healthcheck");

  const choose = async (action, klass, profile) => {
    const a = await api("POST", "/analyses", { url: link });
    const o = (await api("POST", `/analyses/${a.id}/options`, { profile })).find((x) => x.action === action && x.class === klass);
    assert.ok(o, `no ${klass} ${action}`);
    return (await api("POST", "/jobs", { analysis_id: a.id, option_id: o.id, profile, allow_transcode: true }))[0].id;
  };
  const job = (id) => api("GET", `/jobs/${id}`);

  let id = await choose("copy", 2160, "tv");
  await until("2160p download", async () => (await job(id)).state === "completed");
  let m = await api("GET", `/media/${id}`);
  assert.deepEqual([m.actual.width, m.actual.height, m.actual.vcodec, m.mismatch], [3840, 2160, "hevc", []]);
  assert.match(inside(`stat -c %u:%g "/downloads/${m.path}"`), /^1234:1235$/);
  say("2160p is 2160p according to ffprobe, moved across file systems, owned by PUID:PGID");

  const a = await api("POST", "/analyses", { url: link });
  const o = (await api("POST", `/analyses/${a.id}/options`, { profile: "tv" })).find((x) => x.action === "copy");
  id = (await api("POST", "/jobs", { analysis_id: a.id, option_id: o.id, profile: "tv", to_device: true }))[0].id;
  const kept = await until("file for the browser", async () => { const j = await job(id); return j.state === "completed" && j; });
  const file = await fetch(`${base}/jobs/${id}/files/0`, { headers: { cookie } });
  assert.equal((await file.arrayBuffer()).byteLength, kept.files[0].size);
  assert.equal(inside(`ls /tmp-downloads/jobs/${id}`), "out");
  await api("DELETE", `/jobs/${id}`);
  assert.equal(inside("ls /tmp-downloads/jobs"), "");
  say("a file for the browser stays out of the library");

  delay = 1500;
  id = await choose("copy", 2160, "archive");
  await until("half of the download", async () => (await job(id)).progress?.percent > 20);
  docker("stop", "-t", "20", name);
  const before = seen.length;
  delay = 0;
  await start();
  // The tmpfs is empty after a restart, so this proves recovery of the job.
  await until("download after a restart", async () => (await job(id)).state === "completed");
  assert.ok(seen.length > before);
  assert.equal((await job(id)).attempts, 2);
  say("a restart in the middle keeps the job and the login");

  delay = 3000;
  id = await choose("copy", 2160, "archive");
  await until("yt-dlp", async () => (await job(id)).progress?.stage === "downloading" && inside("pidof yt-dlp || true"));
  await api("POST", `/jobs/${id}/cancel`);
  assert.equal(inside("pidof yt-dlp ffmpeg deno || true"), "");
  assert.equal(inside("ls /tmp-downloads/jobs"), "");
  assert.equal(inside("ls -A /downloads | grep partial || true"), "");
  delay = 0;
  say("cancel leaves no processes and no files");

  const custom = { schema: 1, slug: "hevc-only", name: "HEVC", kind: "video", containers: ["mp4"], video_codecs: ["hevc"], audio_codecs: ["aac"], transcode_video: "hevc" };
  await api("PUT", "/profiles/hevc-only", custom);
  await api("PUT", "/profiles/h264-only", { ...custom, slug: "h264-only", name: "H.264", video_codecs: ["h264"], transcode_video: "h264" });
  const convert = async (klass, profile) => {
    id = await choose("video_transcode", klass, profile);
    return until("conversion", async () => { const j = await job(id); return ["completed", "failed"].includes(j.state) && j; }, 150);
  };
  const end = await convert(1080, "hevc-only");
  assert.equal(end.state, "completed", JSON.stringify(end));
  m = await api("GET", `/media/${id}`);
  assert.deepEqual([m.actual.height, m.actual.vcodec, m.mismatch], [1080, "hevc", []]);
  say(`1080p conversion fits into 1 GB (${m.encoder})`);
  const big = await convert(2160, "h264-only");
  assert.ok(big.state === "completed" || big.error_code === "out_of_memory", JSON.stringify(big));
  say(`2160p conversion with 1 GB: ${big.error_code ?? big.state}, the server is alive`);

  await assert.rejects(api("POST", "/analyses", { url: "http://169.254.169.254/latest/meta-data/" }), /blocked_address/);
  const report = await api("GET", "/system/report");
  assert.doesNotMatch(report, /host\.docker|correct horse/);
  say("local addresses are blocked, the report is clean");
  console.log(report);
} finally {
  clean();
  rmSync(site, { recursive: true, force: true });
  server.closeAllConnections();
  server.close();
}
