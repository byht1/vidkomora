import { useCallback, useEffect, useState } from "react";
import { LanguageSelect } from "../App";
import { api, type CookieFile, type EngineStatus, type Profile, type ProfileItem, type Report, type Session, type Setting, setCsrf, type Token, url } from "../api";
import { dynamic, useFormat, useI18n } from "../i18n";
import { Check, CopyButton, Failure, Field, FolderList, submit, useAction } from "../ui";
import { applyTheme, getTheme, type Theme } from "../theme";
import { profileName, TemplateField } from "./Downloads";

const tabs = ["general", "profiles", "cookies", "tokens", "engine", "system", "account"] as const;

export function Settings({ onLogout }: { onLogout: () => void }) {
  const { t } = useI18n();
  const read = () => tabs.find((x) => location.hash === `#/settings/${x}`) ?? "general";
  const [tab, setTab] = useState(read);
  useEffect(() => {
    const f = () => setTab(read());
    addEventListener("hashchange", f);
    return () => removeEventListener("hashchange", f);
  }, []);
  const Page = { general: General, profiles: Profiles, cookies: Cookies, tokens: Tokens, engine: Engine, system: System, account: () => null }[tab];
  return (
    <div className="settings">
      <nav aria-label={t("nav.settings")}>{tabs.map((x) => <a key={x} href={`#/settings/${x}`} aria-current={x === tab ? "page" : undefined}>{t(`settings.${x}`)}</a>)}</nav>
      <section aria-labelledby="tab-title"><h2 id="tab-title">{t(`settings.${tab}`)}</h2>{tab === "account" ? <Account onLogout={onLogout} /> : <Page />}</section>
    </div>
  );
}

/** Loads a value once and again on demand. */
function useLoad<T>(path: string) {
  const [data, setData] = useState<T | null>(null);
  const [error, setError] = useState<unknown>(null);
  const load = useCallback(() => api<T>("GET", path).then(setData).catch(setError), [path]);
  useEffect(() => void load(), [load]);
  return { data, setData, error, load };
}

function General() {
  const { t } = useI18n();
  const { data, setData, error } = useLoad<Setting[]>("/settings");
  const profiles = useLoad<ProfileItem[]>("/profiles");
  const [edit, setEdit] = useState<Record<string, unknown>>({});
  const [saved, setSaved] = useState(false);
  const save = useAction(async () => {
    const body = Object.fromEntries(Object.entries(edit).map(([k, v]) => [k, data?.find((s) => s.key === k)?.type === "int" ? Number(v) : v]));
    setData(await api<Setting[]>("PATCH", "/settings", body));
    setEdit({});
    setSaved(true);
  });
  const set = (k: string, v: unknown) => { setEdit({ ...edit, [k]: v }); setSaved(false); };
  return (
    <form onSubmit={submit(save.run)}>
      <Failure error={error} />
      {data?.map((s) => {
        const locked = s.source === "env";
        const v = edit[s.key] ?? s.value;
        const label = dynamic(t, "setting", s.key);
        const hint = locked ? t("settings.env", { env: s.env }) : dynamic(t, "settingHelp", s.key) || undefined;
        if (s.type === "bool")
          return <div className="field" key={s.key}><Check label={label} checked={v as boolean} disabled={locked} onChange={(x) => set(s.key, x)} />{hint && <p className="hint">{hint}</p>}</div>;
        if (s.key === "output_template") return <TemplateField key={s.key} label={label} hint={hint} disabled={locked} value={String(v)} onChange={(x) => set(s.key, x)} />;
        return (
          <Field key={s.key} label={label} hint={hint}>
            {(p) =>
              s.key === "default_profile" ? (
                <select {...p} disabled={locked} value={String(v)} onChange={(e) => set(s.key, e.target.value)}>{profiles.data?.map((x) => <option key={x.slug} value={x.slug}>{profileName(t, x)}</option>)}</select>
              ) : s.type === "int" ? (
                <input {...p} type="number" required min={s.min ?? 0} max={s.max} disabled={locked} value={String(v)} onChange={(e) => set(s.key, e.target.value)} />
              ) : (
                <input {...p} disabled={locked} value={Array.isArray(v) ? v.join(", ") : String(v)} onChange={(e) => set(s.key, e.target.value)} />
              )
            }
          </Field>
        );
      })}
      <Failure error={save.error} />
      <div className="row"><button className="primary" disabled={save.busy || !Object.keys(edit).length}>{t("common.save")}</button><span role="status" className="ok">{saved && t("common.saved")}</span></div>
    </form>
  );
}

