import { useCallback, useEffect, useSyncExternalStore } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, unwrap, type ApiSchemas } from "./api";
import { randomId } from "./utils";
import { live } from "./ws";

export type ProactiveEntry = ApiSchemas["AssistantProactiveEntry"];

/* ---- which conversation the chat shows -------------------------------------- */

/**
 * The web chat shows one conversation at a time. It used to be fixed for the
 * app session (sessionStorage, a fresh id per open), and still is by default;
 * a message the assistant started opens its own conversation instead, and the
 * page, the widget and the inbox all follow the same id through this store.
 */
const KEY = "hh-assistant-conversation";
const listeners = new Set<() => void>();

function read(): string {
  let id = sessionStorage.getItem(KEY);
  if (!id) {
    // Not crypto.randomUUID: it does not exist on the plain-http LAN origin.
    id = randomId(32);
    sessionStorage.setItem(KEY, id);
  }
  return id;
}

/** A conversation id from a link: short, and only characters ids are made of. */
export function validConversationId(id: string | null | undefined): id is string {
  return !!id && id.length <= 128 && /^[A-Za-z0-9._:-]+$/.test(id);
}

export function openAssistantConversation(id: string) {
  if (!validConversationId(id) || id === read()) return;
  sessionStorage.setItem(KEY, id);
  listeners.forEach((l) => l());
}

/** Leaves whatever is open for a fresh, empty conversation. */
export function startNewAssistantConversation() {
  sessionStorage.setItem(KEY, randomId(32));
  listeners.forEach((l) => l());
}

export function useAssistantConversation(): string {
  return useSyncExternalStore(
    (cb) => {
      listeners.add(cb);
      return () => listeners.delete(cb);
    },
    read,
  );
}

/* ---- the inbox of messages the assistant started ---------------------------- */

export const proactiveFeedKey = ["assistant", "proactive", "feed"] as const;

export function useProactiveFeed(enabled = true) {
  return useQuery({
    queryKey: proactiveFeedKey,
    queryFn: async () =>
      unwrap(await api.GET("/assistant/proactive/feed", { params: { query: { limit: 50 } } })),
    enabled,
    staleTime: 30_000,
  });
}

export function useProactiveUnread(enabled = true): number {
  const feed = useProactiveFeed(enabled);
  return (feed.data ?? []).filter((e) => !e.readAt).length;
}

/** Marks messages read, at once on screen and then on the server. */
export function useMarkProactiveRead() {
  const queryClient = useQueryClient();
  const mutation = useMutation({
    mutationFn: async (ids: string[]) => {
      await Promise.all(
        ids.map(async (id) =>
          unwrap(await api.POST("/assistant/proactive/feed/{id}/read", { params: { path: { id } } })),
        ),
      );
    },
    onMutate: (ids) => {
      const now = new Date().toISOString();
      queryClient.setQueryData<ProactiveEntry[]>(proactiveFeedKey, (cur) =>
        cur?.map((e) => (ids.includes(e.id) && !e.readAt ? { ...e, readAt: now } : e)),
      );
    },
    onError: () => void queryClient.invalidateQueries({ queryKey: proactiveFeedKey }),
  });
  const { mutate } = mutation;
  return useCallback(
    (ids: string[]) => {
      if (ids.length > 0) mutate(ids);
    },
    [mutate],
  );
}

/**
 * Opens what the assistant started in the chat: the conversation it opened,
 * with every unread message of that conversation marked read.
 */
export function useOpenProactive() {
  const queryClient = useQueryClient();
  const markRead = useMarkProactiveRead();
  return useCallback(
    (conversation: string) => {
      openAssistantConversation(conversation);
      const feed = queryClient.getQueryData<ProactiveEntry[]>(proactiveFeedKey) ?? [];
      markRead(feed.filter((e) => e.conversation === conversation && !e.readAt).map((e) => e.id));
      void queryClient.invalidateQueries({ queryKey: ["assistant", "history", conversation] });
    },
    [markRead, queryClient],
  );
}

/**
 * Keeps the inbox live: each message the assistant starts arrives on the
 * per-user "assistant.proactive" topic as the entry itself. Mount once per
 * shell; onNew hears messages not seen before (for a toast).
 */
export function useProactiveLive(onNew: (entry: ProactiveEntry) => void) {
  const queryClient = useQueryClient();
  useEffect(() => {
    return live.subscribe("assistant.proactive", (data) => {
      const entry = data as ProactiveEntry | undefined;
      if (!entry?.id || !entry.conversation) {
        void queryClient.invalidateQueries({ queryKey: proactiveFeedKey });
        return;
      }
      let fresh = true;
      queryClient.setQueryData<ProactiveEntry[]>(proactiveFeedKey, (cur) => {
        if (!cur) return cur;
        if (cur.some((e) => e.id === entry.id)) {
          fresh = false;
          return cur.map((e) => (e.id === entry.id ? entry : e));
        }
        return [entry, ...cur];
      });
      if (!queryClient.getQueryData(proactiveFeedKey)) {
        void queryClient.invalidateQueries({ queryKey: proactiveFeedKey });
      }
      // The conversation it opened now has a message in it.
      void queryClient.invalidateQueries({ queryKey: ["assistant", "history", entry.conversation] });
      if (fresh && !entry.readAt) onNew(entry);
    });
  }, [queryClient, onNew]);
}
