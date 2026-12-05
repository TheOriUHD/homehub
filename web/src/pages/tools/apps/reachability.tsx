import { useState } from "react";
import { useMutation } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { AlertTriangle, ArrowRight, Info } from "lucide-react";
import { api, isApiError, unwrap } from "@/lib/api";
import type { ApiSchemas } from "@/lib/api";
import { cn } from "@/lib/utils";
import { Badge } from "@/ui/badge";
import { Button } from "@/ui/button";
import { Field } from "@/ui/field";
import { Input } from "@/ui/input";
import { useToast } from "@/ui/toast";
import { CopyIconButton, ToolCard } from "../kit";

/**
 * Port check + ICMP ping. Posts a host (and an optional TCP port) to
 * /tools/reachability and renders the two probes the server ran back: an
 * ICMP echo and, when a port was given, a TCP connect. The ping card copes
 * with hosts where ICMP is unavailable (no CAP_NET_RAW); the TCP card only
 * appears when a port was actually probed.
 */

type ReachResult = ApiSchemas["ReachResult"];

interface Preset {
  host: string;
  port?: number;
}

const PRESETS: Preset[] = [{ host: "192.168.1.1", port: 443 }, { host: "1.1.1.1", port: 53 }, { host: "1.1.1.1" }];

/** Human milliseconds: more precision for the small, sub-ms numbers. */
function fmtMs(n: number): string {
  if (n >= 100) return String(Math.round(n));
  if (n >= 10) return n.toFixed(1);
  return n.toFixed(2);
}

export default function Tool() {
  const { t } = useTranslation();
  const toast = useToast();
  const [host, setHost] = useState("");
  const [portStr, setPortStr] = useState("");
  const [portErr, setPortErr] = useState<string | null>(null);

  const check = useMutation({
    mutationFn: async (vars: { host: string; port?: number }) =>
      unwrap(await api.POST("/tools/reachability", { body: vars })),
    onError: (e) => toast("error", isApiError(e) ? e.message : String(e)),
  });

  const run = (h: string, port?: number) => {
    setPortErr(null);
    check.mutate({ host: h, port });
  };

  const submit = () => {
    const h = host.trim();
    if (!h) return;
    let port: number | undefined;
    const p = portStr.trim();
    if (p !== "") {
      const n = Number(p);
      if (!/^\d+$/.test(p) || n < 1 || n > 65535) {
        setPortErr(t("tools.utility.reachability.errorPort"));
        return;
      }
      port = n;
    }
    run(h, port);
  };

  const applyPreset = (preset: Preset) => {
    setHost(preset.host);
    setPortStr(preset.port != null ? String(preset.port) : "");
    setPortErr(null);
    run(preset.host, preset.port);
  };

  const result = check.data;
  const errMsg = check.isError ? (isApiError(check.error) ? check.error.message : String(check.error)) : null;

  return (
    <div className="space-y-4">
      <ToolCard
        title={t("tools.utility.reachability.target")}
      >
        <form
          onSubmit={(e) => {
            e.preventDefault();
            submit();
          }}
        >
          <div className="flex flex-col gap-3 sm:flex-row sm:items-start">
            <div className="min-w-0 flex-1">
              <Field label={t("tools.utility.reachability.host")}>
                {(p) => (
                  <Input
                    {...p}
                    value={host}
                    onChange={(e) => setHost(e.target.value)}
                    placeholder="192.168.1.1"
                    spellCheck={false}
                    autoComplete="off"
                    autoCapitalize="off"
                    className="font-mono"
                  />
                )}
              </Field>
            </div>
            <div className="sm:w-44">
              <Field
                label={t("tools.utility.reachability.port")}
                optional={t("common.optional")}
                hint={t("tools.utility.reachability.portHint")}
                error={portErr}
              >
                {(p) => (
                  <Input
                    {...p}
                    value={portStr}
                    onChange={(e) => {
                      setPortStr(e.target.value.replace(/[^\d]/g, ""));
                      if (portErr) setPortErr(null);
                    }}
                    placeholder="443"
                    inputMode="numeric"
                    maxLength={5}
                    className="font-mono"
                  />
                )}
              </Field>
            </div>
            <div className="sm:mt-6">
              <Button
                type="submit"
                variant="primary"
                loading={check.isPending}
                disabled={!host.trim()}
                className="w-full sm:w-auto"
              >
                {t("tools.utility.reachability.check")}
              </Button>
            </div>
          </div>
        </form>

        <div className="mt-3 flex flex-wrap items-center gap-1.5">
          <span className="text-fg-muted mr-1 text-xs">{t("tools.utility.reachability.examples")}</span>
          {PRESETS.map((preset) => (
            <Button
              key={`${preset.host}:${preset.port ?? ""}`}
              size="sm"
              variant="ghost"
              className="font-mono text-xs"
              onClick={() => applyPreset(preset)}
            >
              {preset.port != null
                ? `${preset.host}:${preset.port}`
                : `${preset.host} · ${t("tools.utility.reachability.pingOnly")}`}
            </Button>
          ))}
        </div>
      </ToolCard>

      {errMsg ? (
        <ToolCard>
          <div className="text-danger flex items-start gap-2 text-sm">
            <AlertTriangle className="mt-0.5 size-4 shrink-0" />
            <span>{errMsg}</span>
          </div>
        </ToolCard>
      ) : result ? (
        <Results data={result} />
      ) : (
        <ToolCard>
          <p className="text-fg-muted text-sm">{t("tools.utility.reachability.empty")}</p>
        </ToolCard>
      )}
    </div>
  );
}

