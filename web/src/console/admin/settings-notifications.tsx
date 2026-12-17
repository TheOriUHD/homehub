import { Fragment, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { Bell, Pencil, Plus, Smartphone, Trash2, X } from "lucide-react";
import {
  api,
  isApiError,
  unwrap,
  type Channel,
  type NoticePolicy,
  type TestConnectionResult,
} from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { RES } from "@/lib/perms";
import { cn } from "@/lib/utils";
import { ConfirmDialog } from "@/ui/confirm";
import { useToast } from "@/ui/toast";
import { ChannelEditor, channelTypeIcon } from "@/pages/app-settings";
import {
  EmptyRow,
  LinkBar,
  Notice,
  StatusDot,
  TabBar,
  Table,
  Tag,
  Toggle,
} from "../ui";
import {
  ApplyBar,
  Check,
  DASH,
  IconToggle,
  MiniField,
  Radios,
  Row,
  RowHeading,
  useAgo,
} from "./parts";
import { useNotificationPrefs } from "./alarms";
import { NOTIFY_RES } from "./settings-overview";

type Tab = "channels" | "mine" | "policy" | "push";

/**
 * Notifications (screenshot 30): where HomeHub's notifications go. The
 * outbound channels (admins), the viewer's own routing per event, and the
 * Telegram delivery policy, as tabs like UniFi's General | Storage | Push.
 */
export function NotificationSettings() {
  const { t } = useTranslation();
  const channels = useQuery({
    queryKey: ["channels"],
    queryFn: async () => unwrap(await api.GET("/channels")),
    retry: (count, err) =>
      !(isApiError(err) && err.status === 403) && count < 2,
  });
  const policy = useQuery({
    queryKey: ["notice-policy"],
    queryFn: async () => unwrap(await api.GET("/telegram/notice-policy")),
    retry: (count, err) =>
      !(isApiError(err) && err.status === 403) && count < 2,
  });
  const forbidden = (e: unknown) => isApiError(e) && e.status === 403;
  const tabs: { value: Tab; label: string }[] = [
    ...(!forbidden(channels.error)
      ? [
          {
            value: "channels" as Tab,
            label: t("console.admin.notifications.channels"),
          },
        ]
      : []),
    { value: "mine", label: t("console.admin.notifications.mine") },
    ...(!forbidden(policy.error)
      ? [
          {
            value: "policy" as Tab,
            label: t("console.admin.notifications.policy"),
          },
        ]
      : []),
    { value: "push", label: t("console.admin.notifications.push.tab") },
  ];
  const [tab, setTab] = useState<Tab>("channels");
  const current = tabs.some((x) => x.value === tab) ? tab : tabs[0].value;

  return (
    <div>
      <TabBar
        value={current}
        onChange={setTab}
        options={tabs}
        className="mb-4 inline-flex"
      />
      {current === "channels" && (
        <ChannelsTab
          channels={channels.data ?? []}
          loading={channels.isLoading}
          error={channels.error}
        />
      )}
      {current === "mine" && <MineTab />}
      {current === "policy" && <PolicyTab />}
      {current === "push" && <PushTab />}
    </div>
  );
}

/** The non-secret part of a channel's address, so two of one type tell apart. */
function channelTarget(c: Channel): string {
  const cfg = c.config as Record<string, unknown>;
  const s = (k: string) =>
    typeof cfg[k] === "string" || typeof cfg[k] === "number"
      ? String(cfg[k])
      : "";
  switch (c.type) {
    case "ntfy":
      return [s("server"), s("topic")].filter(Boolean).join(" / ") || DASH;
    case "email":
      return s("from") || s("host") || DASH;
    case "telegram":
      return s("chatId") || DASH;
    case "gotify":
      return s("server") || DASH;
    case "webhook":
      return s("url") || DASH;
    default:
      return DASH;
  }
}

function ChannelsTab({
  channels,
  loading,
  error,
}: {
  channels: Channel[];
  loading: boolean;
  error: unknown;
}) {
  const { t } = useTranslation();
  const { can } = useAuth();
  const toast = useToast();
  const qc = useQueryClient();
  const configure = can(NOTIFY_RES, "configure");
  const [editor, setEditor] = useState<{ channel: Channel | null } | null>(
    null,
  );
  const [deleting, setDeleting] = useState<Channel | null>(null);
  const [results, setResults] = useState<Record<string, TestConnectionResult>>(
    {},
  );
  const err = (e: unknown) =>
    toast("error", isApiError(e) ? e.message : t("common.unknownError"));

  const toggle = useMutation({
    mutationFn: async ({ c, enabled }: { c: Channel; enabled: boolean }) =>
      unwrap(
        await api.PATCH("/channels/{id}", {
          params: { path: { id: c.id } },
          body: { type: c.type, name: c.name, config: c.config, enabled },
        }),
      ),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["channels"] }),
    onError: err,
  });
  const test = useMutation({
    mutationFn: async (id: string) =>
      unwrap(
        await api.POST("/channels/{id}/test", { params: { path: { id } } }),
      ),
    onSuccess: (r, id) => setResults((p) => ({ ...p, [id]: r })),
    onError: (e, id) =>
      setResults((p) => ({
        ...p,
        [id]: {
          ok: false,
          message: isApiError(e) ? e.message : t("common.unknownError"),
        },
      })),
  });
  const remove = useMutation({
    mutationFn: async (id: string) =>
      unwrap(await api.DELETE("/channels/{id}", { params: { path: { id } } })),
    onSuccess: () => {
      setDeleting(null);
      toast("success", t("channels.deleted"));
      void qc.invalidateQueries({ queryKey: ["channels"] });
    },
    onError: err,
  });

  return (
    <section className="u-panel px-4 py-3">
      <p className="text-fg-muted pb-2 text-[13px]">{t("channels.intro")}</p>
      <Table
        hover={false}
        minWidth={760}
        className="[&_td]:h-[35px] [&_td:first-child]:pl-2 [&_th:first-child]:pl-2 [&_thead_th]:bg-transparent"
        head={
          <>
            <th>{t("common.name")}</th>
            <th>{t("console.admin.integrations.type")}</th>
            <th>{t("console.admin.notifications.target")}</th>
            <th>{t("common.enabled")}</th>
            <th className="w-0" aria-label={t("common.actions")} />
          </>
        }
      >
        {loading ? (
          <EmptyRow colSpan={5} title={t("common.loading")} />
        ) : error ? (
          <EmptyRow colSpan={5} title={t("console.admin.loadFailed")}>
            {isApiError(error) ? error.message : String(error)}
          </EmptyRow>
        ) : channels.length === 0 ? (
          <EmptyRow colSpan={5} title={t("channels.empty.title")}>
            {t("channels.empty.body")}
          </EmptyRow>
        ) : (
          channels.map((c) => {
            const Icon = channelTypeIcon[c.type];
            const r = results[c.id];
            return (
              <Fragment key={c.id}>
                <tr className={c.enabled ? undefined : "is-faded"}>
                  <td>
                    <span className="flex items-center gap-2.5">
                      <StatusDot tone={c.enabled ? "ok" : "off"} />
                      <span className="text-fg">{c.name}</span>
                    </span>
                  </td>
                  <td>
                    <span className="inline-flex items-center gap-2">
                      <Icon className="text-fg-muted size-4" />
                      {t(`channels.types.${c.type}`)}
                    </span>
                  </td>
                  <td className="max-w-[320px] truncate">{channelTarget(c)}</td>
                  <td>
                    <Toggle
                      checked={c.enabled}
                      disabled={!configure || toggle.isPending}
                      label={t("channels.toggleAria", { name: c.name })}
                      onChange={(enabled) => toggle.mutate({ c, enabled })}
                    />
                  </td>
                  <td>
                    {configure && (
                      <span className="flex items-center justify-end gap-1">
                        <button
                          type="button"
                          className="u-link mr-2 text-sm"
                          disabled={test.isPending}
                          onClick={() => test.mutate(c.id)}
                        >
                          {test.isPending && test.variables === c.id
                            ? t("systems.testing")
                            : t("channels.test")}
                        </button>
                        <button
                          type="button"
                          className="u-btn-icon"
                          aria-label={t("common.edit")}
                          onClick={() => setEditor({ channel: c })}
                        >
                          <Pencil className="size-4" />
                        </button>
                        <button
                          type="button"
                          className="u-btn-icon hover:text-danger"
                          aria-label={t("common.delete")}
                          onClick={() => setDeleting(c)}
                        >
                          <Trash2 className="size-4" />
                        </button>
                      </span>
                    )}
                  </td>
                </tr>
                {r && (
                  <tr>
                    <td
                      colSpan={5}
                      className={cn(
                        "u-wrap text-sm",
                        r.ok ? "text-online" : "text-danger",
                      )}
                      role="status"
                    >
                      {r.message ||
                        (r.ok
                          ? t("channels.testOk")
                          : t("channels.testFailed"))}
                    </td>
                  </tr>
                )}
              </Fragment>
            );
          })
        )}
      </Table>
      {configure && (
        <div className="mt-3 mb-1">
          <LinkBar>
            <button
              type="button"
              className="u-link"
              onClick={() => setEditor({ channel: null })}
            >
              {t("console.ui.createNew")}
            </button>
          </LinkBar>
        </div>
      )}
      <ChannelEditor
        open={editor !== null}
        onOpenChange={(o) => !o && setEditor(null)}
        channel={editor?.channel ?? null}
      />
      <ConfirmDialog
        open={deleting !== null}
        onOpenChange={(o) => !o && setDeleting(null)}
        title={t("channels.deleteConfirmTitle", { name: deleting?.name ?? "" })}
        body={t("channels.deleteConfirmBody")}
        confirmLabel={t("settingsPage.deleteChannel")}
        loading={remove.isPending}
        onConfirm={() => deleting && remove.mutate(deleting.id)}
      />
    </section>
  );
}

