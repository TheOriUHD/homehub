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
 * Reddit refuses its API to anonymous clients from many servers. An admin can
 * paste the cookies of a signed-in browser session; the server keeps them
 * sealed and only ever sends them to Reddit. The cookies are never shown back.
 */
export function RedditLoginLink() {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const state = useQuery({
    queryKey: ["grab", "reddit-login"],
    queryFn: async () => unwrap(await api.GET("/grab/reddit-login")),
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
          ? t("tools.downloader.reddit.linkAs", { account: s.account })
          : s.saved
            ? t("tools.downloader.reddit.linkSaved")
            : t("tools.downloader.reddit.link")}
      </button>
      {open && <RedditLoginDialog onClose={() => setOpen(false)} />}
    </>
  );
}

function RedditLoginDialog({ onClose }: { onClose: () => void }) {
  const { t } = useTranslation();
  const toast = useToast();
  const queryClient = useQueryClient();
  const [cookies, setCookies] = useState("");
  const [forgetting, setForgetting] = useState(false);
  const state = useQuery({
    queryKey: ["grab", "reddit-login"],
    queryFn: async () => unwrap(await api.GET("/grab/reddit-login")),
  });
  const save = useMutation({
    mutationFn: async () =>
      unwrap(await api.PUT("/grab/reddit-login", { body: { cookies } })),
    onSuccess: (s) => {
      queryClient.setQueryData(["grab", "reddit-login"], s);
      setCookies("");
      if (s.checked === "signedOut") {
        toast("error", t("tools.downloader.reddit.savedSignedOut"));
      } else if (s.checked === "ok" && s.account) {
        toast(
          "success",
          t("tools.downloader.reddit.savedAs", { account: s.account }),
        );
      } else {
        toast("success", t("tools.downloader.reddit.savedUnchecked"));
      }
    },
    onError: () => toast("error", t("tools.downloader.reddit.noCookies")),
  });
  const forget = useMutation({
    mutationFn: async () => unwrap(await api.DELETE("/grab/reddit-login")),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["grab", "reddit-login"],
      });
      setForgetting(false);
      toast("success", t("tools.downloader.reddit.forgotten"));
    },
  });
  const s = state.data;
  const status = !s?.saved
    ? t("tools.downloader.reddit.statusNone")
    : s.checked === "ok" && s.account
      ? t("tools.downloader.reddit.statusOk", { account: s.account })
      : s.checked === "signedOut"
        ? t("tools.downloader.reddit.statusSignedOut")
        : t("tools.downloader.reddit.statusUnknown");

  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent
        title={t("tools.downloader.reddit.title")}
        description={t("tools.downloader.reddit.body")}
        className="max-w-lg"
      >
        <p className="text-fg mb-3 text-sm">{status}</p>
        <Field
          label={t("tools.downloader.reddit.cookies")}
          hint={t("tools.downloader.reddit.cookiesHint")}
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
              placeholder="reddit_session=…; token_v2=…"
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
              {t("tools.downloader.reddit.forget")}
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
            {t("tools.downloader.reddit.save")}
          </Button>
        </div>
        <ConfirmDialog
          open={forgetting}
          onOpenChange={setForgetting}
          title={t("tools.downloader.reddit.forgetTitle")}
          body={t("tools.downloader.reddit.forgetBody")}
          confirmLabel={t("tools.downloader.reddit.forget")}
          loading={forget.isPending}
          onConfirm={() => forget.mutate()}
        />
      </DialogContent>
    </Dialog>
  );
}
