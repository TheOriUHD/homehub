import { useMemo, useState } from "react";
import { useMutation } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { AlertTriangle, CalendarClock, Fingerprint, Globe } from "lucide-react";
import { api, isApiError, unwrap, type ApiSchemas } from "@/lib/api";
import { cn } from "@/lib/utils";
import { Badge } from "@/ui/badge";
import { Button } from "@/ui/button";
import { Field } from "@/ui/field";
import { Input } from "@/ui/input";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { useToast } from "@/ui/toast";
import { CopyIconButton, ResultRow, ToolCard } from "../kit";

/**
 * SSL / TLS certificate checker. POSTs a host+port to /tools/ssl and lays the
 * server's certificate reply out clearly: a prominent validity header with a
 * big days-remaining counter, the leaf certificate's full detail, and the
 * presented chain (leaf → intermediate → root). Every value is copyable and
 * connect failures surface both inline and via a toast.
 */

type SSLResult = ApiSchemas["SSLResult"];
type CertInfo = ApiSchemas["CertInfo"];

const EXAMPLES = ["github.com", "cloudflare.com", "expired.badssl.com", "self-signed.badssl.com"];

// ---- formatting helpers ---------------------------------------------------

function fmtDate(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleString(undefined, {
    year: "numeric",
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  });
}

/** Pull the CN out of a "CN=…,O=…" DN, else return the whole string. */
function commonName(dn: string): string {
  const m = dn.match(/CN=([^,]+)/i);
  return (m ? m[1] : dn).trim() || dn;
}

/** Colour for the big counter and its accents, per the <14 / <30 thresholds. */
function daysAccent(days: number, expired: boolean): string {
  if (expired || days < 0 || days < 14) return "text-danger";
  if (days < 30) return "text-warning";
  return "text-success";
}

// ---- component ------------------------------------------------------------

export default function Tool() {
  const { t } = useTranslation();
  const [host, setHost] = useState("");
  const [port, setPort] = useState("");
  const [touched, setTouched] = useState(false);

  const portError = useMemo(() => {
    const raw = port.trim();
    if (raw === "") return null;
    if (!/^\d+$/.test(raw)) return t("tools.utility.ssl.errorPortNumber");
    const n = Number(raw);
    if (n < 1 || n > 65535) return t("tools.utility.ssl.errorPortRange");
    return null;
  }, [port, t]);

  const toast = useToast();

  const mutation = useMutation<SSLResult, unknown, { host: string; port?: number }>({
    mutationFn: async (body) => unwrap(await api.POST("/tools/ssl", { body })),
    onError: (e) => toast("error", isApiError(e) ? e.message : String(e)),
  });

  const submit = () => {
    setTouched(true);
    const h = host.trim();
    if (!h || portError) return;
    const p = port.trim() === "" ? undefined : Number(port);
    mutation.mutate({ host: h, port: p });
  };

  const runExample = (h: string) => {
    setHost(h);
    setPort("");
    setTouched(true);
    mutation.mutate({ host: h });
  };

  const result = mutation.data;
  const connectError = mutation.isError ? (isApiError(mutation.error) ? mutation.error.message : String(mutation.error)) : null;

  return (
    <div className="space-y-4">
      <ToolCard
        title={t("tools.utility.ssl.host")}
      >
        <form
          onSubmit={(e) => {
            e.preventDefault();
            submit();
          }}
          className="flex flex-col gap-3 sm:flex-row sm:items-start"
        >
          <div className="min-w-0 flex-1">
            <Field
              label={t("tools.utility.ssl.hostLabel")}
              error={touched && !host.trim() ? t("tools.utility.ssl.errorHost") : null}
            >
              {(p) => (
                <Input
                  {...p}
                  value={host}
                  onChange={(e) => setHost(e.target.value)}
                  placeholder="github.com"
                  spellCheck={false}
                  autoComplete="off"
                  autoCapitalize="off"
                  autoFocus
                  className="font-mono"
                />
              )}
            </Field>
          </div>
          <div className="sm:w-32">
            <Field label={t("tools.utility.ssl.port")} optional="443" error={touched ? portError : null}>
              {(p) => (
                <Input
                  {...p}
                  value={port}
                  onChange={(e) => setPort(e.target.value)}
                  placeholder="443"
                  inputMode="numeric"
                  spellCheck={false}
                  autoComplete="off"
                  className="font-mono"
                />
              )}
            </Field>
          </div>
          <Button type="submit" variant="primary" loading={mutation.isPending} className="sm:mt-6">
            {mutation.isPending ? t("tools.utility.ssl.checking") : t("tools.utility.ssl.check")}
          </Button>
        </form>

        <div className="mt-3 flex flex-wrap items-center gap-1.5">
          <span className="text-fg-muted mr-1 text-xs">{t("tools.utility.ssl.examples")}</span>
          {EXAMPLES.map((h) => (
            <Button
              key={h}
              size="sm"
              variant="ghost"
              className="font-mono text-xs"
              disabled={mutation.isPending}
              onClick={() => runExample(h)}
            >
              {h}
            </Button>
          ))}
        </div>
      </ToolCard>

      {connectError && !mutation.isPending && (
        <ToolCard>
          <div className="flex items-start gap-2.5 text-sm">
            <AlertTriangle className="text-danger mt-0.5 size-4 shrink-0" />
            <div className="min-w-0">
              <p className="text-fg font-medium">{t("tools.utility.ssl.connectFailed")}</p>
              <p className="text-fg-muted mt-0.5">{connectError}</p>
            </div>
          </div>
        </ToolCard>
      )}

      {result && <Results r={result} />}
    </div>
  );
}

