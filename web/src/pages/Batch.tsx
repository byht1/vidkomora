import { useEffect, useRef, useState } from "react";
import type { JobRequest, ProfileItem } from "../api";
import { dynamic, useI18n } from "../i18n";
import { findLinks } from "../links";
import { Failure, Field, submit, useAction } from "../ui";
import { defaults, ExtrasForm, ProfilePicks, Rules, TemplateField } from "./Downloads";

const most = 200; // maxLinks in archive.go

/** Several links, one choice. Videos that lack it ask in the queue. */
export function Batch({ text, onText, profiles, start, template, cookie, onAdd, onClose }: {
  text: string; onText: (v: string) => void; profiles: ProfileItem[]; start: string; template: string; cookie: string; onAdd: (r: JobRequest) => Promise<void>; onClose: () => void;
}) {
  const { t } = useI18n();
  const [slug, setSlug] = useState(profiles.some((p) => p.slug === start) ? start : profiles[0]!.slug);
  const profile = profiles.find((p) => p.slug === slug)!;
  const [container, setContainer] = useState("");
  const [height, setHeight] = useState(0);
  const [lower, setLower] = useState(false);
  const [convert, setConvert] = useState(false);
  const [extras, setExtras] = useState(defaults);
  const [name, setName] = useState(template);
  const box = useRef<HTMLTextAreaElement>(null);
  useEffect(() => box.current?.focus(), []);
  const add = useAction(onAdd);
  const { links, wrong } = findLinks(text);
  const audio = profile.kind === "audio";
  const send = (device: boolean) =>
    void add.run({
      urls: links, profile: slug, container, height: audio ? 0 : height, allow_lower: lower, allow_transcode: convert, extras,
      cookie_id: cookie, template: name === template ? "" : name, to_device: device,
    });
  const blocked = add.busy || !links.length || wrong.length > 0 || links.length > most;
  return (
    <form className="batch" onSubmit={submit(() => { if (!blocked) send(false); })}>
      <h2>{t("batch.title")}</h2>
      <Field label={t("batch.links")} hint={t("batch.linksHelp")}>
        {(p) => <textarea {...p} rows={7} ref={box} spellCheck={false} placeholder={"https://…\nhttps://…"} value={text} onChange={(e) => onText(e.target.value)} />}
      </Field>
      <div role="status">
        {links.length > 0 && <p><strong>{t("batch.count", { count: links.length })}</strong></p>}
        {wrong.length > 0 && <p className="bad">{t("batch.wrong", { list: wrong.slice(0, 5).join(", ") })}</p>}
        {links.length > most && <p className="bad">{t("help.too_many_links")}</p>}
      </div>
      <ProfilePicks profiles={profiles} slug={slug} onSlug={(s) => { setSlug(s); setContainer(""); }} container={container} onContainer={setContainer} />
      {profile.builtin && <p className="meta">{dynamic(t, "profileHelp", profile.slug)}</p>}
      <Rules audio={audio} height={height} onHeight={setHeight} lower={lower} onLower={setLower} convert={convert} onConvert={setConvert} />
      <details className="extras">
        <summary>{t("home.extras")}</summary>
        <ExtrasForm subtitles={[]} audio={audio} value={extras} onChange={setExtras} />
        <TemplateField value={name} onChange={setName} />
      </details>
      <Failure error={add.error} />
      <div className="row">
        <button className="primary big" disabled={blocked}>{t("home.saveServer")}</button>
        <button type="button" className="big" disabled={blocked} onClick={() => send(true)}>{t("library.save")}</button>
        <button type="button" className="big quiet" onClick={onClose}>{t("common.cancel")}</button>
      </div>
      <p className="hint">{t("batch.help")}</p>
    </form>
  );
}
