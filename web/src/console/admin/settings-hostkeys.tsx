import { useState } from "react";
import { useTranslation } from "react-i18next";
import type { SSHKnownHost } from "@/lib/api";
import { isApiError } from "@/lib/api";
import { HostKeyDialog, useKnownHosts } from "@/pages/ssh-host-keys";
import { EmptyRow, Table } from "../ui";
import { DASH, useShortStamp } from "./parts";

/**
 * SSH Host Keys: every pin HomeHub holds. A row opens the same check, trust
 * and forget dialog the classic SSH page uses.
 */
export function HostKeySettings() {
  const { t } = useTranslation();
  const known = useKnownHosts();
  const short = useShortStamp();
  const [open, setOpen] = useState<SSHKnownHost | null>(null);
  const rows = known.data?.items ?? [];

  return (
    <div>
      <p className="text-fg-muted max-w-[720px] px-4 pt-2 pb-3 text-sm">{t("ssh.hostKey.knownSubtitle")}</p>
      <Table
        minWidth={760}
        className="[&_td]:h-[35px]"
        head={
          <>
            <th>{t("ssh.hostKey.cols.address")}</th>
            <th>{t("ssh.hostKey.cols.usedBy")}</th>
            <th>{t("ssh.hostKey.cols.fingerprint")}</th>
            <th>{t("console.admin.settings.pinned")}</th>
          </>
        }
      >
        {known.isLoading ? (
          <EmptyRow colSpan={4} title={t("common.loading")} />
        ) : known.isError ? (
          <EmptyRow colSpan={4} title={t("console.admin.loadFailed")}>
            {isApiError(known.error) ? known.error.message : String(known.error)}
          </EmptyRow>
        ) : rows.length === 0 ? (
          <EmptyRow colSpan={4} title={t("ssh.hostKey.knownEmpty")} />
        ) : (
          rows.map((h) => (
            <tr key={`${h.host}:${h.port}`} onClick={() => setOpen(h)}>
              <td className="text-fg">
                {h.host}
                {h.port !== 22 ? `:${h.port}` : ""}
              </td>
              <td className="max-w-[300px] truncate">{h.usedBy?.length ? h.usedBy.join(", ") : DASH}</td>
              <td className="max-w-[380px] truncate font-mono text-[13px]">{h.fingerprint}</td>
              <td className="u-num">{short(h.updatedAt)}</td>
            </tr>
          ))
        )}
      </Table>
      {open && <HostKeyDialog host={open.host} port={open.port} label={open.usedBy?.[0] ?? open.host} onClose={() => setOpen(null)} />}
    </div>
  );
}
