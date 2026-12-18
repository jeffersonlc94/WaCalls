import type { ProxyInfo } from "./proxy";

export type SessionState = "connecting" | "qr" | "open" | "logged_out";

export type SessionInfo = {
  id: string;
  name: string;
  jid: string;
  state: SessionState;
  paired: boolean;
  proxy?: ProxyInfo;
  /** "qr" = linked device (QR code), "waba" = official WhatsApp Cloud API. */
  kind?: "qr" | "waba";
  error?: string;
};
