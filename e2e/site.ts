import { join } from "node:path";
import AxeBuilder from "@axe-core/playwright";
import { expect, test } from "@playwright/test";

for (const [path, save, server, good, bad] of [
  ["./", "Save", "Save to the server", "As promised.", "The file is not what was promised."],
  ["./uk/", "Зберегти", "Зберегти на сервер", "Як обіцяно.", "Файл не такий, як обіцяно."],
] as const)
  test(`landing page ${path}`, async ({ page }) => {
    const problems: string[] = [];
    page.on("console", (m) => m.type() === "error" && problems.push(m.text()));
    page.on("response", (r) => r.status() >= 400 && problems.push(r.url()));
    page.on("request", (r) => !r.url().startsWith("http://127.0.0.1:18081/") && problems.push(`outside: ${r.url()}`));
    await page.setViewportSize({ width: 1360, height: 860 });
    for (const colorScheme of ["light", "dark"] as const) {
      await page.emulateMedia({ colorScheme });
      await page.goto(path);
      await page.getByRole("button", { name: server, exact: true }).click();
      await expect(page.getByRole("status")).toContainText(good);
      await page.getByRole("checkbox").check();
      await page.getByRole("button", { name: save, exact: true }).click();
      await expect(page.getByRole("status")).toContainText(bad);
      await expect(page.getByRole("status")).toContainText("720p");
      const r = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21aa", "wcag22aa"]).analyze();
      expect(r.violations.map((v) => `${colorScheme} ${v.id}: ${v.nodes.map((n) => n.target).join(" | ")}`)).toEqual([]);
      for (const i of await page.locator("img").all()) await i.scrollIntoViewIfNeeded();
      if (process.env.SHOTS) await page.screenshot({ path: join(process.env.SHOTS, `site-${path.includes("uk") ? "uk" : "en"}-${colorScheme}.png`), fullPage: true });
    }
    for (const width of [900, 1100]) {
      await page.setViewportSize({ width, height: 740 });
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
    }
    for (const a of await page.getByRole("navigation").getByRole("link").all()) await expect(page.locator((await a.getAttribute("href"))!)).toHaveCount(1);
    await page.setViewportSize({ width: 360, height: 740 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360);
    if (process.env.SHOTS) await page.screenshot({ path: join(process.env.SHOTS, `site-${path.includes("uk") ? "uk" : "en"}-phone.png`), fullPage: true });
    expect(problems).toEqual([]);
  });
