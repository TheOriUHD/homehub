import { Fragment, useEffect, useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import {
  Bell,
  BellRing,
  CheckCircle2,
  Mail,
  MessageSquare,
  Pencil,
  Send,
  Trash2,
  Webhook,
  XCircle,
  type LucideIcon,
} from "lucide-react";
import {
  api,
  unwrap,
  isApiError,
  type Channel,
  type ChannelInput,
  type TestConnectionResult,
} from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { LOOK, type Look } from "@/lib/look";
import { cn } from "@/lib/utils";
import { Card, CardBody, CardHeader } from "@/ui/card";
import { Button } from "@/ui/button";
import { Input, PasswordInput } from "@/ui/input";
import { Field } from "@/ui/field";
import { PageHeader } from "@/ui/page-header";
import { Switch } from "@/ui/switch";
import { Dialog, DialogContent } from "@/ui/dialog";
import { ConfirmDialog } from "@/ui/confirm";
import { CopyBlock } from "@/ui/misc";
import { EmptyState, ErrorState } from "@/ui/states";
import { Skeleton, SkeletonRows } from "@/ui/skeleton";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { useToast } from "@/ui/toast";

export function AppSettingsPage() {
  const { t } = useTranslation();
  const { can } = useAuth();

  return (
    <div className="space-y-4">
      <PageHeader title={t("settingsPage.title")} context={t("settingsPage.subtitle")} />
      <div className="grid items-start gap-4 lg:grid-cols-2">
        <div className="min-w-0 space-y-4">
          {can("system/settings", "configure") && <LookCard />}
          <GeneralCard />
          {can("system/settings", "configure") && <OidcCard />}
        </div>
        <div className="min-w-0 space-y-4">
          <RetentionCard />
          <HistoryRetentionCard />
        </div>
      </div>
      <ChannelsCard />
    </div>
  );
}

// ---- look ------------------------------------------------------------------

/**
 * LookCard switches the app between the classic look and Liquid Glass, for
 * everyone. The look is fixed for the life of a page, so a change reloads this
 * one; everyone else gets it on their next load.
 */
function LookCard() {
  const { t } = useTranslation();
  const toast = useToast();
  const save = useMutation({
    mutationFn: async (look: Look) => unwrap(await api.PATCH("/settings", { body: { look } })),
    onSuccess: () => {
      toast("success", t("settingsPage.look.saved"));
      window.setTimeout(() => window.location.reload(), 600);
    },
  });
  const options: { value: Look; label: string; hint: string }[] = [
    { value: "glass", label: t("settingsPage.look.glass"), hint: t("settingsPage.look.glassHint") },
    { value: "classic", label: t("settingsPage.look.classic"), hint: t("settingsPage.look.classicHint") },
    { value: "console", label: t("settingsPage.look.console"), hint: t("settingsPage.look.consoleHint") },
  ];
  const error = save.error && isApiError(save.error) ? save.error.message : null;
  return (
    <Card>
      <CardHeader title={t("settingsPage.look.title")} description={t("settingsPage.look.intro")} />
      <CardBody>
        <div role="radiogroup" aria-label={t("settingsPage.look.title")} className="grid gap-2 sm:grid-cols-3">
          {options.map((option) => {
            const current = option.value === LOOK;
            return (
              <button
                key={option.value}
                type="button"
                role="radio"
                aria-checked={current}
                disabled={save.isPending}
                onClick={() => !current && save.mutate(option.value)}
                className={cn(
                  "flex cursor-pointer flex-col items-start gap-1 rounded-lg border p-3 text-left transition-colors",
                  "disabled:cursor-wait disabled:opacity-60",
                  current ? "border-accent bg-accent-soft" : "border-edge hover:border-edge-strong hover:bg-surface-hover",
                )}
              >
                <span className="text-fg text-sm font-medium">{option.label}</span>
                <span className="text-fg-muted text-xs">{option.hint}</span>
              </button>
            );
          })}
        </div>
        {error && <p className="text-danger mt-2 text-sm">{error}</p>}
      </CardBody>
    </Card>
  );
}

// ---- general ---------------------------------------------------------------

function GeneralCard() {
  const { t } = useTranslation();
  const toast = useToast();
  const queryClient = useQueryClient();

  const settings = useQuery({
    queryKey: ["settings"],
    queryFn: async () => unwrap(await api.GET("/settings")),
  });

  const [appUrl, setAppUrl] = useState("");
  const [sessionTtl, setSessionTtl] = useState("");
  useEffect(() => {
    if (settings.data) {
      setAppUrl(settings.data.appUrl);
      setSessionTtl(String(settings.data.sessionTtlHours));
    }
  }, [settings.data]);

  const save = useMutation({
    mutationFn: async () =>
      unwrap(
        await api.PATCH("/settings", {
          body: { appUrl, sessionTtlHours: Number(sessionTtl) },
        }),
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["settings"] });
      toast("success", t("settingsPage.saved"));
    },
  });

  const error = save.error && isApiError(save.error) ? save.error.message : null;

  return (
    <Card>
      {settings.isLoading ? (
        <CardBody className="space-y-4">
          <Skeleton className="h-8 w-full" />
          <Skeleton className="h-8 w-full" />
        </CardBody>
      ) : settings.isError ? (
        <ErrorState error={settings.error} onRetry={() => void settings.refetch()} />
      ) : (
        <>
          <CardHeader title={t("settingsPage.general")} />
          <CardBody>
            <form
              className="space-y-4"
              onSubmit={(e) => {
                e.preventDefault();
                save.mutate();
              }}
            >
              <Field label={t("settingsPage.appUrl")} hint={t("settingsPage.appUrlHint")} error={error}>
                {(p) => (
                  <Input
                    {...p}
                    type="url"
                    placeholder="https://hub.example.com"
                    value={appUrl}
                    onChange={(e) => setAppUrl(e.target.value)}
                  />
                )}
              </Field>
              <Field label={t("settingsPage.sessionTtl")} hint={t("settingsPage.sessionTtlHint")}>
                {(p) => (
                  <Input
                    {...p}
                    type="number"
                    min={1}
                    max={8760}
                    required
                    className="w-32"
                    value={sessionTtl}
                    onChange={(e) => setSessionTtl(e.target.value)}
                  />
                )}
              </Field>
              <div className="flex justify-end">
                <Button type="submit" variant="primary" loading={save.isPending}>
                  {save.isPending ? t("common.saving") : t("settingsPage.saveChanges")}
                </Button>
              </div>
            </form>
          </CardBody>
        </>
      )}
    </Card>
  );
}

