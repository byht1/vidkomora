import { readFileSync } from "node:fs";
import AxeBuilder from "@axe-core/playwright";
import { type BrowserContext, expect, type Page, test } from "@playwright/test";

test.describe.configure({ mode: "serial" });

let context: BrowserContext;
let page: Page;
const problems: string[] = [];

test.beforeAll(async ({ browser }) => {
  context = await browser.newContext();
  page = await context.newPage();
  page.on("pageerror", (e) => problems.push(e.message));
  page.on("console", (m) => m.type() === "error" && !/status of 4/.test(m.text()) && problems.push(m.text()));
});
test.afterAll(async () => {
  expect(problems).toEqual([]);
  await context.close();
});

async function accessible() {
  for (const theme of ["light", "dark"]) {
    await page.evaluate((t) => (document.documentElement.dataset.theme = t), theme);
    const r = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21aa", "wcag22aa"]).analyze();
    expect(r.violations.map((v) => `${theme} ${v.id}: ${v.nodes.map((n) => n.target).join(" | ")}`)).toEqual([]);
  }
  await page.evaluate(() => delete document.documentElement.dataset.theme);
}

const analyze = async (path: string) => {
  await page.getByLabel("Посилання на відео").fill(`https://video.test/${path}`);
  await page.keyboard.press("Enter");
};

test("first start: code, folders, administrator", async () => {
  await page.goto("./");
  await expect(page.getByRole("heading", { name: "Налаштування VidKomora" })).toBeVisible();
  await accessible();
  await page.getByLabel("Код налаштування").fill("AAAA-BBBB-CCCC");
  await page.getByRole("button", { name: "Далі" }).click();
  await expect(page.getByRole("alert")).toContainText("Код неправильний");
  const code = /setup_code=(\S+)/.exec(readFileSync(process.env.E2E_LOG!, "utf8"))![1]!;
  await page.getByLabel("Код налаштування").fill(code);
  await page.getByRole("button", { name: "Далі" }).click();
  await expect(page.getByText("Готові файли")).toBeVisible();
  await page.getByLabel("Імʼя користувача").fill("admin");
  await page.getByLabel("Пароль").fill("correct horse");
  await page.getByRole("button", { name: "Створити обліковий запис" }).click();
  await expect(page.getByText("Черга порожня")).toBeVisible();
});

test("log out and log in", async () => {
  await page.goto("./#/settings/account");
  await page.getByRole("button", { name: "Вийти" }).click();
  await page.getByLabel("Імʼя користувача").fill("admin");
  await page.getByLabel("Пароль").fill("wrong password");
  await page.getByRole("button", { name: "Увійти" }).click();
  await expect(page.getByRole("alert")).toContainText("Неправильне імʼя або пароль");
  await accessible();
  await page.getByLabel("Пароль").fill("correct horse");
  await page.getByRole("button", { name: "Увійти" }).click();
  await expect(page.getByText("Черга порожня")).toBeVisible();
  await page.getByRole("link", { name: "Завантаження" }).click();
  await expect(page.getByRole("heading", { name: "Вставте посилання" })).toBeVisible();
  await accessible();
});

test("the chosen 2160p arrives as 2160p", async () => {
  await analyze("ok");
  await expect(page.getByRole("heading", { name: "Тестове відео" })).toBeVisible();
  await page.getByRole("radio", { name: /^2160p.*VP9.*Перевірте пристрій/ }).check();
  await expect(page.getByText("Пристрій може не підтримувати VP9")).toBeVisible();
  await accessible();
  await page.getByRole("button", { name: "Зберегти на сервер" }).click();
  const save = page.getByRole("link", { name: "Зберегти на цей пристрій" });
  await expect(save).toBeVisible();
  const [file] = await Promise.all([page.waitForEvent("download"), save.click()]);
  expect(file.suggestedFilename()).toBe("Тестове відео [2160p].mp4");
  expect(JSON.parse(readFileSync(await file.path(), "utf8")).streams[0]).toMatchObject({ width: 3840, height: 2160 });
});

