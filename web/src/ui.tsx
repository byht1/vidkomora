import { type FormEvent, type ReactNode, useEffect, useId, useRef, useState } from "react";
import { ApiError, type Probe } from "./api";
import { dynamic, useFormat, useI18n } from "./i18n";

const codecs: Record<string, string> = {
  h264: "H.264", hevc: "HEVC", vp9: "VP9", vp8: "VP8", av1: "AV1", aac: "AAC", opus: "Opus", mp3: "MP3", flac: "FLAC", ac3: "AC-3", eac3: "E-AC-3", vorbis: "Vorbis", alac: "ALAC",
};
export const codec = (c?: string) => (c && c !== "unknown" ? (codecs[c] ?? c) : "");

/** "2160p, VP9, 60 fps, HDR10, Opus" */
export function streams(p: Pick<Probe, "class" | "vcodec" | "acodec" | "fps" | "hdr">): string {
  return [p.class ? `${p.class}p` : "", codec(p.vcodec), p.fps ? `${Math.round(p.fps)} fps` : "", p.hdr, codec(p.acodec)].filter(Boolean).join(", ");
}

/** Explains a failure and the next step. */
export function Problem({ code, detail, wait }: { code: string; detail?: string | undefined; wait?: number | undefined }) {
  const { t } = useI18n();
  const known = code === "network_client" ? "offline" : code;
  return (
    <div className="problem" role="alert">
      {known === "offline" ? (
        <strong>{t("common.offline")}</strong>
      ) : (
        <>
          <strong>{dynamic(t, "error", known, "error.unknown")}</strong>
          <p>{wait ? t("login.wait", { seconds: wait }) : dynamic(t, "help", known, "help.unknown")}</p>
        </>
      )}
      {detail && (
        <details>
          <summary>{t("common.details")}</summary>
          <pre>{detail}</pre>
        </details>
      )}
    </div>
  );
}

/** A cover, or a quiet placeholder when there is none or it does not load. */
export function Thumb({ src }: { src?: string | false | undefined }) {
  const [broken, setBroken] = useState(false);
  return (
    <span className="thumb">
      {src && !broken ? <img src={src} alt="" loading="lazy" onError={() => setBroken(true)} /> : <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M9 7v10l8-5z" /></svg>}
    </span>
  );
}

export function Failure({ error }: { error: unknown }) {
  if (!error) return null;
  const e = error instanceof ApiError ? error : new ApiError("internal", 0, String(error));
  return <Problem code={e.code} detail={e.detail} wait={e.retryAfter} />;
}

/** Runs an async action and keeps its state. */
export function useAction<A extends unknown[]>(fn: (...a: A) => Promise<unknown>) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const run = async (...a: A) => {
    setBusy(true);
    setError(null);
    try {
      await fn(...a);
      return true;
    } catch (e) {
      setError(e);
      return false;
    } finally {
      setBusy(false);
    }
  };
  return { run, busy, error, setError };
}

export const submit = (f: () => unknown) => (e: FormEvent) => {
  e.preventDefault();
  void f();
};

export function Field({ label, hint, children }: { label: string; hint?: string | undefined; children: (p: { id: string; "aria-describedby"?: string }) => ReactNode }) {
  const id = useId();
  return (
    <div className="field">
      <label htmlFor={id}>{label}</label>
      {children(hint ? { id, "aria-describedby": `${id}-h` } : { id })}
      {hint && <p id={`${id}-h`} className="hint">{hint}</p>}
    </div>
  );
}

export function Check({ label, checked, onChange, disabled }: { label: ReactNode; checked: boolean; onChange: (v: boolean) => void; disabled?: boolean }) {
  return (
    <label className="check">
      <input type="checkbox" checked={checked} disabled={disabled} onChange={(e) => onChange(e.target.checked)} />
      <span>{label}</span>
    </label>
  );
}

/** A native modal: the browser handles focus and the Escape key. */
export function Confirm({ title, children, yes, danger, onYes, onClose }: { title: string; children?: ReactNode; yes: string; danger?: boolean; onYes: () => void; onClose: () => void }) {
  const { t } = useI18n();
  const ref = useRef<HTMLDialogElement>(null);
  const id = useId();
  useEffect(() => ref.current?.showModal(), []);
  return (
    <dialog ref={ref} aria-labelledby={id} onClose={onClose}>
      <h2 id={id}>{title}</h2>
      {children}
      <div className="row end">
        <button type="button" onClick={() => ref.current?.close()}>{t("common.cancel")}</button>
        <button type="button" className={danger ? "danger" : "primary"} onClick={() => { onYes(); ref.current?.close(); }}>{yes}</button>
      </div>
    </dialog>
  );
}

export function CopyButton({ text }: { text: string }) {
  const { t } = useI18n();
  const [ok, setOk] = useState(false);
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(text);
    } catch {
      // Plain http on a home network has no clipboard API.
      const a = document.createElement("textarea");
      a.value = text;
      document.body.append(a);
      a.select();
      document.execCommand("copy");
      a.remove();
    }
    setOk(true);
  };
  return <button type="button" onClick={copy} aria-live="polite">{ok ? t("common.copied") : t("common.copy")}</button>;
}

export function FolderList({ folders }: { folders: { name: string; path: string; writable: boolean; free_bytes: number }[] }) {
  const { t } = useI18n();
  const f = useFormat();
  return (
    <ul className="plain">
      {folders.map((x) => (
        <li key={x.name} className={x.writable ? "good" : "bad"}>
          <strong>{dynamic(t, "folder", x.name)}</strong> <code>{x.path}</code>
          <div>{x.writable ? t("setup.folderOk", { free: f.size(x.free_bytes) || "0" }) : t("setup.folderBad")}</div>
        </li>
      ))}
    </ul>
  );
}