// ---- sign-in provider ------------------------------------------------------

function OidcCard() {
  const { t } = useTranslation();
  const toast = useToast();
  const queryClient = useQueryClient();

  const settings = useQuery({
    queryKey: ["oidc-settings"],
    queryFn: async () => unwrap(await api.GET("/settings/oidc")),
  });

  const [enabled, setEnabled] = useState(false);
  const [issuerUrl, setIssuerUrl] = useState("");
  const [clientId, setClientId] = useState("");
  const [clientSecret, setClientSecret] = useState("");
  const [buttonLabel, setButtonLabel] = useState("");
  useEffect(() => {
    if (settings.data) {
      setEnabled(settings.data.enabled);
      setIssuerUrl(settings.data.issuerUrl);
      setClientId(settings.data.clientId);
      setButtonLabel(settings.data.buttonLabel);
      setClientSecret("");
    }
  }, [settings.data]);

  const save = useMutation({
    mutationFn: async () =>
      unwrap(
        await api.PUT("/settings/oidc", {
          body: { enabled, issuerUrl, clientId, buttonLabel, ...(clientSecret ? { clientSecret } : {}) },
        }),
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["oidc-settings"] });
      void queryClient.invalidateQueries({ queryKey: ["oidc-login-config"] });
      toast("success", t("settingsPage.saved"));
    },
  });

  const test = useMutation({
    mutationFn: async () => unwrap(await api.POST("/settings/oidc/test", { body: { issuerUrl } })),
  });

  const error = save.error && isApiError(save.error) ? save.error.message : null;

  if (settings.isError) return null;
  if (settings.isLoading || !settings.data) {
    return (
      <Card>
        <CardBody className="space-y-4">
          <Skeleton className="h-8 w-full" />
          <Skeleton className="h-8 w-full" />
        </CardBody>
      </Card>
    );
  }

  return (
    <Card>
      <CardHeader title={t("settingsPage.oidc.title")} description={t("settingsPage.oidc.intro")} />
      <CardBody>
        <form
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault();
            save.mutate();
          }}
        >
          <label className="text-fg flex items-center justify-between gap-3 text-sm font-medium">
            {t("settingsPage.oidc.enabled")}
            <Switch checked={enabled} onCheckedChange={setEnabled} />
          </label>
          <Field label={t("settingsPage.oidc.issuer")} hint={t("settingsPage.oidc.issuerHint")} error={error}>
            {(p) => (
              <Input
                {...p}
                type="url"
                placeholder="https://id.example.com"
                value={issuerUrl}
                onChange={(e) => setIssuerUrl(e.target.value)}
              />
            )}
          </Field>
          <Field label={t("settingsPage.oidc.clientId")}>
            {(p) => <Input {...p} value={clientId} onChange={(e) => setClientId(e.target.value)} />}
          </Field>
          <Field
            label={t("settingsPage.oidc.clientSecret")}
            hint={settings.data.hasClientSecret ? t("settingsPage.oidc.clientSecretKeep") : undefined}
          >
            {(p) => (
              <PasswordInput
                {...p}
                autoComplete="off"
                value={clientSecret}
                onChange={(e) => setClientSecret(e.target.value)}
              />
            )}
          </Field>
          <Field label={t("settingsPage.oidc.buttonLabel")}>
            {(p) => (
              <Input {...p} maxLength={60} value={buttonLabel} onChange={(e) => setButtonLabel(e.target.value)} />
            )}
          </Field>
          {settings.data.callbackUrl ? (
            <div className="space-y-1">
              <CopyBlock label={t("settingsPage.oidc.callback")} value={settings.data.callbackUrl} />
              <p className="text-fg-muted text-xs">{t("settingsPage.oidc.callbackHint")}</p>
            </div>
          ) : (
            <p className="text-danger text-sm">{t("settingsPage.oidc.noAppUrl")}</p>
          )}
          {test.data && (
            <p
              className={`flex items-center gap-1.5 text-sm ${test.data.ok ? "text-success-soft-fg" : "text-danger-soft-fg"}`}
              role="status"
            >
              {test.data.ok ? (
                <CheckCircle2 className="size-4 shrink-0" />
              ) : (
                <XCircle className="size-4 shrink-0" />
              )}
              <span className="min-w-0 break-words">
                {test.data.ok ? t("settingsPage.oidc.testOk") : test.data.message || t("settingsPage.oidc.testFailed")}
              </span>
            </p>
          )}
          <div className="flex justify-end gap-2">
            <Button
              type="button"
              variant="secondary"
              disabled={!issuerUrl.trim()}
              loading={test.isPending}
              onClick={() => test.mutate()}
            >
              {t("settingsPage.oidc.test")}
            </Button>
            <Button type="submit" variant="primary" loading={save.isPending}>
              {save.isPending ? t("common.saving") : t("settingsPage.saveChanges")}
            </Button>
          </div>
        </form>
      </CardBody>
    </Card>
  );
}

