import { useEffect, useState } from "react";
import { Check, ChevronDown, ChevronUp, CircleHelp, Copy, Eye, EyeOff, Loader2, PhoneCall, RefreshCw, Save, ShieldCheck, Unplug } from "lucide-react";
import { toast } from "sonner";
import { errorText, toastError } from "@/lib/errors";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  disableWabaSip,
  getCallPermission,
  getWabaSession,
  getWabaSip,
  getWebhookRoute,
  sendPermissionRequest,
  setWabaCalling,
  setWebhookOverride,
  subscribeWabaApp,
  updateWabaSession,
  type SipSettings,
  type WabaConfig,
  type WebhookRoute,
} from "@/services/waba";
import type { SessionInfo } from "@/types/session";
import { getApiBase } from "@/lib/auth";
import { cn } from "@/lib/utils";

const copy = (text: string) => {
  void navigator.clipboard.writeText(text).then(
    () => toast.success("Copiado"),
    () => toast.error("Falha ao copiar"),
  );
};

const HelpTip = ({ text }: { text: string }) => (
  <Tooltip>
    <TooltipTrigger asChild>
      <button
        type="button"
        className="inline-flex h-8 w-6 items-center justify-center text-muted-foreground hover:text-foreground"
        aria-label="O que este botão faz?"
      >
        <CircleHelp className="h-4 w-4" />
      </button>
    </TooltipTrigger>
    <TooltipContent className="max-w-xs leading-relaxed">{text}</TooltipContent>
  </Tooltip>
);

const sipServers = (sip: SipSettings): string =>
  sip.servers.map((s) => (s.port ? `${s.hostname}:${s.port}` : s.hostname)).join(", ") || "servidor não informado pela Meta";

const permLabels: Record<string, string> = {
  no_permission: "Sem permissão de ligação",
  temporary: "Permissão temporária",
  permanent: "Permissão permanente",
};

type Confirm = { title: string; description: string; confirmLabel: string; action: () => void };

/** Value with a copy button; a secret one stays hidden until the eye is clicked. */
const CopyRow = ({ label, value, secret }: { label: string; value: string; secret?: boolean }) => {
  const [shown, setShown] = useState(!secret);
  return (
    <div className="space-y-1">
      <p className="text-xs text-muted-foreground">{label}</p>
      <div className="flex items-center gap-2">
        <code className="min-w-0 flex-1 truncate rounded-md bg-muted px-2 py-1.5 text-xs">
          {shown ? value : "••••••••••••••••"}
        </code>
        {secret && (
          <Button
            type="button"
            variant="outline"
            size="icon"
            onClick={() => setShown((v) => !v)}
            aria-label={shown ? `Ocultar ${label}` : `Ver ${label}`}
          >
            {shown ? <EyeOff className="h-4 w-4" /> : <Eye className="h-4 w-4" />}
          </Button>
        )}
        <Button type="button" variant="outline" size="icon" onClick={() => copy(value)} aria-label={`Copiar ${label}`}>
          <Copy className="h-4 w-4" />
        </Button>
      </div>
    </div>
  );
};

