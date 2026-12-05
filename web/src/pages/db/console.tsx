import { useRef, useState, type KeyboardEvent as ReactKeyboardEvent } from "react";
import { useMutation } from "@tanstack/react-query";
import { Navigate, useParams } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { KeyRound, Loader2, Play, ScrollText } from "lucide-react";
import { api, unwrap, isApiError, type DbQueryResult } from "@/lib/api";
import { cn } from "@/lib/utils";
import { Button } from "@/ui/button";
import { Textarea } from "@/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/ui/select";
import { useToast } from "@/ui/toast";
import { connectionIdentity, useDbDatabases, useDbInstances } from "./shared";

/** Radix Select items can't carry an empty value; NUL can't be a DB name. */
const NO_SCOPE = "\u0000";

/**
 * The SQL console: one statement at a time against the instance, optionally
 * scoped to a database. The tab only renders for SQL engines with a control
 * grant; the server still authorizes and audits every run.
 */
export function DbConsolePage() {
  const { t } = useTranslation();
  const { instanceId } = useParams({ from: "/shell/db/$instanceId/console" });
  const toast = useToast();

  const instances = useDbInstances();
  const instance = instances.data?.find((row) => row.id === instanceId);
  const databases = useDbDatabases(instanceId);

  const [scope, setScope] = useState<string>(NO_SCOPE);
  const [statement, setStatement] = useState("");
  const [result, setResult] = useState<DbQueryResult | null>(null);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  // Session-local statement history, recalled with ↑ in an empty editor.
  const historyRef = useRef<string[]>([]);
  const indexRef = useRef<number | null>(null);

  const run = useMutation({
    mutationFn: async (input: { statement: string; database?: string }) =>
      unwrap(
        await api.POST("/db/{id}/query", {
          params: { path: { id: instanceId } },
          body: input,
        }),
      ),
    onSuccess: (res) => {
      setResult(res);
      setErrorMsg(null);
    },
    onError: (err) => {
      if (isApiError(err) && err.status === 403) {
        toast("error", t("db.console.runFailed"), err.message);
        return;
      }
      // 502 carries the engine's own message — shown verbatim.
      setErrorMsg(isApiError(err) ? err.message : t("common.unknownError"));
      setResult(null);
    },
  });

  if (instance && instance.engine !== "mysql") {
    return <Navigate to="/db/$instanceId" params={{ instanceId }} replace />;
  }

  const submit = () => {
    const trimmed = statement.trim();
    if (!trimmed || run.isPending) return;
    const history = historyRef.current;
    if (history[history.length - 1] !== trimmed) history.push(trimmed);
    indexRef.current = null;
    run.mutate({
      statement: trimmed,
      ...(scope !== NO_SCOPE ? { database: scope } : {}),
    });
  };

  const onKeyDown = (e: ReactKeyboardEvent<HTMLTextAreaElement>) => {
    if ((e.ctrlKey || e.metaKey) && e.key === "Enter") {
      e.preventDefault();
      submit();
      return;
    }
    const history = historyRef.current;
    if (e.key === "ArrowUp" && (statement === "" || indexRef.current !== null)) {
      if (history.length === 0) return;
      e.preventDefault();
      indexRef.current =
        indexRef.current === null ? history.length - 1 : Math.max(0, indexRef.current - 1);
      setStatement(history[indexRef.current]);
    } else if (e.key === "ArrowDown" && indexRef.current !== null) {
      e.preventDefault();
      if (indexRef.current < history.length - 1) {
        indexRef.current += 1;
        setStatement(history[indexRef.current]);
      } else {
        indexRef.current = null;
        setStatement("");
      }
    } else if (e.key !== "ArrowUp" && e.key !== "ArrowDown") {
      indexRef.current = null;
    }
  };

  const identity = instance ? connectionIdentity(instance) : null;

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-2">
        {identity !== null && (
          <>
            <span
              title={t("db.console.identityTitle")}
              className="text-fg-muted flex min-w-0 items-center gap-1.5 font-mono text-xs"
            >
              <KeyRound className="text-fg-subtle size-4 shrink-0" aria-hidden />
              <span className="truncate">{identity}</span>
            </span>
            <span className="text-fg-muted flex items-center gap-1.5 text-xs" title={t("db.console.auditedTitle")}>
              <ScrollText className="text-fg-subtle size-4" aria-hidden />
              {t("db.console.audited")}
            </span>
          </>
        )}
        <Select value={scope} onValueChange={setScope}>
          <SelectTrigger className="ml-auto w-48 sm:w-60" aria-label={t("db.console.scope")}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value={NO_SCOPE}>{t("db.console.noScope")}</SelectItem>
            {(databases.data ?? []).map((db) => (
              <SelectItem key={db.name} value={db.name}>
                {db.name}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Button
          variant="primary"
          loading={run.isPending}
          disabled={statement.trim() === ""}
          onClick={submit}
        >
          {!run.isPending && <Play className="size-4" aria-hidden />}
          {t("db.console.run")}
        </Button>
      </div>

      <Textarea
        value={statement}
        onChange={(e) => setStatement(e.target.value)}
        onKeyDown={onKeyDown}
        placeholder={t("db.console.placeholder")}
        aria-label={t("db.console.statementAria")}
        autoComplete="off"
        autoCorrect="off"
        autoCapitalize="off"
        spellCheck={false}
        className="min-h-28 font-mono text-xs"
      />
      <p className="text-fg-muted text-xs">
        {t("db.console.runHint")} · {t("db.console.historyHint")}
      </p>

      <ResultPane result={result} errorMsg={errorMsg} pending={run.isPending} />
    </div>
  );
}

function ResultPane({
  result,
  errorMsg,
  pending,
}: {
  result: DbQueryResult | null;
  errorMsg: string | null;
  pending: boolean;
}) {
  const { t } = useTranslation();
  const hasColumns = result !== null && result.columns.length > 0;

  return (
    <div className="card overflow-hidden">
      {pending ? (
        <div className="flex items-center justify-center py-12">
          <Loader2 aria-hidden className="text-fg-subtle size-4 animate-spin" />
          <span className="sr-only">{t("common.loading")}</span>
        </div>
      ) : errorMsg !== null ? (
        <pre role="alert" className="text-danger overflow-x-auto px-4 py-3 font-mono text-xs whitespace-pre-wrap">
          {errorMsg}
        </pre>
      ) : result === null ? (
        <p className="text-fg-muted px-4 py-8 text-center text-sm">{t("db.console.idle")}</p>
      ) : (
        <>
          {result.truncated && (
            <div className="bg-warning-soft text-warning-soft-fg border-edge border-b px-4 py-2 text-xs" role="status">
              {t("db.console.truncatedBanner", { count: result.rows.length })}
            </div>
          )}

          {hasColumns ? (
            <div className="max-h-96 overflow-auto">
              <table className="w-full border-collapse font-mono text-xs tabular-nums">
                <thead>
                  <tr>
                    {result.columns.map((col, i) => (
                      <th
                        key={i}
                        className="bg-bg-subtle text-fg-muted sticky top-0 h-8 px-3 text-left font-medium whitespace-nowrap"
                      >
                        {col}
                      </th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {result.rows.map((row, i) => (
                    <tr key={i} className="border-edge border-t">
                      {row.map((cell, j) => (
                        <td
                          key={j}
                          className={cn(
                            "h-8 px-3 py-1 whitespace-pre",
                            cell === "NULL" ? "text-fg-subtle italic" : "text-fg",
                          )}
                        >
                          {cell}
                        </td>
                      ))}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          ) : (
            <p className="text-fg px-4 py-6 text-sm">{t("db.console.rowsAffected", { count: result.rowsAffected })}</p>
          )}

          <div className="bg-bg-subtle border-edge text-fg-muted flex items-center justify-between gap-3 border-t px-3 py-1.5 text-xs tabular-nums">
            <span>
              {hasColumns
                ? t("db.console.rows", { count: result.rows.length })
                : t("db.console.rowsAffected", { count: result.rowsAffected })}
            </span>
            <span>{t("db.console.duration", { ms: result.durationMs.toFixed(1) })}</span>
          </div>
        </>
      )}
    </div>
  );
}