// ---- metric retention ------------------------------------------------------

function RetentionCard() {
  const { t } = useTranslation();
  const toast = useToast();
  const queryClient = useQueryClient();

  const settings = useQuery({
    queryKey: ["settings"],
    queryFn: async () => unwrap(await api.GET("/settings")),
  });

  const [rawHours, setRawHours] = useState("");
  const [fiveMinDays, setFiveMinDays] = useState("");
  const [hourlyDays, setHourlyDays] = useState("");
  useEffect(() => {
    if (settings.data) {
      setRawHours(String(settings.data.metricsRawRetentionHours));
      setFiveMinDays(String(settings.data.metrics5mRetentionDays));
      setHourlyDays(String(settings.data.metrics1hRetentionDays));
    }
  }, [settings.data]);

  const save = useMutation({
    mutationFn: async () =>
      unwrap(
        await api.PATCH("/settings", {
          body: {
            metricsRawRetentionHours: Number(rawHours),
            metrics5mRetentionDays: Number(fiveMinDays),
            metrics1hRetentionDays: Number(hourlyDays),
          },
        }),
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["settings"] });
      toast("success", t("settingsPage.saved"));
    },
  });

  const error = save.error && isApiError(save.error) ? save.error.message : null;

  // The general card above surfaces settings load errors with a retry.
  if (settings.isError) return null;

  if (settings.isLoading) {
    return (
      <Card>
        <CardBody className="space-y-4">
          <Skeleton className="h-8 w-full" />
          <Skeleton className="h-8 w-full" />
          <Skeleton className="h-8 w-full" />
        </CardBody>
      </Card>
    );
  }

  return (
    <Card>
      <CardHeader title={t("settingsPage.retention.title")} description={t("settingsPage.retention.intro")} />
      <CardBody>
        <form
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault();
            save.mutate();
          }}
        >
          <Field
            label={t("settingsPage.retention.raw")}
            hint={t("settingsPage.retention.rawHint")}
            error={error}
          >
            {(p) => (
              <Input
                {...p}
                type="number"
                min={6}
                max={720}
                required
                className="w-32"
                value={rawHours}
                onChange={(e) => setRawHours(e.target.value)}
              />
            )}
          </Field>
          <Field label={t("settingsPage.retention.fiveMin")} hint={t("settingsPage.retention.fiveMinHint")}>
            {(p) => (
              <Input
                {...p}
                type="number"
                min={1}
                max={365}
                required
                className="w-32"
                value={fiveMinDays}
                onChange={(e) => setFiveMinDays(e.target.value)}
              />
            )}
          </Field>
          <Field label={t("settingsPage.retention.hourly")} hint={t("settingsPage.retention.hourlyHint")}>
            {(p) => (
              <Input
                {...p}
                type="number"
                min={7}
                max={3650}
                required
                className="w-32"
                value={hourlyDays}
                onChange={(e) => setHourlyDays(e.target.value)}
              />
            )}
          </Field>
          <div className="flex justify-end">
            <Button type="submit" variant="primary" loading={save.isPending}>
              {save.isPending ? t("common.saving") : t("settingsPage.saveChanges")}
            </Button>
          </div>
        </form>
      </CardBody>
    </Card>
  );
}

