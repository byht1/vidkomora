// Starts the real program with fake yt-dlp, ffmpeg and ffprobe in fresh folders.
import { execFileSync, spawn } from "node:child_process";
import { copyFileSync, createWriteStream, mkdirSync, mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

const root = join(import.meta.dirname, "..");
const dir = mkdtempSync(join(tmpdir(), "vidkomora-e2e-"));
const exe = process.platform === "win32" ? ".exe" : "";
const tools = join(dir, "tools");
for (const d of ["tools", "config", "downloads", "tmp"]) mkdirSync(join(dir, d));
const build = (out, pkg) => execFileSync("go", ["build", "-o", out, pkg], { cwd: root, stdio: "inherit" });
build(join(dir, `vidkomora${exe}`), "./cmd/vidkomora");
build(join(tools, `yt-dlp${exe}`), "./testdata/faketools");
for (const n of ["ffmpeg", "ffprobe"]) copyFileSync(join(tools, `yt-dlp${exe}`), join(tools, n + exe));
writeFileSync(join(tools, "VERSION"), "2026.01.01\n");

mkdirSync(join(import.meta.dirname, "test-results"), { recursive: true });
const log = createWriteStream(process.env.E2E_LOG);
const p = spawn(join(dir, `vidkomora${exe}`), [], {
  env: {
    ...process.env, VIDKOMORA_CONFIG_DIR: join(dir, "config"), VIDKOMORA_DOWNLOADS_DIR: join(dir, "downloads"), VIDKOMORA_TMP_DIR: join(dir, "tmp"),
    VIDKOMORA_YTDLP_DIR: tools, VIDKOMORA_FFMPEG_DIR: tools, VIDKOMORA_DENO: "deno", VIDKOMORA_LISTEN: "127.0.0.1:18080", VIDKOMORA_BASE_PATH: "/downloader",
    VIDKOMORA_MIN_FREE_SPACE_MB: "10", VIDKOMORA_ENGINE_UPDATE_CHECK: "false",
    VIDKOMORA_ALLOWED_PRIVATE_HOSTS: "127.0.0.1", // covers for screenshots.ts
  },
  stdio: ["ignore", "inherit", "pipe"],
});
p.stderr.pipe(log);
p.stderr.pipe(process.stderr);
p.on("exit", (c) => process.exit(c ?? 1));
for (const s of ["SIGINT", "SIGTERM"]) process.on(s, () => p.kill(s));
