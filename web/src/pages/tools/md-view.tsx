import { lazy, Suspense, useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link, useParams } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { ArrowLeft, BookOpenText, Code2, ExternalLink, SquarePen } from "lucide-react";
import { api, unwrap } from "@/lib/api";
import { extractHeadings } from "@/components/markdown-doc";
import { TocNav, useScrollSpy } from "@/components/md-toc";
import { Button } from "@/ui/button";
import { PageLoader } from "@/ui/misc";
import { PageHeader } from "@/ui/page-header";
import { ErrorState } from "@/ui/states";
import { SEGMENTS, segment } from "./kit";

const MarkdownDoc = lazy(() => import("@/components/markdown-doc"));

const isMdName = (name: string) => /\.(md|markdown)$/i.test(name);

/**
 * The full-page markdown reader: one workspace file rendered as a document at
 * its own link, with a table of contents that tracks scrolling. This is what
 * the editor's "open full page" and the file manager's .md rows point at —
 * write a doc once, then read and share it as a page.
 */
export function ToolsMdViewPage() {
  const { t } = useTranslation();
  const { fileId } = useParams({ from: "/shell/tools/md/$fileId" });
  const [plain, setPlain] = useState(false);

  const file = useQuery({
    queryKey: ["files", fileId],
    queryFn: async () => unwrap(await api.GET("/files/{id}", { params: { path: { id: fileId } } })),
  });

  const content = file.data?.content ?? "";
  const isMd = file.data ? isMdName(file.data.name) : true;
  const rendered = isMd && !plain;
  const toc = useMemo(() => (rendered ? extractHeadings(content).filter((h) => h.level <= 3) : []), [rendered, content]);
  const activeHeading = useScrollSpy(toc);

  if (file.isLoading) return <PageLoader className="py-20" />;
  if (file.isError || !file.data) {
    return <ErrorState error={file.error ?? new Error("not found")} onRetry={() => void file.refetch()} />;
  }

  return (
    <div className="mx-auto max-w-6xl">
      <PageHeader
        leading={
          <Link to="/tools/files" className="text-fg-muted hover:text-fg inline-flex items-center gap-1.5 text-sm">
            <ArrowLeft className="size-4" />
            {t("tools.files.title")}
          </Link>
        }
        title={<span className="min-w-0 truncate font-mono">{file.data.name}</span>}
        actions={
          <>
            {isMd && (
              <div className={SEGMENTS}>
                <button type="button" onClick={() => setPlain(false)} className={segment(!plain)}>
                  <BookOpenText className="size-4" />
                  {t("tools.mdView.rendered")}
                </button>
                <button type="button" onClick={() => setPlain(true)} className={segment(plain)}>
                  <Code2 className="size-4" />
                  {t("tools.mdView.plain")}
                </button>
              </div>
            )}
            <Link to="/tools/editor" search={{ file: fileId }}>
              <Button size="sm" variant="secondary">
                <SquarePen className="size-4" />
                {t("tools.files.open")}
              </Button>
            </Link>
            <a href={`/md/${fileId}`} target="_blank" rel="noreferrer" title={t("tools.editor.fullPage")}>
              <Button size="sm" variant="ghost" aria-label={t("tools.editor.fullPage")}>
                <ExternalLink className="size-4" />
              </Button>
            </a>
          </>
        }
      />

      <div className="flex items-start gap-6">
        {/* the document */}
        <div className="border-edge bg-surface min-w-0 flex-1 rounded-lg border px-4 py-4 sm:px-8 sm:py-6">
          {rendered ? (
            <Suspense fallback={<PageLoader className="py-16" />}>
              <MarkdownDoc content={content} />
            </Suspense>
          ) : (
            <pre className="text-fg overflow-x-auto font-mono text-xs leading-relaxed whitespace-pre-wrap">
              {content}
            </pre>
          )}
        </div>

        {/* table of contents */}
        {rendered && toc.length > 1 && (
          <TocNav
            toc={toc}
            active={activeHeading}
            title={t("tools.mdView.contents")}
            className="sticky top-20 hidden w-56 shrink-0 xl:block"
          />
        )}
      </div>
    </div>
  );
}
