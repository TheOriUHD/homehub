import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import type { PatchpilotHost } from "@/lib/api";
import { SSHHostPicker, useSSHHosts } from "@/pages/ssh-hosts";
import { Button } from "@/ui/button";
import { Dialog, DialogContent } from "@/ui/dialog";
import { Field } from "@/ui/field";
import { Input } from "@/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/ui/select";
import { Switch } from "@/ui/switch";
import { useToast } from "@/ui/toast";
import { useBindHost, useLinkPveGuest, usePveGuests, useUpdateHost } from "./shared";

const NO_GUEST = "none";

function guestKey(g: { integrationId: string; kind: string; vmid: number }): string {
  return `${g.integrationId}:${g.kind}:${g.vmid}`;
}

function hostGuestKey(host: PatchpilotHost): string {
  return host.pveIntegrationId && host.pveKind && host.pveVmid != null
    ? guestKey({ integrationId: host.pveIntegrationId, kind: host.pveKind, vmid: host.pveVmid })
    : NO_GUEST;
}

/**
 * EditHostDialog is the add-host form again, for a host that already exists:
 * where it lives (a registry entry, or an address typed by hand), what it is
 * called, whether it may reboot itself, and the checks around patching it.
 * Saving applies only what changed, binding first — an address typed for a host
 * that is being bound is meaningless, the entry's address wins from that moment
 * on. The suggested guest stays a suggestion: a link means snapshots of that
 * guest, so it takes a click.
 */
