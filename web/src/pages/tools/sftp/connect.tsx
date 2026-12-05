import { useState, type FormEvent } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { Link } from "@tanstack/react-router";
import { Server } from "lucide-react";
import { api, isApiError, unwrap, type ApiSchemas } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { SHELL } from "@/lib/perms";
import { Button } from "@/ui/button";
import { Field } from "@/ui/field";
import { Input, PasswordInput, Textarea } from "@/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/ui/select";
import { SkeletonRows } from "@/ui/skeleton";
import { EmptyState } from "@/ui/states";
import type { SftpSession } from "./shared";

/** ConnectPanel fills an empty pane: a saved SSH host in one click, or a typed-in server. */
export function ConnectPanel({ onConnected, onCancel }: { onConnected: (s: SftpSession) => void; onCancel?: () => void }) {
  const { t } = useTranslation();
  const { can } = useAuth();
  const [error, setError] = useState<string | null>(null);
  const canManual = can("system/ssh", SHELL);
  const hosts = useQuery({
    queryKey: ["ssh-hosts"],
    queryFn: async () => unwrap(await api.GET("/ssh-hosts")),
  });
  const usable = (hosts.data ?? []).filter((h) => can("system/ssh", SHELL) || can(`ssh/${h.id}`, SHELL));

  const connect = useMutation({
    mutationFn: async (body: ApiSchemas["SftpConnect"]) =>
      unwrap(await api.POST("/sftp/sessions", { body })),
    onSuccess: onConnected,
    onError: (err) => setError(isApiError(err) ? err.message : t("common.unknownError")),
  });

  const [form, setForm] = useState({ host: "", port: "22", username: "", authType: "password" as "password" | "key", secret: "", passphrase: "" });
  const update = (patch: Partial<typeof form>) => setForm((prev) => ({ ...prev, ...patch }));
  const manual = (e: FormEvent) => {
    e.preventDefault();
    setError(null);
    connect.mutate({
      host: form.host.trim(), port: Number(form.port) || 22, username: form.username.trim(), authType: form.authType,
      secret: form.secret, ...(form.passphrase ? { passphrase: form.passphrase } : {}),
    });
  };

  return (
    <div className="mx-auto w-full max-w-lg space-y-6 overflow-y-auto p-4">
      <section>
        <h2 className="text-fg mb-2 text-sm font-medium">{t("tools.sftp.connect.hosts")}</h2>
        {hosts.isLoading ? (
          <SkeletonRows rows={3} />
        ) : usable.length === 0 ? (
          <EmptyState
            title={t("tools.sftp.connect.noHosts")}
            action={<Link to="/ssh-hosts" className="text-accent text-sm font-medium hover:underline">{t("tools.sftp.connect.addHost")}</Link>}
          />
        ) : (
          <ul className="border-edge divide-edge divide-y rounded-lg border">
            {usable.map((h) => (
              <li key={h.id}>
                <button
                  type="button"
                  disabled={connect.isPending}
                  className="hover:bg-surface-hover flex w-full items-center gap-3 px-3 py-2 text-left transition-colors disabled:opacity-50"
                  onClick={() => {
                    setError(null);
                    connect.mutate({ hostId: h.id });
                  }}
                >
                  <Server className="text-fg-subtle size-4 shrink-0" aria-hidden />
                  <span className="min-w-0">
                    <span className="text-fg block truncate text-sm font-medium">{h.name}</span>
                    <span className="text-fg-muted block truncate font-mono text-xs">{`${h.username}@${h.hostname}:${h.port}`}</span>
                  </span>
                </button>
              </li>
            ))}
          </ul>
        )}
      </section>

      {canManual && (
        <form className="space-y-3" onSubmit={manual}>
          <h2 className="text-fg text-sm font-medium">{t("tools.sftp.connect.manual")}</h2>
          <div className="grid grid-cols-[1fr_6rem] gap-3">
            <Field label={t("tools.sftp.connect.host")}>
              {(p) => <Input {...p} className="font-mono" placeholder="192.168.1.10" value={form.host} onChange={(e) => update({ host: e.target.value })} />}
            </Field>
            <Field label={t("tools.sftp.connect.port")}>
              {(p) => <Input {...p} inputMode="numeric" value={form.port} onChange={(e) => update({ port: e.target.value })} />}
            </Field>
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={t("tools.sftp.connect.username")}>
              {(p) => <Input {...p} autoComplete="off" value={form.username} onChange={(e) => update({ username: e.target.value })} />}
            </Field>
            <Field label={t("tools.sftp.connect.auth")}>
              {() => (
                <Select value={form.authType} onValueChange={(v) => update({ authType: v as "password" | "key", secret: "" })}>
                  <SelectTrigger>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="password">{t("tools.sftp.connect.password")}</SelectItem>
                    <SelectItem value="key">{t("tools.sftp.connect.key")}</SelectItem>
                  </SelectContent>
                </Select>
              )}
            </Field>
          </div>
          {form.authType === "password" ? (
            <Field label={t("tools.sftp.connect.password")}>
              {(p) => <PasswordInput {...p} autoComplete="new-password" value={form.secret} onChange={(e) => update({ secret: e.target.value })} />}
            </Field>
          ) : (
            <>
              <Field label={t("tools.sftp.connect.key")}>
                {(p) => <Textarea {...p} rows={4} className="font-mono text-xs" placeholder="-----BEGIN OPENSSH PRIVATE KEY-----" value={form.secret} onChange={(e) => update({ secret: e.target.value })} />}
              </Field>
              <Field label={t("tools.sftp.connect.passphrase")} optional={t("common.optional")}>
                {(p) => <PasswordInput {...p} autoComplete="new-password" value={form.passphrase} onChange={(e) => update({ passphrase: e.target.value })} />}
              </Field>
            </>
          )}
          <p className="text-fg-muted text-xs">{t("tools.sftp.connect.notStored")}</p>
          <div className="flex gap-2">
            <Button type="submit" variant="primary" loading={connect.isPending} disabled={!form.host.trim() || !form.username.trim() || !form.secret}>
              {t("tools.sftp.connect.submit")}
            </Button>
            {onCancel && (
              <Button variant="ghost" onClick={onCancel}>
                {t("common.cancel")}
              </Button>
            )}
          </div>
        </form>
      )}
      {!canManual && onCancel && (
        <Button variant="ghost" onClick={onCancel}>
          {t("common.cancel")}
        </Button>
      )}
      {error && (
        <p role="alert" className="bg-danger-soft text-danger-soft-fg rounded-lg px-3 py-2 text-sm break-words">
          {error}
        </p>
      )}
    </div>
  );
}
