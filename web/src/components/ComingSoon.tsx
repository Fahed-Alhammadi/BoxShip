/** Placeholder for a page whose milestone task has not landed yet. */
export function ComingSoon({ title }: { title: string }) {
  return (
    <section className="space-y-2">
      <h2 className="text-base font-semibold">{title}</h2>
      <p className="text-sm text-muted">Coming soon.</p>
    </section>
  );
}