test("conversion starts only after a question", async () => {
  await analyze("ok");
  await page.getByRole("radio", { name: /^2160p.*Буде перекодовано/ }).check();
  await page.getByRole("button", { name: "Зберегти на сервер" }).click();
  await expect(page.getByRole("dialog")).toContainText("VP9 → HEVC");
  await page.keyboard.press("Escape");
  await expect(page.getByRole("dialog")).toBeHidden();
  await page.getByRole("button", { name: "Зберегти на сервер" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Перекодувати" }).click();
  await expect(page.getByRole("link", { name: "Зберегти на цей пристрій" })).toHaveCount(2);
});

test("a lower result is reported, not hidden", async () => {
  await analyze("lower");
  await page.getByRole("radio", { name: /^2160p.*Перевірте пристрій/ }).check();
  await page.getByRole("button", { name: "Зберегти на сервер" }).click();
  await expect(page.getByText("Файл не такий, як обіцяно")).toBeVisible();
  await expect(page.getByText("720p, VP9")).toBeVisible();
  await accessible();
  await page.getByRole("button", { name: "Залишити файл як є" }).click();
  await expect(page.getByText("Файл не такий, як обіцяно")).toBeHidden();
});

test("errors explain the next step", async () => {
  await analyze("login");
  await expect(page.getByRole("alert")).toContainText("Сайт просить увійти");
  await expect(page.getByRole("alert")).toContainText("Додайте cookies.txt у налаштуваннях");
});

test("a running download shows progress and can be stopped", async () => {
  await analyze("slow");
  await page.getByRole("button", { name: "Зберегти на сервер" }).click();
  await expect(page.getByText(/Завантажую \d+%.*лишилося/)).toBeVisible();
  await page.getByRole("button", { name: "Зупинити" }).click();
  await expect(page.getByText("Зупинено")).toBeVisible();
});

test("playlist: only the chosen videos", async () => {
  await analyze("playlist");
  await page.getByRole("checkbox", { name: /Елемент 2/ }).uncheck();
  await expect(page.getByText("Вибрано: 2")).toBeVisible();
  await page.getByRole("radio", { name: /Архів/ }).check();
  await page.getByRole("button", { name: "Зберегти на сервер" }).click();
  await page.getByRole("link", { name: "Бібліотека" }).click();
  await expect(page.getByText("Файлів: 5")).toBeVisible();
});

test("library: verdict, search, delete", async () => {
  await expect(page.getByText("Відрізняється: роздільність")).toBeVisible();
  await expect(page.getByText("Як обіцяно")).toHaveCount(4);
  await accessible();
  await page.getByLabel("Пошук").fill("нічого такого");
  await expect(page.getByText("Нічого не знайдено")).toBeVisible();
  await page.getByLabel("Пошук").fill("тест");
  await expect(page.getByText("Файлів: 5")).toBeVisible();
  await page.getByRole("button", { name: "Видалити" }).first().click();
  await page.getByRole("dialog").getByRole("button", { name: "Видалити" }).click();
  await expect(page.getByText("Файлів: 4")).toBeVisible();
});

test("Save: the browser gets the file by itself, the library does not", async () => {
  await page.getByRole("button", { name: "Прибрати завершені" }).click();
  await expect(page.getByRole("link", { name: "Зберегти на цей пристрій" }).and(page.locator(".queue a"))).toHaveCount(0);
  await analyze("ok");
  await page.getByRole("radio", { name: /^2160p.*Перевірте пристрій/ }).check();
  const [file] = await Promise.all([page.waitForEvent("download"), page.getByRole("button", { name: /^Зберегти \(/ }).click()]);
  expect(file.suggestedFilename()).toBe("Тестове відео [2160p].mp4");
  expect(JSON.parse(readFileSync(await file.path(), "utf8")).streams[0]).toMatchObject({ width: 3840, height: 2160 });
  await expect(page.getByText("Сервер видалить цей файл")).toBeVisible();
  await accessible();
  // Once is enough: neither a reload nor another tab starts it again.
  let again = 0;
  const count = () => again++;
  page.on("download", count);
  await page.reload();
  const other = await context.newPage();
  other.on("download", count);
  await other.goto("./");
  await expect(other.getByText("Сервер видалить цей файл")).toBeVisible();
  await page.waitForTimeout(1500);
  expect(again).toBe(0);
  page.off("download", count);
  await other.close();
  const [manual] = await Promise.all([page.waitForEvent("download"), page.locator(".queue").getByRole("link", { name: "Зберегти на цей пристрій" }).click()]);
  expect(await manual.failure()).toBeNull();
  await page.getByRole("link", { name: "Бібліотека" }).click();
  await expect(page.getByText("Файлів: 4")).toBeVisible();
});

test("several links: one button, and only the video without the format asks", async () => {
  await page.getByRole("button", { name: "Прибрати завершені" }).click();
  await page.getByRole("link", { name: "Завантаження" }).click();
  // A real paste: one line cannot hold several links, so the form opens.
  await page.getByLabel("Посилання на відео").evaluate((el) => {
    const d = new DataTransfer();
    d.setData("text", "https://video.test/ok?a\nhttps://video.test/ok?b\nбез посилання");
    el.dispatchEvent(new ClipboardEvent("paste", { clipboardData: d, bubbles: true, cancelable: true }));
  });
  const form = page.locator(".batch");
  await expect(form.getByText("Відео: 2")).toBeVisible();
  await expect(form.getByText("Тут немає посилання")).toContainText("без посилання");
  await expect(form.getByRole("button", { name: "Зберегти на сервер" })).toBeDisabled();
  await form.getByLabel("Посилання").fill("https://video.test/ok?a\nhttps://video.test/ok?b");
  await form.getByRole("radio", { name: /Архів/ }).check();
  await form.getByLabel("Якість").selectOption("1080");
  await accessible();
  await form.getByRole("button", { name: "Зберегти на сервер" }).click();
  await expect(page.getByText("Додано до черги: 2")).toBeVisible();
  await expect(page.locator(".queue .job.completed")).toHaveCount(2);

  // 1440p is not offered: nothing is lowered in silence, the format is changed for this video.
  await page.getByRole("button", { name: "Додати кілька посилань" }).click();
  await form.getByLabel("Посилання").fill("https://video.test/ok?c\nhttps://video.test/ok?d");
  await form.getByLabel("Якість").selectOption("1440");
  await form.getByRole("button", { name: "Зберегти на сервер" }).click();
  const notice = page.getByText(/Немає вибраного формату.*: 2\./);
  await expect(notice).toBeVisible();
  await accessible();
  await page.getByRole("button", { name: "Змінити формат" }).click();
  await page.getByRole("radio", { name: /^1080p/ }).first().check();
  await page.locator(".choice").getByRole("button", { name: "Зберегти на сервер" }).click();
  await expect(page.getByText(/Немає вибраного формату.*: 1\./)).toBeVisible();
  await page.locator(".queue").getByRole("button", { name: "Взяти найкращу доступну" }).click();
  await expect(page.getByText(/Немає вибраного формату/)).toBeHidden();
  await expect(page.locator(".queue .job.completed")).toHaveCount(4);
});

test("library: chosen videos arrive as one zip", async () => {
  await page.getByRole("link", { name: "Бібліотека" }).click();
  await expect(page.getByText("Файлів: 8")).toBeVisible();
  const boxes = page.getByRole("checkbox", { name: /^Вибрати «/ });
  await boxes.nth(0).check();
  await boxes.nth(1).check();
  await boxes.nth(2).check();
  await expect(page.getByText(/Вибрано: 3/)).toBeVisible();
  await accessible();
  const [file] = await Promise.all([page.waitForEvent("download"), page.getByRole("button", { name: "одним ZIP" }).click()]);
  expect(file.suggestedFilename()).toMatch(/^VidKomora .*\.zip$/);
  expect(await file.failure()).toBeNull();
  const zip = readFileSync(await file.path());
  expect(zip.subarray(0, 4).toString("latin1")).toBe("PK\x03\x04");
  expect(zip.readUInt16LE(zip.length - 12)).toBe(3); // files in the directory
  await expect(page.getByText(/Вибрано:/)).toBeHidden();
});

test("a new yt-dlp is announced in the corner of a wide screen only", async () => {
  const status = { current: "2026.01.01", bundled: "2026.01.01", installed: [], latest: "2026.02.02", update_available: true };
  await page.route("**/system/engine", (r) => r.fulfill({ json: status }));
  await page.route("**/system/engine/update", (r) => r.fulfill({ json: { ...status, current: "2026.02.02", update_available: false } }));
  await page.goto("./#/library");
  await page.reload();
  const toast = page.locator(".toast");
  await expect(toast).toContainText("Доступна нова версія yt-dlp 2026.02.02");
  await accessible();
  const box = (await toast.boundingBox())!;
  const view = page.viewportSize()!;
  expect(view.width - box.x - box.width).toBeLessThan(40);
  expect(view.height - box.y - box.height).toBeLessThan(40);
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(toast).toBeHidden();
  await page.setViewportSize(view);
  await toast.getByRole("button", { name: "Оновити yt-dlp" }).click();
  await expect(toast).toContainText("yt-dlp оновлено до 2026.02.02");
  await toast.getByRole("button", { name: "Закрити" }).click();
  await expect(toast).toHaveCount(0);
  await page.reload();
  await expect(toast).toBeVisible();
  await toast.getByRole("button", { name: "Закрити" }).click();
  await page.reload();
  await expect(page.getByText("Файлів: 8")).toBeVisible();
  await expect(toast).toHaveCount(0); // this version was closed
  await page.unrouteAll();
});

test("settings: every tab opens, a change is saved, environment values are locked", async () => {
  await page.getByRole("link", { name: "Налаштування" }).click();
  await page.getByLabel("Одночасних завантажень").fill("3");
  await page.getByLabel("Шаблон імені файлу").fill("{uploader}/{year}/{title}");
  await expect(page.getByText("Приклад: Blender/2014/Big Buck Bunny_ 4K.mkv")).toBeVisible();
  await page.getByRole("button", { name: "Зберегти" }).click();
  await expect(page.getByText("Збережено")).toBeVisible();
  await expect(page.getByLabel("Завжди лишати вільними, МБ")).toBeDisabled();
  await accessible();
  for (const tab of ["Профілі пристроїв", "Cookies", "Токени API", "yt-dlp", "Діагностика і копія", "Вигляд і обліковий запис"]) {
    await page.getByRole("link", { name: tab }).click();
    await expect(page.getByRole("heading", { name: tab, level: 2 })).toBeVisible();
    await page.waitForLoadState("networkidle").catch(() => {});
    await accessible();
  }
  await page.getByLabel("Мова").selectOption("en");
  await expect(page.getByRole("link", { name: "Library" })).toBeVisible();
  await page.getByLabel("Language").selectOption("uk");
});

test("phone: nothing scrolls sideways", async () => {
  await page.setViewportSize({ width: 360, height: 740 });
  for (const p of ["downloads", "library", "settings", "settings/profiles", "settings/system"]) {
    await page.goto(`./#/${p}`);
    await page.waitForTimeout(300);
    expect(await page.evaluate(() => document.documentElement.scrollWidth), p).toBeLessThanOrEqual(360);
  }
});