function Profiles() {
  const { t } = useI18n();
  const { data, error, load } = useLoad<ProfileItem[]>("/profiles");
  const [text, setText] = useState("");
  const clean = ({ builtin: _, ...p }: ProfileItem): Profile => p;
  const save = useAction(async () => {
    const p = JSON.parse(text) as Profile;
    await api("PUT", `/profiles/${encodeURIComponent(p.slug)}`, p);
    setText("");
    await load();
  });
  const remove = useAction(async (slug: string) => { await api("DELETE", `/profiles/${slug}`); await load(); });
  const download = (p: ProfileItem) => {
    const a = document.createElement("a");
    a.href = URL.createObjectURL(new Blob([JSON.stringify(clean(p), null, 2)], { type: "application/json" }));
    a.download = `vidkomora-profile-${p.slug}.json`;
    a.click();
    URL.revokeObjectURL(a.href);
  };
  return (
    <>
      <p>{t("profiles.help")}</p>
      <Failure error={error ?? remove.error} />
      <ul className="plain">
        {data?.map((p) => (
          <li key={p.slug}>
            <strong>{profileName(t, p)}</strong> {p.builtin && <small>{t("profiles.builtin")}</small>}
            <p className="meta">{[p.containers, p.video_codecs, p.audio_codecs, p.audio_format].flat().filter(Boolean).join(", ")}</p>
            <div className="row">
              <button type="button" onClick={() => download(p)}>{t("profiles.export")}</button>
              <button type="button" onClick={() => setText(JSON.stringify({ ...clean(p), slug: `${p.slug}-2`, name: `${profileName(t, p)} 2` }, null, 2))}>{t("profiles.copy")}</button>
              {!p.builtin && <button type="button" className="quiet" onClick={() => remove.run(p.slug)}>{t("common.delete")}</button>}
            </div>
          </li>
        ))}
      </ul>
      <form onSubmit={submit(save.run)}>
        <h3>{t("profiles.import")}</h3>
        <input type="file" accept=".json,application/json" aria-label={t("profiles.import")} onChange={async (e) => setText((await e.target.files?.[0]?.text()) ?? "")} />
        <Field label={t("profiles.json")}>{(p) => <textarea {...p} rows={12} required spellCheck={false} value={text} onChange={(e) => setText(e.target.value)} />}</Field>
        <Failure error={save.error} />
        <button className="primary" disabled={save.busy}>{t("common.save")}</button>
      </form>
    </>
  );
}

function Cookies() {
  const { t } = useI18n();
  const f = useFormat();
  const { data, error, load } = useLoad<CookieFile[]>("/cookies");
  const [name, setName] = useState("");
  const [file, setFile] = useState<File | null>(null);
  const [round, setRound] = useState(0); // clears the file input
  const add = useAction(async () => {
    await api("POST", "/cookies", { name, content: await file!.text() });
    setName("");
    setFile(null);
    setRound(round + 1);
    await load();
  });
  const remove = useAction(async (id: string) => { await api("DELETE", `/cookies/${id}`); await load(); });
  return (
    <>
      <p>{t("cookies.help")}</p>
      <Failure error={error ?? remove.error} />
      {data?.length === 0 && <p>{t("cookies.empty")}</p>}
      <ul className="plain">{data?.map((c) => <li key={c.id}><strong>{c.name}</strong><p className="meta">{c.domains.join(", ")}, {f.date(c.created_at)}</p><button type="button" className="quiet" onClick={() => remove.run(c.id)}>{t("common.delete")}</button></li>)}</ul>
      <form onSubmit={submit(add.run)}>
        <Field label={t("cookies.name")}>{(p) => <input {...p} required maxLength={100} value={name} onChange={(e) => setName(e.target.value)} />}</Field>
        <Field label={t("cookies.file")}>{(p) => <input {...p} key={round} type="file" required accept=".txt,text/plain" onChange={(e) => setFile(e.target.files?.[0] ?? null)} />}</Field>
        <Failure error={add.error} />
        <button className="primary" disabled={add.busy}>{t("cookies.add")}</button>
      </form>
    </>
  );
}

function Tokens() {
  const { t } = useI18n();
  const f = useFormat();
  const { data, error, load } = useLoad<Token[]>("/tokens");
  const [name, setName] = useState("");
  const [scope, setScope] = useState("full");
  const [secret, setSecret] = useState("");
  const add = useAction(async () => {
    setSecret((await api<{ secret: string }>("POST", "/tokens", { name, scope })).secret);
    setName("");
    await load();
  });
  const remove = useAction(async (id: string) => { await api("DELETE", `/tokens/${id}`); await load(); });
  return (
    <>
      <p>{t("tokens.help")}</p>
      <Failure error={error ?? remove.error} />
      {data?.length === 0 && <p>{t("tokens.empty")}</p>}
      <ul className="plain">{data?.map((x) => <li key={x.id}><strong>{x.name}</strong><p className="meta">{t(x.scope === "read" ? "tokens.read" : "tokens.full")}, {x.last_used_at ? t("tokens.used", { date: f.date(x.last_used_at) }) : t("tokens.never")}</p><button type="button" className="quiet" onClick={() => remove.run(x.id)}>{t("common.delete")}</button></li>)}</ul>
      {secret && <div className="secret" role="status"><p>{t("tokens.once")}</p><code>{secret}</code> <CopyButton key={secret} text={secret} /></div>}
      <form onSubmit={submit(add.run)}>
        <Field label={t("tokens.name")}>{(p) => <input {...p} required maxLength={100} value={name} onChange={(e) => setName(e.target.value)} />}</Field>
        <Field label={t("tokens.scope")}>{(p) => <select {...p} value={scope} onChange={(e) => setScope(e.target.value)}><option value="full">{t("tokens.full")}</option><option value="read">{t("tokens.read")}</option></select>}</Field>
        <Failure error={add.error} />
        <button className="primary" disabled={add.busy}>{t("tokens.add")}</button>
      </form>
    </>
  );
}

