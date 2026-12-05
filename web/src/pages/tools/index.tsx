import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { ArrowLeftRight, CloudDownload, FileCode2, FolderOpen, FolderSync, type LucideIcon } from "lucide-react";
import { api, unwrap } from "@/lib/api";
import { fileLanguage, formatBytes, timeAgo } from "@/lib/file-lang";
import { Card } from "@/ui/card";
import { PageHeader } from "@/ui/page-header";
import { Table, TBody, TD, TR } from "@/ui/table";
import { CATEGORY_ORDER, TOOLS } from "./registry";

/**
 * The utilities hub: the built-in apps (editor, files, converter) plus every
 * self-contained tool from the registry, grouped by category, and the
 * workspace's most recent files for one-click re-entry.
 */
export function ToolsPage() {
  const { t } = useTranslation();
  const files = useQuery({
    queryKey: ["files"],
    queryFn: async () => unwrap(await api.GET("/files")),
  });
  const recent = (files.data ?? []).slice(0, 6);

  return (
    <div>
      <PageHeader title={t("tools.title")} />
      <div className="space-y-4">
        <Section title={t("tools.apps")}>
          <ToolRow to="/tools/editor" search={{ file: undefined }} icon={FileCode2} title={t("tools.editor.title")} desc={t("tools.editor.tile")} />
          <ToolRow
            to="/tools/files"
            icon={FolderOpen}
            title={t("tools.files.title")}
            desc={t("tools.files.tile")}
            foot={t("tools.editor.fileCount", { count: files.data?.length ?? 0 })}
          />
          <ToolRow to="/tools/sftp" icon={FolderSync} title={t("tools.sftp.title")} desc={t("tools.sftp.tile")} />
          <ToolRow to="/tools/convert" icon={ArrowLeftRight} title={t("tools.converter.title")} desc={t("tools.converter.tile")} />
          <ToolRow to="/tools/download" icon={CloudDownload} title={t("tools.downloader.title")} desc={t("tools.downloader.tile")} />
        </Section>

        {CATEGORY_ORDER.map((cat) => {
          const tools = TOOLS.filter((x) => x.category === cat);
          if (tools.length === 0) return null;
          return (
            <Section key={cat} title={t(`tools.categories.${cat}`)}>
              {tools.map((tool) => (
                <ToolRow
                  key={tool.id}
                  to="/tools/$toolId"
                  params={{ toolId: tool.id }}
                  icon={tool.icon}
                  title={t(`tools.utility.${tool.id}.title`)}
                  desc={t(`tools.utility.${tool.id}.desc`)}
                />
              ))}
            </Section>
          );
        })}

        {recent.length > 0 && (
          <Section title={t("tools.recent")}>
            {recent.map((f) => (
              <TR key={f.id} interactive className="relative">
                <TD className="max-w-0 w-full">
                  <Link
                    to="/tools/editor"
                    search={{ file: f.id }}
                    className="text-fg flex items-center gap-2 font-mono text-xs after:absolute after:inset-0"
                  >
                    <FileCode2 className="text-fg-subtle size-4 shrink-0" />
                    <span className="truncate">{f.name}</span>
                  </Link>
                </TD>
                <TD className="text-fg-muted hidden text-xs whitespace-nowrap sm:table-cell">{fileLanguage(f.name)}</TD>
                <TD className="text-fg-muted text-right text-xs whitespace-nowrap">{formatBytes(f.size)}</TD>
                <TD className="text-fg-muted hidden text-right text-xs whitespace-nowrap sm:table-cell">{timeAgo(f.updatedAt)}</TD>
              </TR>
            ))}
          </Section>
        )}
      </div>
    </div>
  );
}

function Section({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <section>
      <h2 className="text-fg mb-2 text-base font-semibold">{title}</h2>
      <Card className="overflow-hidden">
        <Table>
          <TBody>{children}</TBody>
        </Table>
      </Card>
    </section>
  );
}

/** One row of the hub. The whole row is the link, so Ctrl-click still opens a tab. */
function ToolRow({
  to,
  search,
  params,
  icon: Icon,
  title,
  desc,
  foot,
}: {
  to: string;
  search?: Record<string, unknown>;
  params?: Record<string, string>;
  icon: LucideIcon;
  title: string;
  desc: string;
  foot?: string;
}) {
  return (
    <TR interactive className="relative">
      <TD className="w-56 whitespace-nowrap">
        <Link
          to={to}
          params={params as never}
          search={search as never}
          className="text-fg flex items-center gap-2 font-medium after:absolute after:inset-0"
        >
          <Icon className="text-fg-muted size-4 shrink-0" />
          {title}
        </Link>
      </TD>
      <TD colSpan={foot === undefined ? 2 : 1} className="text-fg-muted hidden sm:table-cell">{desc}</TD>
      {foot !== undefined && <TD className="text-fg-muted text-right text-xs whitespace-nowrap">{foot}</TD>}
    </TR>
  );
}
