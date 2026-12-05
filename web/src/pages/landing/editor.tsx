import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import {
  closestCenter,
  DndContext,
  DragOverlay,
  KeyboardSensor,
  PointerSensor,
  rectIntersection,
  useDroppable,
  useSensor,
  useSensors,
  type Active,
  type CollisionDetection,
  type DragEndEvent,
  type DragOverEvent,
  type DragStartEvent,
  type DroppableContainer,
  type KeyboardCoordinateGetter,
  type UniqueIdentifier,
} from "@dnd-kit/core";
import {
  arrayMove,
  rectSortingStrategy,
  SortableContext,
  sortableKeyboardCoordinates,
  useSortable,
} from "@dnd-kit/sortable";
import { CSS } from "@dnd-kit/utilities";
import { Eye, EyeOff, GripVertical, Pencil, Plus, Trash2 } from "lucide-react";
import { api, unwrap, isApiError, type ApiSchemas } from "@/lib/api";
import { LANDING_ICON_NAMES, landingIcon } from "@/lib/landing-icons";
import { cn } from "@/lib/utils";
import { Button } from "@/ui/button";
import { Dialog, DialogContent } from "@/ui/dialog";
import { Field } from "@/ui/field";
import { Input } from "@/ui/input";
import { PageLoader } from "@/ui/misc";
import { ErrorState } from "@/ui/states";
import { useToast } from "@/ui/toast";
import { Divider, TILE_BOX, TILE_GRID, TileFace, type LandingStatus } from "./tile";

type Item = ApiSchemas["LandingItem"];

const ROOT = "root";
const ZONE = "zone:";

function newId(): string {
  // crypto.randomUUID does not exist on the plain-http LAN origin.
  const bytes = crypto.getRandomValues(new Uint8Array(8));
  return Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
}

const itemId = (item: Item) => (item.type === "tile" ? item.key! : item.id!);
const isSystem = (item: Item) => item.key?.startsWith("integration:") ?? false;
const isCustom = (item: Item) => item.key?.startsWith("custom:") ?? false;
const tileTitle = (item: Item) => item.title || item.display?.title || item.key?.replace(/^caddy:/, "") || "";

/** What a save sends: the stored fields only, never the resolved display. */
function toStored(items: Item[], fallbackGroupTitle: string): Item[] {
  return items.map((item) => {
    if (item.type === "divider") return { type: item.type, id: item.id, title: item.title?.trim() || undefined };
    if (item.type === "group") {
      return {
        type: item.type,
        id: item.id,
        title: item.title?.trim() || fallbackGroupTitle,
        tiles: toStored(item.tiles ?? [], fallbackGroupTitle),
      };
    }
    return {
      type: item.type,
      key: item.key,
      hidden: item.hidden ?? false,
      title: item.title || undefined,
      url: item.url,
      icon: item.icon,
    };
  });
}

/** The container a sortable id lives in: the page, or a group's id. */
function containerOf(items: Item[], id: UniqueIdentifier): string | null {
  const text = String(id);
  if (text.startsWith(ZONE)) return text.slice(ZONE.length);
  if (items.some((item) => itemId(item) === text)) return ROOT;
  return items.find((item) => item.tiles?.some((tile) => tile.key === text))?.id ?? null;
}

function listOf(items: Item[], container: string): Item[] {
  return container === ROOT ? items : (items.find((item) => item.id === container)?.tiles ?? []);
}

function withList(items: Item[], container: string, next: Item[]): Item[] {
  if (container === ROOT) return next;
  return items.map((item) => (item.id === container ? { ...item, tiles: next } : item));
}

function findTile(items: Item[], id: string): Item | undefined {
  for (const item of items) {
    if (item.key === id) return item;
    const inside = item.tiles?.find((tile) => tile.key === id);
    if (inside) return inside;
  }
  return undefined;
}

function mapTile(items: Item[], key: string, change: (tile: Item) => Item): Item[] {
  return items.map((item) => {
    if (item.key === key) return change(item);
    if (item.tiles) return { ...item, tiles: item.tiles.map((t) => (t.key === key ? change(t) : t)) };
    return item;
  });
}

function dropTile(items: Item[], key: string): Item[] {
  return items
    .filter((item) => item.key !== key)
    .map((item) => (item.tiles ? { ...item, tiles: item.tiles.filter((t) => t.key !== key) } : item));
}