function Engine() {
  const { t } = useI18n();
  const { data, setData, error } = useLoad<EngineStatus>("/system/engine");
  const act = useAction(async (what: string) => setData(await api<EngineStatus>("POST", `/system/engine/${what}`)));
  return (
    <>
      <p>{t("engine.help")}</p>
      <Failure error={error ?? act.error} />
      {data && (
        <>
          <p><strong>{t("engine.current", { version: data.current })}</strong></p>
          <p role="status">{act.busy ? t("engine.working") : data.update_available ? t("engine.latest", { version: data.latest ?? "" }) : data.latest ? t("engine.upToDate") : t("engine.unknown")}</p>
          <div className="row">
            {data.update_available && <button type="button" className="primary" disabled={act.busy} onClick={() => act.run("update")}>{t("engine.update")}</button>}
            <button type="button" disabled={act.busy} onClick={() => act.run("check")}>{t("engine.check")}</button>
            {data.rollback_to && <button type="button" disabled={act.busy} onClick={() => act.run("rollback")}>{t("engine.rollback", { version: data.rollback_to })}</button>}
          </div>
        </>
      )}
    </>
  );
}

function System() {
  const { t } = useI18n();
  const { data, error } = useLoad<Report>("/system/diagnostics");
  const report = useLoad<string>("/system/report");
  return (
    <>
      <Failure error={error ?? report.error} />
      {!data && !error && <p role="status">{t("common.loading")}</p>}
      {data && <><FolderList folders={data.folders} /><p>{t("system.encoders")}: {data.hardware_encoders.join(", ") || t("system.none")}</p></>}
      {report.data && <><h3>{t("system.report")}</h3><p>{t("system.reportHelp")}</p><textarea readOnly rows={14} aria-label={t("system.report")} value={report.data} /><CopyButton text={report.data} /></>}
      <h3>{t("system.backup")}</h3>
      <p>{t("system.backupHelp")}</p>
      <a className="button" href={url("/system/backup")} download>{t("system.backup")}</a>
    </>
  );
}

function Account({ onLogout }: { onLogout: () => void }) {
  const [theme, setTheme] = useState(getTheme);
  const { t, lang, setLang } = useI18n();
  const [current, setCurrent] = useState("");
  const [password, setPassword] = useState("");
  const [ok, setOk] = useState(false);
  const locale = useAction(async (l: string) => { setLang(l); await api("PATCH", "/auth/me", { locale: l }); });
  const change = useAction(async () => {
    setCsrf((await api<Session>("POST", "/auth/password", { current, password })).csrf_token);
    setCurrent("");
    setPassword("");
    setOk(true);
  });
  return (
    <>
      <LanguageSelect value={lang} onChange={(l) => void locale.run(l)} />
      <Failure error={locale.error} />
      <Field label={t("theme.label")}>
        {(p) => (
          <select {...p} value={theme} onChange={(e) => { const v = e.target.value as Theme; applyTheme(v); setTheme(v); }}>
            {(["system", "light", "dark"] as const).map((x) => <option key={x} value={x}>{t(`theme.${x}`)}</option>)}
          </select>
        )}
      </Field>
      <button type="button" onClick={onLogout}>{t("nav.logout")}</button>
      <form onSubmit={submit(change.run)}>
        <h3>{t("account.change")}</h3>
        <Field label={t("account.current")}>{(p) => <input {...p} type="password" required autoComplete="current-password" value={current} onChange={(e) => setCurrent(e.target.value)} />}</Field>
        <Field label={t("account.new")} hint={t("login.passwordHint")}>{(p) => <input {...p} type="password" required minLength={10} autoComplete="new-password" value={password} onChange={(e) => setPassword(e.target.value)} />}</Field>
        <Failure error={change.error} />
        <button className="primary" disabled={change.busy}>{t("account.change")}</button>
        <p role="status" className="ok">{ok && t("account.changed")}</p>
      </form>
    </>
  );
}