// ---- history retention -----------------------------------------------------

function HistoryRetentionCard() {
  const { t } = useTranslation();
  const toast = useToast();
  const queryClient = useQueryClient();

  const settings = useQuery({
    queryKey: ["settings"],
    queryFn: async () => unwrap(await api.GET("/settings")),
  });

  const [auditDays, setAuditDays] = useState("");
  const [patchpilotDays, setPatchpilotDays] = useState("");
  useEffect(() => {
    if (settings.data) {
      setAuditDays(String(settings.data.auditRetentionDays));
      setPatchpilotDays(String(settings.data.patchpilotRetentionDays));
    }
  }, [settings.data]);

  const save = useMutation({
    mutationFn: async () =>
      unwrap(
        await api.PATCH("/settings", {
          body: {
            auditRetentionDays: Number(auditDays),
            patchpilotRetentionDays: Number(patchpilotDays),
          },
        }),
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["settings"] });
      toast("success", t("settingsPage.saved"));
    },
  });

  const error = save.error && isApiError(save.error) ? save.error.message : null;

  // The general card surfaces load errors; the metric card shows the skeleton.
  if (settings.isError || settings.isLoading) return null;

  return (
    <Card>
      <CardHeader title={t("settingsPage.history.title")} description={t("settingsPage.history.intro")} />
      <CardBody>
        <form
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault();
            save.mutate();
          }}
        >
          <Field label={t("settingsPage.history.audit")} hint={t("settingsPage.history.auditHint")} error={error}>
            {(p) => (
              <Input
                {...p}
                type="number"
                min={30}
                max={3650}
                required
                className="w-32"
                value={auditDays}
                onChange={(e) => setAuditDays(e.target.value)}
              />
            )}
          </Field>
          <Field label={t("settingsPage.history.patchpilot")} hint={t("settingsPage.history.patchpilotHint")}>
            {(p) => (
              <Input
                {...p}
                type="number"
                min={7}
                max={3650}
                required
                className="w-32"
                value={patchpilotDays}
                onChange={(e) => setPatchpilotDays(e.target.value)}
              />
            )}
          </Field>
          <div className="flex justify-end">
            <Button type="submit" variant="primary" loading={save.isPending}>
              {save.isPending ? t("common.saving") : t("settingsPage.saveChanges")}
            </Button>
          </div>
        </form>
      </CardBody>
    </Card>
  );
}

// ---- outbound channels -----------------------------------------------------

type ChannelType = Channel["type"];

export const channelTypeIcon: Record<ChannelType, LucideIcon> = {
  webhook: Webhook,
  email: Mail,
  ntfy: BellRing,
  gotify: Bell,
  telegram: Send,
  discord: MessageSquare,
};

type ChannelFieldSpec = {
  key: string;
  labelKey: string;
  hintKey?: string;
  secret?: boolean;
  required?: boolean;
  numeric?: boolean;
  defaultValue?: string;
};

