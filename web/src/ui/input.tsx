import { forwardRef, useState, type InputHTMLAttributes, type TextareaHTMLAttributes } from "react";
import { Eye, EyeOff } from "lucide-react";
import { useTranslation } from "react-i18next";
import { cn } from "@/lib/utils";

const base =
  "hh-field w-full h-8 rounded-md border border-edge bg-surface px-2.5 text-sm text-fg " +
  "placeholder:text-fg-subtle transition-colors " +
  "hover:border-edge-strong focus:border-accent focus:outline-none focus:ring-1 focus:ring-accent " +
  "disabled:pointer-events-none disabled:opacity-50 " +
  "aria-invalid:border-danger aria-invalid:focus:ring-danger";

export const Input = forwardRef<HTMLInputElement, InputHTMLAttributes<HTMLInputElement>>(
  ({ className, ...props }, ref) => (
    <input ref={ref} className={cn(base, className)} {...props} />
  ),
);
Input.displayName = "Input";

export const Textarea = forwardRef<HTMLTextAreaElement, TextareaHTMLAttributes<HTMLTextAreaElement>>(
  ({ className, ...props }, ref) => (
    <textarea ref={ref} className={cn(base, "h-auto min-h-20 py-1.5", className)} {...props} />
  ),
);
Textarea.displayName = "Textarea";

/** PasswordInput adds a reveal toggle; reveal state never leaves the field. */
export const PasswordInput = forwardRef<HTMLInputElement, InputHTMLAttributes<HTMLInputElement>>(
  ({ className, ...props }, ref) => {
    const [visible, setVisible] = useState(false);
    const { t } = useTranslation();
    return (
      <div className="relative">
        <Input
          ref={ref}
          type={visible ? "text" : "password"}
          className={cn("pr-8", className)}
          {...props}
        />
        <button
          type="button"
          tabIndex={-1}
          aria-label={visible ? t("common.hide") : t("common.show")}
          onClick={() => setVisible((v) => !v)}
          className="text-fg-subtle hover:text-fg absolute inset-y-0 right-0 flex w-8 cursor-pointer items-center justify-center transition-colors"
        >
          {visible ? <EyeOff className="size-4" /> : <Eye className="size-4" />}
        </button>
      </div>
    );
  },
);
PasswordInput.displayName = "PasswordInput";
