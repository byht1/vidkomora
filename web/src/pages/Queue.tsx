import { useState } from "react";
import { api, type Job, type JobRequest, url } from "../api";
import { useFormat, useI18n } from "../i18n";
import { Failure, Problem, Thumb, streams, useAction } from "../ui";

const order: Record<Job["state"], number> = { needs_decision: 0, running: 1, failed: 2, queued: 3, completed: 4, canceled: 5 };

export function Queue({ jobs, onChoose }: { jobs: Job[]; onChoose: (j: Job) => void }) {
  const { t } = useI18n();
  const [limit, setLimit] = useState(50);
  const sorted = jobs.toSorted((a, b) => order[a.state] - order[b.state] || (a.state === "queued" ? a.position - b.position : b.position - a.position));
  const finished = jobs.filter((j) => j.state === "completed" || j.state === "canceled");
  const clear = useAction(async () => { for (const j of finished) await api("DELETE", `/jobs/${j.id}`); });
  return (
    <aside className="queue" aria-labelledby="queue-title">
      <div className="row between">
        <h2 id="queue-title">{t("queue.title")}</h2>
        {finished.length > 0 && <button type="button" className="quiet" disabled={clear.busy} onClick={clear.run}>{t("queue.clear")}</button>}
      </div>
      <Failure error={clear.error} />
      {jobs.length === 0 && <p>{t("queue.empty")}</p>}
      <ul className="plain">{sorted.slice(0, limit).map((j) => <Row key={j.id} j={j} onChoose={onChoose} />)}</ul>
      {sorted.length > limit && <button type="button" onClick={() => setLimit(limit + 50)}>{t("library.more")}</button>}
    </aside>
  );
}

function Row({ j, onChoose }: { j: Job; onChoose: (j: Job) => void }) {
  const { t } = useI18n();
  const f = useFormat();
  const act = useAction((what: string) => (what === "delete" ? api("DELETE", `/jobs/${j.id}`) : api("POST", `/jobs/${j.id}/${what}`)));
  // The same request again, with the one permission the user has just given.
  const allow = useAction((more: Partial<JobRequest>) => {
    const r = j.request;
    return api("POST", `/jobs/${j.id}/replace`, {
      url: r.url, profile: r.profile.slug, container: r.container ?? "", height: r.height ?? 0, extras: r.extras, cookie_id: r.cookie_id ?? "", template: r.template ?? "",
      allow_lower: r.allow_lower ?? false, allow_transcode: r.allow_transcode ?? false, ...more,
    });
  });
  const p = j.progress;
  const o = j.request.option;
  const busy = act.busy || allow.busy;
  const stage = p ? t(`stage.${p.stage}`) : t(`state.${j.state}`);
  return (
    <li className={`job ${j.state}`}>
      <Thumb src={j.info.thumbnail && url(`/jobs/${j.id}/thumbnail`)} />
      <div className="who">
        <strong className="title" title={j.info.title}>{j.info.title}</strong>
        {o && <p className="meta">{streams(o)}, {o.container.toUpperCase()}</p>}
        <p className="stage">
          {stage}
          {p && p.percent >= 0 && ` ${f.num(p.percent, 0)}%`}
          {p?.speed ? `, ${f.size(p.speed)}/${t("common.second")}` : ""}
          {p?.eta ? `, ${t("queue.eta", { time: f.time(p.eta) })}` : ""}
        </p>
      </div>
      <div className="body">
        {j.state === "running" && <progress aria-label={`${j.info.title}: ${stage}`} max={100} {...(p && p.percent >= 0 ? { value: p.percent } : {})} />}
        {(j.state === "failed" || j.state === "needs_decision") && j.error_code && <Problem code={j.error_code} detail={j.error_detail} />}
        {j.error_code === "mismatch" && j.probe && o && (
          <dl className="compare">
            <dt>{t("library.promised")}</dt><dd>{streams(o)}</dd>
            <dt>{t("library.actual")}</dt><dd>{streams(j.probe)}</dd>
          </dl>
        )}
        <Failure error={act.error ?? allow.error} />
        <div className="row">
          {(j.state === "running" || j.state === "queued") && <button type="button" disabled={busy} onClick={() => act.run("cancel")}>{t("queue.cancel")}</button>}
          {j.state === "needs_decision" && j.error_code === "transcode_needed" && <button type="button" disabled={busy} onClick={() => allow.run({ allow_transcode: true })}>{t("queue.allowConvert")}</button>}
          {j.state === "needs_decision" && j.error_code === "quality_unavailable" && <button type="button" disabled={busy} onClick={() => allow.run({ allow_lower: true })}>{t("queue.allowLower")}</button>}
          {j.state === "needs_decision" && <button type="button" className="primary" disabled={busy} onClick={() => onChoose(j)}>{t("queue.choose")}</button>}
          {j.state === "needs_decision" && j.error_code === "mismatch" && <button type="button" disabled={busy} onClick={() => act.run("accept")}>{t("queue.accept")}</button>}
          {(j.state === "failed" || j.state === "canceled") && <button type="button" disabled={busy} onClick={() => act.run("retry")}>{t("queue.retry")}</button>}
          {j.state === "completed" && j.media_id && <a className="button" href={url(`/media/${j.media_id}/file`)} download>{t("library.save")}</a>}
        </div>
      </div>
      {j.state !== "running" && j.state !== "queued" && (
        <button type="button" className="quiet remove" aria-label={`${t("queue.remove")}: ${j.info.title}`} title={t("queue.remove")} disabled={busy} onClick={() => act.run("delete")}>✕</button>
      )}
    </li>
  );
}