function Results({ data }: { data: ReachResult }) {
  const { t } = useTranslation();
  const { ping, tcp } = data;
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
        <span className="text-fg font-mono text-sm font-semibold">{data.host}</span>
        {data.ip && data.ip !== data.host && (
          <span className="text-fg-subtle flex items-center gap-1 font-mono text-xs">
            <ArrowRight className="size-4 shrink-0" />
            {data.ip}
            <CopyIconButton value={data.ip} label={t("tools.utility.reachability.copyIp")} />
          </span>
        )}
      </div>

      <div className={cn("grid gap-4", tcp && "md:grid-cols-2")}>
        {ping && (
          <ToolCard
            title={t("tools.utility.reachability.icmpPing")}
          >
            {ping.available === false ? (
              <div className="text-fg-muted flex items-start gap-2 text-sm">
                <Info className="text-fg-subtle mt-0.5 size-4 shrink-0" />
                <span>
                  {ping.error
                    ? t("tools.utility.reachability.pingUnavailableError", { error: ping.error })
                    : t("tools.utility.reachability.pingUnavailable")}
                </span>
              </div>
            ) : (
              <div className="flex items-center justify-between gap-4">
                <div className="min-w-0">
                  <Badge tone={ping.alive ? "success" : "danger"}>{ping.alive ? t("tools.utility.reachability.alive") : t("tools.utility.reachability.noReply")}</Badge>
                  <p className="text-fg-muted mt-1 text-xs">
                    {ping.alive
                      ? t("tools.utility.reachability.rttHint")
                      : ping.error || t("tools.utility.reachability.noEcho")}
                  </p>
                </div>
                {ping.alive && ping.rttMs != null && (
                  <div className="shrink-0 text-right">
                    <div className="text-fg text-base font-semibold tabular-nums">
                      {fmtMs(ping.rttMs)}
                      <span className="text-fg-muted ml-1 text-xs font-normal">ms</span>
                    </div>
                  </div>
                )}
              </div>
            )}
          </ToolCard>
        )}

        {tcp && (
          <ToolCard
            title={t("tools.utility.reachability.tcpPort", { port: tcp.port })}
          >
            <div className="flex items-center justify-between gap-4">
              <div className="min-w-0">
                <Badge tone={tcp.open ? "success" : "danger"}>{tcp.open ? t("tools.utility.reachability.open") : t("tools.utility.reachability.closed")}</Badge>
                <p className="text-fg-muted mt-1 text-xs">
                  {tcp.open ? t("tools.utility.reachability.handshakeDone") : tcp.error || t("tools.utility.reachability.refused")}
                </p>
              </div>
              <div className="shrink-0 text-right">
                <div className="text-fg-muted text-xs">
                  {tcp.open ? t("tools.utility.reachability.latency") : t("tools.utility.reachability.port")}
                </div>
                <div className="text-fg text-base font-semibold tabular-nums">
                  {tcp.open ? (
                    <>
                      {fmtMs(tcp.latencyMs)}
                      <span className="text-fg-muted ml-1 text-xs font-normal">ms</span>
                    </>
                  ) : (
                    tcp.port
                  )}
                </div>
              </div>
            </div>
          </ToolCard>
        )}
      </div>
    </div>
  );
}