// ---- results --------------------------------------------------------------

function Results({ r }: { r: SSLResult }) {
  const { t } = useTranslation();
  const expired = r.expired || r.daysRemaining < 0;
  const ok = r.valid && !expired;

  const status = ok
    ? { id: "valid", label: "Valid", tone: "success" as const }
    : expired
      ? { id: "expired", label: "Expired", tone: "danger" as const }
      : { id: "invalid", label: "Invalid", tone: "danger" as const };

  const counterCls = daysAccent(r.daysRemaining, expired);
  const daysLabel =
    r.daysRemaining < 0
      ? t("tools.utility.ssl.expiredAgo", { count: Math.abs(r.daysRemaining) })
      : t("tools.utility.ssl.daysRemaining");

  const leaf = r.leaf;
  const sans = leaf.dnsNames ?? [];

  // The copied summary stays in fixed English, like a config snippet.
  const summary = [
    ["Host", `${r.host}:${r.port}`],
    ["Status", status.label],
    ["Days remaining", String(r.daysRemaining)],
    ["Subject", leaf.subject],
    ["Issuer", leaf.issuer],
    ["Valid from", fmtDate(leaf.notBefore)],
    ["Valid until", fmtDate(leaf.notAfter)],
    ["Serial", leaf.serial],
    ["Signature", leaf.sigAlgo],
    ["TLS", r.tlsVersion],
    ["Cipher", r.cipher],
    ["SANs", sans.join(", ")],
  ]
    .map(([k, v]) => `${k.padEnd(16)}${v}`)
    .join("\n");

  return (
    <>
      {/* Status header ---------------------------------------------------- */}
      <ToolCard>
        <div className="flex flex-wrap items-center justify-between gap-4">
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-2">
              <Badge tone={status.tone}>{t(`tools.utility.ssl.status.${status.id}`)}</Badge>
              <span className="text-fg flex items-center gap-1.5 font-mono text-sm font-semibold">
                <Globe className="text-fg-subtle size-4" />
                {r.host}
                <span className="text-fg-subtle">:{r.port}</span>
              </span>
            </div>
            <p className="text-fg-muted mt-1 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-xs">
              <span>{r.tlsVersion}</span>
              <span className="text-fg-subtle">·</span>
              <span className="font-mono">{r.cipher}</span>
            </p>
          </div>

          <div className="text-right">
            <div className={cn("text-base font-semibold tabular-nums", counterCls)}>
              {r.daysRemaining}
            </div>
            <div className="text-fg-muted text-xs">{daysLabel}</div>
          </div>
        </div>

        {!r.valid && r.validationError && (
          <div className="bg-danger-soft mt-3 flex items-start gap-2 rounded-md px-3 py-2 text-sm">
            <AlertTriangle className="text-danger mt-0.5 size-4 shrink-0" />
            <div className="min-w-0">
              <p className="text-fg font-medium">{t("tools.utility.ssl.validationFailed")}</p>
              <p className="text-fg-muted break-words">{r.validationError}</p>
            </div>
          </div>
        )}
      </ToolCard>

      {/* Leaf certificate ------------------------------------------------- */}
      <ToolCard
        title={t("tools.utility.ssl.certificate")}
        right={<CopyIconButton value={summary} label={t("tools.utility.ssl.copyDetails")} />}
      >
        <div className="grid grid-cols-1 gap-x-8 lg:grid-cols-2">
          <ResultRow label={t("tools.utility.ssl.subject")} value={leaf.subject} />
          <ResultRow label={t("tools.utility.ssl.issuer")} value={leaf.issuer} />
          <ResultRow label={t("tools.utility.ssl.validFrom")} value={fmtDate(leaf.notBefore)} />
          <ResultRow label={t("tools.utility.ssl.validUntil")} value={fmtDate(leaf.notAfter)} />
          <ResultRow label={t("tools.utility.ssl.daysRemainingLabel")} value={String(r.daysRemaining)} />
          <ResultRow label={t("tools.utility.ssl.serial")} value={leaf.serial} />
          <ResultRow label={t("tools.utility.ssl.sigAlgo")} value={leaf.sigAlgo} />
          <ResultRow label={t("tools.utility.ssl.tlsVersion")} value={r.tlsVersion} />
          <ResultRow label={t("tools.utility.ssl.cipher")} value={r.cipher} />
        </div>

        <div className="border-edge mt-3 border-t pt-3">
          <div className="mb-2 flex items-center gap-2">
            <span className="text-fg-muted flex items-center gap-1.5 text-xs">
              <Fingerprint className="size-4" />
              {t("tools.utility.ssl.sans")} ({sans.length})
            </span>
            <span className="flex-1" />
            {sans.length > 0 && <CopyIconButton value={sans.join("\n")} label={t("tools.utility.ssl.copySans")} />}
          </div>
          {sans.length === 0 ? (
            <p className="text-fg-muted text-xs">{t("tools.utility.ssl.noSans")}</p>
          ) : (
            <div className="flex flex-wrap gap-1.5">
              {sans.map((name) => (
                <span
                  key={name}
                  className="border-edge bg-bg-subtle text-fg inline-flex h-6 items-center gap-1 rounded-sm border pr-0.5 pl-1.5 font-mono text-xs"
                >
                  {name}
                  <CopyIconButton value={name} label={t("tools.utility.ssl.copyName", { name })} className="size-5" />
                </span>
              ))}
            </div>
          )}
        </div>
      </ToolCard>

      {/* Chain ------------------------------------------------------------ */}
      <ToolCard
        title={t("tools.utility.ssl.chain")}
        right={<span className="text-fg-muted text-xs">{t("tools.utility.ssl.certCount", { count: r.chain.length })}</span>}
        className="overflow-hidden"
      >
        {r.chain.length === 0 ? (
          <p className="text-fg-muted text-xs">{t("tools.utility.ssl.noChain")}</p>
        ) : (
          <div className="border-edge -mx-4 -mb-4 border-t">
            <Table>
              <THead>
                <TR>
                  <TH>#</TH>
                  <TH>{t("tools.utility.ssl.role")}</TH>
                  <TH>{t("tools.utility.ssl.subject")}</TH>
                  <TH>{t("tools.utility.ssl.issuer")}</TH>
                  <TH>{t("tools.utility.ssl.validUntil")}</TH>
                </TR>
              </THead>
              <TBody>
                {r.chain.map((cert, i) => (
                  <ChainRow key={`${cert.serial}-${i}`} cert={cert} index={i} last={i === r.chain.length - 1} total={r.chain.length} />
                ))}
              </TBody>
            </Table>
          </div>
        )}
      </ToolCard>
    </>
  );
}

