import { useState } from "react";
import { useParams } from "@tanstack/react-router";
import { useTranslation, Trans } from "react-i18next";
import {
  Cloud,
  CloudOff,
  ExternalLink,
  Globe,
  MoreHorizontal,
  Pencil,
  Plus,
  Rocket,
  Trash2,
  Unlink,
} from "lucide-react";
import { type CaddyDnsRecord, type CaddyDnsState, type CaddyPublishResult } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { StatusText } from "@/ui/badge";
import { Button } from "@/ui/button";
import { Card, CardBody, CardHeader } from "@/ui/card";
import { ConfirmDialog } from "@/ui/confirm";
import { Dialog, DialogContent } from "@/ui/dialog";
import { Dropdown, DropdownContent, DropdownItem, DropdownSeparator, DropdownTrigger } from "@/ui/dropdown";
import { Field } from "@/ui/field";
import { Input, PasswordInput } from "@/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/ui/select";
import { Switch } from "@/ui/switch";
import { PageLoader } from "@/ui/misc";
import { EmptyState, ErrorState } from "@/ui/states";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { Tooltip } from "@/ui/tooltip";
import { useToast } from "@/ui/toast";
import {
  caddyResource,
  useCaddyDns,
  useCaddyLive,
  useCaddyPublish,
  useCfLink,
  useCfUnlink,
  useDnsCreate,
  useDnsDelete,
  useDnsUpdate,
} from "./shared";

/**
 * CaddyDnsPage is the Cloudflare half of the reverse-proxy workflow: the
 * linked zone's records matched against Caddy sites, record management, and
 * the one-shot "publish" (DNS record + Caddy site together). Unlinked, it
 * renders the guided linking card.
 */
export function CaddyDnsPage() {
  const { instanceId } = useParams({ from: "/shell/caddy/$instanceId/dns" });
  const { can } = useAuth();
  const dns = useCaddyDns(instanceId);
  useCaddyLive(instanceId);

  const canControl = can(caddyResource(instanceId), "control");
  const canConfigure = can(caddyResource(instanceId), "configure");

  if (dns.isLoading) return <PageLoader />;
  if (dns.isError) {
    return (
      <Card>
        <ErrorState error={dns.error} onRetry={() => void dns.refetch()} />
      </Card>
    );
  }
  if (!dns.data!.linked) {
    return <CfLinkCard instanceId={instanceId} canConfigure={canConfigure} />;
  }
  return <DnsBoard instanceId={instanceId} state={dns.data!.state!} canControl={canControl} canConfigure={canConfigure} />;
}

// ---- linking -------------------------------------------------------------------

function CfLinkCard({ instanceId, canConfigure }: { instanceId: string; canConfigure: boolean }) {
  const { t } = useTranslation();
  return (
    <Card>
      <CardHeader title={t("caddy.dns.link.title")} description={t("caddy.dns.link.body")} />
      <CardBody>
        {canConfigure ? (
          <div className="max-w-xl">
            <CfLinkForm instanceId={instanceId} />
          </div>
        ) : (
          <p className="text-fg-muted text-sm">{t("caddy.dns.link.noPermission")}</p>
        )}
      </CardBody>
    </Card>
  );
}

/** The link flow: paste token → verify (zones come back) → pick zone, set the
 * default target and proxied mode → link. Also reused for re-configuration. */