/** Screenshot 30's list: each event, the bell for in-app, one icon per channel. */
function MineTab() {
  const { t } = useTranslation();
  const prefs = useNotificationPrefs();
  const data = prefs.query.data;
  if (prefs.query.isError)
    return (
      <p className="text-danger text-sm">{t("console.admin.loadFailed")}</p>
    );
  if (!data) return null;

  const groups: { key: string; events: string[] }[] = [
    {
      key: "systems",
      events: data.eventTypes.filter((e) => e.startsWith("integration.")),
    },
    {
      key: "alarms",
      events: data.eventTypes.filter((e) => e.startsWith("alert.")),
    },
    {
      key: "activity",
      events: data.eventTypes.filter(
        (e) => !e.startsWith("integration.") && !e.startsWith("alert."),
      ),
    },
  ].filter((g) => g.events.length > 0);

  return (
    <div className="max-w-[512px]">
      <Notice className="mb-2">
        {t("console.admin.notifications.mineIntro")}
      </Notice>
      {groups.map((g) => (
        <div key={g.key} className="pl-[17px]">
          <h3 className="text-fg pt-3 pb-0.5 text-sm font-semibold">
            {t(`console.admin.notifications.group.${g.key}`)}
          </h3>
          {g.events.map((eventType) => {
            const pref = prefs.get(eventType);
            return (
              <div
                key={eventType}
                className="flex min-h-[44px] items-center gap-2.5"
              >
                <span className="text-fg/85 min-w-0 flex-1 text-sm">
                  {t(`notifPrefs.events.${eventType}`, {
                    defaultValue: eventType,
                  })}
                </span>
                <IconToggle
                  icon={Bell}
                  on={pref.inapp}
                  label={t("notifPrefs.inapp")}
                  onChange={(inapp) => prefs.put({ ...pref, inapp })}
                />
                {data.channels.map((c) => (
                  <IconToggle
                    key={c.id}
                    icon={
                      channelTypeIcon[c.type as keyof typeof channelTypeIcon] ??
                      Bell
                    }
                    on={pref.channelIds.includes(c.id)}
                    label={c.name}
                    onChange={(on) =>
                      prefs.put({
                        ...pref,
                        channelIds: on
                          ? [...pref.channelIds, c.id]
                          : pref.channelIds.filter((id) => id !== c.id),
                      })
                    }
                  />
                ))}
                {data.hasPushDevices && (
                  <IconToggle
                    icon={Smartphone}
                    on={pref.push}
                    label={t("notifPrefs.push")}
                    onChange={(push) => prefs.put({ ...pref, push })}
                  />
                )}
              </div>
            );
          })}
        </div>
      ))}
      {data.hasPushDevices && (
        <div className="pl-[17px]">
          <h3 className="text-fg pt-3 pb-0.5 text-sm font-semibold">
            {t("console.admin.notifications.group.phone")}
          </h3>
          <div className="flex min-h-[44px] items-center gap-2.5">
            <span className="text-fg/85 min-w-0 flex-1 text-sm">
              {t("notifPrefs.events.signals")}
            </span>
            <IconToggle
              icon={Smartphone}
              on={prefs.get("signals").push}
              label={t("notifPrefs.push")}
              onChange={(push) => prefs.put({ ...prefs.get("signals"), push })}
            />
          </div>
          <div className="flex min-h-[44px] items-center gap-2.5">
            <span className="text-fg/85 min-w-0 flex-1 text-sm">
              {t("notifPrefs.events.assistant")}
            </span>
            <IconToggle
              icon={Smartphone}
              on={prefs.get("assistant").push}
              label={t("notifPrefs.push")}
              onChange={(push) =>
                prefs.put({ ...prefs.get("assistant"), push })
              }
            />
          </div>
        </div>
      )}
    </div>
  );
}

