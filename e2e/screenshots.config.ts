import base from "./playwright.config";

export default { ...base, testMatch: "screenshots.ts", use: { ...base.use, locale: "en-US" } };
