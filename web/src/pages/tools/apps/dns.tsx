import { useEffect, useMemo, useState, type FormEvent } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { AlertTriangle, Clock, Globe, Info, Search, Server } from "lucide-react";
import { api, isApiError, unwrap, type ApiSchemas } from "@/lib/api";
import { cn } from "@/lib/utils";
import { Badge } from "@/ui/badge";
import { Button } from "@/ui/button";
import { Field } from "@/ui/field";
import { Input } from "@/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/ui/select";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { useToast } from "@/ui/toast";
import { CopyIconButton, ToolCard } from "../kit";

/**
 * DNS lookup. Resolvers load on mount from the server (which also
 * auto-detects any paired AdGuard/Pi-hole instances); a query is a single
 * POST /tools/dns. The last successful answer is held in state so it stays
 * on screen while a follow-up query is in flight.
 */

type ResolverOption = ApiSchemas["ResolverOption"];
type DNSResult = ApiSchemas["DNSResult"];
type DNSRecord = ApiSchemas["DNSRecord"];

const RECORD_TYPES = ["A", "AAAA", "CNAME", "TXT", "MX", "NS", "PTR"] as const;
type RecordType = (typeof RECORD_TYPES)[number];

const PRESETS: { name: string; type: RecordType }[] = [
  { name: "example.com", type: "A" },
  { name: "cloudflare.com", type: "AAAA" },
  { name: "google.com", type: "MX" },
  { name: "github.com", type: "TXT" },
  { name: "1.1.1.1", type: "PTR" },
];