/**
 * What an active item may land on. A tile aims at other tiles, dividers and the
 * inside of groups, so a group's own box never swallows it. A group or divider
 * stays among its peers at the top level, because groups do not nest.
 */
function mayLandOn(active: Active, target: DroppableContainer): boolean {
  const from = active.data.current;
  const to = target.data.current;
  if (from?.kind === "tile") return to?.kind !== "group";
  return to?.sortable?.containerId === from?.sortable?.containerId;
}

/**
 * Closest of what the dragged item touches, else closest overall. Centres alone
 * cannot work here: a group's inside spans the page, so its centre is far from
 * a tile that is clearly within it. A tile in a group beats the group's inside,
 * which only catches what lands on empty space.
 */
const collision: CollisionDetection = (args) => {
  const targets = args.droppableContainers.filter((target) => mayLandOn(args.active, target));
  if (args.active.data.current?.kind !== "tile") {
    // A group is so tall that its own centre and corners stay nearest however
    // far it moves, so a full-width row goes by its top edge.
    const distance = (target: DroppableContainer) =>
      Math.abs((args.droppableRects.get(target.id)?.top ?? Infinity) - args.collisionRect.top);
    return [...targets]
      .sort((a, b) => distance(a) - distance(b))
      .slice(0, 1)
      .map((target) => ({ id: target.id, data: { droppableContainer: target } }));
  }
  const touching = new Set(rectIntersection({ ...args, droppableContainers: targets }).map((hit) => hit.id));
  const touched = targets.filter((target) => touching.has(target.id));
  const solid = touched.filter((target) => !String(target.id).startsWith(ZONE));
  const droppableContainers = solid.length > 0 ? solid : touched.length > 0 ? touched : targets;
  return closestCenter({ ...args, droppableContainers });
};

/** The arrow keys follow the same rule as the pointer. */
const keyboardCoordinates: KeyboardCoordinateGetter = (event, args) => {
  const { active, droppableContainers } = args.context;
  if (!active) return sortableKeyboardCoordinates(event, args);
  const limited = {
    get: (id: UniqueIdentifier) => droppableContainers.get(id),
    getEnabled: () => droppableContainers.getEnabled().filter((target) => mayLandOn(active, target)),
  } as typeof droppableContainers;
  return sortableKeyboardCoordinates(event, { ...args, context: { ...args.context, droppableContainers: limited } });
};

