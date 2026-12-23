import { useEffect, useState } from "react";
import { api, type Media, url } from "../api";
import { dynamic, useFormat, useI18n } from "../i18n";
import { Confirm, Failure, Field, Thumb, streams, useAction } from "../ui";

export function Library({ version }: { version: number }) {
  const { t } = useI18n();
  const f = useFormat();
  const [q, setQ] = useState("");
  const [limit, setLimit] = useState(50);
  const [data, setData] = useState<{ items: Media[]; total: number } | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [removing, setRemoving] = useState<Media | null>(null);
  const remove = useAction((m: Media) => api("DELETE", `/media/${m.id}`));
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
      <Failure error={error ?? remove.error} />
      {data && <p role="status" className="meta">{data.total ? t("library.total", { count: data.total }) : q ? t("library.nothing") : t("library.empty")}</p>}
      <ul className="plain shelf">
        {data?.items.map((m) => (
          <li key={m.id}>
            <Thumb src={m.thumbnail && url(`/media/${m.id}/thumbnail`)} />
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
