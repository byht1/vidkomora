import { useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { type Analysis, api, type CookieFile, type Extras, type Job, type JobRequest, type Media, type Option, type ProfileItem, type Setting, url } from "../api";
import { saveHere } from "../device";
import { dynamic, type Key, type T, useFormat, useI18n } from "../i18n";
import { Check, codec, Confirm, Failure, Field, streams, submit, Thumb, useAction } from "../ui";

const defaults: Extras = { thumbnail: true, metadata: true, chapters: true, subtitles: { mode: "none", langs: [], auto: false } };

export const profileName = (t: T, p: { slug: string; name: string }) => dynamic(t, "profile", p.slug) === p.slug ? p.name : dynamic(t, "profile", p.slug);

type Props = { slot: HTMLElement | null; visible: boolean; replacing: Job | null; onReplaced: () => void; mediaVersion: number };

export function Downloads({ slot, visible, replacing, onReplaced, mediaVersion }: Props) {
  const { t } = useI18n();
  const [link, setLink] = useState("");
  const [cookie, setCookie] = useState("");
  const [cookies, setCookies] = useState<CookieFile[]>([]);
  const [profiles, setProfiles] = useState<ProfileItem[]>([]);
  const [start, setStart] = useState("tv");
  const [template, setTemplate] = useState("");
  const [a, setA] = useState<Analysis | null>(null);
  const [added, setAdded] = useState<"" | "device" | "server">("");
  const input = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (!visible) return; // settings may have changed
    void api<CookieFile[]>("GET", "/cookies").then(setCookies).catch(() => {});
    void api<ProfileItem[]>("GET", "/profiles").then(setProfiles).catch(() => {});
    void api<Setting[]>("GET", "/settings").then((l) => {
      const v = (k: string) => String(l.find((s) => s.key === k)?.value ?? "");
      setStart(v("default_profile") || "tv");
      setTemplate(v("output_template"));
    }).catch(() => {});
  }, [visible]);

  const analyze = useAction(async (u: string, playlist: boolean) => {
    location.hash = "#/downloads";
    setA(null);
    setAdded("");
    setA(await api<Analysis>("POST", "/analyses", { url: u.trim(), playlist, cookie_id: cookie }));
  });
  const { run } = analyze;
  const again = useRef(run);
  useEffect(() => void (again.current = run));

  useEffect(() => {
    if (!replacing) return;
    setLink(replacing.request.url);
    void again.current(replacing.request.url, false);
  }, [replacing]);

  const add = async (r: JobRequest) => {
    let ids = replacing ? [replacing.id] : [];
    if (replacing) await api("POST", `/jobs/${replacing.id}/replace`, r);
    else ids = (await api<Job[]>("POST", "/jobs", r)).map((j) => j.id);
    if (r.to_device) saveHere(...ids);
    setA(null);
    setLink("");
    onReplaced();
    setAdded(r.to_device ? "device" : "server");
    input.current?.focus();
  };

  const form = (
    <form className="link" onSubmit={submit(() => run(link, false))}>
      <input ref={input} aria-label={t("home.url")} type="url" inputMode="url" required placeholder={t("home.placeholder")} autoComplete="off" value={link} onChange={(e) => { setLink(e.target.value); setAdded(""); }} />
      {cookies.length > 0 && (
        <select aria-label={t("home.cookies")} value={cookie} onChange={(e) => setCookie(e.target.value)}>
          <option value="">{t("home.noCookies")}</option>
          {cookies.map((c) => <option key={c.id} value={c.id}>{c.name} ({c.domains.slice(0, 2).join(", ")})</option>)}
        </select>
      )}
      <button disabled={analyze.busy}>{t("home.analyze")}</button>
    </form>
  );

  return (
    <>
      {slot && createPortal(form, slot)}
      <div hidden={!visible}>
        {replacing && (
          <p className="row notice"><span>{t("queue.choosing", { title: replacing.info.title })}</span>
            <button type="button" onClick={() => { onReplaced(); setA(null); setLink(""); }}>{t("common.cancel")}</button></p>
        )}
        <div role="status">
          {analyze.busy && <div className="hero waiting"><p className="cap working">{t("home.analyzing")}</p></div>}
          {added && <p className="notice ok">{t(added === "device" ? "home.addedDevice" : "home.added")}</p>}
        </div>
        <Failure error={analyze.error} />
        {a && profiles.length > 0 && (
          <Choice key={a.id} a={a} profiles={profiles} start={replacing?.request.profile.slug ?? start} template={template} onAdd={add}
            onPlaylist={!replacing && a.kind === "video" && /[?&]list=/.test(a.url) ? () => void run(a.url, true) : undefined} />
        )}
        {!a && !analyze.busy && <Welcome version={mediaVersion} quiet={Boolean(analyze.error)} />}
      </div>
    </>
  );
}

