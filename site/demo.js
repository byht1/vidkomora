// The choice of quality from the application, with sample data.
const form = document.querySelector("form");
const say = form.dataset;
const result = form.querySelector(".result");
const calm = matchMedia("(prefers-reduced-motion: reduce)");
let run = 0;

const el = (tag, text, cls) => Object.assign(document.createElement(tag), { textContent: text ?? "", className: cls ?? "" });

form.addEventListener("change", (e) => {
  if (e.target.name === "q") form.querySelector(".help").textContent = e.target.dataset.help;
  run++;
  result.replaceChildren();
});

form.addEventListener("submit", async (e) => {
  e.preventDefault();
  const id = ++run;
  const asked = form.elements.q.value;
  const less = form.elements.less.checked;
  const where = e.submitter?.value ?? "device";
  const text = el("p", say.working);
  const bar = el("progress");
  bar.max = 100;
  bar.value = 0;
  bar.setAttribute("aria-label", say.working);
  result.replaceChildren(text, bar);
  for (let n = 0; n <= 100 && !calm.matches; n += 4) {
    bar.value = n;
    if (n === 88) text.textContent = say.measuring;
    await new Promise((r) => setTimeout(r, 55));
    if (id !== run) return;
  }
  const got = less ? asked.replace(/^\d+p/, "720p") : asked;
  const list = el("dl");
  list.append(el("dt", say.asked), el("dd", asked), el("dt", say.got), el("dd", got, less ? "bad" : "good"));
  const verdict = el("p");
  verdict.append(el("strong", less ? say.bad : say.good, less ? "bad" : "good"), ` ${less ? say.badhelp : where === "device" ? say.gooddevice : say.goodserver}`);
  result.replaceChildren(list, verdict);
});

for (const b of document.querySelectorAll(".cmd button")) {
  const label = b.textContent;
  b.addEventListener("click", async () => {
    const code = b.previousElementSibling;
    try {
      await navigator.clipboard.writeText(code.textContent);
      b.textContent = b.dataset.done;
      setTimeout(() => (b.textContent = label), 2000);
    } catch {
      getSelection().selectAllChildren(code);
    }
  });
}
