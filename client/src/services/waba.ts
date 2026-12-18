import { getClientId } from "@/lib/client-id";
import { apiUrl, getApiKey } from "@/lib/auth";

export type WabaConfigInput = {
  name: string;
  phone_number_id: string;
  access_token: string;
  waba_id?: string;
  app_secret?: string;
  verify_token?: string;
  graph_version?: string;
  forward_url?: string;
  /** "own" = client's own Meta app, "provider" = my Tech Provider app. */
  app_mode?: "own" | "provider";
};

export type WabaConfig = {
  id: string;
  name: string;
  phone_number_id: string;
  waba_id: string;
  access_token: string; // masked
  app_secret: string; // masked
  has_app_secret: boolean;
  verify_token: string;
  graph_version: string;
  forward_url: string;
  display_phone: string;
  webhook_path: string;
  app_mode: "own" | "provider";
  app_verify_token: string;
  public_url: string;
};

export type WabaApp = {
  app_id: string;
  app_secret: string; // masked
  has_app_secret: boolean;
  config_id: string;
  verify_token: string;
  graph_version: string;
  forward_url: string;
  public_url: string;
  webhook_path: string;
};

export type CallPermission = {
  permission: { status: "no_permission" | "temporary" | "permanent" | string; expiration_time?: number };
  actions?: { action_name: string; can_perform_action: boolean }[];
};

const request = async <T>(method: string, path: string, body?: unknown): Promise<T> => {
  const r = await fetch(apiUrl(path), {
    method,
    headers: { "X-Client-Id": getClientId(), "X-API-Key": getApiKey(), "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const text = await r.text();
  let data: unknown = null;
  try {
    data = text ? JSON.parse(text) : null;
  } catch {}
  if (!r.ok) {
    const msg = (data as { error?: string } | null)?.error ?? text ?? `${r.status}`;
    throw new Error(msg);
  }
  return data as T;
};

export const createWabaSession = (cfg: WabaConfigInput) =>
  request<{ id: string; config: WabaConfig }>("POST", "/api/waba/sessions", cfg);

export const getWabaSession = (sid: string) =>
  request<{ config: WabaConfig }>("GET", `/api/waba/sessions/${sid}`).then((r) => r.config);

export const updateWabaSession = (sid: string, cfg: Partial<WabaConfigInput>) =>
  request<{ config: WabaConfig }>("PUT", `/api/waba/sessions/${sid}`, cfg).then((r) => r.config);

export const validateWabaSession = (sid: string) => request("POST", `/api/waba/sessions/${sid}/validate`);

export const getWabaSettings = (sid: string) =>
  request<Record<string, unknown>>("GET", `/api/waba/sessions/${sid}/settings`);

export const setWabaCalling = (sid: string, enabled: boolean) =>
  request<{ success: boolean; status: string }>("POST", `/api/waba/sessions/${sid}/calling`, { enabled });

export type SipSettings = {
  status: "ENABLED" | "DISABLED" | string;
  servers: { hostname: string; port?: number; app_id?: number | string }[];
  /** "SDES" is the SIP audio format; WaCalls needs "DTLS" (Meta's default). */
  key_exchange: "DTLS" | "SDES" | string;
};

export const getWabaSip = (sid: string) =>
  request<{ sip: SipSettings }>("GET", `/api/waba/sessions/${sid}/sip`).then((r) => r.sip);

export const disableWabaSip = (sid: string) =>
  request<{ sip: SipSettings }>("POST", `/api/waba/sessions/${sid}/sip/disable`).then((r) => r.sip);

export const getCallPermission = (sid: string, phone: string) =>
  request<CallPermission>("GET", `/api/waba/sessions/${sid}/permission?phone=${encodeURIComponent(phone)}`);

export const sendPermissionRequest = (sid: string, phone: string, body: string) =>
  request<{ message_id?: string; already_permitted?: boolean }>("POST", `/api/waba/sessions/${sid}/permission-request`, { phone, body });

export const getWabaApp = () => request<{ app: WabaApp }>("GET", "/api/waba/app").then((r) => r.app);

export const saveWabaApp = (app: Partial<Omit<WabaApp, "has_app_secret" | "webhook_path">>) =>
  request<{ app: WabaApp }>("PUT", "/api/waba/app", app).then((r) => r.app);

export const finishEmbeddedSignup = (body: {
  code: string;
  waba_id: string;
  phone_number_id: string;
  name: string;
  pin?: string;
}) => request<{ id: string; config: WabaConfig; warnings?: string[] }>("POST", "/api/waba/embedded-signup", body);

export const subscribeWabaApp = (sid: string) => request("POST", `/api/waba/sessions/${sid}/subscribe`);

/** Where Meta currently delivers the number's webhooks. */
export type WebhookRoute = { source: "phone_number" | "waba" | "app"; url: string };

export const getWebhookRoute = (sid: string) =>
  request<WebhookRoute>("GET", `/api/waba/sessions/${sid}/webhook-route`);

export const setWebhookOverride = (sid: string, remove = false, callback_url?: string) =>
  request<{ success: boolean; callback_url: string }>("POST", `/api/waba/sessions/${sid}/webhook-override`, {
    remove,
    callback_url,
  });
