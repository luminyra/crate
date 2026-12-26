import { cn } from "cn";
import { TriangleAlert } from "lucide-react";
import type { ReactNode } from "react";

// Trouble is a notice of what does not work until somebody does something: its
// name, what it means, and what to do.
export function Trouble({ title, tone = "bad", children, className }: { title: string; tone?: "bad" | "warn"; children: ReactNode; className?: string }) {
  return (
    <section aria-label={title} className={cn("flex gap-3 rounded-xl border px-4 py-4 text-sm sm:px-5", tone === "bad" ? "border-destructive/30 bg-destructive/5" : "border-warning/30 bg-warning/5", className)}>
      <TriangleAlert className={cn("mt-0.5 size-4 shrink-0", tone === "bad" ? "text-destructive" : "text-warning")} aria-hidden="true" />
      <div className="flex min-w-0 flex-1 flex-col items-start gap-2 text-pretty">
        <p className="font-medium">{title}</p>
        {children}
      </div>
    </section>
  );
}
