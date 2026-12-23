export type Theme = "system" | "light" | "dark";

export const getTheme = (): Theme => (localStorage.getItem("theme") as Theme | null) ?? "system";

export function applyTheme(t: Theme = getTheme()) {
  localStorage.setItem("theme", t);
  if (t === "system") delete document.documentElement.dataset.theme;
  else document.documentElement.dataset.theme = t;
}