/** Before a link: an invitation and the newest files. */
function Welcome({ version, quiet }: { version: number; quiet: boolean }) {
  const { t } = useI18n();
  const [recent, setRecent] = useState<Media[]>([]);
  useEffect(() => void api<{ items: Media[] }>("GET", "/media?limit=6").then((d) => setRecent(d.items)).catch(() => {}), [version]);
  return (
    <>
      {!quiet && <div className="welcome"><h2>{t("home.welcome")}</h2><p>{t("home.welcomeHelp")}</p></div>}
      {recent.length > 0 && (
        <section aria-labelledby="recent">
          <h3 id="recent">{t("home.recent")}</h3>
          <ul className="plain posters">
            {recent.map((m) => (
              <li key={m.id}><a href="#/library"><Thumb src={m.thumbnail && url(`/media/${m.id}/thumbnail`)} /><strong className="title">{m.title}</strong><span className="meta">{streams(m.actual)}</span></a></li>
            ))}
          </ul>
        </section>
      )}
    </>
  );
}

function Choice({ a, profiles, start, template, onAdd, onPlaylist }: { a: Analysis; profiles: ProfileItem[]; start: string; template: string; onAdd: (r: JobRequest) => Promise<void>; onPlaylist?: (() => void) | undefined }) {
  const { t } = useI18n();
  const f = useFormat();
  const [slug, setSlug] = useState(profiles.some((p) => p.slug === start) ? start : profiles[0]!.slug);
  const profile = profiles.find((p) => p.slug === slug)!;
  const [container, setContainer] = useState("");
  const [options, setOptions] = useState<Option[] | null>(null);
  const [picked, setPicked] = useState("");
  const [extras, setExtras] = useState(defaults);
  const [name, setName] = useState(template);
  const [items, setItems] = useState<Set<number>>(() => new Set(a.entries.map((e) => e.index)));
  const [height, setHeight] = useState(0);
  const [lower, setLower] = useState(false);
  const [convert, setConvert] = useState(false);
  const [asking, setAsking] = useState<"" | "device" | "server">("");
  const [error, setError] = useState<unknown>(null);
  const add = useAction(onAdd);
  const list = a.kind === "playlist";
  const [cover, setCover] = useState(Boolean(a.thumbnail));

  useEffect(() => {
    if (list) return;
    let live = true;
    api<Option[]>("POST", `/analyses/${a.id}/options`, { profile: slug, container })
      .then((o) => {
        if (!live) return;
        setError(null);
        setOptions(o);
        // Preselect the best choice that needs no conversion.
        setPicked((o.find((x) => x.compatible && x.action === "copy") ?? o.find((x) => x.action === "copy") ?? o[0])?.id ?? "");
      })
      .catch((e) => live && setError(e));
    return () => void (live = false);
  }, [a.id, slug, container, list]);

  const option = options?.find((o) => o.id === picked);
  const formats = profile.kind === "audio" ? ["mp3", "m4a", "opus", "flac"] : ["mp4", "mkv", "webm"];
  const send = (allow: boolean, device: boolean) =>
    void add.run({
      analysis_id: a.id, profile: slug, container, extras, template: name === template ? "" : name, allow_transcode: allow, to_device: device,
      ...(list ? { items: [...items], height, allow_lower: lower } : { option_id: picked }),
    });
  const go = (device: boolean) =>
    list ? send(convert, device) : option && option.action !== "copy" ? setAsking(device ? "device" : "server") : send(false, device);
  const blocked = add.busy || (list ? items.size === 0 : !option);

  return (
    <section className="choice" aria-label={a.title}>
      <div className={cover ? "hero" : "hero bare"}>
        {cover && <img src={url(`/analyses/${a.id}/thumbnail`)} alt="" onError={() => setCover(false)} />}
        <div className="cap">
          <h2>{a.title}</h2>
          <p>{[a.uploader, f.time(a.duration)].filter(Boolean).join(", ")}</p>
          {onPlaylist && <p>{t("home.playlistHint")} <button type="button" onClick={onPlaylist}>{t("home.openPlaylist")}</button></p>}
        </div>
      </div>
      <form onSubmit={submit(() => go(true))}>
        {list && <Items a={a} items={items} onChange={setItems} />}
        <div className="picks">
        <fieldset className="seg">
          <legend>{t("home.device")}</legend>
          {profiles.map((p) => (
            <label key={p.slug}>
              <input className="over" type="radio" name="profile" value={p.slug} checked={p.slug === slug} onChange={() => { setSlug(p.slug); setContainer(""); }} />
              <span>{profileName(t, p)}</span>
            </label>
          ))}
        </fieldset>
        <Field label={t("home.container")}>
          {(p) => (
            <select {...p} value={container} onChange={(e) => setContainer(e.target.value)}>
              <option value="">{t("home.auto")}</option>
              {formats.map((x) => <option key={x} value={x}>{x.toUpperCase()}</option>)}
            </select>
          )}
        </Field>
        </div>
        {profile.builtin && <p className="meta">{dynamic(t, "profileHelp", profile.slug)}</p>}
        {list ? (
          <>
            {profile.kind !== "audio" && (
              <Field label={t("playlist.height")}>
                {(p) => (
                  <select {...p} value={height} onChange={(e) => setHeight(Number(e.target.value))}>
                    <option value={0}>{t("playlist.best")}</option>
                    {[4320, 2160, 1440, 1080, 720, 480, 360].map((h) => <option key={h} value={h}>{h}p</option>)}
                  </select>
                )}
              </Field>
            )}
            {height > 0 && <Check label={t("playlist.lower")} checked={lower} onChange={setLower} />}
            <Check label={t("playlist.transcode")} checked={convert} onChange={setConvert} />
          </>
        ) : (
          options && <Options options={options} picked={picked} onPick={setPicked} />
        )}
        <Failure error={error} />
        <details className="extras">
          <summary>{t("home.extras")}</summary>
          <ExtrasForm a={a} audio={profile.kind === "audio"} value={extras} onChange={setExtras} />
          <TemplateField value={name} onChange={setName} analysis={list ? "" : a.id} />
        </details>
        <Failure error={add.error} />
        <div className="row">
          <button className="primary big" disabled={blocked}>
            {!list && option && option.action !== "copy" ? t("home.saveConvert") : t("home.save")}
            {!list && option?.size ? ` (≈ ${f.size(option.size)})` : ""}
          </button>
          <button type="button" className="big" disabled={blocked} onClick={() => go(false)}>{t("home.saveServer")}</button>
        </div>
        <p className="hint">{t("home.saveHelp")}</p>
      </form>
      {asking && option && (
        <Confirm title={t(option.action === "video_transcode" ? "confirm.title" : "confirm.audioTitle")} yes={t("confirm.yes")} onYes={() => send(true, asking === "device")} onClose={() => setAsking("")}>
          <p>{plan(option)}</p>
          <Warnings o={option} />
        </Confirm>
      )}
    </section>
  );
}

