import { type Job, url } from "./api";

// Jobs started by "Save" in this tab. Other devices see the same queue, but
// the file must arrive only where the button was pressed.
const key = "vidkomora-save";

function waiting(): string[] {
  try {
    return JSON.parse(sessionStorage.getItem(key) ?? "[]") as string[];
  } catch {
    return [];
  }
}

export function saveHere(...ids: string[]) {
  sessionStorage.setItem(key, JSON.stringify([...new Set([...waiting(), ...ids])]));
}

const links: string[] = [];
let busy = false;

export function download(href: string) {
  const a = document.createElement("a");
  a.href = href;
  a.download = "";
  document.body.append(a);
  a.click();
  a.remove();
}

/** Browsers drop downloads that start in the same moment. */
function next() {
  const href = links.shift();
  busy = href !== undefined;
  if (!href) return;
  download(href);
  setTimeout(next, 1000);
}

/** Hands finished files of this tab to the browser, once. */
export function saveFinished(jobs: Job[]) {
  const ids = waiting();
  const ready = jobs.filter((j) => ids.includes(j.id) && j.state === "completed" && j.files?.length);
  if (!ready.length) return;
  sessionStorage.setItem(key, JSON.stringify(ids.filter((id) => !ready.some((j) => j.id === id))));
  for (const j of ready) j.files!.forEach((_, n) => links.push(url(`/jobs/${j.id}/files/${n}`)));
  if (!busy) next();
}
