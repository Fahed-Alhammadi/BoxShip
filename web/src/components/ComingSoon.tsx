import { Hourglass } from "lucide-react";
import { PageHeader } from "./ui";

/** Placeholder for a page whose milestone task has not landed yet. */
export function ComingSoon({ title }: { title: string }) {
  return (
    <section className="space-y-4">
      <PageHeader title={title} />
      <div className="flex flex-col items-center gap-2 rounded-lg border border-dashed border-line-strong bg-surface px-4 py-10 text-center">
        <Hourglass aria-hidden="true" className="size-6 text-muted" />
        <p className="text-sm text-muted">Coming soon.</p>
      </div>
    </section>
  );
}
