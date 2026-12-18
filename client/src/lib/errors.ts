import { toast } from "sonner";

/** Error of the WaCalls API: `message` is meant for the user, `code` is Meta's error code. */
export class ApiError extends Error {
  constructor(
    message: string,
    public status: number,
    public code?: number,
  ) {
    super(message);
  }
}

// Answers of the server written for developers, in words of who uses the panel.
const texts: Record<string, string> = {
  "phone required": "Informe o número de telefone.",
  "max concurrent calls": "Limite de ligações ao mesmo tempo atingido.",
  "no such call": "Essa ligação já terminou.",
  "operator already on a call": "Você já está em uma ligação.",
  "claimed by another client": "Outro atendente já atendeu essa ligação.",
  "no such waba session": "Sessão não encontrada. Atualize a página.",
  "not paired": "O WhatsApp desta sessão não está conectado.",
  "no such session": "Sessão não encontrada. Atualize a página.",
};

const byStatus: Record<number, string> = {
  401: "Sua chave de acesso não é válida. Entre de novo.",
  429: "Limite de ligações ao mesmo tempo atingido.",
  503: "O WhatsApp desta sessão não está conectado.",
};

const byName: Record<string, string> = {
  NotAllowedError: "O microfone está bloqueado. Libere o acesso no navegador e tente de novo.",
  NotFoundError: "Nenhum microfone encontrado neste computador.",
  NotReadableError: "O microfone está em uso por outro programa.",
};

/** Builds the error of a failed response from its status and body. */
export const apiError = (status: number, body: string): ApiError => {
  let data: { error?: unknown; code?: unknown } | null = null;
  try {
    data = JSON.parse(body);
  } catch {}
  const raw = typeof data?.error === "string" ? data.error : "";
  const message = texts[raw] ?? (raw || byStatus[status] || `Não foi possível concluir (erro ${status}).`);
  return new ApiError(message, status, typeof data?.code === "number" ? data.code : undefined);
};

/** Turns any failure into a sentence for the user. */
export const errorInfo = (e: unknown): { message: string; code?: number; status?: number } => {
  if (e instanceof ApiError) return { message: e.message, code: e.code, status: e.status };
  const err = e as Error;
  if (byName[err?.name]) return { message: byName[err.name] };
  // Errors of lib/api.ts: "<path> <status> <body>".
  const m = /^\/api\/\S+ (\d{3})(?: ([\s\S]*))?$/.exec(err?.message ?? "");
  if (m) return errorInfo(apiError(Number(m[1]), m[2] ?? ""));
  if (err instanceof TypeError && /fetch/i.test(err.message)) {
    return { message: "Sem conexão com o WaCalls. Verifique se ele está no ar." };
  }
  return { message: err?.message || "Não foi possível concluir." };
};

export const errorText = (e: unknown): string => {
  const { message, code } = errorInfo(e);
  return code ? `${message} (erro ${code})` : message;
};

export const toastError = (e: unknown): void => {
  const { message, code } = errorInfo(e);
  toast.error(message, code ? { description: `Código do erro: ${code}` } : undefined);
};