function ChainRow({ cert, index, last, total }: { cert: CertInfo; index: number; last: boolean; total: number }) {
  const { t } = useTranslation();
  const role: { id: string; tone: "warning" | "neutral" } =
    total === 1
      ? { id: "selfSigned", tone: "warning" }
      : index === 0
        ? { id: "leaf", tone: "neutral" }
        : last
          ? { id: "root", tone: "neutral" }
          : { id: "intermediate", tone: "neutral" };

  return (
    <TR>
      <TD className="text-fg-muted font-mono text-xs">{index + 1}</TD>
      <TD>
        <span className="flex items-center gap-1.5">
          <Badge tone={role.tone}>{t(`tools.utility.ssl.roles.${role.id}`)}</Badge>
          {cert.isCA && <Badge>CA</Badge>}
        </span>
      </TD>
      <TD className="max-w-64">
        <NameCell value={commonName(cert.subject)} full={cert.subject} label={t("tools.utility.ssl.copySubject")} />
      </TD>
      <TD className="max-w-64">
        <NameCell value={commonName(cert.issuer)} full={cert.issuer} label={t("tools.utility.ssl.copyIssuer")} />
      </TD>
      <TD className="text-fg-muted text-xs whitespace-nowrap">
        <span className="flex items-center gap-1">
          <CalendarClock className="size-4" />
          {fmtDate(cert.notAfter)}
        </span>
      </TD>
    </TR>
  );
}

function NameCell({ value, full, label }: { value: string; full: string; label: string }) {
  return (
    <div className="flex items-center gap-1">
      <span className="text-fg min-w-0 flex-1 truncate font-mono text-xs" title={full}>
        {value}
      </span>
      <CopyIconButton value={full} label={label} />
    </div>
  );
}
