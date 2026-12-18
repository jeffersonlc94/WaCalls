import { useEffect, useState, type FormEvent } from "react";
import { Copy, Loader2 } from "lucide-react";
import { toast } from "sonner";
import { toastError } from "@/lib/errors";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { getWabaApp, saveWabaApp, type WabaApp } from "@/services/waba";
import { getApiBase } from "@/lib/auth";
import { cn } from "@/lib/utils";

type Form = {
  app_id: string;
  app_secret: string;
  config_id: string;
  verify_token: string;
  graph_version: string;
  forward_url: string;
  public_url: string;
};

const blank: Form = {
  app_id: "",
  app_secret: "",
  config_id: "",
  verify_token: "",
  graph_version: "",
  forward_url: "",
  public_url: "",
};

const copy = (v: string) => void navigator.clipboard.writeText(v).then(() => toast.success("Copiado"));

/** One-time settings of my Meta Tech Provider app, shared by every "provider" session. */
export const TechProviderDialog = ({ open, onOpenChange }: { open: boolean; onOpenChange: (o: boolean) => void }) => {
  const [app, setApp] = useState<WabaApp | null>(null);
  const [form, setForm] = useState<Form>(blank);
  const [busy, setBusy] = useState(false);
  const [tab, setTab] = useState<"app" | "signup" | "webhook">("app");

  useEffect(() => {
    if (!open) return;
    getWabaApp()
      .then((a) => {
        setApp(a);
        setForm({ ...a, app_secret: "" });
      })
      .catch((e) => toastError(e));
  }, [open]);

  const field = (k: keyof Form, label: string, hint?: string, extra: Record<string, unknown> = {}) => (
    <div className="space-y-1.5">
      <Label htmlFor={`tp-${k}`}>{label}</Label>
      <Input
        id={`tp-${k}`}
        value={form[k]}
        onChange={(e) => setForm((f) => ({ ...f, [k]: e.target.value }))}
        {...extra}
      />
      {hint && <p className="text-xs text-muted-foreground">{hint}</p>}
    </div>
  );

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    try {
      const a = await saveWabaApp(form);
      setApp(a);
      setForm({ ...a, app_secret: "" });
      toast.success("App de Tech Provider salvo");
    } catch (err) {
      toastError(err);
    } finally {
      setBusy(false);
    }
  };

  const base = (form.public_url || getApiBase() || window.location.origin).replace(/\/$/, "");
  const callback = `${base}/webhook/waba`;

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[92vh] w-[95vw] overflow-y-auto sm:max-w-2xl">
        <form onSubmit={submit} className="space-y-4">
          <DialogHeader>
            <DialogTitle>Meu app (Tech Provider)</DialogTitle>
            <DialogDescription>
              O seu app na Meta, usado pelos clientes que se conectam através de você. Configure uma vez.
            </DialogDescription>
          </DialogHeader>

          <div className="flex flex-wrap gap-1 border-b">
            {(
              [
                ["app", "App"],
                ["signup", "Embedded Signup"],
                ["webhook", "Webhook"],
              ] as const
            ).map(([key, label]) => (
              <button
                key={key}
                type="button"
                onClick={() => setTab(key)}
                className={cn(
                  "-mb-px border-b-2 px-3 py-2 text-sm font-medium transition-colors",
                  tab === key
                    ? "border-primary text-foreground"
                    : "border-transparent text-muted-foreground hover:text-foreground",
                )}
              >
                {label}
              </button>
            ))}
          </div>

          <div className="min-h-[220px]">
            {tab === "app" && (
              <div className="grid gap-4 sm:grid-cols-2">
                {field("app_id", "App ID", "developers.facebook.com → seu app → Configurações do app → Básico.")}
                {field(
                  "app_secret",
                  `App secret${app?.has_app_secret ? ` (salvo: ${app.app_secret})` : ""}`,
                  "Mesma página → Chave secreta do aplicativo → Mostrar. Vazio mantém a salva.",
                  { type: "password", autoComplete: "off", placeholder: app?.has_app_secret ? "Deixe vazio para manter" : "" },
                )}
                {field("graph_version", "Versão da Graph API", "Igual à do seu app, ex.: v24.0.", { placeholder: "v24.0" })}
              </div>
            )}

            {tab === "signup" && (
              <div className="space-y-4">
                {field(
                  "config_id",
                  "ID de configuração do Embedded Signup",
                  "Login do Facebook para Empresas → Configurações → configuração do WhatsApp Embedded Signup.",
                )}
                <p className="rounded-lg border bg-muted/30 p-3 text-xs text-muted-foreground">
                  Para o botão “Conectar com o Facebook” funcionar, esta página precisa estar num endereço HTTPS e o domínio
                  dela precisa estar em “Domínios permitidos para o SDK do JavaScript”, nas configurações do Login do
                  Facebook do seu app.
                </p>
              </div>
            )}

            {tab === "webhook" && (
              <div className="space-y-4">
                <div className="grid gap-4 sm:grid-cols-2">
                  {field("public_url", "URL pública do WaCalls", "HTTPS que a Meta alcança (túnel ou domínio).", {
                    placeholder: "https://…",
                  })}
                  {field("verify_token", "Token de verificação do webhook", "Vazio = gerar um novo.")}
                </div>
                {field(
                  "forward_url",
                  "Repassar webhooks para (sua plataforma)",
                  "Cada evento recebido pelo WaCalls é repassado para cá com a assinatura original, inclusive de clientes sem sessão no WaCalls.",
                  { placeholder: "https://sua-plataforma.exemplo.com/webhook" },
                )}
                {app?.verify_token && (
                  <div className="space-y-2 rounded-lg border bg-muted/30 p-3 text-xs">
                    <p className="font-medium">Para colar na Meta (WhatsApp → Configuração)</p>
                    <p className="text-muted-foreground">
                      Use se quiser receber todos os clientes no WaCalls. Para um número só, use “Redirecionar webhooks deste
                      número” no painel da sessão.
                    </p>
                    <div className="flex items-center gap-2">
                      <span className="w-10 shrink-0 text-muted-foreground">URL</span>
                      <code className="min-w-0 flex-1 truncate rounded bg-muted px-2 py-1">{callback}</code>
                      <Button type="button" variant="outline" size="icon" onClick={() => copy(callback)} aria-label="Copiar URL">
                        <Copy className="h-4 w-4" />
                      </Button>
                    </div>
                    <div className="flex items-center gap-2">
                      <span className="w-10 shrink-0 text-muted-foreground">Token</span>
                      <code className="min-w-0 flex-1 truncate rounded bg-muted px-2 py-1">{app.verify_token}</code>
                      <Button type="button" variant="outline" size="icon" onClick={() => copy(app.verify_token)} aria-label="Copiar token">
                        <Copy className="h-4 w-4" />
                      </Button>
                    </div>
                  </div>
                )}
              </div>
            )}
          </div>

          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              Fechar
            </Button>
            <Button type="submit" disabled={busy}>
              {busy && <Loader2 className="h-4 w-4 animate-spin" />}
              Salvar
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
};
