import type { ReactNode } from "react";
import { LogoMark, Wordmark } from "./logo";

/** Centered layout for setup, sign-in, invite, and forced-change screens. */
export function AuthLayout({ children, footer }: { children: ReactNode; footer?: ReactNode }) {
  return (
    <div className="bg-bg flex min-h-full flex-col items-center justify-center px-4 py-10">
      <div className="mb-4 flex items-center gap-2">
        <LogoMark />
        <Wordmark />
      </div>
      <div className="card w-full max-w-sm p-4">
        {children}
      </div>
      {footer && <div className="text-fg-muted mt-4 text-sm">{footer}</div>}
    </div>
  );
}
