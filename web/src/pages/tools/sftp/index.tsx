import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { Columns2, Square } from "lucide-react";
import { api, isApiError, unwrap } from "@/lib/api";
import { Button } from "@/ui/button";
import { PageHeader } from "@/ui/page-header";
import { useToast } from "@/ui/toast";
import { ConflictDialog } from "./dialogs";
import { Pane, type PaneActions } from "./pane";
import { baseName, listKey, loadLayout, parentOf, saveLayout, topNames, type DragPayload, type Layout, type SftpListing } from "./shared";
import { Transfers, useUploads } from "./transfers";

/**
 * The SFTP browser. Each pane looks at any open connection, so split view can
 * be two folders on one server or one folder each on two: a drag between them
 * runs on HomeHub, not through the browser.
 */
export function ToolsSftpPage() {
  const { t } = useTranslation();
  const toast = useToast();
  const qc = useQueryClient();
  const [layout, setLayout] = useState<Layout>(loadLayout);
  const [active, setActive] = useState<0 | 1>(0);
  useEffect(() => saveLayout(layout), [layout]);

  const sessions = useQuery({
    queryKey: ["sftp", "sessions"],
    queryFn: async () => unwrap(await api.GET("/sftp/sessions")),
    refetchInterval: 60_000,
  });
  const open = useMemo(() => sessions.data ?? [], [sessions.data]);

  const tasks = useQuery({
    queryKey: ["sftp", "tasks"],
    queryFn: async () => unwrap(await api.GET("/sftp/tasks")),
    refetchInterval: (q) => (q.state.data?.some((task) => task.status === "running") ? 1000 : false),
  });

  // A finished task changed folders neither pane is watching for.
  const running = useRef(new Set<string>());
  useEffect(() => {
    let finished = false;
    const now = new Set<string>();
    for (const task of tasks.data ?? []) {
      if (task.status === "running") now.add(task.id);
      else if (running.current.has(task.id)) {
        finished = true;
        if (task.status === "failed") toast("error", task.error ?? t("common.unknownError"));
      }
    }
    running.current = now;
    if (finished) void qc.invalidateQueries({ queryKey: ["sftp", "list"] });
  }, [tasks.data, qc, toast, t]);

  const refreshTasks = useCallback(() => void qc.invalidateQueries({ queryKey: ["sftp", "tasks"] }), [qc]);

  const uploads = useUploads(
    (sessionId, dir) => void qc.invalidateQueries({ queryKey: listKey(sessionId, dir) }),
    () => void qc.invalidateQueries({ queryKey: ["sftp", "sessions"] }),
  );

  // ---- conflicts -------------------------------------------------------------
  const [asking, setAsking] = useState<{ names: string[]; answer: (a: "overwrite" | "skip" | null) => void } | null>(null);
  const ask = (names: string[]) =>
    new Promise<"overwrite" | "skip" | null>((resolve) => {
      setAsking({
        names,
        answer: (a) => {
          setAsking(null);
          resolve(a);
        },
      });
    });

  /** clashes asks the server what is really in the folder, not what a pane last showed. */
  const clashes = async (sessionId: string, dir: string, names: string[]) => {
    const listing = await qc.fetchQuery<SftpListing>({
      queryKey: listKey(sessionId, dir),
      queryFn: async () => unwrap(await api.GET("/sftp/sessions/{id}/list", { params: { path: { id: sessionId }, query: { path: dir } } })),
    });
    const there = new Set(listing.entries.map((e) => e.name));
    return names.filter((name) => there.has(name));
  };

  const fail = useCallback((err: unknown) => toast("error", isApiError(err) ? err.message : t("common.unknownError")), [toast, t]);

  const actions: PaneActions = {
    upload: (sessionId, dir, gathered) => {
      void (async () => {
        if (gathered.files.length === 0 && gathered.dirs.length === 0) return;
        const conflicts = await clashes(sessionId, dir, topNames(gathered, dir));
        let overwrite = false;
        if (conflicts.length > 0) {
          const answer = await ask(conflicts);
          if (answer === null) return;
          overwrite = answer === "overwrite";
        }
        // Parents are created by the upload itself, so only empty folders need this.
        const filled = new Set(gathered.files.flatMap((f) => [parentOf(f.path)]));
        for (const path of gathered.dirs) {
          if (!filled.has(path)) unwrap(await api.POST("/sftp/sessions/{id}/mkdir", { params: { path: { id: sessionId } }, body: { path } }));
        }
        if (gathered.files.length === 0) void qc.invalidateQueries({ queryKey: listKey(sessionId, dir) });
        uploads.enqueue(sessionId, gathered.files, overwrite);
      })().catch(fail);
    },
    transfer: (kind, from: DragPayload, to) => {
      void (async () => {
        const paths = from.paths.filter((p) => !(from.sessionId === to.sessionId && parentOf(p) === to.dir));
        if (paths.length === 0) return;
        const conflicts = await clashes(to.sessionId, to.dir, paths.map(baseName));
        let conflict: "overwrite" | "skip" = "skip";
        if (conflicts.length > 0) {
          const answer = await ask(conflicts);
          if (answer === null) return;
          conflict = answer;
        }
        unwrap(
          await api.POST("/sftp/tasks", {
            body: { kind, sessionId: from.sessionId, paths, targetSessionId: to.sessionId, targetDir: to.dir, conflict },
          }),
        );
        refreshTasks();
      })().catch(fail);
    },
    remove: (sessionId, paths) => {
      void (async () => {
        unwrap(await api.POST("/sftp/tasks", { body: { kind: "delete", sessionId, paths } }));
        refreshTasks();
      })().catch(fail);
    },
    disconnect: (sessionId) => {
      void (async () => {
        unwrap(await api.DELETE("/sftp/sessions/{id}", { params: { path: { id: sessionId } } }));
        void qc.invalidateQueries({ queryKey: ["sftp", "sessions"] });
      })().catch(fail);
    },
  };

  const patchPane = (index: 0 | 1, change: Partial<Layout["panes"][0]>) =>
    setLayout((prev) => {
      const panes: Layout["panes"] = [prev.panes[0], prev.panes[1]];
      panes[index] = { ...panes[index], ...change };
      return { ...prev, panes };
    });

  const sessionOf = (index: 0 | 1) => {
    const id = layout.panes[index].sessionId;
    return open.find((s) => s.id === id) ?? null;
  };

  const paneNode = (index: 0 | 1) => {
    const session = sessionOf(index);
    const otherIndex = index === 0 ? 1 : 0;
    const otherSession = layout.split ? sessionOf(otherIndex) : null;
    const pathOf = (i: 0 | 1, s: { id: string; home: string }) => layout.panes[i].paths[s.id] ?? s.home;
    return (
      <Pane
        key={index}
        session={session}
        sessions={open}
        path={session ? pathOf(index, session) : undefined}
        active={active === index}
        other={otherSession ? { session: otherSession, path: pathOf(otherIndex, otherSession) } : null}
        actions={actions}
        onFocus={() => setActive(index)}
        onNavigate={(path) => session && patchPane(index, { paths: { ...layout.panes[index].paths, [session.id]: path } })}
        onSession={(id) => patchPane(index, { sessionId: id })}
      />
    );
  };

  return (
    <div className="flex h-[calc(100dvh-5rem)] min-h-96 flex-col gap-3">
      <PageHeader
        className="mb-0"
        title={t("tools.sftp.title")}
        context={t("tools.sftp.subtitle")}
        actions={
          <Button variant="secondary" onClick={() => setLayout((prev) => ({ ...prev, split: !prev.split }))}>
            {layout.split ? <Square /> : <Columns2 />}
            {layout.split ? t("tools.sftp.single") : t("tools.sftp.split")}
          </Button>
        }
      />
      <div className={`grid min-h-0 flex-1 gap-3 ${layout.split ? "grid-rows-2 md:grid-cols-2 md:grid-rows-1" : "grid-cols-1"}`}>
        {paneNode(0)}
        {layout.split && paneNode(1)}
      </div>
      <Transfers
        uploads={uploads.uploads}
        tasks={tasks.data ?? []}
        onCancelUpload={uploads.cancel}
        onCancelTask={(id) => {
          void (async () => {
            unwrap(await api.DELETE("/sftp/tasks/{id}", { params: { path: { id } } }));
            refreshTasks();
          })().catch(fail);
        }}
        onClear={() => {
          uploads.clear();
          void (async () => {
            for (const task of tasks.data ?? []) {
              if (task.status !== "running") await api.DELETE("/sftp/tasks/{id}", { params: { path: { id: task.id } } });
            }
            refreshTasks();
          })().catch(fail);
        }}
      />
      {asking && <ConflictDialog names={asking.names} onAnswer={asking.answer} />}
    </div>
  );
}
