import { useEffect, useState, type ChangeEvent, type ComponentProps, type FormEvent, type ReactNode } from "react";
import { Building2, Facebook, KeyRound, Loader2, Settings2 } from "lucide-react";
import { toast } from "sonner";
import { toastError } from "@/lib/errors";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { cn } from "@/lib/utils";
import { runEmbeddedSignup } from "@/lib/facebook";
import { setActiveSession } from "@/stores/sessions";
import {
  createWabaSession,
  finishEmbeddedSignup,
  getWabaApp,
  type WabaApp,
  type WabaConfigInput,
} from "@/services/waba";

type Mode = "provider" | "own";

const empty: WabaConfigInput = {
  name: "",
  phone_number_id: "",
  access_token: "",
  waba_id: "",
  app_secret: "",
  verify_token: "",
  graph_version: "",
  forward_url: "",
};

const Field = ({
  id,
  label,
  hint,
  ...props
}: { id: string; label: string; hint?: string } & ComponentProps<typeof Input>) => (
  <div className="space-y-1.5">
    <Label htmlFor={id}>{label}</Label>
    <Input id={id} {...props} />
    {hint && <p className="text-xs text-muted-foreground">{hint}</p>}
  </div>
);

const ModeCard = ({
  active,
  onClick,
  icon,
  title,
  text,
}: {
  active: boolean;
  onClick: () => void;
  icon: ReactNode;
  title: string;
  text: string;
}) => (
  <button
    type="button"
    onClick={onClick}
    className={cn(
      "flex flex-1 flex-col gap-1 rounded-lg border p-3 text-left transition-colors",
      active ? "border-primary bg-primary/5" : "hover:bg-muted",
    )}
  >
    <span className="flex items-center gap-2 text-sm font-medium">
      {icon}
      {title}
    </span>
    <span className="text-xs text-muted-foreground">{text}</span>
  </button>
);

/**
 * New official-API session. Two ways:
 *  - "provider": the client's number joins through my Tech Provider app (Embedded Signup,
 *    or a token my platform already has). App secret and webhook are configured once.
 *  - "own": the client has their own Meta app; its token and app secret go here.
 */
