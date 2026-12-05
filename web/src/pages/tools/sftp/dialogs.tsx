import { lazy, Suspense, useEffect, useMemo, useRef, useState } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { api, isApiError, unwrap } from "@/lib/api";
import { formatBytes, formatDateTime } from "@/lib/utils";
import { Button } from "@/ui/button";
import { Dialog, DialogContent } from "@/ui/dialog";
import { Field } from "@/ui/field";
import { Input } from "@/ui/input";
import { Checkbox, PageLoader } from "@/ui/misc";
import { ErrorState } from "@/ui/states";
import { useToast } from "@/ui/toast";
import { downloadUrl, isDir, validName, type SftpEntry } from "./shared";

const CodeEditor = lazy(() => import("@/components/code-editor").then((m) => ({ default: m.CodeEditor })));

/** NameDialog asks for one path segment: new folder, new file, rename. */
export function NameDialog({
  title,
  initial = "",
  confirm,
  onSubmit,
  onClose,
}: {
  title: string;
  initial?: string;
  confirm: string;
  onSubmit: (name: string) => Promise<unknown>;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const [name, setName] = useState(initial);
  const [error, setError] = useState<string | null>(null);
  const submit = useMutation({
    mutationFn: () => onSubmit(name.trim()),
    onSuccess: onClose,
    onError: (err) => setError(isApiError(err) ? err.message : t("common.unknownError")),
  });
  const ok = validName(name) && name.trim() !== initial;
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent
        title={title}
        footer={
          <>
            <Button variant="ghost" onClick={onClose}>
              {t("common.cancel")}
            </Button>
            <Button variant="primary" disabled={!ok} loading={submit.isPending} onClick={() => submit.mutate()}>
              {confirm}
            </Button>
          </>
        }
      >
        <Field label={t("common.name")} error={error}>
          {(p) => (
            <Input
              {...p}
              autoFocus
              className="font-mono"
              value={name}
              onChange={(e) => {
                setError(null);
                setName(e.target.value);
              }}
              onFocus={(e) => e.target.setSelectionRange(0, initial.lastIndexOf(".") > 0 ? initial.lastIndexOf(".") : initial.length)}
              onKeyDown={(e) => {
                if (e.key === "Enter" && ok) submit.mutate();
              }}
            />
          )}
        </Field>
      </DialogContent>
    </Dialog>
  );
}

/** ConflictDialog is the one question a transfer can ask. */
export function ConflictDialog({ names, onAnswer }: { names: string[]; onAnswer: (answer: "overwrite" | "skip" | null) => void }) {
  const { t } = useTranslation();
  return (
    <Dialog open onOpenChange={(open) => !open && onAnswer(null)}>
      <DialogContent
        title={t("tools.sftp.conflict.title", { count: names.length })}
        description={t("tools.sftp.conflict.body")}
        footer={
          <>
            <Button variant="ghost" className="mr-auto" onClick={() => onAnswer(null)}>
              {t("common.cancel")}
            </Button>
            <Button variant="secondary" onClick={() => onAnswer("skip")}>
              {t("tools.sftp.conflict.skip")}
            </Button>
            <Button variant="danger" onClick={() => onAnswer("overwrite")}>
              {t("tools.sftp.conflict.overwrite")}
            </Button>
          </>
        }
      >
        <ul className="text-fg max-h-48 overflow-y-auto font-mono text-xs">
          {names.slice(0, 50).map((name) => (
            <li key={name} className="truncate py-0.5">{name}</li>
          ))}
          {names.length > 50 && <li className="text-fg-muted py-0.5">{t("tools.sftp.conflict.more", { count: names.length - 50 })}</li>}
        </ul>
      </DialogContent>
    </Dialog>
  );
}

const WHO = ["owner", "group", "other"] as const;
const WHAT = [
  ["read", 4],
  ["write", 2],
  ["exec", 1],
] as const;

