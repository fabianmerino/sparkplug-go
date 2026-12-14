import { useTranslation } from "react-i18next";
import { EmptyState, PageHeader } from "@/components/page";

export function NotFoundPage() {
  const { t } = useTranslation();
  return (
    <>
      <PageHeader title={t("errors.notFound")} />
      <EmptyState>404</EmptyState>
    </>
  );
}

export function ForbiddenPage() {
  const { t } = useTranslation();
  return <EmptyState>{t("errors.forbidden")}</EmptyState>;
}
