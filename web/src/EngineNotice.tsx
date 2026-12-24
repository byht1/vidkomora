import { useEffect, useState } from "react";
import { api, type EngineStatus } from "./api";
import { useI18n } from "./i18n";
import { Failure, useAction } from "./ui";

const key = "vidkomora-hidden-update";
const onTab = () => location.hash === "#/settings/engine"; // the same buttons are there

/** A new yt-dlp version, in the corner of a wide screen. style.css hides it on others. */
export function EngineNotice() {
  const { t } = useI18n();
  const [s, setS] = useState<EngineStatus | null>(null);
  const [here, setHere] = useState(onTab);
  const [hidden, setHidden] = useState(() => localStorage.getItem(key));
  const [done, setDone] = useState(false);
  useEffect(() => {
    const load = () => void api<EngineStatus>("GET", "/system/engine").then(setS).catch(() => {});
    const move = () => { setHere(onTab()); load(); }; // Settings may have updated it
    load();
    const timer = setInterval(load, 30 * 60_000);
    addEventListener("hashchange", move);
    return () => { clearInterval(timer); removeEventListener("hashchange", move); };
  }, []);
  const update = useAction(async () => {
    setS(await api<EngineStatus>("POST", "/system/engine/update"));
    setDone(true);
  });
  const close = () => {
    setDone(false);
    if (!s?.update_available || !s.latest) return;
    localStorage.setItem(key, s.latest);
    setHidden(s.latest);
  };
  const fresh = s?.update_available && s.latest !== hidden;
  if (!s || here || !(fresh || done)) return null;
  return (
    <aside className="toast" aria-label="yt-dlp">
      <div role="status">
        <strong>{fresh ? t("engine.toast", { version: s.latest ?? "" }) : t("engine.updated", { version: s.current })}</strong>
        {fresh && <p className="meta">{t("engine.current", { version: s.current })}</p>}
      </div>
      <Failure error={update.error} />
      {fresh && <button type="button" className="primary" disabled={update.busy} onClick={update.run}>{t(update.busy ? "engine.working" : "engine.update")}</button>}
      <button type="button" className="quiet remove" aria-label={t("common.close")} title={t("common.close")} disabled={update.busy} onClick={close}>✕</button>
    </aside>
  );
}