/** PropertiesDialog shows an item's details and edits its permissions. */
export function PropertiesDialog({
  sessionId,
  entries,
  onDone,
  onClose,
}: {
  sessionId: string;
  entries: SftpEntry[];
  onDone: () => void;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const toast = useToast();
  const first = entries[0];
  const [mode, setMode] = useState(first.mode.slice(-4));
  const [recursive, setRecursive] = useState(false);
  const digits = Number.parseInt(mode, 8) || 0;
  const valid = /^[0-7]{3,4}$/.test(mode);
  const anyDir = entries.some(isDir);
  const toggle = (shift: number, bit: number) => {
    const next = digits ^ (bit << shift);
    setMode(next.toString(8).padStart(4, "0"));
  };
  const apply = useMutation({
    mutationFn: async () => {
      for (const entry of entries) {
        unwrap(
          await api.POST("/sftp/sessions/{id}/chmod", {
            params: { path: { id: sessionId } },
            body: { path: entry.path, mode, recursive },
          }),
        );
      }
    },
    onSuccess: () => {
      onDone();
      onClose();
    },
    onError: (err) => toast("error", isApiError(err) ? err.message : t("common.unknownError")),
  });
  const rows: [string, string][] =
    entries.length === 1
      ? [
          [t("tools.sftp.props.path"), first.path],
          ...(first.linkTarget ? ([[t("tools.sftp.props.link"), first.linkTarget]] as [string, string][]) : []),
          [t("tools.sftp.columns.size"), formatBytes(first.size)],
          [t("tools.sftp.columns.modified"), formatDateTime(first.modified)],
          [t("tools.sftp.columns.owner"), `${first.uid}:${first.gid}`],
        ]
      : [];
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent
        title={entries.length === 1 ? first.name : t("tools.sftp.props.many", { count: entries.length })}
        footer={
          <>
            <Button variant="ghost" onClick={onClose}>
              {t("common.cancel")}
            </Button>
            <Button variant="primary" disabled={!valid} loading={apply.isPending} onClick={() => apply.mutate()}>
              {t("common.save")}
            </Button>
          </>
        }
      >
        <div className="space-y-4">
          {rows.length > 0 && (
            <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-sm">
              {rows.map(([label, value]) => (
                <div key={label} className="contents">
                  <dt className="text-fg-muted">{label}</dt>
                  <dd className="text-fg min-w-0 font-mono text-xs break-all">{value}</dd>
                </div>
              ))}
            </dl>
          )}
          <table className="text-sm">
            <thead>
              <tr>
                <th />
                {WHAT.map(([what]) => (
                  <th key={what} className="text-fg-muted px-3 pb-1 text-xs font-medium">{t(`tools.sftp.props.${what}`)}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {WHO.map((who, row) => (
                <tr key={who}>
                  <th scope="row" className="text-fg-muted pr-3 text-left text-xs font-medium">{t(`tools.sftp.props.${who}`)}</th>
                  {WHAT.map(([what, bit]) => (
                    <td key={what} className="px-3 py-1 text-center">
                      <input
                        type="checkbox"
                        aria-label={`${t(`tools.sftp.props.${who}`)} ${t(`tools.sftp.props.${what}`)}`}
                        checked={(digits & (bit << (6 - row * 3))) !== 0}
                        onChange={() => toggle(6 - row * 3, bit)}
                      />
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
          <Field label={t("tools.sftp.props.octal")} className="max-w-32" error={valid ? null : t("tools.sftp.props.octalError")}>
            {(p) => <Input {...p} className="font-mono" value={mode} onChange={(e) => setMode(e.target.value)} />}
          </Field>
          {anyDir && (
            <Checkbox checked={recursive} onCheckedChange={setRecursive} label={t("tools.sftp.props.recursive")} hint={t("tools.sftp.props.recursiveHint")} />
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}

/** EditorDialog opens a remote text file. A save refuses to overwrite a newer one. */
export function EditorDialog({
  sessionId,
  path,
  name,
  onSaved,
  onClose,
}: {
  sessionId: string;
  path: string;
  name: string;
  onSaved: () => void;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const toast = useToast();
  const text = useQuery({
    queryKey: ["sftp", "text", sessionId, path],
    queryFn: async () =>
      unwrap(await api.GET("/sftp/sessions/{id}/text", { params: { path: { id: sessionId }, query: { path } } })),
    gcTime: 0,
    retry: false,
    refetchOnWindowFocus: false,
  });
  const value = useRef<string | null>(null);
  const [dirty, setDirty] = useState(false);
  const stamp = useRef<string | undefined>(undefined);
  useEffect(() => {
    if (text.data) stamp.current = text.data.modified;
  }, [text.data]);
  const save = useMutation({
    mutationFn: async () =>
      unwrap(
        await api.PUT("/sftp/sessions/{id}/text", {
          params: { path: { id: sessionId } },
          body: { path, content: value.current ?? text.data!.content, expectedModified: stamp.current },
        }),
      ),
    onSuccess: (saved) => {
      stamp.current = saved.modified;
      setDirty(false);
      onSaved();
      toast("success", t("tools.sftp.editor.saved"));
    },
    onError: (err) => toast("error", isApiError(err) ? err.message : t("common.unknownError")),
  });
  const close = () => {
    if (!dirty || window.confirm(t("tools.sftp.editor.discard"))) onClose();
  };
  return (
    <Dialog open onOpenChange={(open) => !open && close()}>
      <DialogContent
        wide
        title={name}
        description={path}
        footer={
          <>
            <Button variant="ghost" onClick={close}>
              {t("common.close")}
            </Button>
            <Button variant="primary" disabled={!dirty} loading={save.isPending} onClick={() => save.mutate()}>
              {t("common.save")}
            </Button>
          </>
        }
      >
        {text.isLoading ? (
          <PageLoader />
        ) : text.isError ? (
          <ErrorState error={text.error} />
        ) : (
          <div className="border-edge h-[60vh] overflow-hidden rounded-md border">
            <Suspense fallback={<PageLoader />}>
              <CodeEditor
                fileName={name}
                initialValue={text.data!.content}
                autoFocus
                onChange={(next) => {
                  value.current = next;
                  setDirty(next !== text.data!.content);
                }}
                onSave={() => {
                  if (dirty) save.mutate();
                }}
              />
            </Suspense>
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}

/** ImageDialog previews through a blob, which keeps the remote file off this origin. */
export function ImageDialog({ sessionId, path, name, onClose }: { sessionId: string; path: string; name: string; onClose: () => void }) {
  const { t } = useTranslation();
  const blob = useQuery({
    queryKey: ["sftp", "image", sessionId, path],
    queryFn: async () => {
      const res = await fetch(downloadUrl(sessionId, path));
      if (!res.ok) throw new Error(res.statusText);
      return res.blob();
    },
    gcTime: 0,
    retry: false,
  });
  const url = useMemo(() => (blob.data ? URL.createObjectURL(blob.data) : null), [blob.data]);
  useEffect(() => () => {
    if (url) URL.revokeObjectURL(url);
  }, [url]);
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent wide title={name} description={path}>
        {blob.isLoading ? (
          <PageLoader />
        ) : url ? (
          <img src={url} alt={t("tools.sftp.preview", { name })} className="mx-auto max-h-[70vh] object-contain" />
        ) : (
          <ErrorState error={blob.error} />
        )}
      </DialogContent>
    </Dialog>
  );
}
