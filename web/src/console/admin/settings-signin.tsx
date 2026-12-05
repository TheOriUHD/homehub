import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { api, isApiError, unwrap } from "@/lib/api";
import { useToast } from "@/ui/toast";
import { CopyButton } from "@/ui/misc";
import { ApplyBar, Check, Row } from "./parts";

/**
 * Sign-In: the OpenID Connect provider, in UniFi's label and control rows.
 * Only shown to people who may configure settings (the nav hides it).
 */
export function SignInSettings() {
  const { t } = useTranslation();
  const toast = useToast();
  const qc = useQueryClient();
  const settings = useQuery({ queryKey: ["oidc-settings"], queryFn: async () => unwrap(await api.GET("/settings/oidc")) });

  const [enabled, setEnabled] = useState(false);
  const [issuerUrl, setIssuerUrl] = useState("");
  const [clientId, setClientId] = useState("");
  const [clientSecret, setClientSecret] = useState("");
  const [buttonLabel, setButtonLabel] = useState("");
  const reset = () => {
    const d = settings.data;
    if (!d) return;
    setEnabled(d.enabled);
    setIssuerUrl(d.issuerUrl);
    setClientId(d.clientId);
    setButtonLabel(d.buttonLabel);
    setClientSecret("");
  };
  useEffect(() => reset(), [settings.data]);

  const save = useMutation({
    mutationFn: async () =>
      unwrap(
        await api.PUT("/settings/oidc", {
          body: { enabled, issuerUrl, clientId, buttonLabel, ...(clientSecret ? { clientSecret } : {}) },
        }),
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["oidc-settings"] });
      void qc.invalidateQueries({ queryKey: ["oidc-login-config"] });
      toast("success", t("settingsPage.saved"));
    },
  });
  const test = useMutation({
    mutationFn: async () => unwrap(await api.POST("/settings/oidc/test", { body: { issuerUrl } })),
  });

  if (settings.isError) return <p className="text-danger py-2 text-sm">{isApiError(settings.error) ? settings.error.message : t("console.admin.loadFailed")}</p>;
  const d = settings.data;
  if (!d) return null;

  const dirty =
    enabled !== d.enabled || issuerUrl !== d.issuerUrl || clientId !== d.clientId || buttonLabel !== d.buttonLabel || clientSecret !== "";

  return (
    <div className="pl-4">
      <p className="text-fg-muted max-w-[660px] pt-2 pb-3 text-sm">{t("settingsPage.oidc.intro")}</p>
      <Row label={t("console.admin.settings.providerSignIn")}>
        <Check checked={enabled} onChange={setEnabled} label={t("console.admin.settings.enabled")} />
      </Row>
      <Row label={t("settingsPage.oidc.issuer")} hint={t("settingsPage.oidc.issuerHint")}>
        <div className="flex max-w-[600px] items-center gap-4">
          <input
            className="u-input w-full max-w-[373px]"
            type="url"
            placeholder="https://id.example.com"
            value={issuerUrl}
            onChange={(e) => setIssuerUrl(e.target.value)}
          />
          <button type="button" className="u-link shrink-0 text-sm" disabled={!issuerUrl.trim() || test.isPending} onClick={() => test.mutate()}>
            {test.isPending ? t("systems.testing") : t("settingsPage.oidc.test")}
          </button>
        </div>
        {test.data && (
          <p className={test.data.ok ? "text-online mt-1.5 text-sm" : "text-danger mt-1.5 text-sm"} role="status">
            {test.data.ok ? t("settingsPage.oidc.testOk") : test.data.message || t("settingsPage.oidc.testFailed")}
          </p>
        )}
      </Row>
      <Row label={t("settingsPage.oidc.clientId")}>
        <input className="u-input w-full max-w-[373px]" value={clientId} onChange={(e) => setClientId(e.target.value)} />
      </Row>
      <Row label={t("settingsPage.oidc.clientSecret")} hint={d.hasClientSecret ? t("settingsPage.oidc.clientSecretKeep") : undefined}>
        <input
          className="u-input w-full max-w-[373px]"
          type="password"
          autoComplete="off"
          placeholder={d.hasClientSecret ? "••••••••" : undefined}
          value={clientSecret}
          onChange={(e) => setClientSecret(e.target.value)}
        />
      </Row>
      <Row label={t("settingsPage.oidc.buttonLabel")}>
        <input className="u-input w-full max-w-[373px]" maxLength={60} value={buttonLabel} onChange={(e) => setButtonLabel(e.target.value)} />
      </Row>
      <Row label={t("settingsPage.oidc.callback")} hint={t("settingsPage.oidc.callbackHint")}>
        {d.callbackUrl ? (
          <span className="flex items-center gap-2">
            <code className="text-fg/90 truncate font-mono text-[13px]">{d.callbackUrl}</code>
            <CopyButton value={d.callbackUrl} />
          </span>
        ) : (
          <span className="text-danger text-sm">{t("settingsPage.oidc.noAppUrl")}</span>
        )}
      </Row>
      <ApplyBar
        dirty={dirty}
        saving={save.isPending}
        onApply={() => save.mutate()}
        onReset={reset}
        error={save.error ? (isApiError(save.error) ? save.error.message : t("common.unknownError")) : null}
      />
    </div>
  );
}
