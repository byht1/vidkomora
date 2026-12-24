import { useCallback, useEffect, useState } from "react";
import { saveFinished } from "./device";
import { api, type Folder, type Job, type Media, type Session, setCsrf, setLoggedOut, url } from "./api";
import { EngineNotice } from "./EngineNotice";
import { languages, useI18n } from "./i18n";
import { Downloads } from "./pages/Downloads";
import { Queue } from "./pages/Queue";
import { Library } from "./pages/Library";
import { Settings } from "./pages/Settings";
import { Failure, Field, FolderList, submit, useAction } from "./ui";

type Phase = "loading" | "setup" | "login" | "ready" | "failed";

export function App() {
  const { t, lang, setLang } = useI18n();
  const [phase, setPhase] = useState<Phase>("loading");
  const [error, setError] = useState<unknown>(null);

  const enter = useCallback((s: Session) => {
    setCsrf(s.csrf_token);
    setPhase("ready");
  }, []);

  const boot = useCallback(async () => {
    setPhase("loading");
    try {
      if ((await api<{ required: boolean }>("GET", "/setup")).required) return setPhase("setup");
    } catch (e) {
      setError(e);
      return setPhase("failed");
    }
    try {
      const s = await api<Session>("GET", "/auth/me");
      setLang(s.user.locale);
      enter(s);
    } catch {
      setPhase("login");
    }
  }, [enter, setLang]);

  useEffect(() => {
    setLoggedOut(() => setPhase("login"));
    void boot();
  }, [boot]);

  if (phase === "ready") return <Shell onLogout={() => setPhase("login")} />;
  return (
    <main className="gate">
      <Brand />
      {phase === "loading" && <p role="status">{t("common.loading")}</p>}
      {phase === "failed" && <><Failure error={error} /><button type="button" onClick={boot}>{t("common.retry")}</button></>}
      {phase === "setup" && <Setup onDone={enter} />}
      {phase === "login" && <Login onDone={(s) => { setLang(s.user.locale); enter(s); }} />}
      {(phase === "setup" || phase === "login") && <LanguageSelect value={lang} onChange={setLang} />}
    </main>
  );
}

function Brand() {
  return <span className="brand"><img src="icon.svg" alt="" width="28" height="28" />VidKomora</span>;
}

export function LanguageSelect({ value, onChange }: { value: string; onChange: (l: string) => void }) {
  const { t } = useI18n();
  return (
    <Field label={t("language")}>
      {(p) => (
        <select {...p} value={value} onChange={(e) => onChange(e.target.value)}>
          {Object.entries(languages).map(([k, l]) => <option key={k} value={k} lang={k}>{l.name}</option>)}
        </select>
      )}
    </Field>
  );
}

function Setup({ onDone }: { onDone: (s: Session) => void }) {
  const { t, lang } = useI18n();
  const [code, setCode] = useState("");
  const [folders, setFolders] = useState<Folder[] | null>(null);
  const [username, setName] = useState("");
  const [password, setPassword] = useState("");
  const check = useAction(async () => setFolders((await api<{ folders: Folder[] }>("POST", "/setup/check", { code })).folders));
  const finish = useAction(async () => onDone(await api<Session>("POST", "/setup/complete", { code, username, password, locale: lang })));
  if (!folders)
    return (
      <form onSubmit={submit(check.run)}>
        <h1>{t("setup.title")}</h1>
        <p>{t("setup.codeHelp")}</p>
        <p>{t("setup.logs")} <code>docker logs vidkomora</code></p>
        <Field label={t("setup.code")}>{(p) => <input {...p} className="code" required autoComplete="off" value={code} onChange={(e) => setCode(e.target.value)} />}</Field>
        <Failure error={check.error} />
        <button className="primary" disabled={check.busy}>{t("setup.next")}</button>
      </form>
    );
  return (
    <form onSubmit={submit(finish.run)}>
      <h1>{t("setup.title")}</h1>
      <h2>{t("setup.folders")}</h2>
      <FolderList folders={folders} />
      <h2>{t("setup.account")}</h2>
      <Field label={t("login.username")}>{(p) => <input {...p} required maxLength={64} autoComplete="username" value={username} onChange={(e) => setName(e.target.value)} />}</Field>
      <Field label={t("login.password")} hint={t("login.passwordHint")}>{(p) => <input {...p} type="password" required minLength={10} autoComplete="new-password" value={password} onChange={(e) => setPassword(e.target.value)} />}</Field>
      <Failure error={finish.error} />
      <button className="primary" disabled={finish.busy}>{t("setup.finish")}</button>
    </form>
  );
}

function Login({ onDone }: { onDone: (s: Session) => void }) {
  const { t } = useI18n();
  const [username, setName] = useState("");
  const [password, setPassword] = useState("");
  const login = useAction(async () => onDone(await api<Session>("POST", "/auth/login", { username, password })));
  return (
    <form onSubmit={submit(login.run)}>
      <h1>{t("login.title")}</h1>
      <Field label={t("login.username")}>{(p) => <input {...p} required autoComplete="username" value={username} onChange={(e) => setName(e.target.value)} />}</Field>
      <Field label={t("login.password")}>{(p) => <input {...p} type="password" required autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} />}</Field>
      <Failure error={login.error} />
      <button className="primary" disabled={login.busy}>{t("login.submit")}</button>
    </form>
  );
}

