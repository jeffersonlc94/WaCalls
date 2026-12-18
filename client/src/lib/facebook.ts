// Meta Embedded Signup through the Facebook JS SDK (Tech Provider onboarding).
// Docs: https://developers.facebook.com/docs/whatsapp/embedded-signup

type FBLoginResponse = { authResponse?: { code?: string } | null; status?: string };
type FBSDK = {
  init: (opts: Record<string, unknown>) => void;
  login: (cb: (r: FBLoginResponse) => void, opts: Record<string, unknown>) => void;
};

declare global {
  interface Window {
    FB?: FBSDK;
    fbAsyncInit?: () => void;
  }
}

let loading: Promise<FBSDK> | null = null;
let initedFor = "";

const loadSDK = (): Promise<FBSDK> => {
  if (window.FB) return Promise.resolve(window.FB);
  if (loading) return loading;
  loading = new Promise((resolve, reject) => {
    window.fbAsyncInit = () => (window.FB ? resolve(window.FB) : reject(new Error("Falha ao carregar o SDK do Facebook")));
    const s = document.createElement("script");
    s.src = "https://connect.facebook.net/en_US/sdk.js";
    s.async = true;
    s.defer = true;
    s.crossOrigin = "anonymous";
    s.onerror = () => {
      loading = null;
      reject(new Error("Não foi possível carregar o SDK do Facebook (bloqueado ou sem internet?)"));
    };
    document.body.appendChild(s);
  });
  return loading;
};

export type EmbeddedSignupResult = { code: string; waba_id: string; phone_number_id: string };

/** Opens Meta's Embedded Signup popup and resolves with the code + the client's WABA and number IDs. */
export const runEmbeddedSignup = async (appId: string, configId: string, graphVersion: string): Promise<EmbeddedSignupResult> => {
  const FB = await loadSDK();
  if (initedFor !== appId) {
    FB.init({ appId, autoLogAppEvents: true, xfbml: false, version: graphVersion || "v23.0" });
    initedFor = appId;
  }

  let ids: { waba_id?: string; phone_number_id?: string } = {};
  let cancelled: string | null = null;
  const onMessage = (event: MessageEvent) => {
    if (typeof event.origin !== "string" || !event.origin.endsWith("facebook.com")) return;
    try {
      const data = typeof event.data === "string" ? JSON.parse(event.data) : event.data;
      if (data?.type !== "WA_EMBEDDED_SIGNUP") return;
      if (data.event === "FINISH" || data.event === "FINISH_ONLY_WABA" || data.event === "FINISH_WHATSAPP_BUSINESS_APP_ONBOARDING") {
        ids = { waba_id: data.data?.waba_id, phone_number_id: data.data?.phone_number_id };
      } else if (data.event === "CANCEL") {
        cancelled = data.data?.current_step ? `cancelled at ${data.data.current_step}` : "cancelled";
      } else if (data.event === "ERROR") {
        cancelled = data.data?.error_message ?? "error";
      }
    } catch {}
  };
  window.addEventListener("message", onMessage);

  try {
    const code = await new Promise<string>((resolve, reject) => {
      FB.login(
        (r) => {
          const c = r.authResponse?.code;
          if (c) resolve(c);
          else reject(new Error("O Embedded Signup não foi concluído"));
        },
        {
          config_id: configId,
          response_type: "code",
          override_default_response_type: true,
          extras: { setup: {}, featureType: "", sessionInfoVersion: "3" },
        },
      );
    });
    // The session-info message can land right after the login callback.
    for (let i = 0; i < 30 && !ids.phone_number_id && !cancelled; i++) await new Promise((r) => setTimeout(r, 100));
    if (cancelled) throw new Error(`Embedded Signup interrompido: ${cancelled}`);
    if (!ids.phone_number_id) throw new Error("O Embedded Signup terminou sem número (nenhum número selecionado?)");
    return { code, waba_id: ids.waba_id ?? "", phone_number_id: ids.phone_number_id };
  } finally {
    window.removeEventListener("message", onMessage);
  }
};
