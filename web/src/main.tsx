import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider } from "@tanstack/react-router";
import "./lib/i18n";
import "./app.css";
import { CONSOLE, GLASS } from "./lib/look";
import { AuthProvider } from "./lib/auth";
import { ToastProvider } from "./ui/toast";
import { TooltipProvider } from "./ui/tooltip";
import { router } from "./router";
import { watchForNewBuild } from "./lib/fresh";

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 15_000,
      retry: 1,
      refetchOnWindowFocus: true,
    },
  },
});

// The glass look is a stylesheet and a renderer the classic look never loads.
// The stylesheet is in before the first render, so nothing paints flat first.
if (GLASS) {
  const [, { startLiquidGlass }] = await Promise.all([import("./glass-app.css"), import("./lib/liquid-glass")]);
  startLiquidGlass();
}
if (CONSOLE) await import("./console/console.css");

watchForNewBuild(router);

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <AuthProvider>
        <TooltipProvider delayDuration={350}>
          <ToastProvider>
            <RouterProvider router={router} />
          </ToastProvider>
        </TooltipProvider>
      </AuthProvider>
    </QueryClientProvider>
  </StrictMode>,
);
