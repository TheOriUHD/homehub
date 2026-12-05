import { Suspense } from "react";
import { Link, useParams } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { PageLoader } from "@/ui/misc";
import { PageHeader } from "@/ui/page-header";
import { EmptyState } from "@/ui/states";
import { toolById } from "./registry";
import { WorkbenchLayout } from "./workbench";

/**
 * A small utility rendered inside the workbench frame: the categorized
 * sidebar on the left, this tool filling the (independently scrolling) right
 * pane. Tools own only their body; the header is central.
 */
export function ToolAppPage() {
  const { t } = useTranslation();
  const { toolId } = useParams({ from: "/shell/tools/$toolId" });
  const tool = toolById(toolId);

  if (!tool) {
    return (
      <WorkbenchLayout>
        <EmptyState
          title={t("tools.unknown")}
          action={
            <Link to="/tools" className="text-accent text-sm hover:underline">
              {t("tools.workbench.allUtilities")}
            </Link>
          }
        />
      </WorkbenchLayout>
    );
  }

  const Body = tool.Component;

  return (
    <WorkbenchLayout>
      <PageHeader
        className="mb-3 shrink-0"
        title={t(`tools.utility.${tool.id}.title`)}
        context={t(`tools.utility.${tool.id}.desc`)}
      />

      {/* A fill tool (e.g. the IP scanner) owns its own inner scroll, so this
          area must not scroll; every other tool scrolls here while the page
          stays locked. Either way there is exactly one content scrollbar. */}
      <div className={tool.fill ? "flex min-h-0 flex-1 flex-col overflow-hidden" : "min-h-0 flex-1 overflow-y-auto"}>
        <Suspense fallback={<PageLoader className="py-16" />}>
          <Body />
        </Suspense>
      </div>
    </WorkbenchLayout>
  );
}
