import { useEffect, useState } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { Navigate, useRouter } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { startAuthentication } from "@simplewebauthn/browser";
import { Fingerprint, LogIn } from "lucide-react";
import { api, unwrap, isApiError } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { DEFAULT_NEXT, safeNext, takeQueryParams } from "@/lib/next";
import { AuthLayout } from "@/components/auth-layout";
import { Button } from "@/ui/button";
import { Input, PasswordInput } from "@/ui/input";
import { Field } from "@/ui/field";

type Stage =
  | { kind: "password" }
  | { kind: "totp"; mfaToken: string; methods: string[] }
  | { kind: "recovery"; mfaToken: string; methods: string[] };

export function LoginPage() {
  const { t } = useTranslation();
  const router = useRouter();
  const { me, loading, refresh } = useAuth();

  const setup = useQuery({
    queryKey: ["setup-status"],
    queryFn: async () => unwrap(await api.GET("/setup/status")),
    staleTime: 0,
  });

  const oidc = useQuery({
    queryKey: ["oidc-login-config"],
    queryFn: async () => unwrap(await api.GET("/auth/oidc/config")),
    staleTime: 0,
  });

  const [next] = useState(() => safeNext(new URLSearchParams(window.location.search).get("next")));
  const [oidcError] = useState(() => takeQueryParams("oidcError").get("oidcError"));
  useEffect(() => {
    if (!loading && me) router.history.replace(next);
  }, [loading, me, next, router]);

  const [stage, setStage] = useState<Stage>({ kind: "password" });
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [error, setError] = useState<string | null>(null);

  // Once the session is live, the effect above takes the browser to next.
  const finish = refresh;

  const login = useMutation({
    mutationFn: async () =>
      unwrap(await api.POST("/auth/login", { body: { username, password } })),
    onSuccess: async (result) => {
      setError(null);
      if (result.status === "mfa_required" && result.mfaToken) {
        setStage({ kind: "totp", mfaToken: result.mfaToken, methods: result.methods ?? [] });
        return;
      }
      await finish();
    },
    onError: (err) => setError(isApiError(err) ? err.message : t("common.unknownError")),
  });

  const totp = useMutation({
    mutationFn: async (args: { mfaToken: string; code: string }) =>
      unwrap(await api.POST("/auth/login/totp", { body: args })),
    onSuccess: finish,
    onError: (err) => setError(isApiError(err) ? err.message : t("common.unknownError")),
  });

  const recovery = useMutation({
    mutationFn: async (args: { mfaToken: string; code: string }) =>
      unwrap(await api.POST("/auth/login/recovery", { body: args })),
    onSuccess: finish,
    onError: (err) => setError(isApiError(err) ? err.message : t("common.unknownError")),
  });

  const passkeyLogin = useMutation({
    mutationFn: async () => {
      const challenge = unwrap(await api.POST("/auth/login/passkey/options"));
      const credential = await startAuthentication({
        optionsJSON: challenge.publicKey as never,
      });
      return unwrap(
        await api.POST("/auth/login/passkey/verify", {
          body: { challengeToken: challenge.challengeToken, credential: credential as unknown as Record<string, unknown> },
        }),
      );
    },
    onSuccess: finish,
    onError: (err) => {
      // A dismissed browser prompt is not an error worth shouting about.
      if (err instanceof DOMException && err.name === "NotAllowedError") return;
      setError(isApiError(err) ? err.message : t("login.passkeyFailed"));
    },
  });

  const passkeyMfa = useMutation({
    mutationFn: async (mfaToken: string) => {
      const challenge = unwrap(
        await api.POST("/auth/login/mfa-passkey/options", { body: { mfaToken } }),
      );
      const credential = await startAuthentication({
        optionsJSON: challenge.publicKey as never,
      });
      return unwrap(
        await api.POST("/auth/login/mfa-passkey/verify", {
          body: { mfaToken, challengeToken: challenge.challengeToken, credential: credential as unknown as Record<string, unknown> },
        }),
      );
    },
    onSuccess: finish,
    onError: (err) => {
      if (err instanceof DOMException && err.name === "NotAllowedError") return;
      setError(isApiError(err) ? err.message : t("login.passkeyFailed"));
    },
  });

  if (!loading && me) return null;
  if (setup.data?.needsSetup) return <Navigate to="/setup" />;

  if (stage.kind !== "password") {
    const isRecovery = stage.kind === "recovery";
    const pending = totp.isPending || recovery.isPending || passkeyMfa.isPending;
    return (
      <AuthLayout>
        <h1 className="text-fg text-xl font-semibold">
          {isRecovery ? t("login.recoveryTitle") : t("login.mfaTitle")}
        </h1>
        <p className="text-fg-muted mt-1 mb-4 text-sm">
          {isRecovery ? t("login.recoveryIntro") : t("login.mfaIntro")}
        </p>
        <form
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault();
            setError(null);
            if (isRecovery) recovery.mutate({ mfaToken: stage.mfaToken, code });
            else totp.mutate({ mfaToken: stage.mfaToken, code });
          }}
        >
          <Field label={isRecovery ? t("login.recoveryCode") : t("login.mfaCode")} error={error}>
            {(p) => (
              <Input
                {...p}
                autoFocus
                required
                inputMode={isRecovery ? "text" : "numeric"}
                autoComplete="one-time-code"
                placeholder={isRecovery ? "xxxx-xxxx-xxxx-xxxx" : "000000"}
                className="text-center font-mono"
                value={code}
                onChange={(e) => setCode(e.target.value)}
              />
            )}
          </Field>
          <Button type="submit" variant="primary" size="lg" className="w-full" loading={pending}>
            {pending ? t("login.verifying") : t("login.verify")}
          </Button>
        </form>
        <div className="mt-3 flex flex-col gap-1 text-center">
          {stage.methods.includes("passkey") && window.isSecureContext && (
            <button
              className="text-accent cursor-pointer text-sm hover:underline"
              onClick={() => passkeyMfa.mutate(stage.mfaToken)}
            >
              {t("login.usePasskeyMfa")}
            </button>
          )}
          {isRecovery ? (
            <button
              className="text-accent cursor-pointer text-sm hover:underline"
              onClick={() => {
                setCode("");
                setError(null);
                setStage({ ...stage, kind: "totp" });
              }}
            >
              {t("login.useTotpCode")}
            </button>
          ) : (
            stage.methods.includes("recovery") && (
              <button
                className="text-accent cursor-pointer text-sm hover:underline"
                onClick={() => {
                  setCode("");
                  setError(null);
                  setStage({ ...stage, kind: "recovery" });
                }}
              >
                {t("login.useRecoveryCode")}
              </button>
            )
          )}
          <button
            className="text-fg-subtle cursor-pointer text-sm hover:underline"
            onClick={() => {
              setStage({ kind: "password" });
              setCode("");
              setError(null);
            }}
          >
            {t("login.startOver")}
          </button>
        </div>
      </AuthLayout>
    );
  }

  return (
    <AuthLayout>
      <h1 className="text-fg mb-4 text-xl font-semibold">{t("login.title")}</h1>
      {oidcError && (
        <p role="alert" className="text-danger mb-4 text-sm">
          {t(`login.oidcError.${oidcError}`, { defaultValue: t("login.oidcError.failed") })}
        </p>
      )}
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault();
          setError(null);
          login.mutate();
        }}
      >
        <Field label={t("login.username")}>
          {(p) => (
            <Input
              {...p}
              autoFocus
              required
              autoComplete="username webauthn"
              value={username}
              onChange={(e) => setUsername(e.target.value)}
            />
          )}
        </Field>
        <Field label={t("login.password")} error={error}>
          {(p) => (
            <PasswordInput
              {...p}
              required
              autoComplete="current-password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
            />
          )}
        </Field>
        <Button type="submit" variant="primary" size="lg" className="w-full" loading={login.isPending}>
          {login.isPending ? t("login.signingIn") : t("login.signIn")}
        </Button>
      </form>

      {(oidc.data?.enabled || window.isSecureContext) && (
        <div className="mt-4 space-y-3">
          <div className="text-fg-subtle flex items-center gap-3 text-sm">
            <span className="border-edge flex-1 border-t" />
            {t("login.or")}
            <span className="border-edge flex-1 border-t" />
          </div>
          <div className="space-y-2">
            {oidc.data?.enabled && (
              <Button
                variant="secondary"
                size="md"
                className="w-full"
                onClick={() => {
                  // A plain navigation: the CSP's form-action would stop a form
                  // from following the redirect to the provider.
                  const query = next === DEFAULT_NEXT ? "" : `?next=${encodeURIComponent(next)}`;
                  window.location.assign(oidc.data.startUrl + query);
                }}
              >
                <LogIn className="size-4" />
                {t("login.continueWith", { name: oidc.data.label })}
              </Button>
            )}
            {window.isSecureContext && (
              <Button
                variant="secondary"
                size="md"
                className="w-full"
                loading={passkeyLogin.isPending}
                onClick={() => {
                  setError(null);
                  passkeyLogin.mutate();
                }}
              >
                <Fingerprint className="size-4" />
                {t("login.usePasskey")}
              </Button>
            )}
          </div>
        </div>
      )}
    </AuthLayout>
  );
}