/** Per-type form fields. Secret keys are stored write-only server-side. */
const channelFields: Record<ChannelType, ChannelFieldSpec[]> = {
  webhook: [
    { key: "url", required: true, labelKey: "channels.fields.url" },
    { key: "authHeader", labelKey: "channels.fields.authHeader", hintKey: "channels.fields.authHeaderHint" },
    { key: "authValue", secret: true, labelKey: "channels.fields.authValue" },
  ],
  email: [
    { key: "host", required: true, labelKey: "channels.fields.smtpHost" },
    { key: "port", required: true, numeric: true, defaultValue: "587", labelKey: "channels.fields.smtpPort" },
    { key: "from", required: true, labelKey: "channels.fields.from" },
    { key: "username", secret: true, labelKey: "channels.fields.username" },
    { key: "password", secret: true, labelKey: "channels.fields.password" },
  ],
  ntfy: [
    { key: "server", required: true, defaultValue: "https://ntfy.sh", labelKey: "channels.fields.server" },
    { key: "topic", required: true, labelKey: "channels.fields.topic" },
    { key: "token", secret: true, labelKey: "channels.fields.token" },
  ],
  gotify: [
    { key: "server", required: true, labelKey: "channels.fields.server" },
    { key: "token", secret: true, required: true, labelKey: "channels.fields.token" },
  ],
  telegram: [
    { key: "chatId", required: true, labelKey: "channels.fields.chatId" },
    { key: "botToken", secret: true, required: true, labelKey: "channels.fields.botToken" },
  ],
  discord: [
    { key: "webhookUrl", secret: true, required: true, labelKey: "channels.fields.webhookUrl", hintKey: "channels.fields.webhookUrlHint" },
  ],
};

