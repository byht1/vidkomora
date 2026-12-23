import type { components } from "./schema";

type S = components["schemas"];
export type Analysis = S["Analysis"];
export type Option = S["Option"];
export type Job = S["Job"];
export type Media = S["Media"];
export type Profile = S["Profile"];
export type ProfileItem = S["ProfileItem"];
export type Setting = S["Setting"];
export type Extras = S["Extras"];
export type JobRequest = S["JobRequest"];
export type Session = S["Session"];
export type Folder = S["Folder"];
export type CookieFile = S["CookieFile"];
export type Token = S["Token"];
export type EngineStatus = S["EngineStatus"];
export type Report = S["Report"];
export type Probe = S["Probe"];

/** A failure with a stable code that the interface explains. */
export class ApiError extends Error {
  constructor(
    readonly code: string,
    readonly status: number,
    readonly detail = "",
    readonly retryAfter = 0,
  ) {
    super(code);
  }
}

let csrf = "";
let onLoggedOut = () => {};
export const setCsrf = (t: string) => void (csrf = t);
export const setLoggedOut = (f: () => void) => void (onLoggedOut = f);

/** Addresses are relative to <base href>, so a base path needs no setup here. */
export const url = (path: string) => `api/v1${path}`;

export async function api<T = void>(method: string, path: string, body?: unknown): Promise<T> {
  let res: Response;
  try {
    res = await fetch(url(path), {
      method,
      headers: { ...(csrf && { "X-CSRF-Token": csrf }), ...(body !== undefined && { "Content-Type": "application/json" }) },
      ...(body !== undefined && { body: JSON.stringify(body) }),
    });
  } catch {
    throw new ApiError("network_client", 0);
  }
  if (!res.ok) {
    const p = (await res.json().catch(() => ({}))) as Partial<S["Problem"]>;
    if (p.code === "login_needed") onLoggedOut();
    throw new ApiError(p.code ?? "internal", res.status, p.detail, p.retry_after);
  }
  if (res.status === 204) return undefined as T;
  return (res.headers.get("Content-Type")?.includes("json") ? res.json() : res.text()) as Promise<T>;
}
