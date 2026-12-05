import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { api, isApiError, unwrap } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { LOOK, type Look } from "@/lib/look";
import { RES } from "@/lib/perms";
import { useToast } from "@/ui/toast";
import { ApplyBar, Radios, Row, RowHeading } from "./parts";

export function useSettings() {
  return useQuery({ queryKey: ["settings"], queryFn: async () => unwrap(await api.GET("/settings")) });
}

/**
 * System (screenshot 25 and 40's "General"): the look, the address HomeHub is
 * reached at, and how long a sign-in lasts. The look applies at once and
 * reloads; the rest waits for Apply Changes, as UniFi does.
 */
export function SystemSettings() {
  const { t } = useTranslation();
  const { can } = useAuth();
  const toast = useToast();
  const qc = useQueryClient();
  const settings = useSettings();
  const configure = can(RES.settings, "configure");

  const [appUrl, setAppUrl] = useState("");
  const [ttl, setTtl] = useState("");
  const reset = () => {
    if (!settings.data) return;
    setAppUrl(settings.data.appUrl);
    setTtl(String(settings.data.sessionTtlHours));
  };
  useEffect(() => reset(), [settings.data]);

  const save = useMutation({
    mutationFn: async () => unwrap(await api.PATCH("/settings", { body: { appUrl, sessionTtlHours: Number(ttl) } })),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["settings"] });
      toast("success", t("settingsPage.saved"));
    },
  });
  const look = useMutation({
    mutationFn: async (l: Look) => unwrap(await api.PATCH("/settings", { body: { look: l } })),
    onSuccess: () => {
      toast("success", t("settingsPage.look.saved"));
      window.setTimeout(() => window.location.reload(), 600);
    },
    onError: (err) => toast("error", isApiError(err) ? err.message : t("common.unknownError")),
  });

  if (settings.isError) return <p className="text-danger py-2 text-sm">{isApiError(settings.error) ? settings.error.message : t("console.admin.loadFailed")}</p>;
  if (!settings.data) return null;

  const dirty = appUrl !== settings.data.appUrl || ttl !== String(settings.data.sessionTtlHours);
  const ttlValid = Number(ttl) >= 1 && Number(ttl) <= 8760;

  return (
    <div className="pl-4">
      {configure && (
        <Row label={t("settingsPage.look.title")} hint={t("settingsPage.look.intro")}>
          <Radios
            name="look"
            value={LOOK}
            disabled={look.isPending}
            onChange={(v) => v !== LOOK && look.mutate(v)}
            options={[
              { value: "console", label: t("settingsPage.look.console"), hint: t("settingsPage.look.consoleHint") },
              { value: "glass", label: t("settingsPage.look.glass"), hint: t("settingsPage.look.glassHint") },
              { value: "classic", label: t("settingsPage.look.classic"), hint: t("settingsPage.look.classicHint") },
            ]}
          />
        </Row>
      )}
      <Row label={t("settingsPage.appUrl")} hint={t("settingsPage.appUrlHint")}>
        <input
          className="u-input w-full max-w-[373px]"
          type="url"
          placeholder="https://hub.example.com"
          value={appUrl}
          disabled={!configure}
          onChange={(e) => setAppUrl(e.target.value)}
        />
      </Row>

      <RowHeading>{t("console.admin.settings.security")}</RowHeading>
      <Row label={t("console.admin.settings.sessionLifetime")} hint={t("settingsPage.sessionTtlHint")}>
        <div className="flex items-center gap-2">
          <input
            className="u-input w-[133px]"
            type="number"
            min={1}
            max={8760}
            value={ttl}
            disabled={!configure}
            onChange={(e) => setTtl(e.target.value)}
          />
          <span className="text-fg-muted text-sm">{t("console.admin.settings.hours")}</span>
        </div>
      </Row>

      <ApplyBar
        dirty={dirty && ttlValid}
        saving={save.isPending}
        onApply={() => save.mutate()}
        onReset={reset}
        error={save.error ? (isApiError(save.error) ? save.error.message : t("common.unknownError")) : null}
      />
    </div>
  );
}