/** Apple push for the iOS app: the .p8 key, its IDs, and a test to the viewer's own phones. */
function PushTab() {
  const { t } = useTranslation();
  const { can } = useAuth();
  const toast = useToast();
  const qc = useQueryClient();
  const configure = can(RES.settings, "configure");
  const state = useQuery({
    queryKey: ["push-config"],
    queryFn: async () => unwrap(await api.GET("/push/config")),
  });
  const prefs = useNotificationPrefs();
  const [draft, setDraft] = useState<{
    enabled: boolean;
    keyId: string;
    teamId: string;
    bundleId: string;
    p8: string;
  } | null>(null);
  const cur = state.data;
  const form =
    draft ??
    (cur
      ? {
          enabled: cur.enabled,
          keyId: cur.keyId,
          teamId: cur.teamId,
          bundleId: cur.bundleId,
          p8: "",
        }
      : null);
  const edit = (patch: Partial<NonNullable<typeof form>>) =>
    form && setDraft({ ...form, ...patch });

  const save = useMutation({
    mutationFn: async () => {
      const { p8, ...rest } = form!;
      return unwrap(
        await api.PUT("/push/config", {
          body: { ...rest, ...(p8 ? { p8 } : {}) },
        }),
      );
    },
    onSuccess: (data) => {
      setDraft(null);
      qc.setQueryData(["push-config"], data);
      toast("success", t("settingsPage.saved"));
    },
  });
  const test = useMutation({
    mutationFn: async () => unwrap(await api.POST("/push/test")),
    onSuccess: (r) => {
      const ok = r.results.filter((x) => x.ok).length;
      if (r.results.length === 0)
        toast("error", t("console.admin.notifications.push.noPhones"));
      else if (ok === r.results.length)
        toast(
          "success",
          t("console.admin.notifications.push.testSent", { count: ok }),
        );
      else
        toast(
          "error",
          t("console.admin.notifications.push.testFailed", {
            ok,
            count: r.results.length,
          }),
        );
    },
    onError: (e) =>
      toast("error", isApiError(e) ? e.message : t("common.unknownError")),
  });

  if (state.isError)
    return (
      <p className="text-danger text-sm">{t("console.admin.loadFailed")}</p>
    );
  if (!form || !cur) return null;
  const ro = !configure;
  return (
    <div className="max-w-[760px]">
      <Notice className="mb-2">
        {t("console.admin.notifications.push.intro")}
      </Notice>
      <Row label={t("console.admin.notifications.push.status")}>
        <span className="flex items-center gap-2 text-sm">
          <StatusDot tone={cur.configured ? "ok" : "off"} />
          {cur.configured
            ? t("console.admin.notifications.push.ready")
            : t("console.admin.notifications.push.notReady")}
        </span>
      </Row>
      {configure && (
        <>
          <Row label={t("console.admin.notifications.push.enabled")}>
            <Toggle
              checked={form.enabled}
              onChange={(enabled) => edit({ enabled })}
            />
          </Row>
          <Row
            label={t("console.admin.notifications.push.keyFile")}
            hint={
              cur.hasKey
                ? t("console.admin.notifications.push.keyKept")
                : undefined
            }
          >
            <input
              type="file"
              accept=".p8"
              className="text-sm"
              onChange={async (e) => {
                const f = e.target.files?.[0];
                if (f) edit({ p8: await f.text() });
              }}
            />
          </Row>
          <Row label={t("console.admin.notifications.push.keyId")}>
            <input
              className="u-input w-full max-w-[373px]"
              disabled={ro}
              value={form.keyId}
              spellCheck={false}
              maxLength={10}
              onChange={(e) => edit({ keyId: e.target.value })}
            />
          </Row>
          <Row label={t("console.admin.notifications.push.teamId")}>
            <input
              className="u-input w-full max-w-[373px]"
              disabled={ro}
              value={form.teamId}
              spellCheck={false}
              maxLength={10}
              onChange={(e) => edit({ teamId: e.target.value })}
            />
          </Row>
          <Row label={t("console.admin.notifications.push.bundleId")}>
            <input
              className="u-input w-full max-w-[373px]"
              disabled={ro}
              value={form.bundleId}
              spellCheck={false}
              onChange={(e) => edit({ bundleId: e.target.value })}
            />
          </Row>
        </>
      )}
      <Row
        label={t("console.admin.notifications.push.test")}
        hint={
          prefs.query.data?.hasPushDevices
            ? undefined
            : t("console.admin.notifications.push.noPhones")
        }
      >
        <button
          type="button"
          className="u-btn-outline px-3"
          disabled={
            !cur.configured ||
            !prefs.query.data?.hasPushDevices ||
            test.isPending
          }
          onClick={() => test.mutate()}
        >
          {t("console.admin.notifications.push.testButton")}
        </button>
      </Row>
      <ApplyBar
        dirty={draft !== null}
        saving={save.isPending}
        onApply={() => save.mutate()}
        onReset={() => setDraft(null)}
        error={
          save.error
            ? isApiError(save.error)
              ? save.error.message
              : t("common.unknownError")
            : null
        }
      />
    </div>
  );
}