export default function LandingEditor({ wrapClass, onClose }: { wrapClass: string; onClose: () => void }) {
  const { t } = useTranslation();
  const toast = useToast();
  const queryClient = useQueryClient();

  const layout = useQuery({
    queryKey: ["landing-layout"],
    queryFn: async () => unwrap(await api.GET("/landing/layout")),
    staleTime: 0,
    gcTime: 0,
    refetchOnWindowFocus: false,
  });
  const suggestions = useQuery({
    queryKey: ["landing-caddy-suggestions"],
    queryFn: async () => unwrap(await api.GET("/landing/caddy-suggestions")),
    staleTime: 0,
  });

  const [items, setItems] = useState<Item[] | null>(null);
  const [version, setVersion] = useState<string | null>(null);
  const [conflict, setConflict] = useState(false);
  const [activeId, setActiveId] = useState<string | null>(null);
  const [dialog, setDialog] = useState<{ tile: Item | null } | null>(null);
  const beforeDrag = useRef<Item[] | null>(null);

  // Taken once per load, so a background refetch cannot wipe an edit.
  useEffect(() => {
    if (layout.data && (items === null || layout.data.updatedAt !== version)) {
      setItems(layout.data.items);
      setVersion(layout.data.updatedAt);
      setConflict(false);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [layout.data]);

  const save = useMutation({
    mutationFn: async () =>
      unwrap(
        await api.PUT("/landing/layout", {
          body: { items: toStored(items ?? [], t("landing.editor.newGroup")), updatedAt: version! },
        }),
      ),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ["public-landing"] });
      onClose();
    },
    onError: (err) => {
      if (isApiError(err) && err.status === 409) setConflict(true);
      else toast("error", isApiError(err) ? err.message : t("common.unknownError"));
    },
  });

  const sensors = useSensors(
    useSensor(PointerSensor, { activationConstraint: { distance: 4 } }),
    useSensor(KeyboardSensor, { coordinateGetter: keyboardCoordinates }),
  );

  const announcements = useMemo(() => {
    const name = (id: UniqueIdentifier) => {
      const all = items ?? [];
      const tile = findTile(all, String(id));
      if (tile) return tileTitle(tile);
      return all.find((item) => item.id === id)?.title || t("landing.editor.dividerName");
    };
    return {
      onDragStart: ({ active }: { active: { id: UniqueIdentifier } }) =>
        t("landing.editor.dnd.picked", { name: name(active.id) }),
      onDragOver: ({ active, over }: { active: { id: UniqueIdentifier }; over: { id: UniqueIdentifier } | null }) =>
        over ? t("landing.editor.dnd.over", { name: name(active.id), target: name(over.id) }) : undefined,
      onDragEnd: ({ active }: { active: { id: UniqueIdentifier } }) =>
        t("landing.editor.dnd.dropped", { name: name(active.id) }),
      onDragCancel: ({ active }: { active: { id: UniqueIdentifier } }) =>
        t("landing.editor.dnd.cancelled", { name: name(active.id) }),
    };
  }, [items, t]);

  if (layout.isError) {
    return <ErrorState error={layout.error} onRetry={() => void layout.refetch()} />;
  }
  if (!items) return <PageLoader className="py-16" />;

  const update = (change: (current: Item[]) => Item[]) => setItems((current) => change(current ?? []));
  const changeTile = (key: string, change: (tile: Item) => Item) => update((all) => mapTile(all, key, change));
  const changeItem = (id: string, change: (item: Item) => Item) =>
    update((all) => all.map((item) => (item.id === id ? change(item) : item)));
  const removeGroup = (id: string) =>
    update((all) => all.flatMap((item) => (item.id === id ? (item.tiles ?? []) : [item])));

  const onDragStart = ({ active }: DragStartEvent) => {
    beforeDrag.current = items;
    setActiveId(String(active.id));
  };

  // A tile changes container as soon as it is over another one, so the target
  // opens up under it; order inside a container settles on drop.
  const onDragOver = ({ active, over }: DragOverEvent) => {
    if (!over) return;
    update((all) => {
      const from = containerOf(all, active.id);
      const to = containerOf(all, over.id);
      const tile = findTile(all, String(active.id));
      if (!from || !to || from === to || !tile) return all;
      const without = dropTile(all, tile.key!);
      const next = [...listOf(without, to)];
      const at = next.findIndex((item) => itemId(item) === String(over.id));
      next.splice(at < 0 ? next.length : at, 0, tile);
      return withList(without, to, next);
    });
  };

  const onDragEnd = ({ active, over }: DragEndEvent) => {
    setActiveId(null);
    if (!over) return;
    update((all) => {
      const from = containerOf(all, active.id);
      const to = containerOf(all, over.id);
      if (!from || from !== to) return all;
      const list = listOf(all, from);
      const a = list.findIndex((item) => itemId(item) === String(active.id));
      const b = list.findIndex((item) => itemId(item) === String(over.id));
      return a < 0 || b < 0 || a === b ? all : withList(all, from, arrayMove(list, a, b));
    });
  };

  const onDragCancel = () => {
    setActiveId(null);
    if (beforeDrag.current) setItems(beforeDrag.current);
  };

  const onPage = new Set(items.flatMap((item) => [item.key, ...(item.tiles ?? []).map((tile) => tile.key)]));
  const offered = (suggestions.data ?? []).filter((site) => !onPage.has(`caddy:${site.host}`));
  const active = activeId ? findTile(items, activeId) : undefined;

  return (
    <>
      <div className="border-edge bg-bg sticky top-0 z-10 border-b">
        <div className={cn(wrapClass, "flex min-h-12 flex-wrap items-center gap-2 py-2")}>
          <Button onClick={() => setDialog({ tile: null })}>
            <Plus strokeWidth={1.5} />
            {t("landing.editor.addTile")}
          </Button>
          <Button
            onClick={() =>
              update((all) => [...all, { type: "group", id: newId(), title: t("landing.editor.newGroup"), tiles: [] }])
            }
          >
            {t("landing.editor.addGroup")}
          </Button>
          <Button onClick={() => update((all) => [...all, { type: "divider", id: newId() }])}>
            {t("landing.editor.addDivider")}
          </Button>
          <span className="ml-auto flex items-center gap-2">
            <Button variant="ghost" onClick={onClose}>
              {t("common.cancel")}
            </Button>
            <Button variant="primary" loading={save.isPending} disabled={conflict} onClick={() => save.mutate()}>
              {t("common.done")}
            </Button>
          </span>
        </div>
      </div>

      <main className={cn(wrapClass, "space-y-3 py-4")}>
        {conflict && (
          <div role="alert" className="bg-warning-soft text-warning-soft-fg flex flex-wrap items-center gap-2 rounded-md px-3 py-2 text-sm">
            <span className="min-w-0 flex-1">{t("landing.editor.conflict")}</span>
            <Button size="sm" onClick={() => void layout.refetch()}>
              {t("landing.editor.loadLatest")}
            </Button>
          </div>
        )}

        {offered.length > 0 && (
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-fg-muted text-xs">{t("landing.editor.caddySites")}</span>
            {offered.map((site) => (
              <Button
                key={site.host}
                size="sm"
                variant="ghost"
                aria-label={t("landing.editor.addSite", { host: site.host })}
                onClick={() => update((all) => [...all, { type: "tile", key: `caddy:${site.host}`, url: site.url }])}
              >
                <Plus strokeWidth={1.5} />
                <span className="font-mono">{site.host}</span>
              </Button>
            ))}
          </div>
        )}

        <DndContext
          sensors={sensors}
          collisionDetection={collision}
          onDragStart={onDragStart}
          onDragOver={onDragOver}
          onDragEnd={onDragEnd}
          onDragCancel={onDragCancel}
          accessibility={{
            announcements,
            screenReaderInstructions: { draggable: t("landing.editor.dnd.instructions") },
          }}
        >
          <SortableContext items={items.map(itemId)} strategy={rectSortingStrategy}>
            <div className={TILE_GRID}>
              {items.map((item) => {
                if (item.type === "tile") {
                  return (
                    <EditTile
                      key={item.key}
                      tile={item}
                      onToggle={() => changeTile(item.key!, (tile) => ({ ...tile, hidden: !tile.hidden }))}
                      onEdit={() => setDialog({ tile: item })}
                      onDelete={() => update((all) => dropTile(all, item.key!))}
                    />
                  );
                }
                if (item.type === "divider") {
                  return (
                    <EditDivider
                      key={item.id}
                      item={item}
                      onTitle={(title) => changeItem(item.id!, (it) => ({ ...it, title }))}
                      onDelete={() => update((all) => all.filter((it) => it.id !== item.id))}
                    />
                  );
                }
                return (
                  <EditGroup
                    key={item.id}
                    item={item}
                    onTitle={(title) => changeItem(item.id!, (it) => ({ ...it, title }))}
                    onDelete={() => removeGroup(item.id!)}
                  >
                    {(item.tiles ?? []).map((tile) => (
                      <EditTile
                        key={tile.key}
                        tile={tile}
                        onToggle={() => changeTile(tile.key!, (it) => ({ ...it, hidden: !it.hidden }))}
                        onEdit={() => setDialog({ tile })}
                        onDelete={() => update((all) => dropTile(all, tile.key!))}
                      />
                    ))}
                  </EditGroup>
                );
              })}
            </div>
          </SortableContext>
          <DragOverlay dropAnimation={null}>
            {active && (
              <div className={cn(TILE_BOX, "shadow-overlay")}>
                <TileFace title={tileTitle(active)} icon={active.icon ?? active.display?.icon} status={tileStatus(active)} />
              </div>
            )}
          </DragOverlay>
        </DndContext>
      </main>

      {dialog && (
        <TileDialog
          tile={dialog.tile}
          onClose={() => setDialog(null)}
          onSave={(saved) => {
            if (dialog.tile) changeTile(dialog.tile.key!, (tile) => ({ ...tile, ...saved }));
            else update((all) => [...all, { type: "tile", key: `custom:${newId()}`, ...saved }]);
            setDialog(null);
          }}
        />
      )}
    </>
  );
}