const plan = (o: Option) =>
  [o.source_vcodec && o.source_vcodec !== o.vcodec ? `${codec(o.source_vcodec)} → ${codec(o.vcodec)}` : "", o.source_acodec !== o.acodec ? `${codec(o.source_acodec)} → ${codec(o.acodec)}` : ""].filter(Boolean).join(", ");

function Warnings({ o }: { o: Option }) {
  const { t } = useI18n();
  if (!o.warnings.length) return null;
  return <ul className="warnings">{o.warnings.map((w) => <li key={w}>{dynamic(t, "warning", w, "", { codec: codec(o.source_vcodec), container: o.container.toUpperCase() })}</li>)}</ul>;
}

function Options({ options, picked, onPick }: { options: Option[]; picked: string; onPick: (id: string) => void }) {
  const { t } = useI18n();
  const f = useFormat();
  if (!options.length) return <p>{t("home.noOptions")}</p>;
  const o = options.find((x) => x.id === picked);
  const action: Key | undefined = o && (!o.video_format && o.action === "audio_transcode" ? "action.audio_only" : `action.${o.action}`);
  return (
    <>
      <fieldset className="tiles">
        <legend>{t("home.quality")}</legend>
        {options.map((x) => (
          <label key={x.id} className={x.action !== "copy" ? "convert" : x.compatible ? "" : "check-device"}>
            <input className="over" type="radio" name="option" value={x.id} checked={x.id === picked} onChange={() => onPick(x.id)} />
            <strong>{x.video_format ? (x.class ? `${x.class}p` : t("home.unknownQuality")) : t("home.audio")}</strong>{" "}
            <span>{[codec(x.vcodec), x.fps ? `${Math.round(x.fps)} fps` : "", x.hdr, x.video_format ? "" : codec(x.acodec)].filter(Boolean).join(", ")}</span>{" "}
            <span>{x.size ? `≈ ${f.size(x.size)}` : ""}</span>{" "}
            <span className="act">{t(x.action !== "copy" ? "short.convert" : x.compatible ? "short.copy" : "short.check")}</span>
          </label>
        ))}
      </fieldset>
      {o && action && (
        <div className={`detail ${o.action === "copy" ? "" : "convert"}`} aria-live="polite">
          <p><strong>{t(action)}</strong> <span className="meta">{[codec(o.vcodec), codec(o.acodec), o.container.toUpperCase()].filter(Boolean).join(", ")}</span></p>
          <Warnings o={o} />
        </div>
      )}
    </>
  );
}