function ChannelsCard() {
  const { t } = useTranslation();
  const toast = useToast();
  const queryClient = useQueryClient();

  const channels = useQuery({
    queryKey: ["channels"],
    queryFn: async () => unwrap(await api.GET("/channels")),
    retry: (count, err) => !(isApiError(err) && err.status === 403) && count < 2,
  });

  const [editorOpen, setEditorOpen] = useState(false);
  const [editing, setEditing] = useState<Channel | null>(null);
  const [deleting, setDeleting] = useState<Channel | null>(null);
  const [testResults, setTestResults] = useState<Record<string, TestConnectionResult>>({});

  const toggle = useMutation({
    mutationFn: async ({ channel, enabled }: { channel: Channel; enabled: boolean }) =>
      unwrap(
        await api.PATCH("/channels/{id}", {
          params: { path: { id: channel.id } },
          body: { type: channel.type, name: channel.name, config: channel.config, enabled },
        }),
      ),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["channels"] }),
    onError: (err) => toast("error", isApiError(err) ? err.message : t("common.unknownError")),
  });

  const test = useMutation({
    mutationFn: async (id: string) =>
      unwrap(await api.POST("/channels/{id}/test", { params: { path: { id } } })),
    onSuccess: (result, id) => setTestResults((prev) => ({ ...prev, [id]: result })),
    onError: (err, id) =>
      setTestResults((prev) => ({
        ...prev,
        [id]: { ok: false, message: isApiError(err) ? err.message : t("common.unknownError") },
      })),
  });

  const remove = useMutation({
    mutationFn: async (id: string) =>
      unwrap(await api.DELETE("/channels/{id}", { params: { path: { id } } })),
    onSuccess: () => {
      setDeleting(null);
      toast("success", t("channels.deleted"));
      void queryClient.invalidateQueries({ queryKey: ["channels"] });
    },
    onError: (err) => toast("error", isApiError(err) ? err.message : t("common.unknownError")),
  });

  // Notification channels are admin-only (system/notifications) — anyone
  // else simply doesn't see the card.
  if (channels.isError && isApiError(channels.error) && channels.error.status === 403) return null;

  return (
    <Card>
      <CardHeader
        title={t("channels.title")}
        description={t("channels.intro")}
        actions={
          <Button
            size="sm"
            variant="secondary"
            onClick={() => {
              setEditing(null);
              setEditorOpen(true);
            }}
          >
            {t("channels.add")}
          </Button>
        }
      />
      {channels.isLoading ? (
        <SkeletonRows rows={2} className="p-4" />
      ) : channels.isError ? (
        <ErrorState error={channels.error} onRetry={() => void channels.refetch()} />
      ) : (channels.data ?? []).length === 0 ? (
        <EmptyState title={t("channels.empty.title")} body={t("channels.empty.body")} />
      ) : (
        <Table>
          <THead>
            <TR>
              <TH>{t("common.name")}</TH>
              <TH className="hidden sm:table-cell">{t("settingsPage.channelType")}</TH>
              <TH>{t("common.enabled")}</TH>
              <TH className="text-right">{t("common.actions")}</TH>
            </TR>
          </THead>
          <TBody>
            {channels.data!.map((channel) => {
              const Icon = channelTypeIcon[channel.type];
              const result = testResults[channel.id];
              const testing = test.isPending && test.variables === channel.id;
              return (
                <Fragment key={channel.id}>
                  <TR>
                    <TD>
                      <span className="flex min-w-0 items-center gap-2">
                        <Icon className="text-fg-subtle size-4 shrink-0" />
                        <span className="text-fg truncate font-medium">{channel.name}</span>
                      </span>
                    </TD>
                    <TD className="text-fg-muted hidden sm:table-cell">{t(`channels.types.${channel.type}`)}</TD>
                    <TD>
                      <div className="flex">
                        <Switch
                          checked={channel.enabled}
                          disabled={toggle.isPending}
                          aria-label={t("channels.toggleAria", { name: channel.name })}
                          onCheckedChange={(enabled) => toggle.mutate({ channel, enabled })}
                        />
                      </div>
                    </TD>
                    <TD>
                      <div className="flex items-center justify-end gap-1">
                        <Button size="sm" variant="secondary" loading={testing} onClick={() => test.mutate(channel.id)}>
                          {t("channels.test")}
                        </Button>
                        <Button
                          size="icon"
                          variant="ghost"
                          aria-label={t("common.edit")}
                          onClick={() => {
                            setEditing(channel);
                            setEditorOpen(true);
                          }}
                        >
                          <Pencil className="size-4" />
                        </Button>
                        <Button
                          size="icon"
                          variant="danger-ghost"
                          aria-label={t("common.delete")}
                          onClick={() => setDeleting(channel)}
                        >
                          <Trash2 className="size-4" />
                        </Button>
                      </div>
                    </TD>
                  </TR>
                  {result && (
                    <TR>
                      <TD colSpan={4}>
                        <p
                          className={`flex items-center gap-1.5 text-sm ${result.ok ? "text-success-soft-fg" : "text-danger-soft-fg"}`}
                          role="status"
                        >
                          {result.ok ? (
                            <CheckCircle2 className="size-4 shrink-0" />
                          ) : (
                            <XCircle className="size-4 shrink-0" />
                          )}
                          {result.message || (result.ok ? t("channels.testOk") : t("channels.testFailed"))}
                        </p>
                      </TD>
                    </TR>
                  )}
                </Fragment>
              );
            })}
          </TBody>
        </Table>
      )}

      <ChannelEditor open={editorOpen} onOpenChange={setEditorOpen} channel={editing} />

      <ConfirmDialog
        open={deleting !== null}
        onOpenChange={(open) => !open && setDeleting(null)}
        title={t("channels.deleteConfirmTitle", { name: deleting?.name ?? "" })}
        body={t("channels.deleteConfirmBody")}
        confirmLabel={t("settingsPage.deleteChannel")}
        loading={remove.isPending}
        onConfirm={() => deleting && remove.mutate(deleting.id)}
      />
    </Card>
  );
}