function tileStatus(tile: Item): LandingStatus {
  return tile.display?.status ?? "unknown";
}

function IconAction({ label, onClick, danger, children }: { label: string; onClick: () => void; danger?: boolean; children: ReactNode }) {
  return (
    <button
      type="button"
      aria-label={label}
      title={label}
      onClick={onClick}
      className={cn(
        "flex size-6 cursor-pointer items-center justify-center rounded-sm transition-colors [&_svg]:size-4",
        danger ? "text-fg-muted hover:bg-danger-soft hover:text-danger" : "text-fg-muted hover:bg-surface-hover hover:text-fg",
      )}
    >
      {children}
    </button>
  );
}

function Grip({ label, handle }: { label: string; handle: ReturnType<typeof useSortable> }) {
  return (
    <button
      type="button"
      ref={handle.setActivatorNodeRef}
      aria-label={label}
      {...handle.attributes}
      {...handle.listeners}
      className="text-fg-subtle hover:text-fg flex size-6 shrink-0 cursor-grab touch-none items-center justify-center rounded-sm transition-colors"
    >
      <GripVertical className="size-4" strokeWidth={1.5} aria-hidden />
    </button>
  );
}

function sortableStyle(handle: ReturnType<typeof useSortable>) {
  // Translate, not Transform: scaling would squash a tile passing a full-width row.
  return { transform: CSS.Translate.toString(handle.transform), transition: handle.transition };
}

