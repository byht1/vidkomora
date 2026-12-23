// Makes the pictures for the README: npx playwright test -c screenshots.config.ts
import { readFileSync } from "node:fs";
import { createServer } from "node:http";
import { join } from "node:path";
import { expect, test } from "@playwright/test";

const out = (n: string) => join(import.meta.dirname, "../docs/images", n);

/** Drawn covers: no picture of another author gets into the repository. */
const skies = [
  ["#8fd0ee", "#fff3b8", "#67b06a", "#2f7a4a"], ["#f3a57c", "#ffe9a8", "#a8557a", "#56305f"],
  ["#26315f", "#f2f0d8", "#3d5a94", "#17203f"], ["#bfe3dc", "#ffffff", "#4f9a94", "#1f5560"],
];
const names = ["Big Buck Bunny", "Sintel", "Tears of Steel", "Elephants Dream"];
const cover = (c: string[]) => `<body style="margin:0"><svg width="1280" height="720" viewBox="0 0 160 90"><path fill="${c[0]}" d="M0 0h160v90H0z"/><circle cx="118" cy="30" r="9" fill="${c[1]}"/>
<path fill="${c[2]}" d="M0 58Q35 28 72 50T160 42V90H0z"/><path fill="${c[3]}" d="M0 74Q50 50 95 68T160 62V90H0zM34 64V46h2v18zM35 26l9 24H26z"/></svg>`;

test("screenshots", async ({ page, context }) => {
  const painter = await context.newPage();
  await painter.setViewportSize({ width: 1280, height: 720 });
  const pictures: Record<string, Buffer> = {};
  for (const [i, n] of names.entries()) {
    await painter.setContent(cover(skies[i]!));
    pictures[n] = await painter.screenshot();
  }
  await painter.close();
  const covers = createServer((q, r) => r.end(pictures[decodeURIComponent(q.url!.slice(1))])).listen(18079, "127.0.0.1");

  await page.setViewportSize({ width: 1360, height: 860 });
  await page.goto("./");
  const code = /setup_code=(\S+)/.exec(readFileSync(process.env.E2E_LOG!, "utf8"))![1]!;
  await page.getByLabel("Setup code").fill(code);
  await page.getByRole("button", { name: "Continue" }).click();
  await page.getByLabel("User name").fill("admin");
  await page.getByLabel("Password").fill("correct horse");
  await page.getByRole("button", { name: "Create the account" }).click();
  const link = page.getByLabel("Video link");
  const start = async (path: string, name: string) => {
    await link.fill(`https://video.test/${path}?title=${encodeURIComponent(name)}`);
    await link.press("Enter");
    await page.getByRole("radio", { name: /^2160p.*Check your device/ }).check();
  };
  const add = async (path: string, name: string) => {
    await start(path, name);
    await page.getByRole("button", { name: "Save to the server" }).click();
    await expect(page.getByText("Added to the queue")).toBeVisible();
  };
  await page.emulateMedia({ colorScheme: "dark" });
  await add("ok", names[3]!);
  await add("ok", names[1]!);
  await expect(page.getByRole("link", { name: "Save to this device" })).toHaveCount(2);
  await add("lower", names[2]!);
  await expect(page.getByText("The file is not what was promised")).toBeVisible();
  await page.screenshot({ path: out("home.png") });
  await add("slow", names[1]!);
  await expect(page.getByText(/Downloading \d+%/)).toBeVisible();
  await start("ok", names[0]!);
  await page.waitForLoadState("networkidle").catch(() => {});
  await page.screenshot({ path: out("choose.png") });
  await page.emulateMedia({ colorScheme: "light" });
  await page.screenshot({ path: out("choose-light.png") });
  await page.emulateMedia({ colorScheme: "dark" });
  await page.setViewportSize({ width: 390, height: 844 });
  await page.screenshot({ path: out("phone.png") });
  await page.setViewportSize({ width: 1360, height: 860 });
  await page.getByRole("link", { name: "Library" }).click();
  await expect(page.locator(".verdict").first()).toBeVisible();
  await page.screenshot({ path: out("library.png") });
  await page.goto("./#/settings/general");
  await expect(page.getByText("Example:").last()).toBeVisible();
  await page.screenshot({ path: out("settings.png") });
  covers.close();
});
