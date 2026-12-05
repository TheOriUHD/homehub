// Networks: the switch's VLANs and which ports carry them, read from the
// overview's `vlans` answer (the switch UI's Networks page, src/pages/Vlans.tsx,
// without its editor). Native is the port's untagged VLAN, tagged rides on
// top; the grid uses the switch UI's VLAN cell colours. A row opens the VLAN.
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { cn } from "@/lib/utils";
import { DetailSection, EmptyRow, InfoList, SidePanel, Table } from "../ui";
import { useSwitch, type SwitchModel } from "./model";
import { DeviceIcon, PortSquare, SwitchGate } from "./parts";

function membership(model: SwitchModel, vlan: number) {
  const native = model.ports.filter((p) =>
    p.vlans.some((v) => v.id === vlan && !v.tagged),
  );
  const tagged = model.ports.filter((p) =>
    p.vlans.some((v) => v.id === vlan && v.tagged),
  );
  return { native, tagged };
}

export function NetworkVlansPage() {
  const { t } = useTranslation();
  const state = useSwitch();
  const [open, setOpen] = useState<number | null>(null);
  return (
    <SwitchGate state={state}>
      {(model) => {
        const counts = new Map<number, number>();
        for (const c of model.clients)
          counts.set(c.vlan, (counts.get(c.vlan) ?? 0) + 1);
        const current = model.vlans.find((v) => v.id === open);
        return (
          <div className="h-full overflow-auto px-4 pt-3 pb-6 lg:px-5">
            <div className="mb-3 flex items-center gap-3">
              <h1 className="text-fg text-[15px]">
                {t("console.network.vlans.title")}
              </h1>
              <span className="text-fg-muted text-sm">
                {t("console.network.vlans.count", {
                  count: model.vlans.length,
                })}
              </span>
            </div>
            <Table
              minWidth={900}
              head={
                <>
                  <th>{t("console.network.panel.name")}</th>
                  <th>{t("console.network.vlans.id")}</th>
                  <th>{t("console.network.vlans.native")}</th>
                  <th>{t("console.network.vlans.tagged")}</th>
                  <th className="text-right">
                    {t("console.network.panel.clients")}
                  </th>
                  <th>
                    <span className="inline-flex gap-1">
                      {model.ports.map((p) => (
                        <span
                          key={p.number}
                          className="nw-num w-[26px] text-center text-xs font-normal"
                        >
                          {p.number}
                        </span>
                      ))}
                    </span>
                  </th>
                </>
              }
            >
              {model.vlans.length === 0 && (
                <EmptyRow
                  colSpan={6}
                  title={t("console.network.dash.noVlans")}
                />
              )}
              {model.vlans.map((v) => {
                const m = membership(model, v.id);
                return (
                  <tr
                    key={v.id}
                    className={cn(open === v.id && "is-selected")}
                    onClick={() => setOpen(v.id)}
                  >
                    <td className="text-fg">
                      {model.vlanName(v.id)}
                      {v.id === model.managementVlan && (
                        <span className="u-pill ml-2">
                          {t("console.network.vlans.management")}
                        </span>
                      )}
                    </td>
                    <td className="u-num">{v.id}</td>
                    <td>{m.native.map((p) => p.number).join(", ") || "–"}</td>
                    <td>{m.tagged.map((p) => p.number).join(", ") || "–"}</td>
                    <td className="u-num text-right">
                      {counts.get(v.id) ?? 0}
                    </td>
                    <td>
                      <span className="inline-flex gap-1">
                        {model.ports.map((p) => {
                          const mem = p.vlans.find((x) => x.id === v.id);
                          return (
                            <span
                              key={p.number}
                              className={cn(
                                "nw-vcell",
                                !mem
                                  ? "nw-vcell--none"
                                  : mem.tagged
                                    ? "nw-vcell--tagged"
                                    : "nw-vcell--native",
                              )}
                              title={`${p.name}: ${!mem ? t("console.network.vlans.notMember") : mem.tagged ? t("console.network.vlans.taggedOne") : t("console.network.vlans.nativeOne")}`}
                            >
                              {mem ? (mem.tagged ? "T" : "N") : ""}
                            </span>
                          );
                        })}
                      </span>
                    </td>
                  </tr>
                );
              })}
            </Table>
            <p className="text-fg-faint mt-3 flex items-center gap-4 text-xs">
              <span className="inline-flex items-center gap-1.5">
                <span className="nw-vcell nw-vcell--native">N</span>
                {t("console.network.vlans.nativeOne")}
              </span>
              <span className="inline-flex items-center gap-1.5">
                <span className="nw-vcell nw-vcell--tagged">T</span>
                {t("console.network.vlans.taggedOne")}
              </span>
            </p>
            {current && (
              <VlanPanel
                model={model}
                vlan={current}
                onClose={() => setOpen(null)}
              />
            )}
          </div>
        );
      }}
    </SwitchGate>
  );
}

function VlanPanel({
  model,
  vlan,
  onClose,
}: {
  model: SwitchModel;
  vlan: SwitchModel["vlans"][number];
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const m = membership(model, vlan.id);
  const clients = model.clients.filter((c) => c.vlan === vlan.id);
  const portList = (ports: SwitchModel["ports"]) =>
    ports.length ? (
      <span className="inline-flex flex-wrap justify-end gap-1.5">
        {ports.map((p) => (
          <PortSquare key={p.number} port={p} size="s" />
        ))}
      </span>
    ) : (
      "–"
    );
  return (
    <SidePanel
      open
      onClose={onClose}
      title={model.vlanName(vlan.id)}
      subtitle={`VLAN ${vlan.id}`}
    >
      <DetailSection
        title={t("console.network.panel.overview")}
        collapsible={false}
      >
        <InfoList
          rows={[
            { label: t("console.network.vlans.id"), value: String(vlan.id) },
            { label: t("console.network.vlans.switchName"), value: vlan.name },
            {
              label: t("console.network.vlans.management"),
              value:
                vlan.id === model.managementVlan
                  ? t("console.network.vlans.yesMgmt", { ip: model.ip || "–" })
                  : t("console.network.vlans.no"),
            },
            {
              label: t("console.network.vlans.native"),
              value: portList(m.native),
            },
            {
              label: t("console.network.vlans.tagged"),
              value: portList(m.tagged),
            },
          ]}
        />
      </DetailSection>
      <DetailSection
        title={`${t("console.network.panel.clients")} (${clients.length})`}
      >
        {clients.length === 0 ? (
          <p className="text-fg-muted text-sm">
            {t("console.network.panel.noClients")}
          </p>
        ) : (
          <ul className="divide-line-strong -my-1 divide-y">
            {clients.slice(0, 50).map((c) => {
              const id = model.identify(c.mac);
              return (
                <li
                  key={c.mac}
                  className="flex items-center gap-3 py-2 text-sm"
                >
                  <span className="bg-ink-700 text-fg-muted grid size-7 shrink-0 place-items-center rounded-md">
                    <DeviceIcon category={id.category} />
                  </span>
                  <span className="text-fg min-w-0 flex-1 truncate">
                    {id.name}
                  </span>
                  <span className="text-fg-faint shrink-0 text-xs">
                    {model.ports.find((p) => p.number === c.port)?.name ?? "–"}
                  </span>
                </li>
              );
            })}
          </ul>
        )}
      </DetailSection>
    </SidePanel>
  );
}