export const WabaConnectDialog = ({
  open,
  onOpenChange,
  onCreated,
  onOpenProviderSettings,
  providerSettingsOpen = false,
}: {
  open: boolean;
  onOpenChange: (o: boolean) => void;
  onCreated?: () => void;
  onOpenProviderSettings?: () => void;
  /** Reload the app settings when the Tech Provider dialog closes. */
  providerSettingsOpen?: boolean;
}) => {
  const [mode, setMode] = useState<Mode>("provider");
  const [form, setForm] = useState<WabaConfigInput>(empty);
  const [pin, setPin] = useState("");
  const [busy, setBusy] = useState<string | null>(null);
  const [advanced, setAdvanced] = useState(false);
  const [app, setApp] = useState<WabaApp | null>(null);

  useEffect(() => {
    if (!open || providerSettingsOpen) return;
    getWabaApp()
      .then(setApp)
      .catch(() => setApp(null));
  }, [open, providerSettingsOpen]);

  const providerReady = !!app?.app_id && !!app?.has_app_secret;
  const signupReady = providerReady && !!app?.config_id;

  const set = (k: keyof WabaConfigInput) => (e: ChangeEvent<HTMLInputElement>) =>
    setForm((f) => ({ ...f, [k]: e.target.value }));

  const done = (id: string, warnings?: string[]) => {
    toast.success("Número da API oficial conectado.");
    for (const w of warnings ?? []) toast.warning(w);
    setActiveSession(id);
    setForm(empty);
    setPin("");
    onOpenChange(false);
    onCreated?.();
  };

  const embedded = async () => {
    if (!app) return;
    setBusy("signup");
    try {
      const r = await runEmbeddedSignup(app.app_id, app.config_id, app.graph_version);
      const res = await finishEmbeddedSignup({ ...r, name: form.name || "WhatsApp API", pin: pin || undefined });
      done(res.id, res.warnings);
    } catch (err) {
      toastError(err);
    } finally {
      setBusy(null);
    }
  };

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy("manual");
    try {
      const body: WabaConfigInput = { ...form, name: form.name || "WhatsApp API", app_mode: mode };
      if (mode === "provider") body.app_secret = "";
      const { id } = await createWabaSession(body);
      done(id);
    } catch (err) {
      toastError(err);
    } finally {
      setBusy(null);
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[92vh] w-[95vw] overflow-y-auto sm:max-w-5xl">
        <form onSubmit={submit} className="space-y-4">
          <DialogHeader>
            <DialogTitle>Nova sessão · API oficial (WABA)</DialogTitle>
            <DialogDescription>
              Conecte um número da API oficial do WhatsApp Business (Cloud API). O token é validado na Graph API
              antes de a sessão ser salva.
            </DialogDescription>
          </DialogHeader>

          <div className="flex flex-col gap-2 sm:flex-row">
            <ModeCard
              active={mode === "provider"}
              onClick={() => setMode("provider")}
              icon={<Building2 className="h-4 w-4" />}
              title="Meu app (Tech Provider)"
              text="O número do cliente entra pelo seu app. App secret e webhook são compartilhados."
            />
            <ModeCard
              active={mode === "own"}
              onClick={() => setMode("own")}
              icon={<KeyRound className="h-4 w-4" />}
              title="App próprio do cliente"
              text="O cliente tem o próprio app na Meta: use o token e o app secret dele."
            />
          </div>

          <Field id="waba-name" label="Nome da sessão" placeholder="Cliente / atendimento" value={form.name} onChange={set("name")} />

          {mode === "provider" && (
            <div className="space-y-4 rounded-lg border p-4">
              {!providerReady && (
                <div className="flex items-center justify-between gap-2 text-sm">
                  <span className="text-amber-600">Configure primeiro o seu app de Tech Provider (App ID e App secret).</span>
                  <Button type="button" size="sm" variant="outline" onClick={onOpenProviderSettings}>
                    <Settings2 className="h-4 w-4" />
                    Configurar
                  </Button>
                </div>
              )}

              <div className="grid gap-6 md:grid-cols-2">
              <div className="space-y-2">
                <p className="text-sm font-medium">Opção A · Embedded Signup (cadastro incorporado)</p>
                <p className="text-xs text-muted-foreground">
                  O cliente entra com o Facebook, escolhe a conta do WhatsApp Business e o número, e o WaCalls recebe
                  um token para ele através do seu app.
                </p>
                <Field
                  id="waba-pin"
                  label="PIN de duas etapas (opcional)"
                  placeholder="6 dígitos, para registrar um número novo na Cloud API"
                  value={pin}
                  onChange={(e) => setPin(e.target.value)}
                  inputMode="numeric"
                />
                <Button type="button" className="w-full" disabled={!signupReady || !!busy} onClick={embedded}>
                  {busy === "signup" ? <Loader2 className="h-4 w-4 animate-spin" /> : <Facebook className="h-4 w-4" />}
                  Conectar com o Facebook
                </Button>
                {providerReady && !app?.config_id && (
                  <p className="text-xs text-muted-foreground">Informe o ID de configuração do Embedded Signup nas configurações para habilitar.</p>
                )}
              </div>

              <div className="space-y-3 border-t pt-4 md:border-l md:border-t-0 md:pl-6 md:pt-0">
                <p className="text-sm font-medium">Opção B · Número já integrado</p>
                <p className="text-xs text-muted-foreground">
                  Cole o Phone number ID e o token que a sua plataforma já tem para este cliente.
                </p>
                <Field id="p-pnid" label="ID do número (Phone number ID)" value={form.phone_number_id} onChange={set("phone_number_id")} />
                <Field
                  id="p-token"
                  label="Token de acesso"
                  type="password"
                  autoComplete="off"
                  value={form.access_token}
                  onChange={set("access_token")}
                  hint="Token de integração do cliente, ou o seu token de usuário do sistema com acesso à WABA dele."
                />
                <Field id="p-waba" label="ID da conta WhatsApp (WABA ID)" value={form.waba_id} onChange={set("waba_id")} />
              </div>
              </div>
            </div>
          )}

          {mode === "own" && (
            <div className="grid gap-4 md:grid-cols-2">
              <Field
                id="waba-pnid"
                label="ID do número (Phone number ID)"
                required
                placeholder="123456789012345"
                value={form.phone_number_id}
                onChange={set("phone_number_id")}
                hint="App na Meta → WhatsApp → Configuração da API → Phone number ID."
              />
              <Field
                id="waba-token"
                label="Token de acesso"
                required
                type="password"
                autoComplete="off"
                placeholder="EAAG…"
                value={form.access_token}
                onChange={set("access_token")}
                hint="Token de usuário do sistema com whatsapp_business_messaging (e whatsapp_business_management)."
              />
              <Field
                id="waba-secret"
                label="App secret (recomendado)"
                type="password"
                autoComplete="off"
                value={form.app_secret}
                onChange={set("app_secret")}
                hint="Configurações do app → Básico → Chave secreta. Valida a assinatura X-Hub-Signature-256 dos webhooks."
              />
              <Field id="waba-id" label="ID da conta WhatsApp (WABA ID)" value={form.waba_id} onChange={set("waba_id")} />
            </div>
          )}

          <button
            type="button"
            className="text-xs font-medium text-primary underline-offset-2 hover:underline"
            onClick={() => setAdvanced((v) => !v)}
          >
            {advanced ? "Ocultar opções avançadas" : "Mostrar opções avançadas"}
          </button>

          {advanced && (
            <div className="grid gap-4 md:grid-cols-3">
              <Field
                id="waba-verify"
                label="Token de verificação da sessão"
                value={form.verify_token}
                onChange={set("verify_token")}
                hint="Deixe vazio para gerar um. Usado na URL de webhook própria desta sessão e como X-WaCalls-Token."
              />
              <Field id="waba-version" label="Versão da Graph API" placeholder="v23.0" value={form.graph_version} onChange={set("graph_version")} />
              <Field
                id="waba-forward"
                label="Repassar webhooks para (opcional)"
                placeholder="https://seu-sistema.exemplo.com/webhook"
                value={form.forward_url}
                onChange={set("forward_url")}
                hint="Repassa cada evento da Meta (com a assinatura) para outro sistema."
              />
            </div>
          )}

          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              Cancelar
            </Button>
            <Button
              type="submit"
              disabled={!!busy || !form.phone_number_id || !form.access_token || (mode === "provider" && !providerReady)}
            >
              {busy === "manual" && <Loader2 className="h-4 w-4 animate-spin" />}
              Conectar com token
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
};