export function ChannelEditor({
  open,
  onOpenChange,
  channel,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  channel: Channel | null;
}) {
  const { t } = useTranslation();
  const toast = useToast();
  const queryClient = useQueryClient();

  const [type, setType] = useState<ChannelType | null>(null);
  const [name, setName] = useState("");
  const [values, setValues] = useState<Record<string, string>>({});

  useEffect(() => {
    if (!open) return;
    if (channel) {
      setType(channel.type);
      setName(channel.name);
      const seeded: Record<string, string> = {};
      for (const spec of channelFields[channel.type]) {
        if (!spec.secret) {
          const v = channel.config[spec.key];
          seeded[spec.key] = v == null ? "" : String(v);
        }
      }
      setValues(seeded);
    } else {
      setType(null);
      setName("");
      setValues({});
    }
  }, [open, channel]);

  const pickType = (next: ChannelType) => {
    setType(next);
    const seeded: Record<string, string> = {};
    for (const spec of channelFields[next]) {
      if (spec.defaultValue) seeded[spec.key] = spec.defaultValue;
    }
    setValues(seeded);
  };

  const save = useMutation({
    mutationFn: async (body: ChannelInput) =>
      channel
        ? unwrap(await api.PATCH("/channels/{id}", { params: { path: { id: channel.id } }, body }))
        : unwrap(await api.POST("/channels", { body })),
    onSuccess: () => {
      toast("success", channel ? t("channels.updated") : t("channels.created"));
      void queryClient.invalidateQueries({ queryKey: ["channels"] });
      onOpenChange(false);
    },
  });

  const specs = useMemo(() => (type ? channelFields[type] : []), [type]);

  const valid =
    type !== null &&
    name.trim().length > 0 &&
    specs.every((spec) => {
      if (!spec.required) return true;
      // Required secrets may stay empty on edit ("leave empty to keep").
      if (spec.secret && channel) return true;
      return (values[spec.key] ?? "").trim().length > 0;
    });

  const submit = () => {
    if (!valid || !type) return;
    const config: Record<string, unknown> = {};
    const secrets: Record<string, string> = {};
    for (const spec of specs) {
      const raw = (values[spec.key] ?? "").trim();
      if (spec.secret) {
        if (raw) secrets[spec.key] = raw;
      } else if (raw) {
        config[spec.key] = spec.numeric ? Number(raw) : raw;
      }
    }
    save.mutate({
      type,
      name: name.trim(),
      config,
      enabled: channel?.enabled ?? true,
      ...(Object.keys(secrets).length > 0 ? { secrets } : {}),
    });
  };

  const apiError = save.error && isApiError(save.error) ? save.error.message : null;

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        title={channel ? t("channels.editTitle", { name: channel.name }) : t("channels.add")}
        description={type === null ? t("channels.pickType") : undefined}
        footer={
          type !== null ? (
            <>
              <Button variant="ghost" onClick={() => onOpenChange(false)}>
                {t("common.cancel")}
              </Button>
              <Button variant="primary" disabled={!valid} loading={save.isPending} onClick={submit}>
                {channel ? t("common.save") : t("common.create")}
              </Button>
            </>
          ) : undefined
        }
      >
        {type === null ? (
          <div className="grid grid-cols-2 gap-2">
            {(Object.keys(channelFields) as ChannelType[]).map((option) => {
              const Icon = channelTypeIcon[option];
              return (
                <button
                  key={option}
                  type="button"
                  onClick={() => pickType(option)}
                  className="border-edge hover:border-edge-strong hover:bg-surface-hover flex h-9 cursor-pointer items-center gap-2 rounded-md border px-3 text-left transition-colors"
                >
                  <Icon className="text-fg-subtle size-4 shrink-0" />
                  <span className="text-fg text-sm font-medium">{t(`channels.types.${option}`)}</span>
                </button>
              );
            })}
          </div>
        ) : (
          <div className="space-y-4">
            {(type === "email" || type === "telegram") && (
              <p className="bg-info-soft text-info-soft-fg rounded-md px-3 py-2 text-sm">
                {t(`channels.${type}.note`)}
              </p>
            )}
            <Field label={t("common.name")} error={apiError}>
              {(p) => (
                <Input
                  {...p}
                  autoFocus
                  placeholder={t("channels.namePlaceholder")}
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                />
              )}
            </Field>
            {specs.map((spec) => {
              const hint = spec.secret && channel ? t("channels.secretKeep") : spec.hintKey ? t(spec.hintKey) : undefined;
              const optional = !spec.required || (spec.secret && channel !== null);
              const onChange = (e: React.ChangeEvent<HTMLInputElement>) =>
                setValues((prev) => ({ ...prev, [spec.key]: e.target.value }));
              return (
                <Field
                  key={spec.key}
                  label={t(spec.labelKey)}
                  hint={hint}
                  optional={optional ? t("common.optional") : undefined}
                >
                  {(p) =>
                    spec.secret ? (
                      <PasswordInput {...p} value={values[spec.key] ?? ""} onChange={onChange} />
                    ) : (
                      <Input
                        {...p}
                        type={spec.numeric ? "number" : "text"}
                        value={values[spec.key] ?? ""}
                        onChange={onChange}
                      />
                    )
                  }
                </Field>
              );
            })}
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}
