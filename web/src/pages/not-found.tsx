import { useNavigate } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { Button } from "@/ui/button";

export function NotFoundPage() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  return (
    <div className="bg-bg flex min-h-full flex-col items-center justify-center px-4 text-center">
      <h1 className="text-fg text-xl font-semibold">{t("errors.notFound.title")}</h1>
      <p className="text-fg-muted text-sm">{t("errors.notFound.body")}</p>
      <Button variant="primary" className="mt-4" onClick={() => void navigate({ to: "/overview" })}>
        {t("errors.notFound.home")}
      </Button>
    </div>
  );
}
