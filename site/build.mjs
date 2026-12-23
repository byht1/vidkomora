// Builds the landing page into site/dist: node site/build.mjs
import { cpSync, mkdirSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import text from "./text.mjs";

const here = import.meta.dirname, root = join(here, ".."), out = join(here, "dist");
const repo = "https://github.com/byht1/vidkomora", home = "https://byht1.github.io/vidkomora/";
const commands = {
  build: `docker build -t vidkomora ${repo}.git`,
  run: "docker run -d --name vidkomora --restart unless-stopped -p 8080:8080 -v vidkomora-config:/config -v vidkomora-downloads:/downloads -v vidkomora-tmp:/tmp-downloads vidkomora",
  logs: "docker logs vidkomora",
};
if (String(Object.keys(text.en)) !== String(Object.keys(text.uk))) throw new Error("the languages have different keys");

const esc = (s) => s.replace(/[&<>"]/g, (c) => `&#${c.charCodeAt(0)};`);
const list = (l) => `<ul>${l.map((x) => `<li>${esc(x)}</li>`).join("")}</ul>`;

function page(lang) {
  const t = Object.fromEntries(Object.entries(text[lang]).map(([k, v]) => [k, typeof v === "string" ? esc(v) : v]));
  const up = lang === "en" ? "" : "../";
  const tile = (q, codec, size, kind, on) =>
    `<label class="${kind}"><input type="radio" name="q" value="${q}, ${codec}" data-help="${t[`${kind}Help`]}"${on ? " checked" : ""}><strong>${q}</strong> <span>${codec}, 30 fps</span> <span>≈ ${size} ${lang === "uk" ? "МБ" : "MB"}</span> <span class="act">${t[kind]}</span></label>`;
  const states = ["working", "measuring", "asked", "got", "good", "goodDevice", "goodServer", "bad", "badHelp"].map((k) => `data-${k.toLowerCase()}="${t[k]}"`).join(" ");
  return `<!doctype html>
<html lang="${lang}">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; font-src 'self'; base-uri 'none'; form-action 'none'">
<title>${t.title}</title>
<meta name="description" content="${t.description}">
<meta name="color-scheme" content="dark light">
<meta property="og:title" content="${t.title}">
<meta property="og:description" content="${t.description}">
<meta property="og:type" content="website">
<meta property="og:image" content="${home}choose.png">
<link rel="canonical" href="${home}${lang === "en" ? "" : "uk/"}">
<link rel="alternate" hreflang="en" href="${home}">
<link rel="alternate" hreflang="uk" href="${home}uk/">
<link rel="icon" href="${up}icon.svg" type="image/svg+xml">
<link rel="stylesheet" href="${up}style.css">
<script src="${up}demo.js" defer></script>
</head>
<body>
<a class="skip" href="#main">${t.skip}</a>
<header>
  <span class="brand"><img src="${up}icon.svg" alt="" width="30" height="30">VidKomora</span>
  <nav><a href="${lang === "en" ? "uk/" : "../"}" hreflang="${lang === "en" ? "uk" : "en"}" lang="${lang === "en" ? "uk" : "en"}">${t.other}</a><a href="${repo}">${t.code}</a></nav>
</header>
<main id="main">
<section class="hero">
  <svg class="scene" viewBox="0 0 160 70" preserveAspectRatio="xMidYMid slice" aria-hidden="true"><path class="sky" d="M0 0h160v70H0z"/><circle class="sun" cx="122" cy="20" r="7"/><path class="far" d="M0 42Q35 16 72 36T160 28V70H0z"/><path class="near" d="M0 60Q50 38 95 55T160 49V70H0zM104 47V34h1.600v13zM104.800 18l7 18h-14z"/></svg>
  <div class="wrap">
    <h1>${t.h1.replace(". ", ".<br>")}</h1>
    <p class="lead">${t.lead}</p>
    <p class="go"><a class="button primary" href="#install">${t.install}</a> <a href="#demo">${t.tryIt}</a></p>
  </div>
</section>

<section class="wrap demo" id="demo" aria-labelledby="demo-title">
  <form ${states}>
    <h2 id="demo-title">${t.demoTitle}</h2>
    <fieldset class="tiles"><legend class="sr">${t.demoTitle}</legend>
      ${tile("2160p", "HEVC", 152, "convert")}
      ${tile("2160p", "VP9", 152, "check", true)}
      ${tile("1080p", "H.264", 52, "copy")}
    </fieldset>
    <p class="help" aria-live="polite">${t.checkHelp}</p>
    <label class="tick"><input type="checkbox" name="less"> ${t.less}</label>
    <p class="go"><button class="primary" value="device">${t.save}</button> <button value="server">${t.saveServer}</button></p>
    <div class="result" role="status"></div>
    <p class="note">${t.demoNote}</p>
  </form>
</section>

<section class="wrap" aria-labelledby="two">
  <h2 id="two">${t.twoTitle}</h2>
  <div class="pair"><div><h3>${t.save}</h3><p>${t.deviceText}</p></div><div><h3>${t.saveServer}</h3><p>${t.serverText}</p></div></div>
</section>

<section class="shots" aria-labelledby="lib">
  <div class="wrap">
    <div class="say"><h2 id="lib">${t.libTitle}</h2><p>${t.libText}</p></div>
    <div class="frames"><img src="${up}library.png" alt="${t.libAlt}" width="1360" height="860" loading="lazy"><img src="${up}phone.png" alt="${t.phoneAlt}" width="390" height="844" loading="lazy"></div>
  </div>
</section>

<section class="wrap split" aria-labelledby="err">
  <div><h2 id="err">${t.errTitle}</h2><p>${t.errText}</p></div>
  <dl>${t.errors.map(([a, b]) => `<div><dt>${esc(a)}</dt><dd>${esc(b)}</dd></div>`).join("")}</dl>
</section>

<section class="wrap pair lists">
  <div><h2>${t.safeTitle}</h2>${list(t.safe)}</div>
  <div><h2>${t.moreTitle}</h2>${list(t.more)}</div>
</section>

<section class="wrap install" id="install" aria-labelledby="inst">
  <h2 id="inst">${t.installTitle}</h2>
  <p>${t.installText}</p>
  <ol>${t.steps.map(([s, c]) => `<li><h3>${esc(s)}</h3><div class="cmd"><code tabindex="0">${esc(commands[c])}</code><button type="button" data-done="${t.copied}" aria-label="${t.copyCode}: ${esc(s)}">${t.copyCode}</button></div></li>`).join("")}</ol>
  <p><a href="${repo}#readme">${t.docs}</a></p>
</section>
</main>
<footer><div class="wrap"><p>${t.law}</p><p>${t.license} <a href="${repo}">GitHub</a></p></div></footer>
</body>
</html>
`;
}

rmSync(out, { recursive: true, force: true });
mkdirSync(join(out, "uk"), { recursive: true });
writeFileSync(join(out, "index.html"), page("en"));
writeFileSync(join(out, "uk/index.html"), page("uk"));
for (const f of ["style.css", "demo.js"]) cpSync(join(here, f), join(out, f));
for (const f of ["choose", "library", "phone"]) cpSync(join(root, `docs/images/${f}.png`), join(out, `${f}.png`));
cpSync(join(root, "web/public/icon.svg"), join(out, "icon.svg"));
for (const f of ["latin", "cyrillic"]) cpSync(join(root, `web/node_modules/@fontsource-variable/onest/files/onest-${f}-wght-normal.woff2`), join(out, `onest-${f}.woff2`));
