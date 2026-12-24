import { useEffect, useState } from "react";
import { api, ApiError, type Media, url } from "../api";
import { download } from "../device";
import { dynamic, useFormat, useI18n } from "../i18n";
import { Check, Confirm, Failure, Field, Thumb, streams, useAction } from "../ui";

const most = 200; // maxArchive in archive.go

export function Library({ version }: { version: number }) {
  const { t } = useI18n();
  const f = useFormat();
  const [q, setQ] = useState("");
  const [limit, setLimit] = useState(50);
  const [data, setData] = useState<{ items: Media[]; total: number } | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [removing, setRemoving] = useState<Media | null>(null);
  // Kept across searches, so files from several searches can go together.
  const [picked, setPicked] = useState<ReadonlyMap<string, Media>>(new Map());
  const pick = (on: boolean, ...l: Media[]) => {
    const next = new Map(picked);
    for (const m of l) if (!on) next.delete(m.id); else if (next.size < most) next.set(m.id, m);
    setPicked(next);
  };
  const remove = useAction(async (m: Media) => {
    await api("DELETE", `/media/${m.id}`);
    pick(false, m);
  });
  const save = useAction(async () => {
    const ids = [...picked.keys()];
    const path = ids.length === 1 ? `/media/${ids[0]}/file` : `/media/archive?ids=${ids.join(",")}`;
    try {
      await api("HEAD", path); // a failed download explains nothing
    } catch (e) {
      throw e instanceof ApiError && e.status === 404 ? new ApiError("file_missing", 404) : e;
    }
    download(url(path));
    setPicked(new Map());
  });
  const shown = data?.items.filter((m) => !m.missing) ?? [];
  const all = shown.length > 0 && shown.every((m) => picked.has(m.id));
  useEffect(() => {
    let live = true;
    const timer = setTimeout(() => {
      api<{ items: Media[]; total: number }>("GET", `/media?q=${encodeURIComponent(q)}&limit=${limit}`)
        .then((d) => { if (live) { setData(d); setError(null); } })
        .catch((e) => live && setError(e));
    }, q ? 200 : 0);
    return () => { live = false; clearTimeout(timer); };
  }, [q, limit, version]);
  return (
    <>
      <Field label={t("library.search")}>{(p) => <input {...p} type="search" value={q} onChange={(e) => { setQ(e.target.value); setLimit(50); }} />}</Field>
      <Failure error={error ?? remove.error ?? save.error} />
      {data && <p role="status" className="meta">{data.total ? t("library.total", { count: data.total }) : q ? t("library.nothing") : t("library.empty")}</p>}
      {(shown.length > 1 || picked.size > 0) && (
        <div className={picked.size ? "row picking active" : "row picking"}>
          <Check label={t("playlist.all")} checked={all} onChange={(v) => pick(v, ...shown)} />
          {picked.size > 0 && (
            <>
              <span role="status">{t("playlist.count", { count: picked.size })} ({f.size([...picked.values()].reduce((n, m) => n + m.size, 0))})</span>
              <button type="button" className="primary" disabled={save.busy} onClick={save.run}>{t(picked.size > 1 ? "library.saveZip" : "library.save")}</button>
              <button type="button" className="quiet" onClick={() => setPicked(new Map())}>{t("library.unpick")}</button>
            </>
          )}
        </div>
      )}
      <ul className="plain shelf">
        {data?.items.map((m) => (
          <li key={m.id} className={picked.has(m.id) ? "picked" : undefined}>
            <div className="cover">
              <Thumb src={m.thumbnail && url(`/media/${m.id}/thumbnail`)} />
              {!m.missing && (
                <label className="pick">
                  <input type="checkbox" aria-label={t("library.pick", { title: m.title })} checked={picked.has(m.id)} disabled={!picked.has(m.id) && picked.size >= most} onChange={(e) => pick(e.target.checked, m)} />
                </label>
              )}
            </div>
            <div className="body">
              <strong className="title">{m.title}</strong>
              <p className="meta">{[m.uploader, f.time(m.duration), f.size(m.size), f.date(m.created_at)].filter(Boolean).join(", ")}</p>
              <p className={m.mismatch.length ? "verdict bad" : "verdict good"}>
                <strong>{streams(m.actual)}</strong>{" "}
                {m.mismatch.length ? t("library.mismatch", { list: m.mismatch.map((x) => dynamic(t, "mismatch", x)).join(", ") }) : t("library.match")}
              </p>
              <p className="path" title={m.path}>{m.path}</p>
              {m.missing && <p className="bad">{t("library.missing")}</p>}
              <div className="row">
                {!m.missing && <a className="button" href={url(`/media/${m.id}/file`)} download>{t("library.save")}</a>}
                <a className="button quiet" href={m.source_url} target="_blank" rel="noreferrer">{t("library.source")}</a>
                <button type="button" className="quiet" onClick={() => setRemoving(m)}>{t("common.delete")}</button>
              </div>
            </div>
          </li>
        ))}
      </ul>
      {data && data.total > data.items.length && limit < 200 && <button type="button" onClick={() => setLimit(limit + 50)}>{t("library.more")}</button>}
      {removing && (
        <Confirm danger title={t("library.deleteTitle", { title: removing.title })} yes={t("common.delete")} onYes={() => void remove.run(removing)} onClose={() => setRemoving(null)}>
          <p>{t("library.deleteHelp")}</p>
        </Confirm>
      )}
    </>
  );
}