/** Management panel for an official WhatsApp Cloud API (WABA) session. */
export const WabaPanel = ({ session }: { session: SessionInfo }) => {
  const [cfg, setCfg] = useState<WabaConfig | null>(null);
  const [open, setOpen] = useState(!session.paired);
  const [busy, setBusy] = useState<string | null>(null);
  const [edit, setEdit] = useState({ access_token: "", app_secret: "", forward_url: "", graph_version: "" });
  const [phone, setPhone] = useState("");
  const [permBody, setPermBody] = useState("Gostaríamos de te ligar sobre a sua solicitação.");
  const [perm, setPerm] = useState<string | null>(null);
  const [confirm, setConfirm] = useState<Confirm | null>(null);
  const [tab, setTab] = useState<"webhook" | "calling" | "permission" | "connection">("webhook");

  useEffect(() => {
    let alive = true;
    getWabaSession(session.id)
      .then((c) => {
        if (!alive) return;
        setCfg(c);
        setEdit({ access_token: "", app_secret: "", forward_url: c.forward_url, graph_version: c.graph_version });
      })
      .catch((e) => toastError(e));
    return () => {
      alive = false;
    };
  }, [session.id, session.state]);

  const [sip, setSip] = useState<SipSettings | null>(null);
  const [sipError, setSipError] = useState<string | null>(null);

  useEffect(() => {
    if (!open || tab !== "calling") return;
    let alive = true;
    setSip(null);
    setSipError(null);
    getWabaSip(session.id)
      .then((s) => alive && setSip(s))
      .catch((e) => alive && setSipError(errorText(e)));
    return () => {
      alive = false;
    };
  }, [open, tab, session.id, session.state]);

  const [route, setRoute] = useState<WebhookRoute | null>(null);
  const [routeError, setRouteError] = useState<string | null>(null);

  useEffect(() => {
    if (!open || tab !== "webhook") return;
    let alive = true;
    setRoute(null);
    setRouteError(null);
    getWebhookRoute(session.id)
      .then((r) => alive && setRoute(r))
      .catch((e) => alive && setRouteError(errorText(e)));
    return () => {
      alive = false;
    };
  }, [open, tab, session.id, session.state]);

  const loadRoute = async () => {
    try {
      setRoute(await getWebhookRoute(session.id));
      setRouteError(null);
    } catch (e) {
      setRoute(null);
      setRouteError(errorText(e));
    }
  };

  const loadSip = async (): Promise<SipSettings> => {
    const s = await getWabaSip(session.id);
    setSip(s);
    setSipError(null);
    return s;
  };

  // Reads the provider again right before asking, so the confirmation names the current one.
  const askDisableSip = () =>
    run("sip", async () => {
      const s = await loadSip();
      if (s.status !== "ENABLED") {
        if (s.key_exchange !== "SDES") {
          toast.info("Este número já está pronto para o WaCalls");
          return;
        }
        setConfirm({
          title: "Corrigir o formato do áudio deste número?",
          description: `${cfg?.display_phone || "Este número"} ainda usa o formato de áudio do provedor SIP (SDES), por isso as ligações caem. O número volta para o padrão da Meta (DTLS), que o WaCalls usa. Se for reativar o SIP um dia, confira com o provedor qual formato ele pede.`,
          confirmLabel: "Corrigir áudio",
          action: () =>
            run("sip", async () => {
              const after = await disableWabaSip(session.id);
              setSip(after);
              if (after.key_exchange === "SDES") toast.warning("A Meta ainda mostra o formato antigo. Atualize em alguns instantes.");
              else toast.success("Formato do áudio corrigido");
            }),
        });
        return;
      }
      setConfirm({
        title: "Desconectar o provedor SIP deste número?",
        description: `${cfg?.display_phone || "Este número"} está conectado a: ${sipServers(s)}. Ao desativar, as ligações por esse provedor param e o número passa a poder usar o WaCalls. O formato do áudio volta para o padrão da Meta (DTLS). Para voltar ao provedor, será preciso ativar o SIP de novo na Meta.`,
        confirmLabel: "Desativar SIP",
        action: () =>
          run("sip", async () => {
            const after = await disableWabaSip(session.id);
            setSip(after);
            if (after.status === "ENABLED") toast.warning("A Meta ainda mostra o SIP ativado. Atualize em alguns instantes.");
            else toast.success("SIP desativado neste número");
          }),
      });
    });

  const run = async (key: string, fn: () => Promise<void>) => {
    setBusy(key);
    try {
      await fn();
    } catch (e) {
      toastError(e);
    } finally {
      setBusy(null);
    }
  };

  const origin = (cfg?.public_url || getApiBase() || window.location.origin).replace(/\/$/, "");
  const webhookUrl = cfg ? `${origin}${cfg.webhook_path}` : "";
  const provider = cfg?.app_mode === "provider";
  const toWaCalls = !!route && route.url.startsWith(`${origin}/webhook/waba`);
  const usingOverride = toWaCalls && route?.source === "phone_number";
  const usingDefault = route?.source === "app";
  const routeLabel = !route
    ? ""
    : toWaCalls
      ? "WaCalls"
      : route.source === "app"
        ? "Padrão do app"
        : route.source === "waba"
          ? "Endereço da conta (WABA)"
          : "Outro endereço";

  return (
    <Card className="mx-auto max-w-3xl">
      <CardHeader className="cursor-pointer select-none" onClick={() => setOpen((v) => !v)}>
        <div className="flex items-center justify-between gap-3">
          <div className="min-w-0">
            <CardTitle className="flex items-center gap-2">
              API oficial (WABA)
              <Badge variant="outline">{provider ? "Meu app (Tech Provider)" : "App próprio do cliente"}</Badge>
            </CardTitle>
            <CardDescription className="truncate">
              {cfg ? `ID do número ${cfg.phone_number_id}${cfg.display_phone ? ` · ${cfg.display_phone}` : ""}` : "Carregando…"}
            </CardDescription>
          </div>
          {open ? <ChevronUp className="h-4 w-4" /> : <ChevronDown className="h-4 w-4" />}
        </div>
        {session.error && <p className="pt-2 text-sm text-destructive">{session.error}</p>}
      </CardHeader>

      {open && cfg && (
        <CardContent className="space-y-4">
          <div className="flex flex-wrap gap-1 border-b">
            {(
              [
                ["webhook", "Webhook"],
                ["calling", "Ligações"],
                ["permission", "Permissão de ligação"],
                ["connection", "Conexão"],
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
          {tab === "webhook" && (
          <section className="space-y-3">
            <div className="space-y-1 rounded-md border p-3">
              <div className="flex items-center justify-between gap-2">
                <div className="flex items-center gap-2 text-sm font-medium">
                  Webhook em uso agora
                  {route && <Badge variant={toWaCalls ? "success" : "outline"}>{routeLabel}</Badge>}
                </div>
                <Button
                  size="icon"
                  variant="ghost"
                  disabled={!!busy}
                  aria-label="Atualizar webhook em uso"
                  onClick={() => run("route", loadRoute)}
                >
                  <RefreshCw className="h-4 w-4" />
                </Button>
              </div>
              {routeError ? (
                <p className="text-xs text-destructive">{routeError}</p>
              ) : !route ? (
                <p className="text-xs text-muted-foreground">Consultando a Meta…</p>
              ) : (
                <>
                  <code className="block break-all text-xs text-muted-foreground">{route.url || "Nenhum endereço configurado"}</code>
                  {!toWaCalls && (
                    <p className="text-xs text-amber-600">
                      {route.source === "phone_number" && route.url.includes("/webhook/waba")
                        ? "Este número aponta para um endereço diferente do atual. Se o endereço do WaCalls mudou, redirecione de novo."
                        : "A Meta não envia os eventos direto para o WaCalls. As ligações só tocam aqui se esse endereço repassar os webhooks."}
                    </p>
                  )}
                </>
              )}
            </div>
            {provider ? (
              <>
                <p className="text-xs text-muted-foreground">
                  O WaCalls cuida só das ligações: ele não guarda nem mostra mensagens. Escolha quem recebe primeiro os
                  eventos deste número. A Meta não separa ligações de mensagens: os dois vão para o mesmo endereço.
                </p>
                <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
                  <div className="flex items-center">
                    <Button
                      size="sm"
                      variant={usingOverride ? "default" : "outline"}
                      aria-pressed={usingOverride}
                      disabled={!!busy}
                      onClick={() =>
                        setConfirm({
                          title: "Redirecionar webhooks deste número?",
                          description:
                            "A Meta passa a enviar tudo deste número (ligações e mensagens) para o WaCalls. Ele usa só as ligações e repassa cada evento para o endereço em “Repassar webhooks para”, se estiver preenchido. Atenção: se o WaCalls sair do ar, a sua plataforma (CRM) também para de receber as mensagens deste número.",
                          confirmLabel: "Redirecionar",
                          action: () =>
                            run("override", async () => {
                              const r = await setWebhookOverride(session.id);
                              toast.success(`Os webhooks deste número agora vão para ${r.callback_url}`);
                              await loadRoute();
                            }),
                        })
                      }
                    >
                      {busy === "override" ? <Loader2 className="h-4 w-4 animate-spin" /> : usingOverride && <Check className="h-4 w-4" />}
                      Redirecionar webhooks deste número para o WaCalls{usingOverride && " (em uso)"}
                    </Button>
                    <HelpTip text="O WaCalls recebe primeiro e repassa para a sua plataforma (CRM). As ligações tocam aqui sem mudar nada no CRM, mas, se o WaCalls cair, o CRM deixa de receber as mensagens deste número." />
                  </div>
                  <div className="flex items-center">
                    <Button
                      size="sm"
                      variant={usingDefault ? "default" : "outline"}
                      aria-pressed={usingDefault}
                      disabled={!!busy}
                      onClick={() =>
                        setConfirm({
                          title: "Voltar ao webhook padrão do app?",
                          description:
                            "Tudo deste número (mensagens e ligações) volta a ir direto para a URL do seu app na Meta, normalmente a sua plataforma (CRM), mesmo que o WaCalls esteja fora do ar. As ligações só continuam tocando no WaCalls se a sua plataforma repassar os eventos de ligação para ele. Sem esse repasse, elas param de tocar aqui.",
                          confirmLabel: "Usar padrão do app",
                          action: () =>
                            run("unoverride", async () => {
                              await setWebhookOverride(session.id, true);
                              toast.success("Número voltou para o webhook padrão do app");
                              await loadRoute();
                            }),
                        })
                      }
                    >
                      {busy === "unoverride" ? <Loader2 className="h-4 w-4 animate-spin" /> : usingDefault && <Check className="h-4 w-4" />}
                      Usar padrão do app{usingDefault && " (em uso)"}
                    </Button>
                    <HelpTip text="A sua plataforma (CRM) recebe primeiro, e as mensagens não dependem do WaCalls. Para as ligações continuarem tocando aqui, a plataforma precisa repassar os eventos de ligação para o WaCalls." />
                  </div>
                  <div className="flex items-center">
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={!!busy || !cfg.waba_id}
                      onClick={() =>
                        setConfirm({
                          title: "Inscrever o seu app nesta WABA?",
                          description:
                            "Inscreve o seu app de Tech Provider na conta do WhatsApp Business deste número, para a Meta enviar os webhooks dela ao seu app. Se já estiver inscrito, nada muda.",
                          confirmLabel: "Inscrever",
                          action: () =>
                            run("subscribe", async () => {
                              await subscribeWabaApp(session.id);
                              toast.success("App inscrito nos webhooks desta WABA");
                            }),
                        })
                      }
                    >
                      {busy === "subscribe" && <Loader2 className="h-4 w-4 animate-spin" />}
                      Inscrever app na WABA
                    </Button>
                    <HelpTip
                      text={
                        cfg.waba_id
                          ? "Inscreve o seu app na conta do WhatsApp Business do cliente. Sem isso, a Meta não envia nenhum webhook dessa conta. O Embedded Signup faz isso sozinho; com token colado, clique uma vez. Repetir não causa problema."
                          : "Precisa do WABA ID: preencha na aba Conexão para habilitar este botão."
                      }
                    />
                  </div>
                </div>
                <CopyRow label="URL de callback própria deste número" value={webhookUrl} />
                <CopyRow label="Token de verificação / X-WaCalls-Token" value={cfg.verify_token} secret />
                {!cfg.has_app_secret && (
                  <p className="text-xs text-amber-600">O app de Tech Provider não tem app secret: as assinaturas não são verificadas.</p>
                )}
              </>
            ) : (
              <>
                <p className="text-xs text-muted-foreground">
                  No painel do app do cliente na Meta → WhatsApp → Configuração, informe esta URL de callback e o token de
                  verificação e assine o campo <code>calls</code> (e <code>messages</code> para as respostas de permissão).
                  Se outro sistema já recebe os webhooks, informe-o em “Repassar webhooks para” abaixo, ou faça ele enviar
                  o payload original para cá com o header <code>X-WaCalls-Token</code>.
                </p>
                <CopyRow label="URL de callback (este número)" value={webhookUrl} />
                <CopyRow label="URL de callback (todos os números, separados por phone_number_id)" value={`${origin}/webhook/waba`} />
                <CopyRow label="Token de verificação / X-WaCalls-Token" value={cfg.verify_token} secret />
                {!cfg.has_app_secret && (
                  <p className="text-xs text-amber-600">
                    Sem app secret: webhooks sem assinatura são aceitos. Informe-o para validar as assinaturas da Meta.
                  </p>
                )}
              </>
            )}
          </section>
          )}

          {tab === "calling" && (
          <section className="space-y-3">
            <div className="flex flex-wrap gap-2">
              <Button
                size="sm"
                disabled={!!busy}
                onClick={() =>
                  setConfirm({
                    title: "Ativar ligações neste número?",
                    description: `${cfg.display_phone || "Este número"} passa a poder fazer e receber ligações pelo WhatsApp. Os clientes podem ver o botão de ligar na conversa.`,
                    confirmLabel: "Ativar ligações",
                    action: () =>
                      run("enable", async () => {
                        await setWabaCalling(session.id, true);
                        toast.success("Ligações ativadas no número");
                      }),
                  })
                }
              >
                {busy === "enable" ? <Loader2 className="h-4 w-4 animate-spin" /> : <PhoneCall className="h-4 w-4" />}
                Ativar ligações
              </Button>
              <Button
                size="sm"
                variant="outline"
                disabled={!!busy}
                onClick={() =>
                  setConfirm({
                    title: "Desativar ligações neste número?",
                    description: `${cfg.display_phone || "Este número"} deixa de fazer e receber ligações pelo WhatsApp, no WaCalls e em qualquer outro provedor. As mensagens continuam funcionando. Você pode ativar de novo quando quiser.`,
                    confirmLabel: "Desativar ligações",
                    action: () =>
                      run("disable", async () => {
                        await setWabaCalling(session.id, false);
                        toast.success("Ligações desativadas no número");
                      }),
                  })
                }
              >
                {busy === "disable" && <Loader2 className="h-4 w-4 animate-spin" />}
                Desativar ligações
              </Button>
            </div>
            <div className="space-y-2 rounded-md border p-3">
              <div className="flex items-center justify-between gap-2">
                <div className="flex items-center gap-1 text-sm font-medium">
                  Provedor conectado por SIP
                  <HelpTip text="Outro provedor de telefonia pode receber as ligações deste número por SIP. Enquanto ele estiver conectado, a Meta não deixa o WaCalls ligar por este número." />
                  {sip && (
                    <Badge variant={sip.status === "ENABLED" ? "destructive" : "success"}>
                      {sip.status === "ENABLED" ? "Conectado" : "Desativado"}
                    </Badge>
                  )}
                </div>
                <Button
                  size="icon"
                  variant="ghost"
                  disabled={!!busy}
                  aria-label="Atualizar provedor SIP"
                  onClick={() => run("sip", async () => void (await loadSip()))}
                >
                  <RefreshCw className="h-4 w-4" />
                </Button>
              </div>
              {sip && !sipError && (
                <div className="flex items-center gap-1 text-sm">
                  Formato do áudio
                  <HelpTip text="O WaCalls só funciona com DTLS, o padrão da Meta. SDES é usado por provedores SIP: com ele, as ligações caem e não tocam aqui." />
                  <Badge variant={sip.key_exchange === "DTLS" ? "success" : "destructive"}>
                    {sip.key_exchange === "DTLS" ? "DTLS · compatível" : `${sip.key_exchange} · não funciona no WaCalls`}
                  </Badge>
                </div>
              )}
              {sipError ? (
                <p className="text-xs text-destructive">{sipError}</p>
              ) : !sip ? (
                <p className="text-xs text-muted-foreground">Consultando a Meta…</p>
              ) : sip.status === "ENABLED" ? (
                <>
                  <p className="text-sm">
                    As ligações deste número vão para <code className="break-all">{sipServers(sip)}</code>
                  </p>
                  <Button size="sm" variant="destructive" disabled={!!busy} onClick={askDisableSip}>
                    {busy === "sip" ? <Loader2 className="h-4 w-4 animate-spin" /> : <Unplug className="h-4 w-4" />}
                    Desativar SIP
                  </Button>
                </>
              ) : sip.key_exchange === "SDES" ? (
                <>
                  <p className="text-sm text-amber-600">
                    O SIP está desativado, mas o número ainda usa o formato de áudio do provedor (SDES). Com ele, as
                    ligações caem e não tocam no WaCalls.
                  </p>
                  <Button size="sm" disabled={!!busy} onClick={askDisableSip}>
                    {busy === "sip" && <Loader2 className="h-4 w-4 animate-spin" />}
                    Corrigir formato do áudio
                  </Button>
                </>
              ) : (
                <p className="text-xs text-muted-foreground">
                  Nenhum provedor está usando este número por SIP.
                  {sip.servers.length > 0 && ` Último cadastrado: ${sipServers(sip)}.`}
                </p>
              )}
            </div>
          </section>
          )}

          {tab === "permission" && (
          <section className="space-y-3">
            <p className="text-xs text-muted-foreground">
              Para ligar para um cliente, ele precisa dar permissão antes. O pedido vai como mensagem interativa do
              WhatsApp e só funciona dentro da janela de atendimento de 24h aberta.
            </p>
            <div className="flex flex-wrap gap-2">
              <Input
                className="min-w-[180px] flex-1"
                placeholder="+55 11 99999 9999"
                value={phone}
                onChange={(e) => {
                  setPhone(e.target.value);
                  setPerm(null);
                }}
                inputMode="tel"
              />
              <Button
                size="sm"
                variant="outline"
                disabled={!!busy || !phone.trim()}
                onClick={() =>
                  run("check", async () => {
                    const r = await getCallPermission(session.id, phone);
                    setPerm(r.permission?.status ?? "unknown");
                  })
                }
              >
                {busy === "check" ? <Loader2 className="h-4 w-4 animate-spin" /> : <ShieldCheck className="h-4 w-4" />}
                Verificar
              </Button>
            </div>
            <Input value={permBody} onChange={(e) => setPermBody(e.target.value)} placeholder="Texto da mensagem" />
            <div className="flex items-center gap-3">
              <Button
                size="sm"
                disabled={!!busy || !phone.trim()}
                onClick={() =>
                  run("request", async () => {
                    const r = await sendPermissionRequest(session.id, phone, permBody);
                    if (r.already_permitted) {
                      setPerm("permanent");
                      toast.info("Este cliente já deu permissão de ligação. Pode ligar direto pelo discador.");
                    } else toast.success("Pedido de permissão enviado");
                  })
                }
              >
                {busy === "request" && <Loader2 className="h-4 w-4 animate-spin" />}
                Enviar pedido de permissão
              </Button>
              {perm && (
                <Badge variant={perm === "no_permission" ? "destructive" : "success"}>{permLabels[perm] ?? `Permissão: ${perm}`}</Badge>
              )}
            </div>
          </section>
          )}

          {tab === "connection" && (
          <section className="space-y-3">
            <div className="grid gap-3 sm:grid-cols-2">
              <div className="space-y-1.5">
                <Label htmlFor="w-token">Token de acesso ({cfg.access_token})</Label>
                <Input
                  id="w-token"
                  type="password"
                  autoComplete="off"
                  placeholder="Deixe vazio para manter"
                  value={edit.access_token}
                  onChange={(e) => setEdit((x) => ({ ...x, access_token: e.target.value }))}
                />
              </div>
              <div className={provider ? "hidden" : "space-y-1.5"}>
                <Label htmlFor="w-secret">App secret {cfg.app_secret ? `(${cfg.app_secret})` : ""}</Label>
                <Input
                  id="w-secret"
                  type="password"
                  autoComplete="off"
                  placeholder="Deixe vazio para manter"
                  value={edit.app_secret}
                  onChange={(e) => setEdit((x) => ({ ...x, app_secret: e.target.value }))}
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="w-forward">Repassar webhooks para</Label>
                <Input
                  id="w-forward"
                  placeholder="https://…"
                  value={edit.forward_url}
                  onChange={(e) => setEdit((x) => ({ ...x, forward_url: e.target.value }))}
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="w-version">Versão da Graph API</Label>
                <Input
                  id="w-version"
                  value={edit.graph_version}
                  onChange={(e) => setEdit((x) => ({ ...x, graph_version: e.target.value }))}
                />
              </div>
            </div>
            <Button
              size="sm"
              variant="outline"
              disabled={!!busy}
              onClick={() =>
                run("save", async () => {
                  const c = await updateWabaSession(session.id, {
                    name: cfg.name,
                    phone_number_id: cfg.phone_number_id,
                    waba_id: cfg.waba_id,
                    verify_token: cfg.verify_token,
                    ...edit,
                  });
                  setCfg(c);
                  setEdit((x) => ({ ...x, access_token: "", app_secret: "" }));
                  toast.success("Salvo e token validado");
                })
              }
            >
              {busy === "save" ? <Loader2 className="h-4 w-4 animate-spin" /> : <Save className="h-4 w-4" />}
              Salvar
            </Button>
          </section>
          )}
        </CardContent>
      )}
      <Dialog open={!!confirm} onOpenChange={(o) => !o && setConfirm(null)}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>{confirm?.title}</DialogTitle>
            <DialogDescription className="leading-relaxed">{confirm?.description}</DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" onClick={() => setConfirm(null)}>
              Cancelar
            </Button>
            <Button
              onClick={() => {
                const c = confirm;
                setConfirm(null);
                c?.action();
              }}
            >
              {confirm?.confirmLabel}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </Card>
  );
};
