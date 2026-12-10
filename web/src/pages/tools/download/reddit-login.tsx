import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { KeyRound } from "lucide-react";
import { api, unwrap } from "@/lib/api";
import { Button } from "@/ui/button";
import { ConfirmDialog } from "@/ui/confirm";
import { Dialog, DialogContent } from "@/ui/dialog";
import { Field } from "@/ui/field";
import { Textarea } from "@/ui/input";
import { useToast } from "@/ui/toast";

/**
 * Site logins for the downloader. Reddit refuses its API to anonymous clients
 * from many servers; X shows sensitive posts' media only to signed-in
 * accounts. An admin can paste the cookies of a signed-in browser session; the
 * server keeps them sealed and only ever sends them to that site. The cookies
 * are never shown back.
 */
type Site = "reddit" | "x";

const PLACEHOLDER = {
  reddit: "reddit_session=…; token_v2=…",
  x: "auth_token=…; ct0=…",
} as const;

async function getLogin(site: Site) {
  return site === "x"
    ? unwrap(await api.GET("/grab/x-login"))
    : unwrap(await api.GET("/grab/reddit-login"));
}

export function RedditLoginLink() {
  return <SiteLoginLink site="reddit" />;
}

export function XLoginLink() {
  return <SiteLoginLink site="x" />;
}

function SiteLoginLink({ site }: { site: Site }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const state = useQuery({
    queryKey: ["grab", `${site}-login`],
    queryFn: () => getLogin(site),
  });
  if (!state.data?.canManage) return null;
  const s = state.data;
  return (
    <>
      <button
        type="button"
        onClick={() => setOpen(true)}
        className="text-accent inline-flex cursor-pointer items-center gap-1 hover:underline"
      >
        <KeyRound className="size-3" />
        {s.saved && s.account
          ? t(`tools.downloader.${site}.linkAs`, { account: s.account })
          : s.saved
            ? t(`tools.downloader.${site}.linkSaved`)
            : t(`tools.downloader.${site}.link`)}
      </button>
      {open && <LoginDialog site={site} onClose={() => setOpen(false)} />}
    </>
  );
}

function LoginDialog({ site, onClose }: { site: Site; onClose: () => void }) {
  const { t } = useTranslation();
  const toast = useToast();
  const queryClient = useQueryClient();
  const [cookies, setCookies] = useState("");
  const [forgetting, setForgetting] = useState(false);
  const key = ["grab", `${site}-login`];
  const state = useQuery({ queryKey: key, queryFn: () => getLogin(site) });
  const save = useMutation({
    mutationFn: async () =>
      site === "x"
        ? unwrap(await api.PUT("/grab/x-login", { body: { cookies } }))
        : unwrap(await api.PUT("/grab/reddit-login", { body: { cookies } })),
    onSuccess: (s) => {
      queryClient.setQueryData(key, s);
      setCookies("");
      if (s.checked === "signedOut") {
        toast("error", t(`tools.downloader.${site}.savedSignedOut`));
      } else if (s.checked === "ok" && s.account) {
        toast(
          "success",
          t(`tools.downloader.${site}.savedAs`, { account: s.account }),
        );
      } else {
        toast("success", t(`tools.downloader.${site}.savedUnchecked`));
      }
    },
    onError: () => toast("error", t(`tools.downloader.${site}.noCookies`)),
  });
  const forget = useMutation({
    mutationFn: async () =>
      site === "x"
        ? unwrap(await api.DELETE("/grab/x-login"))
        : unwrap(await api.DELETE("/grab/reddit-login")),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: key });
      setForgetting(false);
      toast("success", t(`tools.downloader.${site}.forgotten`));
    },
  });
  const s = state.data;
  const status = !s?.saved
    ? t(`tools.downloader.${site}.statusNone`)
    : s.checked === "ok" && s.account
      ? t(`tools.downloader.${site}.statusOk`, { account: s.account })
      : s.checked === "signedOut"
        ? t(`tools.downloader.${site}.statusSignedOut`)
        : t(`tools.downloader.${site}.statusUnknown`);

  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent
        title={t(`tools.downloader.${site}.title`)}
        description={t(`tools.downloader.${site}.body`)}
        className="max-w-lg"
      >
        <p className="text-fg mb-3 text-sm">{status}</p>
        <Field
          label={t(`tools.downloader.${site}.cookies`)}
          hint={t(`tools.downloader.${site}.cookiesHint`)}
        >
          {(p) => (
            <Textarea
              {...p}
              rows={5}
              className="font-mono text-xs"
              autoComplete="off"
              spellCheck={false}
              value={cookies}
              onChange={(e) => setCookies(e.target.value)}
              placeholder={PLACEHOLDER[site]}
            />
          )}
        </Field>
        <div className="mt-4 flex flex-wrap justify-end gap-2">
          {s?.saved && (
            <Button
              variant="ghost"
              className="mr-auto"
              onClick={() => setForgetting(true)}
            >
              {t(`tools.downloader.${site}.forget`)}
            </Button>
          )}
          <Button variant="ghost" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button
            variant="primary"
            disabled={save.isPending || !cookies.trim()}
            onClick={() => save.mutate()}
          >
            {t(`tools.downloader.${site}.save`)}
          </Button>
        </div>
        <ConfirmDialog
          open={forgetting}
          onOpenChange={setForgetting}
          title={t(`tools.downloader.${site}.forgetTitle`)}
          body={t(`tools.downloader.${site}.forgetBody`)}
          confirmLabel={t(`tools.downloader.${site}.forget`)}
          loading={forget.isPending}
          onConfirm={() => forget.mutate()}
        />
      </DialogContent>
    </Dialog>
  );
}
