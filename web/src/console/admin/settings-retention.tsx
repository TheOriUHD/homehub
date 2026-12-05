import { useEffect, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { api, isApiError, unwrap } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { RES } from "@/lib/perms";
import { useToast } from "@/ui/toast";
import { ApplyBar, Row, RowHeading } from "./parts";
import { useSettings } from "./settings-system";

type Field = {
  key: "metricsRawRetentionHours" | "metrics5mRetentionDays" | "metrics1hRetentionDays" | "auditRetentionDays" | "patchpilotRetentionDays";
  label: string;
  hint: string;
  unit: "hours" | "days";
  min: number;
  max: number;
};

/**
 * Data Retention: how long metrics, the audit log and PatchPilot runs are
 * kept. Both of the classic page's retention cards, saved in one PATCH.
 */
export function RetentionSettings() {
  const { t } = useTranslation();
  const { can } = useAuth();
  const toast = useToast();
  const qc = useQueryClient();
  const settings = useSettings();
  const configure = can(RES.settings, "configure");

  const metrics: Field[] = [
    { key: "metricsRawRetentionHours", label: t("console.admin.settings.raw"), hint: t("settingsPage.retention.rawHint"), unit: "hours", min: 6, max: 720 },
    { key: "metrics5mRetentionDays", label: t("console.admin.settings.fiveMin"), hint: t("settingsPage.retention.fiveMinHint"), unit: "days", min: 1, max: 365 },
    { key: "metrics1hRetentionDays", label: t("console.admin.settings.hourly"), hint: t("settingsPage.retention.hourlyHint"), unit: "days", min: 7, max: 3650 },
  ];
  const history: Field[] = [
    { key: "auditRetentionDays", label: t("audit.title"), hint: t("settingsPage.history.auditHint"), unit: "days", min: 30, max: 3650 },
    { key: "patchpilotRetentionDays", label: t("console.admin.settings.patchpilot"), hint: t("settingsPage.history.patchpilotHint"), unit: "days", min: 7, max: 3650 },
  ];
  const fields = [...metrics, ...history];

  const [values, setValues] = useState<Record<string, string>>({});
  const reset = () => {
    const d = settings.data;
    if (!d) return;
    setValues(Object.fromEntries(fields.map((f) => [f.key, String(d[f.key])])));
  };
  useEffect(() => reset(), [settings.data]);

  const save = useMutation({
    mutationFn: async () =>
      unwrap(await api.PATCH("/settings", { body: Object.fromEntries(fields.map((f) => [f.key, Number(values[f.key])])) })),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["settings"] });
      toast("success", t("settingsPage.saved"));
    },
  });

  if (settings.isError) return <p className="text-danger py-2 text-sm">{isApiError(settings.error) ? settings.error.message : t("console.admin.loadFailed")}</p>;
  const d = settings.data;
  if (!d) return null;

  const dirty = fields.some((f) => values[f.key] !== String(d[f.key]));
  const valid = fields.every((f) => {
    const n = Number(values[f.key]);
    return Number.isInteger(n) && n >= f.min && n <= f.max;
  });

  const row = (f: Field) => (
    <Row key={f.key} label={f.label} hint={f.hint}>
      <div className="flex items-center gap-2">
        <input
          className="u-input w-[133px]"
          type="number"
          min={f.min}
          max={f.max}
          disabled={!configure}
          value={values[f.key] ?? ""}
          onChange={(e) => setValues((v) => ({ ...v, [f.key]: e.target.value }))}
        />
        <span className="text-fg-muted text-sm">{t(`console.admin.settings.${f.unit}`)}</span>
      </div>
    </Row>
  );

  return (
    <div className="pl-4">
      <RowHeading>{t("settingsPage.retention.title")}</RowHeading>
      {metrics.map(row)}
      <RowHeading>{t("settingsPage.history.title")}</RowHeading>
      <p className="text-fg-muted pb-1 text-[13px]">{t("settingsPage.history.intro")}</p>
      {history.map(row)}
      <ApplyBar
        dirty={dirty && valid}
        saving={save.isPending}
        onApply={() => save.mutate()}
        onReset={reset}
        error={save.error ? (isApiError(save.error) ? save.error.message : t("common.unknownError")) : null}
      />
    </div>
  );
}