function CfLinkForm({
  instanceId,
  initial,
  onDone,
}: {
  instanceId: string;
  initial?: { zoneName: string; recordContent: string; proxied: boolean };
  onDone?: () => void;
}) {
  const { t } = useTranslation();
  const linkMut = useCfLink(instanceId);
  const toast = useToast();
  const [token, setToken] = useState("");
  const [zones, setZones] = useState<{ id: string; name: string }[] | null>(null);
  const [zoneId, setZoneId] = useState("");
  const [content, setContent] = useState(initial?.recordContent ?? "");
  const [proxied, setProxied] = useState(initial?.proxied ?? false);
  const reconfiguring = Boolean(initial);

  const submit = () => {
    linkMut.mutate(
      {
        token: token.trim() || undefined,
        zoneId: zoneId || undefined,
        recordContent: content.trim(),
        proxied,
      },
      {
        onSuccess: (res) => {
          if (!res.linked && res.zones) {
            setZones(res.zones);
            if (res.zones.length > 0) setZoneId(res.zones[0].id);
            return;
          }
          toast("success", t("caddy.dns.link.linked", { zone: res.zoneName ?? "" }));
          onDone?.();
        },
        onError: (e) => toast("error", t("caddy.dns.link.failed"), String(e)),
      },
    );
  };

  return (
    <div className="space-y-4">
      <Field
        label={t("caddy.dns.link.token")}
        hint={reconfiguring ? t("caddy.dns.link.tokenKeep") : t("caddy.dns.link.tokenHint")}
      >
        {(p) => (
          <PasswordInput
            {...p}
            className="font-mono text-xs"
            value={token}
            onChange={(e) => setToken(e.target.value)}
            placeholder={reconfiguring ? "••••••••" : ""}
          />
        )}
      </Field>
      {!reconfiguring && (
        <p className="text-fg-muted text-xs">
          <Trans
            i18nKey="caddy.dns.link.tokenHowTo"
            components={{
              a: (
                <a
                  href="https://dash.cloudflare.com/profile/api-tokens"
                  target="_blank"
                  rel="noopener noreferrer"
                  className="text-accent hover:underline"
                />
              ),
            }}
          />
          <ExternalLink className="ml-1 inline size-4 align-text-bottom" aria-hidden />
        </p>
      )}
      {zones && zones.length > 0 && (
        <Field label={t("caddy.dns.link.zone")} hint={t("caddy.dns.link.zoneHint")}>
          {(p) => (
            <Select value={zoneId} onValueChange={setZoneId}>
              <SelectTrigger id={p.id}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {zones.map((z) => (
                  <SelectItem key={z.id} value={z.id}>
                    {z.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          )}
        </Field>
      )}
      <Field label={t("caddy.dns.link.content")} hint={t("caddy.dns.link.contentHint")}>
        {(p) => <Input {...p} placeholder="192.168.1.10" value={content} onChange={(e) => setContent(e.target.value)} />}
      </Field>
      <SwitchRow
        label={t("caddy.dns.link.proxied")}
        hint={t("caddy.dns.link.proxiedHint")}
        checked={proxied}
        onChange={setProxied}
      />
      <div className="flex justify-end">
        <Button variant="primary" loading={linkMut.isPending} onClick={submit} disabled={!reconfiguring && !token.trim() && !zones}>
          {zones ? t("caddy.dns.link.confirm") : reconfiguring ? t("common.save") : t("caddy.dns.link.verify")}
        </Button>
      </div>
    </div>
  );
}

// ---- the linked board ------------------------------------------------------------

function DnsBoard({
  instanceId,
  state,
  canControl,
  canConfigure,
}: {
  instanceId: string;
  state: CaddyDnsState;
  canControl: boolean;
  canConfigure: boolean;
}) {
  const { t } = useTranslation();
  const unlink = useCfUnlink(instanceId);
  const del = useDnsDelete(instanceId);
  const toast = useToast();
  const [publish, setPublish] = useState<{ name?: string; createDns?: boolean } | null>(null);
  const [record, setRecord] = useState<{ edit?: CaddyDnsRecord; presetName?: string } | null>(null);
  const [deleting, setDeleting] = useState<CaddyDnsRecord | null>(null);
  const [confirmUnlink, setConfirmUnlink] = useState(false);
  const [settingsOpen, setSettingsOpen] = useState(false);

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <span className="text-fg flex items-center gap-1.5 text-sm font-medium">
          <Globe className="text-fg-subtle size-4" aria-hidden />
          {state.zoneName}
        </span>
        {state.recordContent && (
          <span className="text-fg-muted text-xs">
            {t("caddy.dns.defaultTarget")}: <span className="font-mono">{state.recordContent}</span>
          </span>
        )}
        <div className="ml-auto flex flex-wrap items-center gap-2">
          {canControl && (
            <>
              <Button variant="secondary" onClick={() => setRecord({})}>
                <Plus className="size-4" />
                {t("caddy.dns.addRecord")}
              </Button>
              <Button variant="primary" onClick={() => setPublish({})}>
                <Rocket className="size-4" />
                {t("caddy.dns.publish")}
              </Button>
            </>
          )}
          {canConfigure && (
            <Dropdown>
              <DropdownTrigger asChild>
                <Button size="sm" variant="ghost" aria-label={t("common.actions")}>
                  <MoreHorizontal className="size-4" />
                </Button>
              </DropdownTrigger>
              <DropdownContent align="end">
                <DropdownItem onSelect={() => setSettingsOpen(true)}>
                  <Pencil className="size-4" />
                  {t("caddy.dns.settings")}
                </DropdownItem>
                <DropdownSeparator />
                <DropdownItem destructive onSelect={() => setConfirmUnlink(true)}>
                  <Unlink className="size-4" />
                  {t("caddy.dns.unlink")}
                </DropdownItem>
              </DropdownContent>
            </Dropdown>
          )}
        </div>
      </div>

      {state.missingDns.length > 0 && canControl && (
        <div className="bg-warning-soft text-warning-soft-fg flex flex-wrap items-center gap-2 rounded-lg px-4 py-2 text-sm">
          <span>{t("caddy.dns.missing", { count: state.missingDns.length })}</span>
          {state.missingDns.map((d) => (
            <button
              key={d}
              onClick={() => setRecord({ presetName: d })}
              className="border-warning/40 hover:bg-warning/10 cursor-pointer rounded-sm border px-1.5 py-0.5 font-mono text-xs transition-colors"
              title={t("caddy.dns.missingAdd", { domain: d })}
            >
              {d} +
            </button>
          ))}
        </div>
      )}

      <Card>
        {state.records.length === 0 ? (
          <EmptyState icon={Globe} title={t("caddy.dns.empty.title")} />
        ) : (
          <Table>
            <THead>
              <TR>
                <TH>{t("caddy.dns.cols.type")}</TH>
                <TH>{t("caddy.dns.cols.name")}</TH>
                <TH>{t("caddy.dns.cols.content")}</TH>
                <TH>{t("caddy.dns.cols.proxy")}</TH>
                <TH>{t("caddy.dns.cols.route")}</TH>
                <TH aria-label={t("common.actions")} />
              </TR>
            </THead>
            <TBody>
              {state.records.map((rec) => (
                <TR key={rec.id}>
                  <TD className="text-fg-muted font-mono text-xs">{rec.type}</TD>
                  <TD className="text-fg max-w-56 truncate font-mono text-xs" title={rec.name}>
                    {rec.name}
                  </TD>
                  <TD className="text-fg-muted max-w-64 truncate font-mono text-xs" title={rec.content}>
                    {rec.content}
                  </TD>
                  <TD>
                    <Tooltip label={rec.proxied ? t("caddy.dns.proxied") : t("caddy.dns.dnsOnly")}>
                      {rec.proxied ? <Cloud className="text-fg size-4" /> : <CloudOff className="text-fg-subtle size-4" />}
                    </Tooltip>
                  </TD>
                  <TD>
                    {rec.routeDomain ? (
                      <StatusText tone="success" className="text-fg-muted font-mono text-xs">
                        {rec.routeUpstream}
                      </StatusText>
                    ) : ["A", "AAAA", "CNAME"].includes(rec.type) ? (
                      canControl ? (
                        <button
                          onClick={() => setPublish({ name: rec.name, createDns: false })}
                          className="text-accent cursor-pointer text-xs whitespace-nowrap hover:underline"
                        >
                          {t("caddy.dns.createRoute")}
                        </button>
                      ) : (
                        <span className="text-fg-subtle text-xs">{t("caddy.dns.noRoute")}</span>
                      )
                    ) : (
                      <span className="text-fg-subtle">—</span>
                    )}
                  </TD>
                  <TD>
                    {canControl && (
                      <div className="flex items-center justify-end gap-1">
                        {/* Editing is offered only for types the dialog can
                            round-trip — an MX/SRV needs priority/data fields
                            a full-overwrite PUT would silently destroy. */}
                        {(RECORD_TYPES as readonly string[]).includes(rec.type) && (
                          <Button size="sm" variant="ghost" aria-label={t("common.edit")} onClick={() => setRecord({ edit: rec })}>
                            <Pencil className="size-4" />
                          </Button>
                        )}
                        <Button size="sm" variant="ghost" aria-label={t("common.delete")} onClick={() => setDeleting(rec)}>
                          <Trash2 className="size-4" />
                        </Button>
                      </div>
                    )}
                  </TD>
                </TR>
              ))}
            </TBody>
          </Table>
        )}
      </Card>

      {publish && (
        <PublishDialog
          instanceId={instanceId}
          state={state}
          preset={publish}
          onClose={() => setPublish(null)}
        />
      )}
      {record && (
        <RecordDialog instanceId={instanceId} state={state} edit={record.edit} presetName={record.presetName} onClose={() => setRecord(null)} />
      )}
      <ConfirmDialog
        open={Boolean(deleting)}
        onOpenChange={(o) => !o && setDeleting(null)}
        tone="danger"
        title={t("caddy.dns.deleteConfirm.title")}
        body={t("caddy.dns.deleteConfirm.body", { name: deleting?.name ?? "" })}
        confirmLabel={t("common.delete")}
        loading={del.isPending}
        onConfirm={() =>
          deleting &&
          del.mutate(deleting.id, {
            onSuccess: () => setDeleting(null),
            onError: (e) => {
              setDeleting(null);
              toast("error", t("caddy.dns.toast.failed"), String(e));
            },
          })
        }
      />
      <ConfirmDialog
        open={confirmUnlink}
        onOpenChange={setConfirmUnlink}
        tone="danger"
        title={t("caddy.dns.unlinkConfirm.title")}
        body={t("caddy.dns.unlinkConfirm.body", { zone: state.zoneName })}
        confirmLabel={t("caddy.dns.unlink")}
        loading={unlink.isPending}
        onConfirm={() =>
          unlink.mutate(undefined, {
            onSuccess: () => setConfirmUnlink(false),
            onError: (e) => toast("error", t("caddy.dns.toast.failed"), String(e)),
          })
        }
      />
      {settingsOpen && (
        <Dialog open onOpenChange={(o) => !o && setSettingsOpen(false)}>
          <DialogContent title={t("caddy.dns.settings")}>
            <CfLinkForm
              instanceId={instanceId}
              initial={{ zoneName: state.zoneName, recordContent: state.recordContent, proxied: state.proxiedDefault }}
              onDone={() => setSettingsOpen(false)}
            />
          </DialogContent>
        </Dialog>
      )}
    </div>
  );
}

// ---- publish dialog ---------------------------------------------------------------

function PublishDialog({
  instanceId,
  state,
  preset,
  onClose,
}: {
  instanceId: string;
  state: CaddyDnsState;
  preset: { name?: string; createDns?: boolean };
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const publish = useCaddyPublish(instanceId);
  const toast = useToast();
  // Preset name arrives as a FQDN from the route column; show the short form.
  const short = (fqdn: string) =>
    fqdn === state.zoneName ? "@" : fqdn.endsWith("." + state.zoneName) ? fqdn.slice(0, -(state.zoneName.length + 1)) : fqdn;
  const [name, setName] = useState(preset.name ? short(preset.name) : "");
  const [host, setHost] = useState("");
  const [port, setPort] = useState("");
  const [scheme, setScheme] = useState("http");
  const [createDns, setCreateDns] = useState(preset.createDns ?? true);
  const [proxied, setProxied] = useState(state.proxiedDefault);
  // New sites inherit the TLS DNS challenge your other entries use — without
  // it, a LAN-only domain can never get a certificate.
  const inheritedDns = state.siteDefaults?.dnsProvider ?? "";
  const [useDnsChallenge, setUseDnsChallenge] = useState(true);
  const [result, setResult] = useState<CaddyPublishResult | null>(null);

  // Mirrors the backend's CFNormalizeName exactly: trim, lowercase, strip a
  // trailing dot; "@"/empty/zone → apex; a ".zone" suffix is kept as-is.
  const fqdn = (() => {
    const n = name.trim().toLowerCase().replace(/\.$/, "");
    const zone = state.zoneName.toLowerCase();
    if (n === "" || n === "@" || n === zone) return zone;
    if (n.endsWith("." + zone)) return n;
    return `${n}.${zone}`;
  })();

  const submit = () => {
    publish.mutate(
      {
        name: name.trim() || "@",
        upstreamHost: host.trim(),
        upstreamPort: port.trim() || undefined,
        upstreamScheme: scheme !== "http" ? scheme : undefined,
        createDns,
        proxied: createDns ? proxied : undefined,
        // Omitted = inherit the template; explicit "" = no DNS challenge.
        ...(inheritedDns && !useDnsChallenge ? { dnsProvider: "" } : {}),
      },
      {
        onSuccess: (res) => {
          setResult(res);
          if (res.siteStatus === "created" && (res.dnsStatus === "created" || res.dnsStatus === "exists" || res.dnsStatus === "skipped" || res.dnsStatus === "unlinked")) {
            toast("success", t("caddy.dns.toast.published", { domain: res.domain }));
          }
        },
        onError: (e) => toast("error", t("caddy.dns.toast.failed"), String(e)),
      },
    );
  };

  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent
        title={t("caddy.dns.publishTitle")}
        description={t("caddy.dns.publishBody")}
        footer={
          result ? (
            <Button variant="secondary" onClick={onClose}>
              {t("common.close")}
            </Button>
          ) : (
            <>
              <Button variant="ghost" onClick={onClose}>
                {t("common.cancel")}
              </Button>
              <Button variant="primary" loading={publish.isPending} disabled={!host.trim()} onClick={submit}>
                <Rocket className="size-4" />
                {t("caddy.dns.publish")}
              </Button>
            </>
          )
        }
      >
        {result ? (
          <div className="space-y-3">
            <p className="text-fg font-mono text-xs font-medium">{result.domain}</p>
            <OutcomeRow ok={result.dnsStatus === "created" || result.dnsStatus === "exists" || result.dnsStatus === "skipped" || result.dnsStatus === "unlinked"} label={t("caddy.dns.outcome.dns")} status={t(`caddy.dns.dnsStatus.${result.dnsStatus}`)} message={result.dnsMessage} />
            <OutcomeRow ok={result.siteStatus === "created"} label={t("caddy.dns.outcome.site")} status={t(`caddy.dns.siteStatus.${result.siteStatus}`)} message={result.siteMessage} />
          </div>
        ) : (
          <div className="space-y-4">
            <Field label={t("caddy.dns.form.name")} hint={t("caddy.dns.form.nameHint", { zone: state.zoneName })}>
              {(p) => (
                <div className="flex items-center gap-2">
                  <Input {...p} autoFocus placeholder="@" value={name} onChange={(e) => setName(e.target.value)} />
                  <span className="text-fg-muted max-w-3/5 shrink-0 truncate font-mono text-xs">{fqdn}</span>
                </div>
              )}
            </Field>
            <div className="grid grid-cols-[88px_1fr_88px] gap-2">
              <Field label={t("caddy.editor.scheme")}>
                {(p) => (
                  <Select value={scheme} onValueChange={setScheme}>
                    <SelectTrigger id={p.id}>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="http">http</SelectItem>
                      <SelectItem value="https">https</SelectItem>
                    </SelectContent>
                  </Select>
                )}
              </Field>
              <Field label={t("caddy.dns.form.upstreamHost")}>
                {(p) => <Input {...p} placeholder="192.168.1.20" value={host} onChange={(e) => setHost(e.target.value)} />}
              </Field>
              <Field label={t("caddy.dns.form.upstreamPort")}>
                {(p) => <Input {...p} placeholder="8080" value={port} onChange={(e) => setPort(e.target.value)} />}
              </Field>
            </div>
            <SwitchRow
              label={t("caddy.dns.form.createDns")}
              hint={t("caddy.dns.form.createDnsHint", { content: state.recordContent || "—" })}
              checked={createDns}
              onChange={setCreateDns}
            />
            {createDns && (
              <SwitchRow
                label={t("caddy.dns.link.proxied")}
                hint={t("caddy.dns.link.proxiedHint")}
                checked={proxied}
                onChange={setProxied}
              />
            )}
            {inheritedDns && (
              <SwitchRow
                label={t("caddy.dns.form.dnsChallenge", { provider: inheritedDns })}
                hint={t("caddy.dns.form.dnsChallengeHint")}
                checked={useDnsChallenge}
                onChange={setUseDnsChallenge}
              />
            )}
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}

function OutcomeRow({ ok, label, status, message }: { ok: boolean; label: string; status: string; message: string }) {
  return (
    <div className="border-edge rounded-lg border px-3 py-2">
      <div className="flex items-center justify-between gap-2">
        <span className="text-fg text-sm font-medium">{label}</span>
        <StatusText tone={ok ? "success" : "danger"} className="text-xs">
          {status}
        </StatusText>
      </div>
      {message && <p className="text-fg-muted mt-1 text-xs">{message}</p>}
    </div>
  );
}

/** A labelled setting with its switch on the right, used by every form here. */
function SwitchRow({
  label,
  hint,
  checked,
  onChange,
}: {
  label: string;
  hint: string;
  checked: boolean;
  onChange: (checked: boolean) => void;
}) {
  return (
    <label className="flex items-center justify-between gap-3">
      <span>
        <span className="text-fg block text-sm font-medium">{label}</span>
        <span className="text-fg-muted block text-xs">{hint}</span>
      </span>
      <Switch checked={checked} onCheckedChange={onChange} />
    </label>
  );
}

// ---- record create/edit dialog ------------------------------------------------------

const RECORD_TYPES = ["A", "AAAA", "CNAME", "TXT"] as const;

function RecordDialog({
  instanceId,
  state,
  edit,
  presetName,
  onClose,
}: {
  instanceId: string;
  state: CaddyDnsState;
  edit?: CaddyDnsRecord;
  presetName?: string;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const create = useDnsCreate(instanceId);
  const update = useDnsUpdate(instanceId);
  const toast = useToast();
  const [name, setName] = useState(edit?.name ?? presetName ?? "");
  const [type, setType] = useState(edit?.type ?? "A");
  const [content, setContent] = useState(edit?.content ?? state.recordContent);
  const [proxied, setProxied] = useState(edit?.proxied ?? state.proxiedDefault);
  const busy = create.isPending || update.isPending;

  const submit = () => {
    const body = {
      name: name.trim(),
      type,
      content: content.trim(),
      // Only A/AAAA/CNAME can be proxied — never send a hidden proxied:true
      // for TXT & co. (Cloudflare rejects it).
      proxied: ["A", "AAAA", "CNAME"].includes(type) ? proxied : false,
      // Preserve a deliberate TTL on edit; new records default to auto.
      ...(edit?.ttl ? { ttl: edit.ttl } : {}),
    };
    const opts = {
      onSuccess: () => onClose(),
      onError: (e: unknown) => toast("error", t("caddy.dns.toast.failed"), String(e)),
    };
    if (edit) update.mutate({ recordId: edit.id, body }, opts);
    else create.mutate(body, opts);
  };

  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent
        title={edit ? t("caddy.dns.editRecord") : t("caddy.dns.addRecord")}
        footer={
          <>
            <Button variant="ghost" onClick={onClose}>
              {t("common.cancel")}
            </Button>
            <Button variant="primary" loading={busy} disabled={!name.trim() || !content.trim()} onClick={submit}>
              {edit ? t("common.save") : t("caddy.dns.addRecord")}
            </Button>
          </>
        }
      >
        <div className="space-y-4">
          <div className="grid grid-cols-[96px_1fr] gap-2">
            <Field label={t("caddy.dns.cols.type")}>
              {(p) => (
                <Select value={type} onValueChange={setType}>
                  <SelectTrigger id={p.id}>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {RECORD_TYPES.map((rt) => (
                      <SelectItem key={rt} value={rt}>
                        {rt}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              )}
            </Field>
            <Field label={t("caddy.dns.cols.name")} hint={t("caddy.dns.form.nameHint", { zone: state.zoneName })}>
              {(p) => <Input {...p} autoFocus={!edit} placeholder="@" value={name} onChange={(e) => setName(e.target.value)} />}
            </Field>
          </div>
          <Field label={t("caddy.dns.cols.content")}>
            {(p) => <Input {...p} className="font-mono text-xs" value={content} onChange={(e) => setContent(e.target.value)} />}
          </Field>
          {type !== "TXT" && (
            <SwitchRow
              label={t("caddy.dns.link.proxied")}
              hint={t("caddy.dns.link.proxiedHint")}
              checked={proxied}
              onChange={setProxied}
            />
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}