/** Live queue. The server sends a full snapshot on every connection. */
function useEvents(onMedia: () => void) {
  const [jobs, setJobs] = useState<Job[]>([]);
  const [online, setOnline] = useState(true);
  useEffect(() => {
    let src: EventSource;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const connect = () => {
      src = new EventSource(url("/events"));
      const on = <T,>(type: string, f: (d: T) => void) => src.addEventListener(type, (e) => f(JSON.parse((e as MessageEvent<string>).data) as T));
      on<Job[]>("snapshot", (l) => { setJobs(l); setOnline(true); onMedia(); });
      on<Job>("job", (j) => setJobs((l) => (l.some((x) => x.id === j.id) ? l.map((x) => (x.id === j.id ? j : x)) : [j, ...l])));
      on<{ id: string }>("job_removed", (d) => setJobs((l) => l.filter((x) => x.id !== d.id)));
      on<Media>("media_added", onMedia);
      on<{ id: string }>("media_removed", onMedia);
      src.onerror = () => {
        src.close();
        setOnline(false);
        void api("GET", "/auth/me").catch(() => {}); // shows the login form when the session ended
        timer = setTimeout(connect, 3000);
      };
    };
    connect();
    return () => { src.close(); clearTimeout(timer); };
  }, [onMedia]);
  return { jobs, online };
}

const pages = ["downloads", "library", "settings"] as const;
type Page = (typeof pages)[number];
const current = (): Page => pages.find((p) => location.hash.startsWith(`#/${p}`)) ?? "downloads";

function Shell({ onLogout }: { onLogout: () => void }) {
  const { t } = useI18n();
  const [page, setPage] = useState(current);
  const [slot, setSlot] = useState<HTMLElement | null>(null);
  const [replacing, setReplacing] = useState<Job | null>(null);
  const [mediaVersion, bump] = useState(0);
  const onMedia = useCallback(() => bump((n) => n + 1), []);
  const { jobs, online } = useEvents(onMedia);
  useEffect(() => {
    const f = () => setPage(current());
    addEventListener("hashchange", f);
    return () => removeEventListener("hashchange", f);
  }, []);
  useEffect(() => saveFinished(jobs), [jobs]);
  const active = jobs.filter((j) => j.state === "running" || j.state === "queued" || j.state === "needs_decision").length;
  useEffect(() => void (document.title = `${active ? `(${active}) ` : ""}${t(`nav.${page}`)} | VidKomora`), [page, active, t]);
  // Several videos may lack the chosen format; the queue can be out of sight.
  const lacking = jobs.filter((j) => j.state === "needs_decision" && j.error_code !== "mismatch").toSorted((a, b) => a.position - b.position);
  const logout = async () => {
    await api("POST", "/auth/logout").catch(() => {});
    setCsrf("");
    onLogout();
  };
  const choose = (j: Job) => {
    setReplacing(j);
    location.hash = "#/downloads";
    scrollTo({ top: 0 });
  };
  return (
    <div className={`shell on-${page}`}>
      <a className="skip" href="#main" onClick={(e) => { e.preventDefault(); document.getElementById("main")?.focus(); }}>{t("nav.skip")}</a>
      <div className="stage-area">
        <header>
          <a className="home" href="#/downloads" aria-current={page === "downloads" ? "page" : undefined}><Brand /><span className="sr">{t("nav.downloads")}</span></a>
          <div className="slot" ref={setSlot} />
          <nav>
            {(["library", "settings"] as const).map((p) => <a key={p} href={`#/${p}`} aria-current={p === page ? "page" : undefined}>{t(`nav.${p}`)}</a>)}
          </nav>
        </header>
        {!online && <p className="offline" role="status">{t("common.offline")}</p>}
        <main id="main" tabIndex={-1}>
          <h1 className="sr">{t(`nav.${page}`)}</h1>
          {lacking.length > 0 && !replacing && (
            <p className="row notice between" role="status"><span>{t("queue.lacking", { count: lacking.length, title: lacking[0]!.info.title })}</span>
              <button type="button" className="primary" onClick={() => choose(lacking[0]!)}>{t("queue.fix")}</button></p>
          )}
          {/* Stays mounted: the link field is in the header of every page. */}
          <Downloads slot={slot} visible={page === "downloads"} replacing={replacing} onReplaced={() => setReplacing(null)} mediaVersion={mediaVersion} />
          {page === "library" && <Library version={mediaVersion} />}
          {page === "settings" && <Settings onLogout={logout} />}
        </main>
      </div>
      <Queue jobs={jobs} onChoose={choose} />
      <EngineNotice />
    </div>
  );
}