export default function Tool() {
  const { t } = useTranslation();
  const toast = useToast();

  const [name, setName] = useState("");
  const [type, setType] = useState<RecordType>("A");
  const [resolver, setResolver] = useState("system");
  const [customServer, setCustomServer] = useState("");

  const [nameError, setNameError] = useState<string | null>(null);
  const [customError, setCustomError] = useState<string | null>(null);
  const [apiError, setApiError] = useState<string | null>(null);
  const [result, setResult] = useState<DNSResult | null>(null);

  const resolversQuery = useQuery({
    queryKey: ["tools", "dns", "resolvers"],
    queryFn: async () => unwrap(await api.GET("/tools/dns/resolvers")),
  });
  // If the resolvers list can't load, fall back to a static set so the picker
  // is never empty: the user can always reach the system resolver, the public
  // ones, and the custom-server option.
  const FALLBACK_RESOLVERS: ResolverOption[] = [
    { id: "system", label: t("tools.utility.dns.resolverSystem") },
    { id: "cloudflare", label: "Cloudflare (1.1.1.1)", server: "1.1.1.1:53" },
    { id: "google", label: "Google (8.8.8.8)", server: "8.8.8.8:53" },
    { id: "quad9", label: "Quad9 (9.9.9.9)", server: "9.9.9.9:53" },
    { id: "custom", label: t("tools.utility.dns.resolverCustom") },
  ];
  const resolvers: ResolverOption[] =
    resolversQuery.data && resolversQuery.data.length ? resolversQuery.data : FALLBACK_RESOLVERS;

  // Once resolvers load, snap the selection to a real option if the default
  // ("system") isn't offered by this server.
  useEffect(() => {
    if (resolvers.length && !resolvers.some((r) => r.id === resolver)) {
      setResolver(resolvers[0].id);
    }
  }, [resolvers, resolver]);

  const lookup = useMutation({
    mutationFn: async (body: {
      name: string;
      type: RecordType;
      resolver: string;
      customServer?: string;
    }) => unwrap(await api.POST("/tools/dns", { body })),
    onSuccess: (data) => {
      setResult(data);
      setApiError(null);
    },
    onError: (e) => {
      const msg = isApiError(e) ? e.message : String(e);
      setApiError(msg);
      toast("error", msg);
    },
  });

  const run = (rawName: string, rt: RecordType) => {
    const n = rawName.trim();
    if (!n) {
      setNameError(t("tools.utility.dns.errorName"));
      return;
    }
    const custom = customServer.trim();
    if (resolver === "custom" && !custom) {
      setCustomError(t("tools.utility.dns.errorServer"));
      return;
    }
    setNameError(null);
    setCustomError(null);
    setApiError(null);
    lookup.mutate({
      name: n,
      type: rt,
      resolver,
      customServer: resolver === "custom" ? custom : undefined,
    });
  };

  const submit = (e: FormEvent) => {
    e.preventDefault();
    run(name, type);
  };

  const applyPreset = (p: { name: string; type: RecordType }) => {
    setName(p.name);
    setType(p.type);
    run(p.name, p.type);
  };

  const isPtr = type === "PTR";

  return (
    <div className="space-y-4">
      <ToolCard
        title={t("tools.utility.dns.query")}
      >
        <form onSubmit={submit} className="space-y-3">
          <div className="flex flex-col gap-3 sm:flex-row sm:items-start">
            <div className="min-w-0 flex-1">
              <Field
                label={t("common.name")}
                error={nameError}
                hint={isPtr ? t("tools.utility.dns.nameHintPtr") : undefined}
              >
                {(p) => (
                  <Input
                    {...p}
                    value={name}
                    onChange={(e) => {
                      setName(e.target.value);
                      if (nameError) setNameError(null);
                    }}
                    placeholder={isPtr ? "1.1.1.1" : "example.com"}
                    spellCheck={false}
                    autoComplete="off"
                    autoCapitalize="off"
                    autoCorrect="off"
                    className="font-mono"
                  />
                )}
              </Field>
            </div>

            <div className="sm:w-36">
              <label htmlFor="dns-type" className="text-fg mb-1 block text-sm font-medium">
                {t("tools.utility.dns.type")}
              </label>
              <Select value={type} onValueChange={(v) => setType(v as RecordType)}>
                <SelectTrigger id="dns-type">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {RECORD_TYPES.map((rt) => (
                    <SelectItem key={rt} value={rt}>
                      <span className="font-mono">{rt}</span>
                      <span className="text-fg-subtle ml-2 text-xs">{t(`tools.utility.dns.types.${rt}`)}</span>
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>

            <div className="sm:w-56">
              <label htmlFor="dns-resolver" className="text-fg mb-1 block text-sm font-medium">
                {t("tools.utility.dns.resolver")}
              </label>
              <Select value={resolver} onValueChange={setResolver} disabled={resolversQuery.isLoading}>
                <SelectTrigger id="dns-resolver">
                  <SelectValue placeholder={resolversQuery.isLoading ? t("common.loading") : t("tools.utility.dns.resolver")} />
                </SelectTrigger>
                <SelectContent>
                  {resolvers.map((r) => (
                    <SelectItem key={r.id} value={r.id}>
                      <span>{r.label}</span>
                      {r.server && <span className="text-fg-subtle ml-2 font-mono text-xs">{r.server}</span>}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          </div>

          {resolver === "custom" && (
            <div className="sm:max-w-xs">
              <Field label={t("tools.utility.dns.customServer")} error={customError} hint={t("tools.utility.dns.customServerHint")}>
                {(p) => (
                  <Input
                    {...p}
                    value={customServer}
                    onChange={(e) => {
                      setCustomServer(e.target.value);
                      if (customError) setCustomError(null);
                    }}
                    placeholder="9.9.9.9"
                    spellCheck={false}
                    autoComplete="off"
                    className="font-mono"
                  />
                )}
              </Field>
            </div>
          )}

          <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
            <Button type="submit" variant="primary" size="sm" loading={lookup.isPending}>
              <Search className="size-4" />
              {t("tools.utility.dns.lookUp")}
            </Button>
            <span className="text-fg-muted text-xs">{t("tools.utility.dns.examples")}</span>
            <div className="flex flex-wrap items-center gap-1">
              {PRESETS.map((p) => (
                <Button
                  key={`${p.name}:${p.type}`}
                  type="button"
                  size="sm"
                  variant="ghost"
                  className="font-mono text-xs"
                  onClick={() => applyPreset(p)}
                >
                  {p.name}
                  <span className="text-fg-subtle">·{p.type}</span>
                </Button>
              ))}
            </div>
          </div>
        </form>
      </ToolCard>

      {apiError && (
        <ToolCard>
          <div className="text-fg flex items-start gap-2 text-sm">
            <AlertTriangle className="text-danger mt-0.5 size-4 shrink-0" />
            <span>
              <span className="font-medium">{t("tools.utility.dns.queryFailed")}</span> <span className="text-fg-muted">{apiError}</span>
            </span>
          </div>
        </ToolCard>
      )}

      {result ? (
        <Answer result={result} resolvers={resolvers} pending={lookup.isPending} />
      ) : (
        !apiError && (
          <ToolCard>
            <p className="text-fg-muted text-sm">{t("tools.utility.dns.empty")}</p>
          </ToolCard>
        )
      )}
    </div>
  );
}

function Answer({
  result,
  resolvers,
  pending,
}: {
  result: DNSResult;
  resolvers: ResolverOption[];
  pending: boolean;
}) {
  const { t } = useTranslation();
  const resolverLabel = useMemo(
    () => resolvers.find((r) => r.id === result.resolver)?.label ?? result.resolver,
    [resolvers, result.resolver],
  );

  const hasRecords = result.records.length > 0;
  const copyAll = useMemo(
    () => result.records.map((r) => `${r.type}\t${r.value}${r.ttl ? `\t${r.ttl}` : ""}`).join("\n"),
    [result.records],
  );

  return (
    <ToolCard
      title={
        <span className="flex items-center gap-2">
          <Badge className="font-mono">{result.type}</Badge>
          <span className="text-fg font-mono text-sm">{result.name}</span>
          {pending && <span className="text-fg-subtle text-xs font-normal">{t("tools.utility.dns.querying")}</span>}
        </span>
      }
      right={hasRecords ? <CopyIconButton value={copyAll} label={t("tools.utility.dns.copyAll")} /> : undefined}
      className={cn("overflow-hidden", pending && "opacity-70 transition-opacity")}
    >
      {result.error ? (
        <div className="text-fg flex items-start gap-2 text-sm">
          <Info className="text-warning mt-0.5 size-4 shrink-0" />
          <span>{result.error}</span>
        </div>
      ) : hasRecords ? (
        <div className="border-edge -mx-4 border-y">
          <Table>
            <THead>
              <TR>
                <TH>{t("tools.utility.dns.type")}</TH>
                <TH className="w-full">{t("tools.utility.dns.value")}</TH>
                <TH className="text-right">TTL</TH>
                <TH />
              </TR>
            </THead>
            <TBody>
              {result.records.map((r, i) => (
                <RecordLine key={i} record={r} />
              ))}
            </TBody>
          </Table>
        </div>
      ) : (
        <div className="text-fg flex items-start gap-2 text-sm">
          <Info className="text-warning mt-0.5 size-4 shrink-0" />
          <span>{t("tools.utility.dns.noRecords")}</span>
        </div>
      )}

      <div className="text-fg-subtle mt-3 flex flex-wrap items-center gap-x-4 gap-y-1 text-xs">
        <span className="inline-flex items-center gap-1.5">
          <Globe className="size-4" />
          {resolverLabel}
        </span>
        {result.server && (
          <span className="inline-flex items-center gap-1.5">
            <Server className="size-4" />
            <span className="font-mono">{result.server}</span>
          </span>
        )}
        <span className="inline-flex items-center gap-1.5">
          <Clock className="size-4" />
          {result.queryMs} ms
        </span>
        {hasRecords && (
          <span>{t("tools.utility.dns.recordCount", { count: result.records.length })}</span>
        )}
      </div>
    </ToolCard>
  );
}

function RecordLine({ record }: { record: DNSRecord }) {
  const { t } = useTranslation();
  return (
    <TR>
      <TD className="font-mono text-xs">{record.type}</TD>
      <TD className="font-mono text-xs break-all">
        {record.type === "MX" ? <MxValue value={record.value} /> : <span className="text-fg">{record.value}</span>}
      </TD>
      <TD className="text-fg-muted text-right text-xs">{record.ttl}</TD>
      <TD className="w-8 px-1">
        <CopyIconButton value={record.value} label={t("tools.utility.dns.copyValue")} />
      </TD>
    </TR>
  );
}

/** MX values arrive as "priority host": surface the priority beside the host. */
function MxValue({ value }: { value: string }) {
  const { t } = useTranslation();
  const m = value.match(/^\s*(\d+)\s+(.+?)\s*$/);
  if (!m) return <span className="text-fg">{value}</span>;
  return (
    <span className="inline-flex min-w-0 items-baseline gap-2">
      <span className="text-fg-muted shrink-0 font-sans">{t("tools.utility.dns.priority", { value: m[1] })}</span>
      <span className="text-fg truncate">{m[2]}</span>
    </span>
  );
}