export function EditHostDialog({
  instanceId,
  host,
  open,
  onOpenChange,
}: {
  instanceId: string;
  host: PatchpilotHost;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const { t } = useTranslation();
  const toast = useToast();
  const update = useUpdateHost(instanceId);
  const bind = useBindHost(instanceId);
  const link = useLinkPveGuest(instanceId);
  const registryHosts = useSSHHosts(open);
  const guests = usePveGuests(instanceId, host.id, open);

  const [sshHostId, setSshHostId] = useState<string | null>(host.sshHostId ?? null);
  const [hostname, setHostname] = useState(host.hostname);
  const [sshPort, setSshPort] = useState(String(host.sshPort));
  const [name, setName] = useState(host.name);
  const [autoReboot, setAutoReboot] = useState(host.autoReboot);
  const [guest, setGuest] = useState(hostGuestKey(host));
  const [snapshotEnabled, setSnapshotEnabled] = useState(host.snapshotEnabled);
  const [healthUrl, setHealthUrl] = useState(host.healthUrl ?? "");
  const [healthPort, setHealthPort] = useState(host.healthPort ? String(host.healthPort) : "");
  const [isSelf, setIsSelf] = useState(host.isSelf);
  const [saving, setSaving] = useState(false);

  // Reopening shows the host as it is now, not as the last edit left the form.
  useEffect(() => {
    if (!open) return;
    setSshHostId(host.sshHostId ?? null);
    setHostname(host.hostname);
    setSshPort(String(host.sshPort));
    setName(host.name);
    setAutoReboot(host.autoReboot);
    setGuest(hostGuestKey(host));
    setSnapshotEnabled(host.snapshotEnabled);
    setHealthUrl(host.healthUrl ?? "");
    setHealthPort(host.healthPort ? String(host.healthPort) : "");
    setIsSelf(host.isSelf);
  }, [open, host]);

  const registryHost = registryHosts.data?.find((h) => h.id === sshHostId) ?? null;
  const port = Number(sshPort);
  const manualValid = Boolean(sshHostId) || (hostname.trim() !== "" && port >= 1 && port <= 65535);
  const healthPortNumber = Number(healthPort);
  const healthPortValid = Number.isInteger(healthPortNumber) && healthPortNumber >= 0 && healthPortNumber <= 65535;
  const canSave = manualValid && healthPortValid && name.trim() !== "" && !saving;
  const guestList = guests.data ?? [];
  const suggestion = guest === NO_GUEST ? guestList.find((g) => g.suggested) : undefined;

  const errMsg = (e: unknown): string => {
    const m = (e as { message?: unknown } | null | undefined)?.message;
    return typeof m === "string" && m ? m : t("common.unknownError");
  };

  const save = async () => {
    setSaving(true);
    try {
      const bindingChanged = sshHostId !== (host.sshHostId ?? null);
      if (bindingChanged) await bind.mutateAsync({ hostId: host.id, sshHostId });
      if (guest !== hostGuestKey(host)) {
        const picked = guestList.find((g) => guestKey(g) === guest);
        await link.mutateAsync({
          hostId: host.id,
          guest: picked ? { integrationId: picked.integrationId, kind: picked.kind, vmid: picked.vmid } : null,
        });
      }
      const body: Parameters<typeof update.mutateAsync>[0]["body"] = {};
      if (name.trim() !== host.name) body.name = name.trim();
      if (autoReboot !== host.autoReboot) body.autoReboot = autoReboot;
      if (snapshotEnabled !== host.snapshotEnabled) body.snapshotEnabled = snapshotEnabled;
      if (healthUrl.trim() !== (host.healthUrl ?? "")) body.healthUrl = healthUrl.trim();
      if (healthPortNumber !== (host.healthPort ?? 0)) body.healthPort = healthPortNumber;
      if (isSelf !== host.isSelf) body.isSelf = isSelf;
      if (!sshHostId && (hostname.trim() !== host.hostname || port !== host.sshPort || bindingChanged)) {
        body.hostname = hostname.trim();
        body.sshPort = port;
      }
      if (Object.keys(body).length > 0) await update.mutateAsync({ hostId: host.id, body });
      toast("success", t("patchpilot.editHost.saved"));
      onOpenChange(false);
    } catch (e) {
      toast("error", errMsg(e));
    } finally {
      setSaving(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        title={t("patchpilot.editHost.title", { name: host.name })}
        description={t("patchpilot.editHost.intro")}
        footer={
          <>
            <Button variant="ghost" onClick={() => onOpenChange(false)}>
              {t("common.cancel")}
            </Button>
            <Button variant="primary" disabled={!canSave} loading={saving} onClick={() => void save()}>
              {t("common.save")}
            </Button>
          </>
        }
      >
        <div className="space-y-4">
          <Field label={t("patchpilot.addHost.source")} hint={t("patchpilot.addHost.sourceHint")}>
            {() => (
              <SSHHostPicker
                value={sshHostId}
                onChange={(id) => {
                  const picked = registryHosts.data?.find((h) => h.id === id) ?? null;
                  if (picked && (name.trim() === "" || name === registryHost?.name)) setName(picked.name);
                  setSshHostId(id);
                }}
              />
            )}
          </Field>

          {registryHost ? (
            <div className="space-y-1">
              <p className="text-fg-muted font-mono text-xs">
                {registryHost.username}@{registryHost.hostname}:{registryHost.port}
              </p>
              <p className="text-fg-subtle text-xs">{t("patchpilot.editHost.addressFromRegistry")}</p>
            </div>
          ) : (
            <div className="grid gap-4 sm:grid-cols-[1fr_7rem]">
              <Field label={t("patchpilot.addHost.hostname")} hint={t("patchpilot.editHost.addressHint")}>
                {(p) => (
                  <Input
                    {...p}
                    spellCheck={false}
                    autoComplete="off"
                    className="font-mono text-sm"
                    value={hostname}
                    onChange={(e) => setHostname(e.target.value)}
                  />
                )}
              </Field>
              <Field label={t("patchpilot.addHost.port")}>
                {(p) => <Input {...p} type="number" value={sshPort} onChange={(e) => setSshPort(e.target.value)} />}
              </Field>
            </div>
          )}

          <Field label={t("patchpilot.addHost.name")}>
            {(p) => <Input {...p} value={name} onChange={(e) => setName(e.target.value)} />}
          </Field>

          <div className="border-edge flex items-start gap-3 rounded-lg border px-3 py-2">
            <div className="min-w-0 flex-1">
              <p className="text-fg text-sm font-medium">{t("patchpilot.addHost.autoReboot")}</p>
              <p className="text-fg-subtle text-xs">{t("patchpilot.addHost.autoRebootHint")}</p>
            </div>
            <Switch checked={autoReboot} onCheckedChange={setAutoReboot} />
          </div>

          <Field label={t("patchpilot.editHost.guest")} hint={t("patchpilot.editHost.guestHint")}>
            {() => (
              <Select value={guest} onValueChange={setGuest}>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value={NO_GUEST}>{t("patchpilot.editHost.guestNone")}</SelectItem>
                  {guest !== NO_GUEST && !guestList.some((g) => guestKey(g) === guest) && (
                    <SelectItem value={guest}>{t("patchpilot.editHost.guestLinked", { vmid: host.pveVmid })}</SelectItem>
                  )}
                  {guestList.map((g) => (
                    <SelectItem key={guestKey(g)} value={guestKey(g)}>
                      {`${g.name} (${g.vmid}, ${g.node})`}
                      {g.suggested ? ` · ${t("patchpilot.editHost.guestSuggested")}` : ""}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            )}
          </Field>
          {suggestion && (
            <Button variant="secondary" size="sm" onClick={() => setGuest(guestKey(suggestion))}>
              {t("patchpilot.editHost.useSuggestion", { name: suggestion.name })}
            </Button>
          )}

          {guest !== NO_GUEST && (
            <div className="border-edge flex items-start gap-3 rounded-lg border px-3 py-2">
              <div className="min-w-0 flex-1">
                <p className="text-fg text-sm font-medium">{t("patchpilot.editHost.snapshot")}</p>
                <p className="text-fg-subtle text-xs">{t("patchpilot.editHost.snapshotHint")}</p>
              </div>
              <Switch checked={snapshotEnabled} onCheckedChange={setSnapshotEnabled} />
            </div>
          )}

          <div className="grid gap-4 sm:grid-cols-[1fr_7rem]">
            <Field label={t("patchpilot.editHost.healthUrl")} hint={t("patchpilot.editHost.healthUrlHint")}>
              {(p) => (
                <Input
                  {...p}
                  spellCheck={false}
                  autoComplete="off"
                  placeholder="https://"
                  className="font-mono text-sm"
                  value={healthUrl}
                  onChange={(e) => setHealthUrl(e.target.value)}
                />
              )}
            </Field>
            <Field label={t("patchpilot.editHost.healthPort")}>
              {(p) => (
                <Input {...p} type="number" value={healthPort} onChange={(e) => setHealthPort(e.target.value)} />
              )}
            </Field>
          </div>

          <div className="border-edge flex items-start gap-3 rounded-lg border px-3 py-2">
            <div className="min-w-0 flex-1">
              <p className="text-fg text-sm font-medium">{t("patchpilot.editHost.isSelf")}</p>
              <p className="text-fg-subtle text-xs">{t("patchpilot.editHost.isSelfHint")}</p>
            </div>
            <Switch checked={isSelf} onCheckedChange={setIsSelf} />
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}