const DAYS = ["mon", "tue", "wed", "thu", "fri", "sat", "sun"] as const;

/** The Telegram delivery policy: what interrupts, quiet hours, digest times. */
function PolicyTab() {
  const { t } = useTranslation();
  const { can } = useAuth();
  const toast = useToast();
  const qc = useQueryClient();
  const ago = useAgo();
  const configure = can(RES.settings, "configure");
  const state = useQuery({
    queryKey: ["notice-policy"],
    queryFn: async () => unwrap(await api.GET("/telegram/notice-policy")),
  });
  const [draft, setDraft] = useState<NoticePolicy | null>(null);
  const policy = draft ?? state.data?.policy ?? null;
  const edit = (fn: (p: NoticePolicy) => NoticePolicy) =>
    policy && setDraft(fn(structuredClone(policy)));

  const save = useMutation({
    mutationFn: async () =>
      unwrap(await api.PUT("/telegram/notice-policy", { body: policy! })),
    onSuccess: () => {
      setDraft(null);
      toast("success", t("assistant.telegram.policy.saved"));
      void qc.invalidateQueries({ queryKey: ["notice-policy"] });
    },
  });
  const sendNow = useMutation({
    mutationFn: async () =>
      unwrap(await api.POST("/telegram/notice-policy/digest")),
    onSuccess: (r) => {
      toast(
        "success",
        r.sent
          ? t("assistant.telegram.policy.digestSent", { count: r.items })
          : t("assistant.telegram.policy.digestEmpty"),
      );
      void qc.invalidateQueries({ queryKey: ["notice-policy"] });
    },
    onError: (e) => toast("error", isApiError(e) ? e.message : String(e)),
  });

  if (state.isError)
    return (
      <p className="text-danger text-sm">
        {isApiError(state.error)
          ? state.error.message
          : t("console.admin.loadFailed")}
      </p>
    );
  if (!policy || !state.data) return null;
  const s = state.data;
  const ro = !configure;

  const timeRow = (
    label: string,
    times: string[],
    set: (times: string[]) => void,
  ) => (
    <Row key={label} label={label} align="start">
      <TimeList times={times} readOnly={ro} onChange={set} />
    </Row>
  );

  return (
    <div className="pl-4">
      <p className="text-fg-muted max-w-[660px] pb-2 text-sm">
        {t("assistant.telegram.policy.intro")}
      </p>
      <Row label={t("console.admin.notifications.queue")}>
        <span className="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm">
          <Tag className={cn(s.queued > 0 && "text-warn")}>
            {t("assistant.telegram.policy.queued", { count: s.queued })}
          </Tag>
          {s.nextDigestAt && (
            <span className="text-fg/85">
              {t("assistant.telegram.policy.next", {
                when: ago(s.nextDigestAt),
              })}
            </span>
          )}
          {s.quietNow && (
            <Tag className="text-brand">
              {t("assistant.telegram.policy.quietNow")}
            </Tag>
          )}
          {configure && (
            <button
              type="button"
              className="u-link"
              disabled={sendNow.isPending}
              onClick={() => sendNow.mutate()}
            >
              {t("assistant.telegram.policy.sendNow")}
            </button>
          )}
        </span>
      </Row>

      <RowHeading>{t("assistant.telegram.policy.immediate")}</RowHeading>
      {(["critical", "warning", "info", "recovered"] as const).map((sev) => (
        <Row
          key={sev}
          label={t(`assistant.telegram.policy.${sev}`)}
          hint={
            sev === "recovered"
              ? t("assistant.telegram.policy.recoveredHint")
              : undefined
          }
        >
          <Check
            checked={policy.immediate[sev]}
            disabled={ro || sev === "critical"}
            onChange={(v) =>
              edit((p) => ({ ...p, immediate: { ...p.immediate, [sev]: v } }))
            }
          />
        </Row>
      ))}

      <Row label={t("assistant.telegram.policy.quiet")} align="start">
        <div className="space-y-3 pt-2.5">
          <Check
            checked={policy.quietHours.enabled}
            disabled={ro}
            onChange={(v) =>
              edit((p) => ({
                ...p,
                quietHours: { ...p.quietHours, enabled: v },
              }))
            }
          />
          {policy.quietHours.enabled && (
            <>
              <div className="flex gap-3">
                <MiniField label={t("assistant.telegram.policy.quietFrom")}>
                  <input
                    type="time"
                    className="u-input w-[133px]"
                    disabled={ro}
                    value={policy.quietHours.from}
                    onChange={(e) =>
                      edit((p) => ({
                        ...p,
                        quietHours: { ...p.quietHours, from: e.target.value },
                      }))
                    }
                  />
                </MiniField>
                <MiniField label={t("assistant.telegram.policy.quietTo")}>
                  <input
                    type="time"
                    className="u-input w-[133px]"
                    disabled={ro}
                    value={policy.quietHours.to}
                    onChange={(e) =>
                      edit((p) => ({
                        ...p,
                        quietHours: { ...p.quietHours, to: e.target.value },
                      }))
                    }
                  />
                </MiniField>
              </div>
              <Check
                checked={policy.quietHours.criticalDuring}
                disabled={ro}
                label={t("assistant.telegram.policy.quietCritical")}
                onChange={(v) =>
                  edit((p) => ({
                    ...p,
                    quietHours: { ...p.quietHours, criticalDuring: v },
                  }))
                }
              />
            </>
          )}
        </div>
      </Row>

      <RowHeading>{t("assistant.telegram.policy.digest")}</RowHeading>
      <Row label={t("console.admin.notifications.schedule")}>
        <Radios
          name="digest-mode"
          value={policy.digest.mode}
          disabled={ro}
          onChange={(mode) =>
            edit((p) => ({ ...p, digest: { ...p.digest, mode } }))
          }
          options={[
            {
              value: "weekdays-weekends",
              label: t("assistant.telegram.policy.modeGroups"),
            },
            {
              value: "per-day",
              label: t("assistant.telegram.policy.modeDays"),
            },
          ]}
        />
      </Row>
      {policy.digest.mode === "per-day"
        ? DAYS.map((day) =>
            timeRow(
              t(`assistant.telegram.policy.${day}`),
              policy.digest.days[day] ?? [],
              (times) =>
                edit((p) => ({
                  ...p,
                  digest: {
                    ...p.digest,
                    days: { ...p.digest.days, [day]: times },
                  },
                })),
            ),
          )
        : [
            timeRow(
              t("assistant.telegram.policy.weekdays"),
              policy.digest.weekdays,
              (times) =>
                edit((p) => ({
                  ...p,
                  digest: { ...p.digest, weekdays: times },
                })),
            ),
            timeRow(
              t("assistant.telegram.policy.weekends"),
              policy.digest.weekends,
              (times) =>
                edit((p) => ({
                  ...p,
                  digest: { ...p.digest, weekends: times },
                })),
            ),
          ]}
      <Row
        label={t("assistant.telegram.policy.timezone")}
        hint={t("assistant.telegram.policy.timezoneHint", {
          tz: s.timezoneDefault ?? "UTC",
        })}
      >
        <input
          className="u-input w-full max-w-[373px]"
          disabled={ro}
          value={policy.timezone}
          placeholder={s.timezoneDefault}
          spellCheck={false}
          onChange={(e) => edit((p) => ({ ...p, timezone: e.target.value }))}
        />
      </Row>

      <ApplyBar
        dirty={draft !== null}
        saving={save.isPending}
        onApply={() => save.mutate()}
        onReset={() => setDraft(null)}
        error={
          save.error
            ? isApiError(save.error)
              ? save.error.message
              : t("common.unknownError")
            : null
        }
      />
    </div>
  );
}

