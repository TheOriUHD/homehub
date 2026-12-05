import type { LucideIcon } from "lucide-react";
import { AlertTriangle } from "lucide-react";
import { useTranslation } from "react-i18next";
import { cn } from "@/lib/utils";
import { Button } from "./button";
import { isApiError } from "@/lib/api";

/**
 * EmptyState is one line and the action. `icon` is accepted for existing
 * callers and draws nothing: empty states carry no illustration.
 */
export function EmptyState({
  title,
  body,
  action,
  className,
}: {
  icon?: LucideIcon;
  title: string;
  body?: string;
  action?: React.ReactNode;
  className?: string;
}) {
  return (
    <div className={cn("flex flex-col items-center justify-center px-4 py-8 text-center", className)}>
      <p className="text-fg-muted text-sm">{title}</p>
      {body && <p className="text-fg-subtle max-w-md text-xs">{body}</p>}
      {action && <div className="mt-3">{action}</div>}
    </div>
  );
}

/** ErrorState shows the actual failure and a way forward — never a dead end. */
export function ErrorState({
  error,
  onRetry,
  className,
}: {
  error: unknown;
  onRetry?: () => void;
  className?: string;
}) {
  const { t } = useTranslation();
  const message = isApiError(error) ? error.message : t("common.unknownError");
  return (
    <div className={cn("flex flex-col items-center justify-center px-4 py-8 text-center", className)} role="alert">
      <p className="text-fg flex max-w-md items-start gap-2 text-left text-sm">
        <AlertTriangle aria-hidden className="text-danger mt-0.5 size-4 shrink-0" />
        {message}
      </p>
      {onRetry && (
        <Button variant="secondary" size="sm" className="mt-3" onClick={onRetry}>
          {t("common.retry")}
        </Button>
      )}
    </div>
  );
}