function EditTile({
  tile,
  onToggle,
  onEdit,
  onDelete,
}: {
  tile: Item;
  onToggle: () => void;
  onEdit: () => void;
  onDelete: () => void;
}) {
  const { t } = useTranslation();
  const handle = useSortable({ id: tile.key!, data: { kind: "tile" } });
  const name = tileTitle(tile);
  return (
    <div
      ref={handle.setNodeRef}
      style={sortableStyle(handle)}
      data-tile={name}
      className={cn(TILE_BOX, "pl-1.5", handle.isDragging && "opacity-30")}
    >
      <div className={cn("contents", tile.hidden && "[&>*]:opacity-50")}>
        <TileFace
          title={name}
          icon={tile.icon ?? tile.display?.icon}
          status={tileStatus(tile)}
          start={<Grip label={t("landing.editor.moveTile", { name })} handle={handle} />}
          end={
            <>
              <IconAction
                label={t(tile.hidden ? "landing.editor.show" : "landing.editor.hide", { name })}
                onClick={onToggle}
              >
                {tile.hidden ? <EyeOff strokeWidth={1.5} /> : <Eye strokeWidth={1.5} />}
              </IconAction>
              <IconAction label={t("landing.editor.editTile", { name })} onClick={onEdit}>
                <Pencil strokeWidth={1.5} />
              </IconAction>
              {!isSystem(tile) && (
                <IconAction danger label={t("landing.editor.deleteTile", { name })} onClick={onDelete}>
                  <Trash2 strokeWidth={1.5} />
                </IconAction>
              )}
            </>
          }
        />
      </div>
    </div>
  );
}

function EditDivider({ item, onTitle, onDelete }: { item: Item; onTitle: (title: string) => void; onDelete: () => void }) {
  const { t } = useTranslation();
  const handle = useSortable({ id: item.id!, data: { kind: "divider" } });
  return (
    <div
      ref={handle.setNodeRef}
      style={sortableStyle(handle)}
      className={cn("col-span-full flex items-center gap-2", handle.isDragging && "opacity-30")}
    >
      <Grip label={t("landing.editor.moveDivider")} handle={handle} />
      <Input
        className="w-48"
        aria-label={t("landing.editor.dividerTitle")}
        placeholder={t("landing.editor.dividerTitle")}
        value={item.title ?? ""}
        maxLength={120}
        onChange={(e) => onTitle(e.target.value)}
      />
      <div className="min-w-0 flex-1">
        <Divider />
      </div>
      <IconAction danger label={t("landing.editor.deleteDivider")} onClick={onDelete}>
        <Trash2 strokeWidth={1.5} />
      </IconAction>
    </div>
  );
}

function EditGroup({
  item,
  onTitle,
  onDelete,
  children,
}: {
  item: Item;
  onTitle: (title: string) => void;
  onDelete: () => void;
  children: ReactNode;
}) {
  const { t } = useTranslation();
  const handle = useSortable({ id: item.id!, data: { kind: "group" } });
  const zone = useDroppable({ id: ZONE + item.id });
  const tiles = item.tiles ?? [];
  const name = item.title || t("landing.editor.newGroup");
  return (
    <section
      ref={handle.setNodeRef}
      style={sortableStyle(handle)}
      className={cn("border-edge col-span-full rounded-lg border p-3", handle.isDragging && "opacity-30")}
    >
      <div className="mb-2 flex items-center gap-2">
        <Grip label={t("landing.editor.moveGroup", { name })} handle={handle} />
        <Input
          className="w-48"
          aria-label={t("landing.editor.groupTitle")}
          value={item.title ?? ""}
          maxLength={120}
          onChange={(e) => onTitle(e.target.value)}
        />
        <span className="ml-auto">
          <IconAction danger label={t("landing.editor.deleteGroup", { name })} onClick={onDelete}>
            <Trash2 strokeWidth={1.5} />
          </IconAction>
        </span>
      </div>
      <SortableContext items={tiles.map((tile) => tile.key!)} strategy={rectSortingStrategy}>
        <div
          ref={zone.setNodeRef}
          className={cn(TILE_GRID, "min-h-20 rounded-md", zone.isOver && tiles.length === 0 && "bg-surface-hover")}
        >
          {tiles.length === 0 ? (
            <p className="text-fg-subtle col-span-full self-center text-center text-xs">{t("landing.editor.groupEmpty")}</p>
          ) : (
            children
          )}
        </div>
      </SortableContext>
    </section>
  );
}

