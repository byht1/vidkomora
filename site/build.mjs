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

const line = (d) => `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${d}</svg>`;
const icons = {
  demo: line('<circle cx="12" cy="12" r="9"/><path d="M10 8.500v7l5.500-3.500z"/>'),
  library: line('<rect x="3.500" y="4" width="7" height="7" rx="1.500"/><rect x="13.500" y="4" width="7" height="7" rx="1.500"/><rect x="3.500" y="14" width="7" height="6" rx="1.500"/><rect x="13.500" y="14" width="7" height="6" rx="1.500"/>'),
  safe: line('<path d="M12 3l7.500 2.800v5.700c0 4.400-3.100 7.700-7.500 9.500-4.400-1.800-7.500-5.100-7.500-9.500V5.800z"/><path d="M8.800 12l2.300 2.300 4.200-4.500"/>'),
  install: line('<path d="M12 3.500v11M7.500 10.500l4.500 4.500 4.500-4.500M4 19.500h16"/>'),
  language: line('<circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3c5 5.500 5 12.500 0 18M12 3c-5 5.500-5 12.500 0 18"/>'),
  github: '<svg viewBox="0 0 16 16" fill="currentColor" aria-hidden="true"><path d="M8 0C3.580 0 0 3.580 0 8c0 3.540 2.290 6.530 5.470 7.590.4.070.55-.17.55-.38 0-.19-.01-.82-.01-1.490-2.010.37-2.530-.49-2.690-.94-.09-.23-.48-.94-.82-1.130-.28-.15-.68-.52-.01-.53.63-.01 1.080.58 1.230.82.72 1.210 1.870.87 2.330.66.07-.52.28-.87.51-1.070-1.780-.2-3.640-.89-3.640-3.950 0-.87.31-1.590.82-2.150-.08-.2-.36-1.020.08-2.120 0 0 .67-.21 2.200.82.64-.18 1.320-.27 2-.27s1.360.09 2 .27c1.530-1.040 2.200-.82 2.200-.82.44 1.100.16 1.920.08 2.120.51.56.82 1.270.82 2.150 0 3.070-1.870 3.750-3.650 3.950.29.25.54.73.54 1.480 0 1.070-.01 1.930-.01 2.200 0 .21.15.46.55.38A8.010 8.010 0 0016 8c0-4.420-3.580-8-8-8z"/></svg>',
};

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
<header><div class="wrap">
  <a class="brand" href="./"><img src="${up}icon.svg" alt="" width="32" height="32">VidKomora</a>
  <nav aria-label="${t.navLabel}">${[["demo", "demo", t.navDemo], ["library", "library", t.navLibrary], ["safe", "security", t.navSafe], ["install", "install", t.navInstall]].map(([i, id, s]) => `<a href="#${id}">${icons[i]}<span>${s}</span></a>`).join("")}</nav>
  <div class="tools"><a href="${lang === "en" ? "uk/" : "../"}" hreflang="${lang === "en" ? "uk" : "en"}" lang="${lang === "en" ? "uk" : "en"}">${icons.language}<span>${t.other}</span></a><a class="gh" href="${repo}">${icons.github}<span>GitHub</span></a></div>
</div></header>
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

<section class="shots" id="library" aria-labelledby="lib">
  <div class="wrap">
    <div class="say"><h2 id="lib">${t.libTitle}</h2><p>${t.libText}</p></div>
    <div class="frames"><img src="${up}library.png" alt="${t.libAlt}" width="1360" height="860" loading="lazy"><img src="${up}phone.png" alt="${t.phoneAlt}" width="390" height="844" loading="lazy"></div>
  </div>
</section>

<section class="wrap split" aria-labelledby="err">
  <div><h2 id="err">${t.errTitle}</h2><p>${t.errText}</p></div>
  <dl>${t.errors.map(([a, b]) => `<div><dt>${esc(a)}</dt><dd>${esc(b)}</dd></div>`).join("")}</dl>
</section>

<section class="wrap pair lists" id="security">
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