function Items({ a, items, onChange }: { a: Analysis; items: Set<number>; onChange: (s: Set<number>) => void }) {
  const { t } = useI18n();
  const f = useFormat();
  const all = items.size === a.entries.length;
  return (
    <fieldset className="items">
      <legend>{t("playlist.items")}</legend>
      <div className="row"><Check label={t("playlist.all")} checked={all} onChange={() => onChange(new Set(all ? [] : a.entries.map((e) => e.index)))} /><span role="status">{t("playlist.count", { count: items.size })}</span></div>
      {a.truncated && <p className="hint">{t("playlist.truncated")}</p>}
      <div className="scroll">
        {a.entries.map((e) => (
          <Check key={e.index} checked={items.has(e.index)} label={<>{e.index}. {e.title} <small>{f.time(e.duration)}</small></>}
            onChange={(v) => { const s = new Set(items); if (v) s.add(e.index); else s.delete(e.index); onChange(s); }} />
        ))}
      </div>
    </fieldset>
  );
}

function ExtrasForm({ a, audio, value, onChange }: { a: Analysis; audio: boolean; value: Extras; onChange: (e: Extras) => void }) {
  const { t, lang } = useI18n();
  const s = value.subtitles;
  const [langs, setLangs] = useState("");
  const setSubs = (x: Partial<Extras["subtitles"]>) => onChange({ ...value, subtitles: { ...s, ...x } });
  const parse = (v: string) => v.split(/[\s,]+/).filter(Boolean);
  return (
    <>
      {!audio && (
        <Field label={t("extras.subtitles")}>
          {(p) => (
            <select {...p} value={s.mode} onChange={(e) => {
              const mode = e.target.value as "embed" | "file" | "none";
              const l = langs || [...new Set([lang, "en"])].join(", ");
              setLangs(l);
              setSubs({ mode, langs: mode === "none" ? [] : parse(l) });
            }}>
              <option value="none">{t("extras.none")}</option>
              <option value="embed">{t("extras.embed")}</option>
              <option value="file">{t("extras.file")}</option>
            </select>
          )}
        </Field>
      )}
      {!audio && s.mode !== "none" && (
        <>
          <Field label={t("extras.langs")} hint={a.subtitles.length ? t("extras.available", { list: a.subtitles.slice(0, 40).join(", ") }) : undefined}>
            {(p) => <input {...p} value={langs} onChange={(e) => { setLangs(e.target.value); setSubs({ langs: parse(e.target.value) }); }} />}
          </Field>
          <Check label={t("extras.auto")} checked={s.auto ?? false} onChange={(auto) => setSubs({ auto })} />
        </>
      )}
      <Check label={t("extras.thumbnail")} checked={value.thumbnail} onChange={(thumbnail) => onChange({ ...value, thumbnail })} />
      <Check label={t("extras.metadata")} checked={value.metadata} onChange={(metadata) => onChange({ ...value, metadata })} />
      <Check label={t("extras.chapters")} checked={value.chapters} onChange={(chapters) => onChange({ ...value, chapters })} />
    </>
  );
}

export function TemplateField({ value, onChange, analysis = "", label, hint, disabled }: { value: string; onChange: (v: string) => void; analysis?: string; label?: string; hint?: string | undefined; disabled?: boolean }) {
  const { t } = useI18n();
  const [path, setPath] = useState("");
  const [error, setError] = useState<unknown>(null);
  useEffect(() => {
    if (!value) return;
    let live = true;
    const timer = setTimeout(() => {
      api<{ path: string }>("POST", "/templates/preview", { template: value, analysis_id: analysis })
        .then((r) => { if (live) { setPath(r.path); setError(null); } })
        .catch((e) => { if (live) { setPath(""); setError(e); } });
    }, 250);
    return () => { live = false; clearTimeout(timer); };
  }, [value, analysis]);
  return (
    <>
      <Field label={label ?? t("extras.template")} hint={hint}>{(p) => <input {...p} value={value} disabled={disabled} spellCheck={false} onChange={(e) => onChange(e.target.value)} />}</Field>
      {path && <p className="path">{t("settings.preview", { path })}</p>}
      <Failure error={error} />
    </>
  );
}

