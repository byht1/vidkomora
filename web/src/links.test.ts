import { expect, test } from "vitest";
import { findLinks } from "./links";

test("links are found, repeated ones are dropped, wrong lines are named", () => {
  const r = findLinks("https://a.test/1\r\n\n  Назва https://a.test/2?x=1,2;\nhttps://a.test/1\nhttps://a.test/3,https://a.test/4 https://a.test/5\nvideo.test/6\nftp://a.test/7");
  expect(r.links).toEqual(["https://a.test/1", "https://a.test/2?x=1,2", "https://a.test/3", "https://a.test/4", "https://a.test/5"]);
  expect(r.wrong).toEqual(["video.test/6", "ftp://a.test/7"]);
});