function validUrl(text: string): boolean {
  try {
    const url = new URL(text.trim());
    return (url.protocol === "http:" || url.protocol === "https:") && /^https?:\/\//i.test(text.trim());
  } catch {
    return false;
  }
}

/** Adds a custom tile, or edits one. A system takes only a new title. */
function TileDialog({
  tile,
  onClose,
  onSave,
}: {
  tile: Item | null;
  onClose: () => void;
  onSave: (saved: Pick<Item, "title" | "url" | "icon">) => void;
}) {
  const { t } = useTranslation();
  const [title, setTitle] = useState(tile?.title ?? "");
  const [url, setUrl] = useState(tile?.url ?? "");
  const [icon, setIcon] = useState(tile?.icon ?? tile?.display?.icon ?? "globe");
  const [touched, setTouched] = useState(false);

  const custom = !tile || isCustom(tile);
  const system = !!tile && isSystem(tile);
  const urlBad = custom && !validUrl(url);
  const titleBad = custom && title.trim() === "";

  const submit = () => {
    setTouched(true);
    if (urlBad || titleBad) return;
    if (system) onSave({ title: title.trim() || undefined });
    else if (custom) onSave({ title: title.trim(), url: url.trim(), icon });
    else onSave({ title: title.trim() || undefined, icon });
  };

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent
        title={tile ? t("landing.editor.editTile", { name: tileTitle(tile) }) : t("landing.editor.addTile")}
        footer={
          <>
            <Button variant="ghost" onClick={onClose}>
              {t("common.cancel")}
            </Button>
            <Button variant="primary" onClick={submit}>
              {t("common.save")}
            </Button>
          </>
        }
      >
        <form
          className="space-y-3"
          onSubmit={(e) => {
            e.preventDefault();
            submit();
          }}
        >
          <Field
            label={t("landing.editor.title")}
            hint={system ? t("landing.editor.titleHint") : undefined}
            error={touched && titleBad ? t("common.requiredField") : null}
          >
            {(props) => (
              <Input
                {...props}
                autoFocus
                maxLength={120}
                value={title}
                placeholder={tile?.display?.title}
                onChange={(e) => setTitle(e.target.value)}
              />
            )}
          </Field>
          {custom && (
            <Field label={t("landing.editor.url")} error={touched && urlBad ? t("landing.editor.urlInvalid") : null}>
              {(props) => (
                <Input
                  {...props}
                  className="font-mono"
                  placeholder="https://service.example.com"
                  value={url}
                  onChange={(e) => setUrl(e.target.value)}
                />
              )}
            </Field>
          )}
          {!system && (
            <fieldset>
              <legend className="text-fg mb-1 text-sm font-medium">{t("landing.editor.icon")}</legend>
              <div role="radiogroup" className="grid max-h-40 grid-cols-[repeat(auto-fill,32px)] gap-1 overflow-y-auto">
                {LANDING_ICON_NAMES.map((name) => {
                  const Icon = landingIcon(name);
                  return (
                    <button
                      key={name}
                      type="button"
                      role="radio"
                      aria-checked={icon === name}
                      aria-label={name}
                      title={name}
                      onClick={() => setIcon(name)}
                      className={cn(
                        "flex size-8 cursor-pointer items-center justify-center rounded-md border transition-colors",
                        icon === name
                          ? "border-accent bg-accent-soft text-accent-soft-fg"
                          : "text-fg-muted hover:bg-surface-hover border-transparent",
                      )}
                    >
                      <Icon aria-hidden className="size-4" strokeWidth={1.5} />
                    </button>
                  );
                })}
              </div>
            </fieldset>
          )}
        </form>
      </DialogContent>
    </Dialog>
  );
}
