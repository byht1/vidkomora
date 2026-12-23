import { createContext, type ReactNode, useCallback, useContext, useEffect, useMemo, useState } from "react";
import en from "./locales/en.json";
import uk from "./locales/uk.json";

export type Key = keyof typeof en;

/** To add a language: add a JSON file and one line here, and the code to `locales` in routes.go. */
export const languages: Record<string, { name: string; text: Record<Key, string> }> = {
  en: { name: "English", text: en },
  uk: { name: "Українська", text: uk },
};

export type T = (key: Key, vars?: Record<string, string | number>) => string;
type Ctx = { t: T; lang: string; setLang: (l: string) => void };
const Context = createContext<Ctx>(null!);

function initial(): string {
  const saved = localStorage.getItem("lang");
  if (saved && languages[saved]) return saved;
  return navigator.languages.map((l) => l.slice(0, 2)).find((l) => languages[l]) ?? "en";
}

export function I18n({ children }: { children: ReactNode }) {
  const [lang, set] = useState(initial);
  useEffect(() => void (document.documentElement.lang = lang), [lang]);
  const setLang = useCallback((l: string) => {
    if (!languages[l]) return;
    localStorage.setItem("lang", l);
    set(l);
  }, []);
  const t = useCallback<T>(
    (key, vars) => (languages[lang]?.text[key] ?? en[key] ?? key).replace(/\{(\w+)\}/g, (all, n: string) => (vars && n in vars ? String(vars[n]) : all)),
    [lang],
  );
  const value = useMemo(() => ({ t, lang, setLang }), [t, lang, setLang]);
  return <Context value={value}>{children}</Context>;
}

export const useI18n = () => useContext(Context);

/** Looks up a key made from server data and falls back when it is unknown. */
export function dynamic(t: T, prefix: string, code: string, fallback: Key | "" = "", vars?: Record<string, string | number>): string {
  const key = `${prefix}.${code}` as Key;
  if (key in en) return t(key, vars);
  return fallback ? t(fallback) : code;
}

export function useFormat() {
  const { lang } = useI18n();
  return useMemo(() => {
    const num = (n: number, digits = 1) => new Intl.NumberFormat(lang, { maximumFractionDigits: digits }).format(n);
    const units = lang === "uk" ? ["Б", "КБ", "МБ", "ГБ", "ТБ"] : ["B", "KB", "MB", "GB", "TB"];
    return {
      size(n?: number) {
        if (!n) return "";
        const i = Math.min(Math.floor(Math.log10(n) / 3), 4);
        return `${num(n / 1000 ** i, i > 2 ? 1 : 0)} ${units[i]}`;
      },
      time(s?: number) {
        if (!s || !Number.isFinite(s)) return "";
        const r = Math.round(s);
        const [h, m, x] = [Math.floor(r / 3600), Math.floor((r % 3600) / 60), r % 60];
        return `${h ? `${h}:${String(m).padStart(2, "0")}` : m}:${String(x).padStart(2, "0")}`;
      },
      date: (ms: number) => new Intl.DateTimeFormat(lang, { dateStyle: "medium", timeStyle: "short" }).format(ms),
      num,
    };
  }, [lang]);
}