/** Digest times as chips with a remove, and a time field to add one. */
function TimeList({
  times,
  readOnly,
  onChange,
}: {
  times: string[];
  readOnly: boolean;
  onChange: (times: string[]) => void;
}) {
  const { t } = useTranslation();
  const [next, setNext] = useState("");
  const add = () => {
    if (!next || times.includes(next)) return;
    onChange([...times, next].sort());
    setNext("");
  };
  return (
    <div className="flex flex-wrap items-center gap-2">
      {times.length === 0 && (
        <span className="text-fg-faint text-sm">
          {t("assistant.telegram.policy.noTimes")}
        </span>
      )}
      {times.map((time) => (
        <Tag key={time} className="gap-1 font-mono text-[13px]">
          {time}
          {!readOnly && (
            <button
              type="button"
              className="text-fg-faint hover:text-danger -mr-1 grid size-5 cursor-pointer place-items-center"
              aria-label={t("common.delete")}
              onClick={() => onChange(times.filter((x) => x !== time))}
            >
              <X className="size-3.5" />
            </button>
          )}
        </Tag>
      ))}
      {!readOnly && (
        <span className="flex items-center gap-1">
          <input
            type="time"
            className="u-input w-[110px]"
            value={next}
            onChange={(e) => setNext(e.target.value)}
          />
          <button
            type="button"
            className="u-btn-icon"
            disabled={!next}
            aria-label={t("assistant.telegram.policy.add")}
            title={t("assistant.telegram.policy.add")}
            onClick={add}
          >
            <Plus className="size-4" />
          </button>
        </span>
      )}
    </div>
  );
}
